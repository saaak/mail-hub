// Package push delivers verification-code notices to chat-like channels.
// Each channel type decodes its own JSON config into a Sender.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"mailhub/internal/netproxy"
)

// Notice is one verification code ready to be delivered.
type Notice struct {
	Code       string
	Purpose    string
	Subject    string
	From       string
	Account    string
	ReceivedAt time.Time
	MessageID  int64
	URL        string
}

// Sender delivers one notice. Implementations must respect ctx.
type Sender interface {
	Send(ctx context.Context, n Notice) error
}

var proxyProvider atomic.Value // func() string

// SetProxyProvider installs the function that returns the current outbound
// proxy URL. It is normally called once during startup.
func SetProxyProvider(provider func() string) {
	if provider != nil {
		proxyProvider.Store(provider)
	}
}

func newHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		provider := proxyProvider.Load()
		if provider == nil {
			return nil, nil
		}
		return netproxy.Parse(provider.(func() string)())
	}
	return &http.Client{Transport: transport}
}

// newDirectHTTPClient never uses the outbound proxy. LAN desktop pushes must go
// straight to the Windows machine even when IMAP/AI/push traffic uses a proxy.
func newDirectHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport}
}

// Build validates a channel's JSON config and returns its sender.
func Build(channelType, configJSON string) (Sender, error) {
	switch strings.ToLower(strings.TrimSpace(channelType)) {
	case "bark":
		return newBark(configJSON)
	case "ntfy":
		return newNtfy(configJSON)
	case "windows":
		return newWindows(configJSON)
	case "webhook":
		return newWebhook(configJSON)
	default:
		return nil, fmt.Errorf("unknown channel type %q", channelType)
	}
}

// Title is the notification title: code first, so it is readable at a glance.
func Title(n Notice) string {
	if n.Purpose != "" {
		return n.Code + " · " + n.Purpose
	}
	return "验证码 " + n.Code
}

// Body is the common multi-line body shown by all channels.
func Body(n Notice) string {
	lines := make([]string, 0, 6)
	if n.Purpose != "" {
		lines = append(lines, "用途: "+n.Purpose)
	}
	if n.Account != "" {
		lines = append(lines, "来源: "+n.Account)
	}
	if n.From != "" {
		lines = append(lines, "发件: "+n.From)
	}
	if n.Subject != "" {
		lines = append(lines, "主题: "+truncate(n.Subject, 80))
	}
	if !n.ReceivedAt.IsZero() {
		lines = append(lines, "时间: "+n.ReceivedAt.In(time.Local).Format("2006-01-02 15:04"))
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// ---------- Bark ----------

type barkConfig struct {
	ServerURL string `json:"server_url"`
	DeviceKey string `json:"device_key"`
	Group     string `json:"group"`
	Level     string `json:"level"`
	Sound     string `json:"sound"`
	Icon      string `json:"icon"`
	Action    string `json:"action"`
	AutoCopy  *bool  `json:"auto_copy"`
}

type barkSender struct {
	cfg    barkConfig
	client *http.Client
}

func newBark(configJSON string) (Sender, error) {
	cfg := barkConfig{ServerURL: "https://api.day.app"}
	if strings.TrimSpace(configJSON) != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return nil, fmt.Errorf("bark config: %w", err)
		}
	}
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if cfg.ServerURL == "" {
		cfg.ServerURL = "https://api.day.app"
	}
	if strings.TrimSpace(cfg.DeviceKey) == "" {
		return nil, errors.New("bark config: device_key is required")
	}
	if _, err := url.Parse(cfg.ServerURL); err != nil {
		return nil, fmt.Errorf("bark config: server_url: %w", err)
	}
	if cfg.Level == "" {
		cfg.Level = "timeSensitive"
	}
	if cfg.Group == "" {
		cfg.Group = "mail-hub"
	}
	if cfg.Action == "" {
		// Tap opens the app with a copy/share sheet instead of navigating.
		cfg.Action = "alert"
	}
	return &barkSender{cfg: cfg, client: newHTTPClient()}, nil
}

func (s *barkSender) Send(ctx context.Context, n Notice) error {
	payload := map[string]any{
		"device_key": s.cfg.DeviceKey,
		"title":      n.Code,
		"copy":       n.Code,
		"group":      s.cfg.Group,
		"level":      s.cfg.Level,
		"action":     s.cfg.Action,
	}
	if subject := strings.TrimSpace(n.Subject); subject != "" {
		payload["body"] = subject
	}
	autoCopy := true
	if s.cfg.AutoCopy != nil {
		autoCopy = *s.cfg.AutoCopy
	}
	payload["autoCopy"] = autoCopy
	if s.cfg.Sound != "" {
		payload["sound"] = s.cfg.Sound
	}
	if s.cfg.Icon != "" {
		payload["icon"] = s.cfg.Icon
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := postJSON(ctx, s.client, s.cfg.ServerURL+"/push", body, nil, "bark"); err != nil {
		if strings.Contains(err.Error(), "device token") {
			return fmt.Errorf("%w（Device Key 未在 Bark 服务器注册：请从 Bark App 首页的测试 URL 复制 key，并确认服务器地址与 App 一致）", err)
		}
		return err
	}
	return nil
}

// ---------- ntfy ----------

type ntfyConfig struct {
	ServerURL string `json:"server_url"`
	Topic     string `json:"topic"`
	Token     string `json:"token"`
	Priority  int    `json:"priority"`
	Tags      string `json:"tags"`
	Click     string `json:"click"`
}

type ntfySender struct {
	cfg    ntfyConfig
	client *http.Client
}

func newNtfy(configJSON string) (Sender, error) {
	cfg := ntfyConfig{ServerURL: "https://ntfy.sh", Priority: 4}
	if strings.TrimSpace(configJSON) != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return nil, fmt.Errorf("ntfy config: %w", err)
		}
	}
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if cfg.ServerURL == "" {
		cfg.ServerURL = "https://ntfy.sh"
	}
	if strings.TrimSpace(cfg.Topic) == "" {
		return nil, errors.New("ntfy config: topic is required")
	}
	if cfg.Priority < 1 || cfg.Priority > 5 {
		cfg.Priority = 4
	}
	return &ntfySender{cfg: cfg, client: newHTTPClient()}, nil
}

func (s *ntfySender) Send(ctx context.Context, n Notice) error {
	message := n.Code + "\n" + Body(n)
	payload := map[string]any{
		"topic":    s.cfg.Topic,
		"title":    Title(n),
		"message":  message,
		"priority": s.cfg.Priority,
	}
	if tags := splitNonEmpty(s.cfg.Tags); len(tags) > 0 {
		payload["tags"] = tags
	}
	if u := s.cfg.Click; u != "" {
		payload["click"] = u
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	headers := map[string]string{}
	if s.cfg.Token != "" {
		headers["Authorization"] = "Bearer " + s.cfg.Token
	}
	return postJSON(ctx, s.client, s.cfg.ServerURL, body, headers, "ntfy")
}

// ---------- Windows desktop (LAN direct push) ----------

type windowsConfig struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type windowsSender struct {
	cfg    windowsConfig
	client *http.Client
}

func newWindows(configJSON string) (Sender, error) {
	var cfg windowsConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, fmt.Errorf("windows config: %w", err)
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.URL == "" {
		return nil, errors.New("windows config: url is required")
	}
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("windows config: url: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("windows config: url 必须以 http:// 或 https:// 开头并包含主机")
	}
	return &windowsSender{cfg: cfg, client: newDirectHTTPClient()}, nil
}

func (s *windowsSender) Send(ctx context.Context, n Notice) error {
	payload, err := json.Marshal(map[string]any{
		"event":      "verification_code",
		"code":       n.Code,
		"title":      Title(n),
		"body":       Body(n),
		"purpose":    n.Purpose,
		"subject":    n.Subject,
		"from":       n.From,
		"account":    n.Account,
		"message_id": n.MessageID,
		"time":       n.ReceivedAt.Format(time.RFC3339),
		"url":        n.URL,
	})
	if err != nil {
		return err
	}
	headers := map[string]string{}
	if s.cfg.Token != "" {
		headers["Authorization"] = "Bearer " + s.cfg.Token
	}
	return postJSON(ctx, s.client, s.cfg.URL+"/notify", payload, headers, "windows")
}

// ---------- Generic webhook ----------

type webhookConfig struct {
	URL          string            `json:"url"`
	Method       string            `json:"method"`
	Headers      map[string]string `json:"headers"`
	ContentType  string            `json:"content_type"`
	BodyTemplate string            `json:"body_template"`
}

type webhookSender struct {
	cfg    webhookConfig
	client *http.Client
}

func newWebhook(configJSON string) (Sender, error) {
	var cfg webhookConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, fmt.Errorf("webhook config: %w", err)
	}
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.URL == "" {
		return nil, errors.New("webhook config: url is required")
	}
	if _, err := url.Parse(cfg.URL); err != nil {
		return nil, fmt.Errorf("webhook config: url: %w", err)
	}
	cfg.Method = strings.ToUpper(strings.TrimSpace(cfg.Method))
	if cfg.Method == "" {
		cfg.Method = http.MethodPost
	}
	if cfg.ContentType == "" {
		cfg.ContentType = "application/json"
	}
	return &webhookSender{cfg: cfg, client: newHTTPClient()}, nil
}

func (s *webhookSender) Send(ctx context.Context, n Notice) error {
	title, text := Title(n), Body(n)
	var payload []byte
	if s.cfg.BodyTemplate != "" {
		r := strings.NewReplacer(
			"{{code}}", n.Code,
			"{{title}}", title,
			"{{body}}", text,
			"{{subject}}", n.Subject,
			"{{from}}", n.From,
			"{{account}}", n.Account,
			"{{purpose}}", n.Purpose,
			"{{time}}", n.ReceivedAt.Format(time.RFC3339),
			"{{message_id}}", fmt.Sprintf("%d", n.MessageID),
			"{{url}}", n.URL,
		)
		payload = []byte(r.Replace(s.cfg.BodyTemplate))
	} else {
		var err error
		payload, err = json.Marshal(map[string]any{
			"event":      "verification_code",
			"code":       n.Code,
			"title":      title,
			"body":       text,
			"purpose":    n.Purpose,
			"subject":    n.Subject,
			"from":       n.From,
			"account":    n.Account,
			"message_id": n.MessageID,
			"time":       n.ReceivedAt.Format(time.RFC3339),
			"url":        n.URL,
		})
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, s.cfg.Method, s.cfg.URL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", s.cfg.ContentType)
	for k, v := range s.cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("webhook returned %d: %s", resp.StatusCode, truncate(string(respBody), 200))
	}
	return nil
}

// ---------- shared helpers ----------

func postJSON(ctx context.Context, client *http.Client, endpoint string, payload []byte, headers map[string]string, name string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode/100 != 2 {
		return errorFromResponse(name, resp.StatusCode, respBody)
	}
	// Bark (and some ntfy deployments) answer HTTP 200 with a JSON error code.
	if strings.Contains(string(respBody), `"code"`) {
		var m struct {
			Code    *int   `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(respBody, &m) == nil && m.Code != nil && *m.Code != 200 {
			return fmt.Errorf("%s returned code %d: %s", name, *m.Code, m.Message)
		}
	}
	return nil
}

// bracketedToken matches credentials echoed back by a server (Bark includes
// the unknown device key in brackets in its error message). Keep push logs
// free of secrets.
var bracketedToken = regexp.MustCompile(`\[[0-9A-Za-z]{16,}\]`)

func errorFromResponse(name string, status int, body []byte) error {
	var m struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && strings.TrimSpace(m.Message) != "" {
		msg := bracketedToken.ReplaceAllString(m.Message, "[device_key]")
		if m.Code != nil {
			return fmt.Errorf("%s: %s (code %d)", name, msg, *m.Code)
		}
		return fmt.Errorf("%s: %s", name, msg)
	}
	return fmt.Errorf("%s returned %d: %s", name, status, truncate(string(body), 200))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func splitNonEmpty(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
