package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mailhub/internal/extract"
	"mailhub/internal/store"
)

func TestProcessExtractsAndPushes(t *testing.T) {
	var mu sync.Mutex
	var received []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		received = append(received, p)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "mailhub.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ch := &store.Channel{
		Name:    "bark",
		Type:    "bark",
		Config:  fmt.Sprintf(`{"server_url":%q,"device_key":"k"}`, srv.URL),
		Enabled: true,
	}
	if err := st.CreateChannel(ch); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAccountChannels(CaptureAccountID, []int64{ch.ID}); err != nil {
		t.Fatal(err)
	}

	disp := NewDispatcher(st, 5*time.Second, "http://nas.local:8025", nil)
	proc := NewProcessor(st, extract.New(nil, nil), disp, 100, nil)

	raw := "From: noreply@example.com\r\n" +
		"Subject: Login code\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"您的验证码是 246810，5 分钟内有效。\r\n"
	rm := RawMail{Source: "smtp", AccountID: CaptureAccountID, DedupeKey: "smtp:test-1", Raw: []byte(raw)}
	if _, err := proc.Process(context.Background(), rm); err != nil {
		t.Fatalf("Process: %v", err)
	}

	msgs, err := st.ListMessages(store.MessageFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("messages = %d", len(msgs))
	}
	m := msgs[0]
	if !m.HasCode || m.Code != "246810" || m.ExtractMethod != "rule" || !m.Pushed {
		t.Fatalf("message after processing: %+v", m)
	}

	mu.Lock()
	n := len(received)
	var p map[string]any
	if n > 0 {
		p = received[0]
	}
	mu.Unlock()
	if n != 1 {
		t.Fatalf("push calls = %d", n)
	}
	if p["title"] != "246810" || p["copy"] != "246810" {
		t.Fatalf("payload = %v", p)
	}
	if p["body"] != "Login code" {
		t.Fatalf("body = %v, want the mail subject only", p["body"])
	}
	if _, ok := p["url"]; ok {
		t.Fatalf("bark payload must not jump anywhere, got url=%v", p["url"])
	}
}

func TestDuplicateDoesNotReprocess(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer srv.Close()

	st, _ := store.Open(filepath.Join(t.TempDir(), "mailhub.db"), "")
	defer st.Close()
	ch := &store.Channel{Name: "bark", Type: "bark", Config: fmt.Sprintf(`{"server_url":%q,"device_key":"k"}`, srv.URL), Enabled: true}
	_ = st.CreateChannel(ch)
	_ = st.SetAccountChannels(CaptureAccountID, []int64{ch.ID})
	proc := NewProcessor(st, extract.New(nil, nil), NewDispatcher(st, 5*time.Second, "", nil), 100, nil)

	raw := []byte("From: a@b.c\r\nSubject: code\r\nContent-Type: text/plain\r\n\r\n您的验证码是 111222\r\n")
	rm := RawMail{Source: "smtp", AccountID: CaptureAccountID, DedupeKey: "smtp:dup", Raw: raw}
	for i := 0; i < 3; i++ {
		if _, err := proc.Process(context.Background(), rm); err != nil {
			t.Fatal(err)
		}
	}
	msgs, _ := st.ListMessages(store.MessageFilter{Limit: 10})
	if len(msgs) != 1 {
		t.Fatalf("messages = %d", len(msgs))
	}
	if hits != 1 {
		t.Fatalf("push calls = %d, want 1", hits)
	}
}
