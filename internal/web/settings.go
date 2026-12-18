package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mailhub/internal/config"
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

// aiSettings returns the runtime AI extractor config, falling back to ai.* in
// config.yaml when the settings page has never saved a value.
func (s *Server) aiSettings() config.AIConfig {
	cfg := s.cfg.AI
	if v, ok, err := s.store.Setting(store.AISettingKey); err == nil && ok && strings.TrimSpace(v) != "" {
		var stored config.AIConfig
		if err := json.Unmarshal([]byte(v), &stored); err == nil {
			normalizeAIConfig(&stored, cfg)
			return stored
		}
	}
	return cfg
}

func normalizeAIConfig(ai *config.AIConfig, fallback config.AIConfig) {
	ai.BaseURL = strings.TrimRight(strings.TrimSpace(ai.BaseURL), "/")
	ai.APIKey = strings.TrimSpace(ai.APIKey)
	ai.Model = strings.TrimSpace(ai.Model)
	if ai.TimeoutSec < 5 {
		ai.TimeoutSec = fallback.TimeoutSec
	}
	if ai.TimeoutSec <= 0 {
		ai.TimeoutSec = 20
	}
	if ai.MaxChars < 500 {
		ai.MaxChars = fallback.MaxChars
	}
	if ai.MaxChars <= 0 {
		ai.MaxChars = 6000
	}
}

func validateAIConfig(ai config.AIConfig) error {
	if ai.Enabled {
		if ai.BaseURL == "" {
			return errors.New("启用 AI 提取需要填写接口地址")
		}
		if ai.Model == "" {
			return errors.New("启用 AI 提取需要填写模型名称")
		}
	}
	if ai.BaseURL != "" {
		u, err := url.Parse(ai.BaseURL)
		if err != nil {
			return fmt.Errorf("接口地址无效：%w", err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("接口地址必须以 http:// 或 https:// 开头并包含主机")
		}
	}
	if strings.ContainsAny(ai.APIKey, "\r\n") {
		return errors.New("API Key 不能包含换行")
	}
	return nil
}

type settingsResponse struct {
	ProxyURL string          `json:"proxy_url"`
	AI       config.AIConfig `json:"ai"`
}

type settingsInput struct {
	ProxyURL *string          `json:"proxy_url"`
	AI       *config.AIConfig `json:"ai"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, settingsResponse{
		ProxyURL: s.outboundProxy(),
		AI:       s.aiSettings(),
	})
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if in.ProxyURL != nil {
		proxyURL := strings.TrimSpace(*in.ProxyURL)
		if _, err := netproxy.Parse(proxyURL); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.store.SetSetting(store.ProxySettingKey, proxyURL); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.poller.Restart()
	}
	if in.AI != nil {
		ai := *in.AI
		normalizeAIConfig(&ai, s.cfg.AI)
		if err := validateAIConfig(ai); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		data, err := json.Marshal(ai)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.store.SetSetting(store.AISettingKey, string(data)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if s.ai != nil {
			s.ai.Configure(ai.Enabled, ai.BaseURL, ai.APIKey, ai.Model,
				time.Duration(ai.TimeoutSec)*time.Second, ai.MaxChars)
		}
	}
	writeJSON(w, http.StatusOK, settingsResponse{
		ProxyURL: s.outboundProxy(),
		AI:       s.aiSettings(),
	})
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
