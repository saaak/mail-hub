package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const idleTimeout = 90 * time.Second

// Message is the subset of an ntfy message event the client needs.
type Message struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Event   string `json:"event"`
	Topic   string `json:"topic"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

// HTTPError is returned when ntfy answers with a non-200 status.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	body := strings.TrimSpace(e.Body)
	if body == "" {
		return fmt.Sprintf("ntfy 返回 HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("ntfy 返回 HTTP %d：%s", e.StatusCode, body)
}

// Client holds the streaming HTTP client. It is safe to use for repeated
// subscriptions.
type Client struct {
	HTTP *http.Client
}

// NewClient creates an HTTP client tuned for long-lived streams.
func NewClient() *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = 20 * time.Second
	tr.ForceAttemptHTTP2 = true
	tr.IdleConnTimeout = 90 * time.Second
	return &Client{HTTP: &http.Client{Transport: tr}}
}

// Subscribe connects to ntfy and blocks until the connection ends or ctx is
// cancelled. onConnected is called once the HTTP stream is established;
// onMessage is called for every message event. Keepalive and open events are
// ignored. Returning nil or an error hands control back to the caller, which
// is responsible for reconnecting.
func (c *Client) Subscribe(ctx context.Context, cfg Config, since string, onConnected func(), onMessage func(Message)) error {
	streamURL := cfg.StreamURL(since)
	if streamURL == "" {
		return errors.New("无法生成 ntfy 订阅地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return fmt.Errorf("创建 ntfy 请求失败：%w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mailhub-ntfy")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("连接 ntfy 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &HTTPError{StatusCode: resp.StatusCode, Body: string(body)}
	}
	if onConnected != nil {
		onConnected()
	}

	body := newIdleReader(resp.Body, idleTimeout)
	defer body.Close()
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg Message
		if err := json.Unmarshal(line, &msg); err != nil {
			continue // ntfy may send fields we do not understand; skip junk lines
		}
		if msg.Event != "" && msg.Event != "message" {
			continue // open / keepalive / poll_request
		}
		if onMessage != nil {
			onMessage(msg)
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("ntfy 连接中断：%w", err)
	}
	return errors.New("ntfy 连接已结束")
}

// idleReader closes the response body when ntfy stays silent for too long.
// ntfy sends a keepalive roughly every 45 seconds, so a silent connection is a
// dead one (common after sleep or a network switch).
type idleReader struct {
	r     io.ReadCloser
	idle  time.Duration
	timer *time.Timer
}

func newIdleReader(r io.ReadCloser, idle time.Duration) *idleReader {
	ir := &idleReader{r: r, idle: idle}
	ir.timer = time.AfterFunc(idle, func() { _ = r.Close() })
	return ir
}

func (ir *idleReader) Read(p []byte) (int, error) {
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(ir.idle)
	}
	return n, err
}

func (ir *idleReader) Close() error {
	ir.timer.Stop()
	return ir.r.Close()
}
