package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseNotice(t *testing.T) {
	n, err := ParseNotice([]byte(`{"event":"verification_code","code":"123456","title":"123456 · 登录","body":"用途: 登录\n来源: Gmail","message_id":7}`))
	if err != nil {
		t.Fatalf("ParseNotice: %v", err)
	}
	if n.Code != "123456" || n.Title != "123456 · 登录" || !strings.Contains(n.Body, "来源: Gmail") {
		t.Fatalf("unexpected notice: %+v", n)
	}
}

func TestParseNoticeRecoversCode(t *testing.T) {
	n, err := ParseNotice([]byte(`{"title":"验证码 777888","body":"用途: 注册"}`))
	if err != nil {
		t.Fatalf("ParseNotice: %v", err)
	}
	if n.Code != "777888" {
		t.Fatalf("code = %q", n.Code)
	}
}

func TestParseNoticeWithoutCode(t *testing.T) {
	n, err := ParseNotice([]byte(`{"body":"只是一条通知"}`))
	if err != nil {
		t.Fatalf("ParseNotice: %v", err)
	}
	if n.Code != "" || n.Title != "mail-hub 通知" {
		t.Fatalf("unexpected notice: %+v", n)
	}
}

func TestParseNoticeRejectsBadJSON(t *testing.T) {
	if _, err := ParseNotice([]byte("{")); err == nil {
		t.Fatal("ParseNotice accepted invalid JSON")
	}
	if _, err := ParseNotice([]byte("  ")); err == nil {
		t.Fatal("ParseNotice accepted an empty body")
	}
}

func TestNotifyHandlerAuthAndNotice(t *testing.T) {
	var got Notice
	h := &NotifyHandler{Token: "secret", OnNotice: func(n Notice) { got = n }}
	mux := http.NewServeMux()
	mux.Handle("/notify", h)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	payload := `{"code":"123456","title":"123456 · 登录","body":"用途: 登录"}`
	resp, err := http.Post(srv.URL+"/notify", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without token = %d", resp.StatusCode)
	}
	if got.Code != "" {
		t.Fatal("handler delivered a notice without a valid token")
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/notify", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if got.Code != "123456" {
		t.Fatalf("delivered notice = %+v", got)
	}
}

func TestNotifyHandlerRejectsBadMethodsAndLargeBodies(t *testing.T) {
	h := &NotifyHandler{Token: "secret"}
	mux := http.NewServeMux()
	mux.Handle("/notify", h)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/notify", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}

	big := strings.Repeat("a", MaxNoticeBytes+1)
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/notify", strings.NewReader(big))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("large body status = %d", resp.StatusCode)
	}
}
