package netproxy

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	cases := []struct {
		raw     string
		wantErr bool
	}{
		{"", false},
		{"http://127.0.0.1:7890", false},
		{"https://proxy.local:8443", false},
		{"socks5://user:pass@127.0.0.1:1080", false},
		{"ftp://127.0.0.1:21", true},
		{"127.0.0.1:7890", true},
		{"http://", true},
	}
	for _, tc := range cases {
		_, err := Parse(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("Parse(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
		}
	}
}

func TestHTTPProxyConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		line, _ := br.ReadString('\n')
		if !strings.HasPrefix(line, "CONNECT example.com:993 HTTP/1.1") {
			t.Errorf("unexpected CONNECT line: %q", line)
			return
		}
		for {
			line, _ := br.ReadString('\n')
			if line == "\r\n" || line == "" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		// Echo one line so the client can prove the tunnel works.
		line, _ = br.ReadString('\n')
		_, _ = io.WriteString(conn, line)
	}()

	dial, err := DialFunc("http://"+ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", "example.com:993")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "ping\n"); err != nil {
		t.Fatal(err)
	}
	got, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if got != "ping\n" {
		t.Fatalf("tunnel echoed %q, want ping", got)
	}
	<-done
}
