package core

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// MaxNoticeBytes bounds one incoming push payload.
const MaxNoticeBytes = 64 * 1024

// Notice is the JSON body mail-hub posts to the Windows client's /notify
// endpoint. It mirrors the default webhook payload.
type Notice struct {
	Event     string `json:"event"`
	Code      string `json:"code"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Purpose   string `json:"purpose"`
	Subject   string `json:"subject"`
	From      string `json:"from"`
	Account   string `json:"account"`
	MessageID int64  `json:"message_id"`
	Time      string `json:"time"`
	URL       string `json:"url"`
}

// ParseNotice decodes and normalizes a push payload. The code is taken from the
// explicit field when it looks valid, otherwise recovered from title/body, so
// older or hand-written payloads still show a copy button.
func ParseNotice(data []byte) (Notice, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return Notice{}, errors.New("推送内容为空")
	}
	var n Notice
	if err := json.Unmarshal(data, &n); err != nil {
		return Notice{}, fmt.Errorf("推送内容不是合法 JSON：%w", err)
	}
	n.Title = strings.TrimSpace(n.Title)
	n.Body = strings.TrimSpace(n.Body)
	n.Code = strings.TrimSpace(n.Code)
	if !IsCode(n.Code) {
		n.Code = CodeFromMessage(n.Title, n.Body)
	}
	if n.Title == "" {
		if n.Code != "" {
			n.Title = "验证码 " + n.Code
		} else {
			n.Title = "mail-hub 通知"
		}
	}
	if n.Body == "" && n.Code != "" {
		n.Body = "点击此通知，或点“复制验证码”写入剪贴板。"
	}
	return n, nil
}

// NotifyHandler receives pushes from mail-hub. It checks the bearer token,
// parses the notice, and hands it to OnNotice.
type NotifyHandler struct {
	Token    string
	OnNotice func(Notice)
}

func (h *NotifyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "只接受 POST")
		return
	}
	if !h.authorized(r) {
		writeJSONError(w, http.StatusUnauthorized, "访问令牌不正确")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxNoticeBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取推送内容失败")
		return
	}
	if len(body) > MaxNoticeBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "推送内容过大")
		return
	}
	notice, err := ParseNotice(body)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.OnNotice != nil {
		h.OnNotice(notice)
	}
	_, _ = io.WriteString(w, `{"ok":true}`)
}

func (h *NotifyHandler) authorized(r *http.Request) bool {
	want := strings.TrimSpace(h.Token)
	if want == "" {
		return true
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(auth) < len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	got := strings.TrimSpace(auth[len(prefix):])
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
