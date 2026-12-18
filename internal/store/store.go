// Package store is mail-hub's SQLite persistence layer: accounts, channels,
// routing, messages and push logs. All secrets (mailbox passwords) are
// encrypted at rest when a storage secret is configured.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db  *sql.DB
	box *secretBox
	now func() time.Time
}

// secretBox encrypts values with AES-256-GCM. A nil key stores plaintext.
type secretBox struct {
	aead cipher.AEAD
}

const encPrefix = "enc:v1:"

// ProxySettingKey is the settings row holding the runtime outbound proxy URL.
const ProxySettingKey = "outbound_proxy"

// AISettingKey is the settings row holding the runtime AI extractor config.
const AISettingKey = "ai_config"

func newSecretBox(secret string) (*secretBox, error) {
	if secret == "" {
		return &secretBox{}, nil
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &secretBox{aead: aead}, nil
}

func (b *secretBox) Encrypt(plain string) (string, error) {
	if plain == "" || b.aead == nil {
		return plain, nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (b *secretBox) Decrypt(stored string) (string, error) {
	if stored == "" || !strings.HasPrefix(stored, encPrefix) {
		return stored, nil
	}
	if b.aead == nil {
		return "", errors.New("stored credential is encrypted but no storage secret is configured")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil {
		return "", err
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("stored credential is truncated")
	}
	plain, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt stored credential (wrong storage secret?)")
	}
	return string(plain), nil
}

// Open opens (and creates if needed) the SQLite database at path.
func Open(path, secret string) (*Store, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create data dir: %w", err)
			}
		}
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	if path == ":memory:" {
		dsn = "file::memory:?cache=shared"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection is plenty for this workload and avoids SQLITE_BUSY games.
	db.SetMaxOpenConns(1)
	box, err := newSecretBox(secret)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, box: box, now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS accounts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			host TEXT NOT NULL,
			port INTEGER NOT NULL DEFAULT 993,
			security TEXT NOT NULL DEFAULT 'tls',
			username TEXT NOT NULL,
			password TEXT NOT NULL DEFAULT '',
			folder TEXT NOT NULL DEFAULT 'INBOX',
			poll_interval_sec INTEGER NOT NULL DEFAULT 60,
			enabled INTEGER NOT NULL DEFAULT 1,
			uid_validity INTEGER NOT NULL DEFAULT 0,
			last_uid INTEGER NOT NULL DEFAULT 0,
			last_poll_at TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			config TEXT NOT NULL DEFAULT '{}',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS routes (
			account_id INTEGER NOT NULL,
			channel_id INTEGER NOT NULL,
			PRIMARY KEY (account_id, channel_id)
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			dedupe_key TEXT NOT NULL UNIQUE,
			source TEXT NOT NULL,
			account_id INTEGER NOT NULL DEFAULT 0,
			uid INTEGER NOT NULL DEFAULT 0,
			message_id TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			from_addr TEXT NOT NULL DEFAULT '',
			to_addr TEXT NOT NULL DEFAULT '',
			date TEXT NOT NULL DEFAULT '',
			text_body TEXT NOT NULL DEFAULT '',
			html_body TEXT NOT NULL DEFAULT '',
			raw BLOB,
			size INTEGER NOT NULL DEFAULT 0,
			has_code INTEGER NOT NULL DEFAULT 0,
			code TEXT NOT NULL DEFAULT '',
			purpose TEXT NOT NULL DEFAULT '',
			extract_method TEXT NOT NULL DEFAULT '',
			pushed INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_source ON messages(source)`,
		`CREATE TABLE IF NOT EXISTS push_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			message_id INTEGER NOT NULL,
			channel_id INTEGER NOT NULL,
			status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL DEFAULT ''
		)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}
	}
	return t
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------- Accounts ----------

type Account struct {
	ID              int64
	Name            string
	Email           string
	Host            string
	Port            int
	Security        string // tls | starttls | none
	Username        string
	Password        string `json:"-"`
	Folder          string
	PollIntervalSec int
	Enabled         bool
	UIDValidity     uint32
	LastUID         uint32
	LastPollAt      time.Time
	LastError       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

const accountColumns = `id, name, email, host, port, security, username, password, folder,
	poll_interval_sec, enabled, uid_validity, last_uid, last_poll_at, last_error, created_at, updated_at`

func (s *Store) scanAccount(row interface{ Scan(...any) error }) (*Account, error) {
	var a Account
	var encPwd, lastPoll, created, updated string
	var enabled, uidValidity int64
	err := row.Scan(&a.ID, &a.Name, &a.Email, &a.Host, &a.Port, &a.Security, &a.Username, &encPwd,
		&a.Folder, &a.PollIntervalSec, &enabled, &uidValidity, &a.LastUID, &lastPoll, &a.LastError, &created, &updated)
	if err != nil {
		return nil, err
	}
	a.Password, err = s.box.Decrypt(encPwd)
	if err != nil {
		return nil, err
	}
	a.Enabled = enabled != 0
	a.UIDValidity = uint32(uidValidity)
	a.LastPollAt = parseTime(lastPoll)
	a.CreatedAt = parseTime(created)
	a.UpdatedAt = parseTime(updated)
	return &a, nil
}

func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT ` + accountColumns + ` FROM accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) GetAccount(id int64) (*Account, error) {
	row := s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, id)
	a, err := s.scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

var ErrNotFound = errors.New("not found")

// CreateAccount inserts a new mailbox account. The caller supplies the
// plaintext password; it is encrypted before hitting the database.
func (s *Store) CreateAccount(a *Account) error {
	if a.Port == 0 {
		a.Port = 993
	}
	if a.Security == "" {
		a.Security = "tls"
	}
	if a.Folder == "" {
		a.Folder = "INBOX"
	}
	if a.PollIntervalSec < 10 {
		a.PollIntervalSec = 60
	}
	now := s.now()
	encPwd, err := s.box.Encrypt(a.Password)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`INSERT INTO accounts
		(name, email, host, port, security, username, password, folder, poll_interval_sec, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Email, a.Host, a.Port, a.Security, a.Username, encPwd, a.Folder, a.PollIntervalSec,
		boolInt(a.Enabled), fmtTime(now), fmtTime(now))
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	a.CreatedAt, a.UpdatedAt = now, now
	return nil
}

// UpdateAccount updates settings. An empty Password keeps the stored secret.
func (s *Store) UpdateAccount(a *Account) error {
	if a.Port == 0 {
		a.Port = 993
	}
	if a.Security == "" {
		a.Security = "tls"
	}
	if a.Folder == "" {
		a.Folder = "INBOX"
	}
	if a.PollIntervalSec < 10 {
		a.PollIntervalSec = 60
	}
	now := s.now()
	var err error
	if a.Password != "" {
		var encPwd string
		encPwd, err = s.box.Encrypt(a.Password)
		if err != nil {
			return err
		}
		_, err = s.db.Exec(`UPDATE accounts SET name=?, email=?, host=?, port=?, security=?, username=?,
			password=?, folder=?, poll_interval_sec=?, enabled=?, updated_at=? WHERE id=?`,
			a.Name, a.Email, a.Host, a.Port, a.Security, a.Username, encPwd, a.Folder, a.PollIntervalSec,
			boolInt(a.Enabled), fmtTime(now), a.ID)
	} else {
		_, err = s.db.Exec(`UPDATE accounts SET name=?, email=?, host=?, port=?, security=?, username=?,
			folder=?, poll_interval_sec=?, enabled=?, updated_at=? WHERE id=?`,
			a.Name, a.Email, a.Host, a.Port, a.Security, a.Username, a.Folder, a.PollIntervalSec,
			boolInt(a.Enabled), fmtTime(now), a.ID)
	}
	if err != nil {
		return err
	}
	a.UpdatedAt = now
	return nil
}

func (s *Store) DeleteAccount(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM push_log WHERE message_id IN (SELECT id FROM messages WHERE account_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE account_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM routes WHERE account_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM accounts WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAccountPolled records that a poll started at t.
func (s *Store) SetAccountPolled(id int64, t time.Time) error {
	_, err := s.db.Exec(`UPDATE accounts SET last_poll_at = ?, last_error = '' WHERE id = ?`, fmtTime(t), id)
	return err
}

// SetAccountSync records the new UID cursor after a successful poll.
func (s *Store) SetAccountSync(id int64, uidValidity, lastUID uint32) error {
	_, err := s.db.Exec(`UPDATE accounts SET uid_validity = ?, last_uid = ?, last_error = '' WHERE id = ?`,
		uidValidity, lastUID, id)
	return err
}

func (s *Store) SetAccountError(id int64, msg string) error {
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, err := s.db.Exec(`UPDATE accounts SET last_error = ? WHERE id = ?`, msg, id)
	return err
}

// ---------- Channels ----------

type Channel struct {
	ID        int64
	Name      string
	Type      string
	Config    string // JSON object, shape depends on Type
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (s *Store) ListChannels() ([]Channel, error) {
	rows, err := s.db.Query(`SELECT id, name, type, config, enabled, created_at, updated_at FROM channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		var enabled int
		var created, updated string
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.Config, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		c.Enabled = enabled != 0
		c.CreatedAt, c.UpdatedAt = parseTime(created), parseTime(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(id int64) (*Channel, error) {
	var c Channel
	var enabled int
	var created, updated string
	err := s.db.QueryRow(`SELECT id, name, type, config, enabled, created_at, updated_at FROM channels WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Type, &c.Config, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Enabled = enabled != 0
	c.CreatedAt, c.UpdatedAt = parseTime(created), parseTime(updated)
	return &c, nil
}

func (s *Store) CreateChannel(c *Channel) error {
	if c.Config == "" {
		c.Config = "{}"
	}
	now := s.now()
	res, err := s.db.Exec(`INSERT INTO channels (name, type, config, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		c.Name, c.Type, c.Config, boolInt(c.Enabled), fmtTime(now), fmtTime(now))
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	c.CreatedAt, c.UpdatedAt = now, now
	return nil
}

func (s *Store) UpdateChannel(c *Channel) error {
	if c.Config == "" {
		c.Config = "{}"
	}
	now := s.now()
	_, err := s.db.Exec(`UPDATE channels SET name=?, type=?, config=?, enabled=?, updated_at=? WHERE id=?`,
		c.Name, c.Type, c.Config, boolInt(c.Enabled), fmtTime(now), c.ID)
	if err != nil {
		return err
	}
	c.UpdatedAt = now
	return nil
}

func (s *Store) DeleteChannel(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM routes WHERE channel_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM channels WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ChannelsForAccount returns enabled channels routed from an account (0 means
// the built-in SMTP capture inbox).
func (s *Store) ChannelsForAccount(accountID int64) ([]Channel, error) {
	rows, err := s.db.Query(`SELECT c.id, c.name, c.type, c.config, c.enabled, c.created_at, c.updated_at
		FROM channels c JOIN routes r ON r.channel_id = c.id
		WHERE r.account_id = ? AND c.enabled = 1 ORDER BY c.id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		var enabled int
		var created, updated string
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.Config, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		c.Enabled = enabled != 0
		c.CreatedAt, c.UpdatedAt = parseTime(created), parseTime(updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------- Routes ----------

func (s *Store) AccountChannels(accountID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT channel_id FROM routes WHERE account_id = ? ORDER BY channel_id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) SetAccountChannels(accountID int64, channelIDs []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM routes WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	for _, cid := range channelIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO routes (account_id, channel_id) VALUES (?, ?)`, accountID, cid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- Messages ----------

type Message struct {
	ID            int64
	DedupeKey     string
	Source        string // imap | smtp
	AccountID     int64
	AccountName   string
	UID           uint32
	MessageID     string
	Subject       string
	FromAddr      string
	ToAddr        string
	Date          time.Time
	TextBody      string
	HTMLBody      string
	Raw           []byte
	Size          int
	HasCode       bool
	Code          string
	Purpose       string
	ExtractMethod string
	Pushed        bool
	CreatedAt     time.Time
	Snippet       string
}

// InsertMessage stores a message. It returns the row id and whether the row
// was new; duplicate dedupe keys are ignored.
func (s *Store) InsertMessage(m *Message) (int64, bool, error) {
	if m.Source == "" {
		m.Source = "imap"
	}
	if m.Date.IsZero() {
		m.Date = s.now()
	}
	now := s.now()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages
		(dedupe_key, source, account_id, uid, message_id, subject, from_addr, to_addr, date,
		 text_body, html_body, raw, size, has_code, code, purpose, extract_method, pushed, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.DedupeKey, m.Source, m.AccountID, m.UID, m.MessageID, m.Subject, m.FromAddr, m.ToAddr, fmtTime(m.Date),
		m.TextBody, m.HTMLBody, m.Raw, m.Size, boolInt(m.HasCode), m.Code, m.Purpose, m.ExtractMethod,
		boolInt(m.Pushed), fmtTime(now))
	if err != nil {
		return 0, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var id int64
		if err := s.db.QueryRow(`SELECT id FROM messages WHERE dedupe_key = ?`, m.DedupeKey).Scan(&id); err != nil {
			return 0, false, err
		}
		m.ID = id
		return id, false, nil
	}
	id, _ := res.LastInsertId()
	m.ID = id
	m.CreatedAt = now
	return id, true, nil
}

func (s *Store) SetMessageExtraction(id int64, hasCode bool, code, purpose, method string) error {
	_, err := s.db.Exec(`UPDATE messages SET has_code=?, code=?, purpose=?, extract_method=? WHERE id=?`,
		boolInt(hasCode), code, purpose, method, id)
	return err
}

func (s *Store) SetMessagePushed(id int64) error {
	_, err := s.db.Exec(`UPDATE messages SET pushed = 1 WHERE id = ?`, id)
	return err
}

func (s *Store) AddPushLog(messageID, channelID int64, status, errMsg string) error {
	if len(errMsg) > 1000 {
		errMsg = errMsg[:1000]
	}
	_, err := s.db.Exec(`INSERT INTO push_log (message_id, channel_id, status, error, created_at) VALUES (?, ?, ?, ?, ?)`,
		messageID, channelID, status, errMsg, fmtTime(s.now()))
	return err
}

const messageColumns = `m.id, m.dedupe_key, m.source, m.account_id, COALESCE(a.name, ''), m.uid, m.message_id,
	m.subject, m.from_addr, m.to_addr, m.date, m.text_body, m.html_body, m.raw, m.size,
	m.has_code, m.code, m.purpose, m.extract_method, m.pushed, m.created_at`

func scanMessage(row interface{ Scan(...any) error }, withBody bool) (*Message, error) {
	var m Message
	var date, created string
	var hasCode, pushed int
	var raw []byte
	cols := []any{&m.ID, &m.DedupeKey, &m.Source, &m.AccountID, &m.AccountName, &m.UID, &m.MessageID,
		&m.Subject, &m.FromAddr, &m.ToAddr, &date, &m.TextBody, &m.HTMLBody, &raw, &m.Size,
		&hasCode, &m.Code, &m.Purpose, &m.ExtractMethod, &pushed, &created}
	if err := row.Scan(cols...); err != nil {
		return nil, err
	}
	m.Date = parseTime(date)
	m.CreatedAt = parseTime(created)
	m.Raw = raw
	m.HasCode = hasCode != 0
	m.Pushed = pushed != 0
	if !withBody {
		// The list query selects a snippet instead of full bodies.
		m.Snippet = m.TextBody
		m.TextBody, m.HTMLBody, m.Raw = "", "", nil
	}
	return &m, nil
}

func (s *Store) GetMessage(id int64) (*Message, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+` FROM messages m LEFT JOIN accounts a ON a.id = m.account_id WHERE m.id = ?`, id)
	m, err := scanMessage(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

type MessageFilter struct {
	Source    string
	Query     string
	Limit     int
	Offset    int
	AccountID *int64 // nil = all; 0 = built-in SMTP capture
}

func (s *Store) ListMessages(f MessageFilter) ([]Message, error) {
	if f.Limit <= 0 {
		f.Limit = 100
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	where := []string{"1=1"}
	var args []any
	if f.Source != "" {
		where = append(where, "m.source = ?")
		args = append(args, f.Source)
	}
	if f.AccountID != nil {
		where = append(where, "m.account_id = ?")
		args = append(args, *f.AccountID)
	}
	if f.Query != "" {
		q := "%" + f.Query + "%"
		where = append(where, "(m.subject LIKE ? OR m.from_addr LIKE ? OR m.to_addr LIKE ? OR m.code LIKE ? OR m.text_body LIKE ?)")
		args = append(args, q, q, q, q, q)
	}
	query := `SELECT m.id, m.dedupe_key, m.source, m.account_id, COALESCE(a.name, ''), m.uid, m.message_id,
		m.subject, m.from_addr, m.to_addr, m.date, substr(m.text_body, 1, 240), '', NULL, m.size,
		m.has_code, m.code, m.purpose, m.extract_method, m.pushed, m.created_at
		FROM messages m LEFT JOIN accounts a ON a.id = m.account_id
		WHERE ` + strings.Join(where, " AND ") + ` ORDER BY m.id DESC LIMIT ? OFFSET ?`
	args = append(args, f.Limit, f.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMessage(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM push_log WHERE message_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// PruneMessages keeps the newest keep messages and push-log rows attached to
// them. keep <= 0 disables pruning.
func (s *Store) PruneMessages(keep int) error {
	if keep <= 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM push_log WHERE message_id NOT IN (SELECT id FROM messages ORDER BY id DESC LIMIT ?)`, keep); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE id NOT IN (SELECT id FROM messages ORDER BY id DESC LIMIT ?)`, keep); err != nil {
		return err
	}
	return tx.Commit()
}

// Stats returns simple counters for the dashboard.
func (s *Store) Stats() (accounts, channels, messages int, err error) {
	err = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM accounts), (SELECT COUNT(*) FROM channels), (SELECT COUNT(*) FROM messages)`).
		Scan(&accounts, &channels, &messages)
	return
}

// PushLogEntry is one delivery attempt, exposed for debugging/tests.
type PushLogEntry struct {
	ID        int64
	MessageID int64
	ChannelID int64
	Status    string
	Error     string
	CreatedAt time.Time
}

func (s *Store) PushLogs(messageID int64) ([]PushLogEntry, error) {
	rows, err := s.db.Query(`SELECT id, message_id, channel_id, status, error, created_at FROM push_log WHERE message_id = ? ORDER BY id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushLogEntry
	for rows.Next() {
		var e PushLogEntry
		var created string
		if err := rows.Scan(&e.ID, &e.MessageID, &e.ChannelID, &e.Status, &e.Error, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = parseTime(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Setting reads one runtime setting. The boolean reports whether the key has
// been saved, which lets callers distinguish "not set" from an empty value.
func (s *Store) Setting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetSetting stores or replaces one runtime setting.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
