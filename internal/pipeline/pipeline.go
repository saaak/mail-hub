// Package pipeline glues mail parsing, code extraction, storage and push
// delivery. Both the IMAP poller and the built-in SMTP server feed it.
package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mailhub/internal/extract"
	"mailhub/internal/mailparse"
	"mailhub/internal/push"
	"mailhub/internal/store"
)

// CaptureAccountID is the synthetic account id used by the built-in SMTP
// capture inbox (route key 0).
const CaptureAccountID = 0

// CaptureAccountName is shown for messages caught by the built-in SMTP server.
const CaptureAccountName = "内网捕获"

// RawMail is a message as received from an IMAP poll or SMTP DATA.
type RawMail struct {
	Source      string // imap | smtp
	AccountID   int64
	AccountName string
	UID         uint32
	DedupeKey   string
	SubjectHint string
	FromHint    string
	ToHint      string
	Raw         []byte
}

// Processor runs the full ingest path for one message.
type Processor struct {
	store      *store.Store
	extractor  *extract.Extractor
	dispatcher *Dispatcher
	retain     int
	logger     *slog.Logger
}

func NewProcessor(st *store.Store, ex *extract.Extractor, disp *Dispatcher, retain int, logger *slog.Logger) *Processor {
	return &Processor{store: st, extractor: ex, dispatcher: disp, retain: retain, logger: logger}
}

// Process parses the raw message, stores it (deduplicated), extracts a
// verification code and pushes it to every channel routed from the account.
func (p *Processor) Process(ctx context.Context, rm RawMail) (int64, error) {
	parsed := mailparse.Parse(rm.Raw)
	subject := strings.TrimSpace(rm.SubjectHint)
	if subject == "" {
		subject = parsed.Subject
	}
	from := parsed.From
	if from == "" {
		from = rm.FromHint
	}
	to := parsed.To
	if to == "" {
		to = rm.ToHint
	}
	accountName := rm.AccountName
	if accountName == "" && rm.AccountID == CaptureAccountID {
		accountName = CaptureAccountName
	}
	date := parsed.Date
	if date.IsZero() {
		date = time.Now()
	}
	msg := &store.Message{
		DedupeKey: rm.DedupeKey,
		Source:    rm.Source,
		AccountID: rm.AccountID,
		UID:       rm.UID,
		MessageID: parsed.MessageID,
		Subject:   subject,
		FromAddr:  from,
		ToAddr:    to,
		Date:      date,
		TextBody:  parsed.Text,
		HTMLBody:  parsed.HTML,
		Raw:       rm.Raw,
		Size:      len(rm.Raw),
	}
	id, inserted, err := p.store.InsertMessage(msg)
	if err != nil {
		return 0, err
	}
	if !inserted {
		return id, nil
	}
	if p.retain > 0 {
		if err := p.store.PruneMessages(p.retain); err != nil && p.logger != nil {
			p.logger.Warn("prune messages failed", "error", err)
		}
	}

	res := p.extractor.Extract(ctx, subject, from, parsed.Text)
	if err := p.store.SetMessageExtraction(id, res.IsCode, res.Code, res.Purpose, res.Method); err != nil {
		return id, err
	}
	if res.IsCode && p.dispatcher != nil {
		p.dispatcher.Dispatch(ctx, id, res.Code, res.Purpose, subject, from, rm.AccountID, accountName, date)
	}
	return id, nil
}

// Dispatcher fans one notice out to the channels routed from an account.
type Dispatcher struct {
	store   *store.Store
	timeout time.Duration
	baseURL string
	logger  *slog.Logger
}

func NewDispatcher(st *store.Store, timeout time.Duration, baseURL string, logger *slog.Logger) *Dispatcher {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Dispatcher{store: st, timeout: timeout, baseURL: strings.TrimRight(baseURL, "/"), logger: logger}
}

// Dispatch sends the notice to all enabled channels routed from accountID.
// It returns true when at least one channel accepted the notification.
func (d *Dispatcher) Dispatch(ctx context.Context, messageID int64, code, purpose, subject, from string, accountID int64, accountName string, receivedAt time.Time) bool {
	channels, err := d.store.ChannelsForAccount(accountID)
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("load channels failed", "account_id", accountID, "error", err)
		}
		return false
	}
	if len(channels) == 0 {
		return false
	}
	notice := push.Notice{
		Code:       code,
		Purpose:    purpose,
		Subject:    subject,
		From:       from,
		Account:    accountName,
		ReceivedAt: receivedAt,
		MessageID:  messageID,
	}
	if d.baseURL != "" {
		notice.URL = fmt.Sprintf("%s/?msg=%d", d.baseURL, messageID)
	}
	var wg sync.WaitGroup
	var anyOK atomic.Bool
	for _, ch := range channels {
		wg.Add(1)
		go func(ch store.Channel) {
			defer wg.Done()
			status, errMsg := "sent", ""
			sender, err := push.Build(ch.Type, ch.Config)
			if err == nil {
				sendCtx, cancel := context.WithTimeout(ctx, d.timeout)
				err = sender.Send(sendCtx, notice)
				cancel()
			}
			if err != nil {
				status, errMsg = "failed", err.Error()
				if d.logger != nil {
					d.logger.Warn("push failed", "channel", ch.Name, "type", ch.Type, "error", err)
				}
			} else {
				anyOK.Store(true)
			}
			if lerr := d.store.AddPushLog(messageID, ch.ID, status, errMsg); lerr != nil && d.logger != nil {
				d.logger.Warn("write push log failed", "error", lerr)
			}
		}(ch)
	}
	wg.Wait()
	if anyOK.Load() {
		if err := d.store.SetMessagePushed(messageID); err != nil && d.logger != nil {
			d.logger.Warn("mark pushed failed", "error", err)
		}
	}
	return anyOK.Load()
}
