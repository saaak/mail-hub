package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"mailhub/internal/netproxy"
	"mailhub/internal/store"
)

// outboundProxy returns the runtime setting, falling back to proxy.url from
// the config file when the settings page has never saved a value.
func (s *Server) outboundProxy() string {
	if v, ok, err := s.store.Setting(store.ProxySettingKey); err == nil && ok {
		return v
	}
	return s.cfg.Proxy.URL
}

type settingsResponse struct {
	ProxyURL string `json:"proxy_url"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, settingsResponse{ProxyURL: s.outboundProxy()})
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsResponse
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	if _, err := netproxy.Parse(in.ProxyURL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetSetting(store.ProxySettingKey, in.ProxyURL); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.poller.Restart()
	writeJSON(w, http.StatusOK, settingsResponse{ProxyURL: in.ProxyURL})
}

// testProxy dials imap.gmail.com:993 through the supplied proxy URL. Gmail is
// the mailbox most often blocked, so it doubles as a quick proxy check.
func (s *Server) testProxy(w http.ResponseWriter, r *http.Request) {
	var in settingsResponse
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	raw := strings.TrimSpace(in.ProxyURL)
	dialFn, err := netproxy.DialFunc(raw, 10*time.Second)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	conn, err := dialFn(ctx, "tcp", "imap.gmail.com:993")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "连接 imap.gmail.com:993 失败: " + err.Error()})
		return
	}
	_ = conn.Close()
	message := "已直连 imap.gmail.com:993"
	if raw != "" {
		message = "已通过代理连接到 imap.gmail.com:993"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": message})
}
