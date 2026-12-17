package mailparse

import (
	"encoding/base64"
	"mime"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestParseMultipartAlternative(t *testing.T) {
	subject := mime.QEncoding.Encode("utf-8", "登录验证码")
	raw := "From: =?utf-8?B?" + b64("测试发件人") + "?= <noreply@example.com>\r\n" +
		"To: me@example.com\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: Mon, 15 Dec 2025 10:00:00 +0800\r\n" +
		"Message-Id: <abc123@example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=xyz\r\n\r\n" +
		"--xyz\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		b64("您的验证码是 123456") + "\r\n" +
		"--xyz\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		b64("<html><body><p>您的验证码是 <b>123456</b></p></body></html>") + "\r\n" +
		"--xyz--\r\n"

	p := Parse([]byte(raw))
	if p.Subject != "登录验证码" {
		t.Errorf("Subject = %q", p.Subject)
	}
	if !strings.Contains(p.From, "noreply@example.com") || !strings.Contains(p.From, "测试发件人") {
		t.Errorf("From = %q", p.From)
	}
	if p.To != "me@example.com" {
		t.Errorf("To = %q", p.To)
	}
	if p.MessageID != "abc123@example.com" {
		t.Errorf("MessageID = %q", p.MessageID)
	}
	if p.Date.IsZero() {
		t.Error("Date was not parsed")
	}
	if p.Text != "您的验证码是 123456" {
		t.Errorf("Text = %q", p.Text)
	}
	if !strings.Contains(p.HTML, "<b>123456</b>") {
		t.Errorf("HTML = %q", p.HTML)
	}
}

func TestParseHTMLOnlyDerivesText(t *testing.T) {
	raw := "From: noreply@example.com\r\n" +
		"Subject: Verify\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		"<html><body><p>Your code is <b>654321</b></p><script>alert('x')</script></body></html>"
	p := Parse([]byte(raw))
	if !strings.Contains(p.Text, "654321") {
		t.Errorf("Text = %q", p.Text)
	}
	if strings.Contains(p.Text, "alert") {
		t.Errorf("script leaked into text: %q", p.Text)
	}
	if !strings.Contains(p.HTML, "654321") {
		t.Errorf("HTML = %q", p.HTML)
	}
}

func TestParseGBK(t *testing.T) {
	gbk := simplifiedchinese.GBK.NewEncoder()
	subjectBytes, err := gbk.Bytes([]byte("验证码"))
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, err := gbk.Bytes([]byte("您的验证码是 888888"))
	if err != nil {
		t.Fatal(err)
	}
	raw := "From: noreply@example.com\r\n" +
		"Subject: =?gbk?B?" + base64.StdEncoding.EncodeToString(subjectBytes) + "?=\r\n" +
		"Content-Type: text/plain; charset=gbk\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString(bodyBytes) + "\r\n"
	p := Parse([]byte(raw))
	if p.Subject != "验证码" {
		t.Errorf("Subject = %q", p.Subject)
	}
	if p.Text != "您的验证码是 888888" {
		t.Errorf("Text = %q", p.Text)
	}
}

func TestTextFromHTML(t *testing.T) {
	got := TextFromHTML(`<div><p>hello</p><p>world &amp; friends</p><style>.x{}</style></div>`)
	if !strings.Contains(got, "hello") || !strings.Contains(got, "world & friends") {
		t.Errorf("TextFromHTML = %q", got)
	}
}
