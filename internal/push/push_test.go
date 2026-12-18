package push

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testNotice() Notice {
	return Notice{
		Code:       "123456",
		Purpose:    "登录",
		Subject:    "登录验证",
		From:       "noreply@example.com",
		Account:    "Gmail",
		ReceivedAt: time.Date(2025, 12, 15, 10, 0, 0, 0, time.Local),
		MessageID:  7,
	}
}

func TestBarkSender(t *testing.T) {
	var gotPath string
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_, _ = io.WriteString(w, `{"code":200,"message":"success"}`)
	}))
	defer srv.Close()

	s, err := Build("bark", fmt.Sprintf(`{"server_url":%q,"device_key":"dev123"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	notice := testNotice()
	notice.URL = "http://nas:8025/?msg=7"
	if err := s.Send(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/push" {
		t.Errorf("path = %q", gotPath)
	}
	if payload["device_key"] != "dev123" {
		t.Errorf("device_key = %v", payload["device_key"])
	}
	if payload["title"] != "123456" {
		t.Errorf("title = %v", payload["title"])
	}
	if payload["body"] != "登录验证" {
		t.Errorf("body = %v (want only the mail subject)", payload["body"])
	}
	if _, ok := payload["url"]; ok {
		t.Errorf("bark payload must not carry a tap URL: %v", payload["url"])
	}
	if payload["action"] != "alert" {
		t.Errorf("action = %v", payload["action"])
	}
	if payload["copy"] != "123456" {
		t.Errorf("copy = %v", payload["copy"])
	}
	if payload["autoCopy"] != true {
		t.Errorf("autoCopy = %v", payload["autoCopy"])
	}
	if payload["group"] != "mail-hub" || payload["level"] != "timeSensitive" {
		t.Errorf("group/level = %v/%v", payload["group"], payload["level"])
	}
}

func TestBarkReportedErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"code":400,"message":"bad device key"}`)
	}))
	defer srv.Close()
	s, err := Build("bark", fmt.Sprintf(`{"server_url":%q,"device_key":"k"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err == nil {
		t.Fatal("expected error for bark code 400")
	}
}

func TestNtfySender(t *testing.T) {
	var payload map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_, _ = io.WriteString(w, `{"id":"abc"}`)
	}))
	defer srv.Close()

	s, err := Build("ntfy", fmt.Sprintf(`{"server_url":%q,"topic":"mytopic","token":"tok","tags":"mail,code"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok" {
		t.Errorf("Authorization = %q", auth)
	}
	if payload["topic"] != "mytopic" {
		t.Errorf("topic = %v", payload["topic"])
	}
	if msg, _ := payload["message"].(string); !strings.HasPrefix(msg, "123456\n") || !strings.Contains(msg, "来源: Gmail") {
		t.Errorf("message = %q", msg)
	}
	if payload["priority"] != float64(4) {
		t.Errorf("priority = %v", payload["priority"])
	}
	if tags, ok := payload["tags"].([]any); !ok || len(tags) != 2 {
		t.Errorf("tags = %v", payload["tags"])
	}
}

func TestWebhookDefaultJSON(t *testing.T) {
	var payload map[string]any
	var contentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&payload)
	}))
	defer srv.Close()

	s, err := Build("webhook", fmt.Sprintf(`{"url":%q}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %q", contentType)
	}
	if payload["code"] != "123456" || payload["event"] != "verification_code" {
		t.Errorf("payload = %v", payload)
	}
	if payload["message_id"] != float64(7) {
		t.Errorf("message_id = %v", payload["message_id"])
	}
}

func TestWindowsSender(t *testing.T) {
	var gotPath, auth string
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	s, err := Build("windows", fmt.Sprintf(`{"url":%q,"token":"tok"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/notify" {
		t.Errorf("path = %q", gotPath)
	}
	if auth != "Bearer tok" {
		t.Errorf("Authorization = %q", auth)
	}
	if payload["code"] != "123456" || payload["title"] != "123456 · 登录" {
		t.Errorf("payload = %v", payload)
	}
	if body, _ := payload["body"].(string); !strings.Contains(body, "来源: Gmail") {
		t.Errorf("body = %q", body)
	}
}

func TestWindowsSenderBypassesOutboundProxy(t *testing.T) {
	SetProxyProvider(func() string { return "http://127.0.0.1:1" })
	defer SetProxyProvider(func() string { return "" })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	s, err := Build("windows", fmt.Sprintf(`{"url":%q}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err != nil {
		t.Fatalf("LAN push must not go through the outbound proxy: %v", err)
	}
}

func TestWebhookTemplateAndHeaders(t *testing.T) {
	var body, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		auth = r.Header.Get("X-Token")
	}))
	defer srv.Close()

	cfg := fmt.Sprintf(`{"url":%q,"headers":{"X-Token":"secret"},"content_type":"text/plain","body_template":"code={{code}} purpose={{purpose}}"}`, srv.URL)
	s, err := Build("webhook", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testNotice()); err != nil {
		t.Fatal(err)
	}
	if body != "code=123456 purpose=登录" {
		t.Errorf("body = %q", body)
	}
	if auth != "secret" {
		t.Errorf("X-Token = %q", auth)
	}
}

func TestBuildValidation(t *testing.T) {
	cases := []struct{ typ, cfg string }{
		{"bark", `{}`},
		{"ntfy", `{}`},
		{"windows", `{}`},
		{"windows", `{"url":"ftp://192.168.1.2:18025"}`},
		{"webhook", `{}`},
		{"smtp", `{}`},
		{"bark", `not-json`},
	}
	for _, tc := range cases {
		if _, err := Build(tc.typ, tc.cfg); err == nil {
			t.Errorf("Build(%q, %q) expected error", tc.typ, tc.cfg)
		}
	}
}

func TestBarkHTTPErrorSanitizesKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"code":400,"message":"failed to get device token: failed to get [0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef] device token from database"}`)
	}))
	defer srv.Close()
	s, err := Build("bark", fmt.Sprintf(`{"server_url":%q,"device_key":"k"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), testNotice())
	if err == nil {
		t.Fatal("expected error for bark HTTP 400")
	}
	msg := err.Error()
	if strings.Contains(msg, "0123456789abcdef") {
		t.Errorf("device key leaked into error: %s", msg)
	}
	for _, want := range []string{"device token", "[device_key]", "未在 Bark 服务器注册"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
}
