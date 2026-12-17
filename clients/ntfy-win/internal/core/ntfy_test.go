package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSubscribeReceivesMessagesAndAuth(t *testing.T) {
	var gotAuth, gotSince string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotSince = r.URL.Query().Get("since")
		if r.URL.Path != "/mytopic/json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		fmt.Fprintln(w, `{"id":"open","time":1,"event":"open","topic":"mytopic"}`)
		fmt.Fprintln(w, `{"id":"m1","time":2,"event":"message","topic":"mytopic","title":"123456 · 登录","message":"123456\n用途: 登录"}`)
		fmt.Fprintln(w, `{"id":"k1","time":3,"event":"keepalive","topic":"mytopic"}`)
		fmt.Fprintln(w, `not-json`)
		fmt.Fprintln(w, `{"id":"m2","time":4,"event":"message","topic":"mytopic","title":"验证码 777888","message":"777888"}`)
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	cfg := Config{ServerURL: srv.URL, Topic: "mytopic", Token: "secret"}
	client := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var mu sync.Mutex
	var messages []Message
	connected := 0
	err := client.Subscribe(ctx, cfg, "since-me", func() {
		mu.Lock()
		connected++
		mu.Unlock()
	}, func(m Message) {
		mu.Lock()
		messages = append(messages, m)
		mu.Unlock()
	})
	if err == nil {
		t.Fatal("Subscribe returned nil after stream ended")
	}
	if ctx.Err() != nil {
		t.Fatalf("Subscribe did not return after stream ended: %v", err)
	}
	if connected != 1 {
		t.Fatalf("connected callback count = %d, want 1", connected)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotSince != "since-me" {
		t.Fatalf("since = %q", gotSince)
	}
	if len(messages) != 2 || messages[0].ID != "m1" || messages[1].ID != "m2" {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestSubscribeReportsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()

	cfg := Config{ServerURL: srv.URL, Topic: "x"}
	err := NewClient().Subscribe(context.Background(), cfg, "", nil, nil)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error = %v, want *HTTPError", err)
	}
	if httpErr.StatusCode != http.StatusForbidden || !strings.Contains(httpErr.Error(), "forbidden") {
		t.Fatalf("unexpected HTTPError: %+v (%v)", httpErr, httpErr)
	}
}

func TestSubscribeHonorsContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	cfg := Config{ServerURL: srv.URL, Topic: "x"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- NewClient().Subscribe(ctx, cfg, "", nil, nil)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Subscribe did not stop after cancel")
	}
}

func TestIdleReaderClosesSilentStream(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ir := newIdleReader(pr, 40*time.Millisecond)
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 1)
		_, err := ir.Read(buf)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("idle read returned nil error after timeout")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle reader did not close a silent stream")
	}
}
