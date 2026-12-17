package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mailhub/internal/imapwatch"
	"mailhub/internal/pipeline"
	"mailhub/internal/push"
	"mailhub/internal/store"
)

// captureInfo describes the built-in SMTP capture endpoint so the UI can show
// the user how to point local services at it.
func (s *Server) captureInfo(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(s.cfg.SMTP.Listen)
	if err != nil {
		port = s.cfg.SMTP.Listen
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        s.cfg.SMTP.Enabled,
		"listen":         s.cfg.SMTP.Listen,
		"host":           host,
		"port":           port,
		"max_message_mb": s.cfg.SMTP.MaxMessageMB,
	})
}

// ---------- Account API ----------

type accountDTO struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Email           string  `json:"email"`
	Host            string  `json:"host"`
	Port            int     `json:"port"`
	Security        string  `json:"security"`
	Username        string  `json:"username"`
	HasPassword     bool    `json:"has_password"`
	Folder          string  `json:"folder"`
	PollIntervalSec int     `json:"poll_interval_sec"`
	Enabled         bool    `json:"enabled"`
	UIDValidity     uint32  `json:"uid_validity"`
	LastUID         uint32  `json:"last_uid"`
	LastPollAt      string  `json:"last_poll_at"`
	LastError       string  `json:"last_error"`
	ChannelIDs      []int64 `json:"channel_ids"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}

func toAccountDTO(a store.Account, channelIDs []int64) accountDTO {
	if channelIDs == nil {
		channelIDs = []int64{}
	}
	return accountDTO{
		ID:              a.ID,
		Name:            a.Name,
		Email:           a.Email,
		Host:            a.Host,
		Port:            a.Port,
		Security:        a.Security,
		Username:        a.Username,
		HasPassword:     a.Password != "",
		Folder:          a.Folder,
		PollIntervalSec: a.PollIntervalSec,
		Enabled:         a.Enabled,
		UIDValidity:     a.UIDValidity,
		LastUID:         a.LastUID,
		LastPollAt:      ts(a.LastPollAt),
		LastError:       a.LastError,
		ChannelIDs:      channelIDs,
		CreatedAt:       ts(a.CreatedAt),
		UpdatedAt:       ts(a.UpdatedAt),
	}
}

type accountInput struct {
	Name            string  `json:"name"`
	Email           string  `json:"email"`
	Host            string  `json:"host"`
	Port            int     `json:"port"`
	Security        string  `json:"security"`
	Username        string  `json:"username"`
	Password        string  `json:"password"`
	Folder          string  `json:"folder"`
	PollIntervalSec int     `json:"poll_interval_sec"`
	Enabled         *bool   `json:"enabled"`
	ChannelIDs      []int64 `json:"channel_ids"`
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.store.ListAccounts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]accountDTO, 0, len(accounts))
	for _, a := range accounts {
		ids, err := s.store.AccountChannels(a.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, toAccountDTO(a, ids))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var in accountInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if err := s.applyAccountInput(&in, nil, true); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	acc := store.Account{
		Name:            in.Name,
		Email:           in.Email,
		Host:            in.Host,
		Port:            in.Port,
		Security:        in.Security,
		Username:        in.Username,
		Password:        in.Password,
		Folder:          in.Folder,
		PollIntervalSec: in.PollIntervalSec,
		Enabled:         enabled,
	}
	if err := s.store.CreateAccount(&acc); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.SetAccountChannels(acc.ID, in.ChannelIDs); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.poller != nil && acc.Enabled {
		s.poller.Trigger(acc.ID)
	}
	writeJSON(w, http.StatusCreated, toAccountDTO(acc, in.ChannelIDs))
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮箱 id 无效")
		return
	}
	existing, err := s.store.GetAccount(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮箱不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in accountInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if err := s.applyAccountInput(&in, existing, false); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	identityChanged := in.Host != existing.Host || in.Username != existing.Username || in.Folder != existing.Folder
	acc := *existing
	acc.Name, acc.Email, acc.Host, acc.Port, acc.Security = in.Name, in.Email, in.Host, in.Port, in.Security
	acc.Username, acc.Folder, acc.PollIntervalSec = in.Username, in.Folder, in.PollIntervalSec
	if in.Password != "" {
		acc.Password = in.Password
	}
	if in.Enabled != nil {
		acc.Enabled = *in.Enabled
	}
	if err := s.store.UpdateAccount(&acc); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if identityChanged {
		// Different server/account/folder: the UID cursor is meaningless.
		if err := s.store.SetAccountSync(acc.ID, 0, 0); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.store.SetAccountChannels(acc.ID, in.ChannelIDs); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.poller != nil && acc.Enabled {
		s.poller.Trigger(acc.ID)
	}
	ids, _ := s.store.AccountChannels(acc.ID)
	writeJSON(w, http.StatusOK, toAccountDTO(acc, ids))
}

// applyAccountInput validates and normalizes account settings. When existing
// is nil this is a create; password is mandatory then.
func (s *Server) applyAccountInput(in *accountInput, existing *store.Account, create bool) error {
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.TrimSpace(in.Email)
	in.Folder = strings.TrimSpace(in.Folder)
	in.Security = strings.ToLower(strings.TrimSpace(in.Security))
	if in.Host == "" {
		return errors.New("IMAP 服务器地址不能为空")
	}
	if in.Username == "" {
		return errors.New("IMAP 用户名不能为空")
	}
	if in.Port == 0 {
		switch in.Security {
		case "none":
			in.Port = 143
		default:
			in.Port = 993
		}
	}
	if in.Port < 1 || in.Port > 65535 {
		return errors.New("端口无效")
	}
	switch in.Security {
	case "":
		in.Security = "tls"
	case "tls", "starttls", "none":
	default:
		return errors.New("security 只能是 tls、starttls 或 none")
	}
	if in.Folder == "" {
		in.Folder = "INBOX"
	}
	if in.PollIntervalSec == 0 {
		in.PollIntervalSec = s.cfg.IMAP.DefaultPollIntervalSec
	}
	if in.PollIntervalSec < 10 {
		return errors.New("轮询间隔不能小于 10 秒")
	}
	if create && in.Password == "" {
		return errors.New("IMAP 密码/授权码不能为空")
	}
	if in.Name == "" {
		if in.Email != "" {
			in.Name = in.Email
		} else {
			in.Name = in.Username
		}
	}
	if in.ChannelIDs == nil {
		in.ChannelIDs = []int64{}
	}
	return nil
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮箱 id 无效")
		return
	}
	if err := s.store.DeleteAccount(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type accountTestInput struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	Password string `json:"password"`
	Folder   string `json:"folder"`
}

func (in accountTestInput) overlay(acc *store.Account) {
	if strings.TrimSpace(in.Host) != "" {
		acc.Host = strings.TrimSpace(in.Host)
	}
	if in.Port != 0 {
		acc.Port = in.Port
	}
	if strings.TrimSpace(in.Security) != "" {
		acc.Security = strings.ToLower(strings.TrimSpace(in.Security))
	}
	if strings.TrimSpace(in.Username) != "" {
		acc.Username = strings.TrimSpace(in.Username)
	}
	if in.Password != "" {
		acc.Password = in.Password
	}
	if strings.TrimSpace(in.Folder) != "" {
		acc.Folder = strings.TrimSpace(in.Folder)
	}
}

func (s *Server) runAccountTest(w http.ResponseWriter, acc store.Account) {
	if strings.TrimSpace(acc.Host) == "" || strings.TrimSpace(acc.Username) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "请填写 IMAP 服务器和用户名"})
		return
	}
	if acc.Port == 0 {
		acc.Port = 993
	}
	if acc.Security == "" {
		acc.Security = "tls"
	}
	if acc.Folder == "" {
		acc.Folder = "INBOX"
	}
	err := imapwatch.TestConnection(acc, time.Duration(s.cfg.IMAP.TimeoutSec)*time.Second, s.outboundProxy())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "连接并登录成功"})
}

func (s *Server) testAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮箱 id 无效")
		return
	}
	acc, err := s.store.GetAccount(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮箱不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in accountTestInput
	_ = decodeBody(r, &in) // empty body is fine
	in.overlay(acc)
	s.runAccountTest(w, *acc)
}

func (s *Server) testNewAccount(w http.ResponseWriter, r *http.Request) {
	var in accountTestInput
	if err := decodeBody(r, &in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	acc := store.Account{
		Host:     strings.TrimSpace(in.Host),
		Port:     in.Port,
		Security: strings.ToLower(strings.TrimSpace(in.Security)),
		Username: strings.TrimSpace(in.Username),
		Password: in.Password,
		Folder:   strings.TrimSpace(in.Folder),
	}
	s.runAccountTest(w, acc)
}

// ---------- Channel API ----------

type channelDTO struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Config    json.RawMessage `json:"config"`
	Enabled   bool            `json:"enabled"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
}

func toChannelDTO(c store.Channel) channelDTO {
	cfg := json.RawMessage(c.Config)
	if !json.Valid(cfg) {
		cfg = json.RawMessage("{}")
	}
	return channelDTO{
		ID:        c.ID,
		Name:      c.Name,
		Type:      c.Type,
		Config:    cfg,
		Enabled:   c.Enabled,
		CreatedAt: ts(c.CreatedAt),
		UpdatedAt: ts(c.UpdatedAt),
	}
}

type channelInput struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Config  json.RawMessage `json:"config"`
	Enabled *bool           `json:"enabled"`
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := s.store.ListChannels()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]channelDTO, 0, len(channels))
	for _, c := range channels {
		out = append(out, toChannelDTO(c))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	var in channelInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	in.Name, in.Type = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Type))
	if in.Type == "" {
		writeErr(w, http.StatusBadRequest, "渠道类型不能为空")
		return
	}
	if in.Name == "" {
		in.Name = in.Type
	}
	cfgStr := "{}"
	if len(in.Config) > 0 {
		if !json.Valid(in.Config) {
			writeErr(w, http.StatusBadRequest, "渠道配置不是合法 JSON")
			return
		}
		cfgStr = string(in.Config)
	}
	if _, err := push.Build(in.Type, cfgStr); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	ch := store.Channel{Name: in.Name, Type: in.Type, Config: cfgStr, Enabled: enabled}
	if err := s.store.CreateChannel(&ch); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toChannelDTO(ch))
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "渠道 id 无效")
		return
	}
	ch, err := s.store.GetChannel(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "渠道不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in channelInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if strings.TrimSpace(in.Name) != "" {
		ch.Name = strings.TrimSpace(in.Name)
	}
	if strings.TrimSpace(in.Type) != "" {
		ch.Type = strings.ToLower(strings.TrimSpace(in.Type))
	}
	if len(in.Config) > 0 {
		if !json.Valid(in.Config) {
			writeErr(w, http.StatusBadRequest, "渠道配置不是合法 JSON")
			return
		}
		ch.Config = string(in.Config)
	}
	if in.Enabled != nil {
		ch.Enabled = *in.Enabled
	}
	if _, err := push.Build(ch.Type, ch.Config); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateChannel(ch); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toChannelDTO(*ch))
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "渠道 id 无效")
		return
	}
	if err := s.store.DeleteChannel(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "渠道 id 无效")
		return
	}
	ch, err := s.store.GetChannel(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "渠道不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sender, err := push.Build(ch.Type, ch.Config)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(s.cfg.Push.TimeoutSec)*time.Second)
	defer cancel()
	notice := push.Notice{
		Code:       "123456",
		Purpose:    "测试推送",
		Subject:    "MailHub 测试邮件",
		From:       "mail-hub",
		Account:    "MailHub",
		ReceivedAt: time.Now(),
	}
	if s.cfg.Server.BaseURL != "" {
		notice.URL = s.cfg.Server.BaseURL
	}
	if err := sender.Send(ctx, notice); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "测试推送已发送"})
}

// ---------- Routes API ----------

// parseRouteAccount parses the {account} segment. 0 is the built-in SMTP
// capture inbox; anything else must be an existing mailbox id.
func (s *Server) parseRouteAccount(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("account"), 10, 64)
	if err != nil || id < 0 {
		return 0, errors.New("路由 id 无效")
	}
	if id > 0 {
		if _, err := s.store.GetAccount(id); errors.Is(err, store.ErrNotFound) {
			return 0, errors.New("邮箱不存在")
		} else if err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Server) getRoute(w http.ResponseWriter, r *http.Request) {
	id, err := s.parseRouteAccount(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	ids, err := s.store.AccountChannels(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if ids == nil {
		ids = []int64{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"account_id": id, "channel_ids": ids})
}

func (s *Server) putRoute(w http.ResponseWriter, r *http.Request) {
	id, err := s.parseRouteAccount(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	var in struct {
		ChannelIDs []int64 `json:"channel_ids"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if err := s.store.SetAccountChannels(id, in.ChannelIDs); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- Messages API ----------

type messageSummaryDTO struct {
	ID            int64  `json:"id"`
	Source        string `json:"source"`
	AccountID     int64  `json:"account_id"`
	AccountName   string `json:"account_name"`
	UID           uint32 `json:"uid"`
	Subject       string `json:"subject"`
	From          string `json:"from"`
	To            string `json:"to"`
	Date          string `json:"date"`
	HasCode       bool   `json:"has_code"`
	Code          string `json:"code"`
	Purpose       string `json:"purpose"`
	ExtractMethod string `json:"extract_method"`
	Pushed        bool   `json:"pushed"`
	Snippet       string `json:"snippet"`
	CreatedAt     string `json:"created_at"`
}

type messageDetailDTO struct {
	messageSummaryDTO
	TextBody string `json:"text_body"`
	HasHTML  bool   `json:"has_html"`
	Size     int    `json:"size"`
}

func toMessageSummary(m store.Message) messageSummaryDTO {
	return messageSummaryDTO{
		ID:            m.ID,
		Source:        m.Source,
		AccountID:     m.AccountID,
		AccountName:   m.AccountName,
		UID:           m.UID,
		Subject:       m.Subject,
		From:          m.FromAddr,
		To:            m.ToAddr,
		Date:          ts(m.Date),
		HasCode:       m.HasCode,
		Code:          m.Code,
		Purpose:       m.Purpose,
		ExtractMethod: m.ExtractMethod,
		Pushed:        m.Pushed,
		Snippet:       m.Snippet,
		CreatedAt:     ts(m.CreatedAt),
	}
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	filter := store.MessageFilter{
		Source: q.Get("source"),
		Query:  q.Get("q"),
		Limit:  limit,
		Offset: offset,
	}
	if v := strings.TrimSpace(q.Get("account_id")); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			writeErr(w, http.StatusBadRequest, "account_id 无效")
			return
		}
		filter.AccountID = &id
	}
	items, err := s.store.ListMessages(filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]messageSummaryDTO, 0, len(items))
	for _, m := range items {
		out = append(out, toMessageSummary(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) getMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮件 id 无效")
		return
	}
	m, err := s.store.GetMessage(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮件不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, messageDetailDTO{
		messageSummaryDTO: toMessageSummary(*m),
		TextBody:          m.TextBody,
		HasHTML:           m.HTMLBody != "",
		Size:              m.Size,
	})
}

func (s *Server) getMessageHTML(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮件 id 无效")
		return
	}
	m, err := s.store.GetMessage(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮件不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Remote resources are blocked on purpose: viewing mail must not call
	// back to tracking pixels. Inline styles are enough for most receipts.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:")
	_, _ = w.Write([]byte(sanitizeHTML(m.HTMLBody)))
}

func (s *Server) getMessageRaw(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮件 id 无效")
		return
	}
	m, err := s.store.GetMessage(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮件不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline; filename=\"message-"+strconv.FormatInt(id, 10)+".eml\"")
	_, _ = w.Write(m.Raw)
}

func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮件 id 无效")
		return
	}
	if err := s.store.DeleteMessage(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) repushMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "邮件 id 无效")
		return
	}
	m, err := s.store.GetMessage(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邮件不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !m.HasCode || m.Code == "" {
		writeErr(w, http.StatusBadRequest, "这封邮件没有抽取到验证码")
		return
	}
	accountName := m.AccountName
	if m.AccountID == pipeline.CaptureAccountID {
		accountName = pipeline.CaptureAccountName
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	delivered := s.dispatcher.Dispatch(ctx, m.ID, m.Code, m.Purpose, m.Subject, m.FromAddr, m.AccountID, accountName, m.Date)
	if !delivered {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "delivered": false, "message": "没有成功的渠道（可能未配置路由或全部发送失败）"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "delivered": true})
}
