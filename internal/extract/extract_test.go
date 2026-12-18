package extract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRuleExtract(t *testing.T) {
	cases := []struct {
		name    string
		subject string
		text    string
		want    string
		ok      bool
	}{
		{
			name:    "chinese suffix",
			subject: "【示例】登录验证",
			text:    "您的验证码是 123456，5 分钟内有效。",
			want:    "123456",
			ok:      true,
		},
		{
			name: "english",
			text: "Your verification code is AB12CD. It expires in 10 minutes.",
			want: "AB12CD",
			ok:   true,
		},
		{
			name: "otp",
			text: "Your OTP is 482913.",
			want: "482913",
			ok:   true,
		},
		{
			name: "code before keyword",
			text: "123456 是您的验证码，请勿泄露。",
			want: "123456",
			ok:   true,
		},
		{
			name: "prefers closest six digits",
			text: "您的验证码为 654321，订单 2026 年有效。",
			want: "654321",
			ok:   true,
		},
		{
			name: "no keyword",
			text: "您的订单已发货，单号 123456789。",
			ok:   false,
		},
		{
			name: "url token is masked",
			text: "您的验证码已发送，请点击 https://example.com/verify?code=abc123 完成验证。",
			ok:   false,
		},
		{
			name: "nothing",
			text: "Hello, see you tomorrow.",
			ok:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RuleExtract(tc.subject, tc.text)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("RuleExtract() = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestAIClientExtract(t *testing.T) {
	var gotAuth string
	var gotBody chatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"content": "```json\n{\"is_code\":true,\"code\":\"778899\",\"purpose\":\"登录\",\"confidence\":0.92}\n```"},
			}},
		})
	}))
	defer srv.Close()

	c := NewAIClient(srv.URL+"/", "sk-test", "test-model", 5*time.Second, 1000)
	res, err := c.Extract(context.Background(), "登录验证", "noreply@example.com", "您的验证码是 778899")
	if err != nil {
		t.Fatalf("Extract error: %v", err)
	}
	if !res.IsCode || res.Code != "778899" || res.Purpose != "登录" || res.Method != "ai" || res.Confidence != 0.92 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotBody.Model != "test-model" || len(gotBody.Messages) != 2 {
		t.Fatalf("unexpected request body: %+v", gotBody)
	}
	if !strings.Contains(gotBody.Messages[1].Content, "778899") {
		t.Fatalf("user prompt missing email text: %s", gotBody.Messages[1].Content)
	}
}

func TestAIClientRejectsHallucinatedCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"content": `{"is_code":true,"code":"999999","purpose":"登录","confidence":0.9}`},
			}},
		})
	}))
	defer srv.Close()
	c := NewAIClient(srv.URL, "", "m", 5*time.Second, 1000)
	if _, err := c.Extract(context.Background(), "hi", "", "您的验证码是 123456"); err == nil {
		t.Fatal("expected error for code not present in message")
	}
}

func TestAIClientNotACode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"content": `{"is_code":false,"code":"","purpose":"","confidence":0}`},
			}},
		})
	}))
	defer srv.Close()
	c := NewAIClient(srv.URL, "", "m", 5*time.Second, 1000)
	res, err := c.Extract(context.Background(), "hi", "", "您的订单已发货")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsCode {
		t.Fatalf("expected no code, got %+v", res)
	}
}

func TestAIClientRuntimeConfigure(t *testing.T) {
	calls := 0
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotModel = req.Model
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"content": `{"is_code":true,"code":"123456","purpose":"登录","confidence":0.9}`},
			}},
		})
	}))
	defer srv.Close()

	c := NewAIClient(srv.URL, "k", "m", 5*time.Second, 1000)
	c.Configure(false, srv.URL, "k", "m", 5*time.Second, 1000)
	if c.Enabled() {
		t.Fatal("AI should be disabled after Configure(false)")
	}
	res, err := c.Extract(context.Background(), "hi", "", "验证码 123456")
	if err != nil || res.IsCode {
		t.Fatalf("disabled AI must not call the model: res=%+v err=%v", res, err)
	}
	if calls != 0 {
		t.Fatalf("disabled AI made %d calls", calls)
	}

	c.Configure(true, srv.URL, "k", "m2", 5*time.Second, 1000)
	res, err = c.Extract(context.Background(), "hi", "", "验证码 123456")
	if err != nil || !res.IsCode || calls != 1 || gotModel != "m2" {
		t.Fatalf("reconfigured AI failed: res=%+v err=%v calls=%d model=%q", res, err, calls, gotModel)
	}
}
