// Package imapwatch keeps one long-lived IMAP session per mailbox. When the
// server supports IDLE the session stays idle and reacts to the server's
// EXISTS notifications, so a new verification code is handled within
// seconds; servers without IDLE fall back to polling. Every session reconnects
// with backoff on failure.
package imapwatch

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"mailhub/internal/netproxy"
	"mailhub/internal/pipeline"
	"mailhub/internal/store"
)

// Poller supervises one watcher goroutine per enabled mailbox.
type Poller struct {
	store           *store.Store
	proc            *pipeline.Processor
	logger          *slog.Logger
	dialTimeout     time.Duration
	defaultInterval time.Duration
	proxy           func() string

	// The watchers map is only touched by the Run goroutine.
	watchers map[int64]*watcher
	wake     chan struct{}
	restart  chan struct{}
}

type watcher struct {
	cancel    context.CancelFunc
	updatedAt time.Time
}

func NewPoller(st *store.Store, proc *pipeline.Processor, logger *slog.Logger, dialTimeout, defaultInterval time.Duration, proxy func() string) *Poller {
	if dialTimeout <= 0 {
		dialTimeout = 30 * time.Second
	}
	if defaultInterval <= 0 {
		defaultInterval = 60 * time.Second
	}
	if proxy == nil {
		proxy = func() string { return "" }
	}
	return &Poller{
		store:           st,
		proc:            proc,
		logger:          logger,
		dialTimeout:     dialTimeout,
		defaultInterval: defaultInterval,
		proxy:           proxy,
		watchers:        map[int64]*watcher{},
		wake:            make(chan struct{}, 1),
		restart:         make(chan struct{}, 1),
	}
}

// Run reconciles watchers until ctx is cancelled. Account changes (new,
// edited, disabled, deleted) are picked up on the next reconcile.
func (p *Poller) Run(ctx context.Context) {
	p.reconcile(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.stopAll()
			return
		case <-ticker.C:
			p.reconcile(ctx)
		case <-p.wake:
			p.reconcile(ctx)
		case <-p.restart:
			p.stopAll()
			p.reconcile(ctx)
		}
	}
}

// Trigger asks the supervisor to reconcile watchers now. It never blocks.
func (p *Poller) Trigger(_ int64) {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Restart drops every live session so mailboxes reconnect with the current
// settings (for example, after the outbound proxy changes).
func (p *Poller) Restart() {
	select {
	case p.restart <- struct{}{}:
	default:
	}
}

func (p *Poller) stopAll() {
	for id, w := range p.watchers {
		w.cancel()
		delete(p.watchers, id)
	}
}

func (p *Poller) reconcile(ctx context.Context) {
	accounts, err := p.store.ListAccounts()
	if err != nil {
		p.logger.Error("list accounts failed", "error", err)
		return
	}
	seen := make(map[int64]bool, len(accounts))
	for i := range accounts {
		acc := accounts[i]
		if !acc.Enabled {
			continue
		}
		seen[acc.ID] = true
		w := p.watchers[acc.ID]
		if w != nil && w.updatedAt.Equal(acc.UpdatedAt) {
			continue
		}
		if w != nil {
			w.cancel()
		}
		wctx, cancel := context.WithCancel(ctx)
		p.watchers[acc.ID] = &watcher{cancel: cancel, updatedAt: acc.UpdatedAt}
		go p.watch(wctx, acc.ID)
	}
	for id, w := range p.watchers {
		if !seen[id] {
			w.cancel()
			delete(p.watchers, id)
		}
	}
}

// watch keeps one account connected, retrying with exponential backoff.
func (p *Poller) watch(ctx context.Context, id int64) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		acc, err := p.store.GetAccount(id)
		if err != nil {
			if err != store.ErrNotFound {
				p.logger.Warn("load account failed", "id", id, "error", err)
			}
			return
		}
		if !acc.Enabled {
			return
		}
		start := time.Now()
		err = p.session(ctx, acc)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = fmt.Errorf("connection closed")
		}
		_ = p.store.SetAccountError(acc.ID, err.Error())
		p.logger.Warn("imap session failed", "account", acc.Name, "error", err, "retry_in", backoff.String())
		// A session that stayed up for a while was healthy; don't keep a long backoff.
		if time.Since(start) > 2*time.Minute {
			backoff = 2 * time.Second
		}
		if err := sleepCtx(ctx, backoff); err != nil {
			return
		}
		backoff *= 2
		if backoff > 60*time.Second {
			backoff = 60 * time.Second
		}
	}
}

// syncState is the in-memory copy of an account's UID cursor for one session.
type syncState struct {
	uidValidity uint32
	lastUID     uint32
}

// session connects, catches up, then idles (or polls if IDLE is unsupported).
func (p *Poller) session(ctx context.Context, acc *store.Account) error {
	updates := make(chan struct{}, 1)
	handler := &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data.NumMessages != nil {
				select {
				case updates <- struct{}{}:
				default:
				}
			}
		},
	}
	c, err := dial(acc, p.dialTimeout, handler, p.proxy())
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(acc.Username, acc.Password).Wait(); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	defer func() { _ = c.Logout().Wait() }()

	folder := acc.Folder
	if folder == "" {
		folder = "INBOX"
	}
	selected, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return fmt.Errorf("select %s: %w", folder, err)
	}
	state := syncState{uidValidity: acc.UIDValidity, lastUID: acc.LastUID}
	if err := p.syncMessages(ctx, c, acc, &state, selected); err != nil {
		return err
	}

	interval := time.Duration(acc.PollIntervalSec) * time.Second
	if interval < 10*time.Second {
		interval = p.defaultInterval
	}

	if !c.Caps().Has(imap.CapIdle) {
		// Fallback for servers without IDLE: check new UIDs on every interval.
		for {
			if err := sleepCtx(ctx, interval); err != nil {
				return nil
			}
			if err := p.syncMessages(ctx, c, acc, &state, selected); err != nil {
				return err
			}
		}
	}

	// IDLE: the server pushes an EXISTS update when new mail arrives. A timer
	// forces a safety resync even if the server stays silent.
	idleCheck := interval
	if idleCheck < 60*time.Second {
		idleCheck = 60 * time.Second
	}
	for {
		// Drop a stale update that may have been queued during SELECT/sync.
		select {
		case <-updates:
		default:
		}
		cmd, err := c.Idle()
		if err != nil {
			return fmt.Errorf("idle: %w", err)
		}
		timer := time.NewTimer(idleCheck)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = cmd.Close()
			_ = cmd.Wait()
			return nil
		case <-updates:
			timer.Stop()
		case <-timer.C:
		}
		if err := cmd.Close(); err != nil {
			_ = cmd.Wait()
			return err
		}
		if err := cmd.Wait(); err != nil {
			return err
		}
		if err := p.syncMessages(ctx, c, acc, &state, selected); err != nil {
			return err
		}
	}
}

// syncMessages fetches everything after the stored UID cursor and feeds it to
// the processor. It also records the baseline on the first session (or when
// UIDVALIDITY changes) so old mail is never replayed.
func (p *Poller) syncMessages(ctx context.Context, c *imapclient.Client, acc *store.Account, state *syncState, selected *imap.SelectData) error {
	_ = p.store.SetAccountPolled(acc.ID, time.Now())

	if state.uidValidity == 0 || state.uidValidity != selected.UIDValidity {
		baseline := uint32(0)
		if selected.UIDNext > 0 {
			baseline = uint32(selected.UIDNext) - 1
		}
		state.uidValidity = selected.UIDValidity
		state.lastUID = baseline
		if err := p.store.SetAccountSync(acc.ID, state.uidValidity, baseline); err != nil {
			return err
		}
		p.logger.Info("imap baseline recorded", "account", acc.Name, "uidvalidity", state.uidValidity, "last_uid", baseline)
		return nil
	}

	last := state.lastUID
	var searchSet imap.UIDSet
	searchSet.AddRange(imap.UID(last+1), 0) // open-ended: last+1 .. *
	searchData, err := c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{searchSet}}, &imap.SearchOptions{ReturnAll: true}).Wait()
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	var fresh []imap.UID
	for _, u := range searchData.AllUIDs() {
		if uint32(u) > last {
			fresh = append(fresh, u)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i] < fresh[j] })

	const chunkSize = 20
	for i := 0; i < len(fresh); i += chunkSize {
		end := i + chunkSize
		if end > len(fresh) {
			end = len(fresh)
		}
		chunk := fresh[i:end]
		var uidSet imap.UIDSet
		for _, u := range chunk {
			uidSet.AddNum(u)
		}
		fetchOpts := &imap.FetchOptions{
			UID:          true,
			Envelope:     true,
			InternalDate: true,
			BodySection:  []*imap.FetchItemBodySection{{Peek: true}},
		}
		bufs, err := c.Fetch(uidSet, fetchOpts).Collect()
		if err != nil {
			return fmt.Errorf("fetch: %w", err)
		}
		sort.Slice(bufs, func(i, j int) bool { return bufs[i].UID < bufs[j].UID })
		for _, buf := range bufs {
			uid := uint32(buf.UID)
			if uid <= last {
				continue
			}
			raw := buf.FindBodySection(&imap.FetchItemBodySection{})
			rm := pipeline.RawMail{
				Source:      "imap",
				AccountID:   acc.ID,
				AccountName: acc.Name,
				UID:         uid,
				DedupeKey:   fmt.Sprintf("imap:%d:%d:%d", acc.ID, state.uidValidity, uid),
				Raw:         raw,
			}
			if buf.Envelope != nil {
				rm.SubjectHint = buf.Envelope.Subject
				if len(buf.Envelope.From) > 0 {
					rm.FromHint = buf.Envelope.From[0].Addr()
				}
			}
			if _, err := p.proc.Process(ctx, rm); err != nil {
				return fmt.Errorf("process uid %d: %w", uid, err)
			}
			last = uid
			state.lastUID = uid
			if err := p.store.SetAccountSync(acc.ID, state.uidValidity, uid); err != nil {
				return err
			}
		}
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// TestConnection opens a read-only IMAP session like the watcher and reports
// whether login and mailbox selection succeed. Used by the web UI.
func TestConnection(acc store.Account, timeout time.Duration, proxyURL string) error {
	c, err := dial(&acc, timeout, nil, proxyURL)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(acc.Username, acc.Password).Wait(); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	defer func() { _ = c.Logout().Wait() }()
	folder := acc.Folder
	if folder == "" {
		folder = "INBOX"
	}
	if _, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return fmt.Errorf("select %s: %w", folder, err)
	}
	return nil
}

func dial(acc *store.Account, timeout time.Duration, handler *imapclient.UnilateralDataHandler, proxyURL string) (*imapclient.Client, error) {
	addr := net.JoinHostPort(acc.Host, strconv.Itoa(acc.Port))
	dialCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	dialFn, err := netproxy.DialFunc(proxyURL, timeout)
	if err != nil {
		return nil, err
	}
	conn, err := dialFn(dialCtx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	opts := &imapclient.Options{
		TLSConfig:             &tls.Config{ServerName: acc.Host, MinVersion: tls.VersionTLS12},
		UnilateralDataHandler: handler,
	}
	switch strings.ToLower(acc.Security) {
	case "none", "insecure", "plain":
		return imapclient.New(conn, opts), nil
	case "starttls":
		c, err := imapclient.NewStartTLS(conn, opts)
		if err != nil {
			return nil, err
		}
		return c, nil
	default:
		tlsConn := tls.Client(conn, opts.TLSConfig)
		if err := tlsConn.HandshakeContext(dialCtx); err != nil {
			conn.Close()
			return nil, err
		}
		return imapclient.New(tlsConn, opts), nil
	}
}
