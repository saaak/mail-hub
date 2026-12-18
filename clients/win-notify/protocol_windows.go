package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mailhub/win-notify/internal/core"
)

const protocolScheme = "mailhubnotify"

// protocolURI is put in the toast button. The random key prevents a web page
// from invoking the registered protocol handler and overwriting the clipboard
// with arbitrary text; the key is only present in local app data and in the
// toast itself.
func protocolURI(code, key string) string {
	q := url.Values{}
	q.Set("code", code)
	if key != "" {
		q.Set("k", key)
	}
	return protocolScheme + "://copy?" + q.Encode()
}

// tryProtocolActivation handles a toast button/body activation. Such a launch
// is short-lived: copy the code and exit, leaving the tray instance alone.
func tryProtocolActivation(args []string) bool {
	for _, arg := range args {
		if !strings.HasPrefix(strings.ToLower(arg), protocolScheme+":") {
			continue
		}
		u, err := url.Parse(arg)
		if err != nil {
			protocolLog("忽略：URL 无法解析")
			return true
		}
		action := u.Host
		if action == "" {
			action = u.Opaque
		}
		if !strings.EqualFold(action, "copy") {
			protocolLog("忽略：未知动作")
			return true
		}
		key := readSessionKey()
		if key != "" {
			got := u.Query().Get("k")
			if subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
				protocolLog("忽略：密钥不匹配")
				return true
			}
		}
		if code := u.Query().Get("code"); core.IsCode(code) {
			if err := copyToClipboard(code); err != nil {
				protocolLog("复制验证码失败：%v", err)
			} else {
				protocolLog("已复制验证码")
			}
		} else {
			protocolLog("忽略：验证码格式无效")
		}
		return true
	}
	return false
}

// protocolLog writes a small line to the same log as the tray process. It is
// deliberately run before the GUI exists, so the code and session key are
// never logged.
func protocolLog(format string, args ...any) {
	path := filepath.Join(appDataDir(), "client.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line := time.Now().Format("2006-01-02 15:04:05") + " 协议激活：" + fmt.Sprintf(format, args...) + "\n"
	_, _ = f.WriteString(line)
}

func readSessionKey() string {
	data, err := os.ReadFile(filepath.Join(appDataDir(), "session.key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func ensureSessionKey() (string, error) {
	path := filepath.Join(appDataDir(), "session.key")
	if data, err := os.ReadFile(path); err == nil {
		key := strings.TrimSpace(string(data))
		if len(key) >= 32 {
			return key, nil
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成协议密钥失败：%w", err)
	}
	key := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
		return "", fmt.Errorf("保存协议密钥失败：%w", err)
	}
	return key, nil
}
