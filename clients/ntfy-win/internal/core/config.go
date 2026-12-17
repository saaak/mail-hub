package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config is the client configuration. The field names match the JSON stored
// for an ntfy channel in mail-hub, so a channel's config can be pasted here
// almost as-is.
type Config struct {
	ServerURL string `json:"server_url"`
	Topic     string `json:"topic"`
	Token     string `json:"token"`
}

// DefaultConfig returns the configuration written on first run.
func DefaultConfig() Config {
	return Config{ServerURL: "https://ntfy.sh"}
}

// LoadConfig reads and validates a JSON config file. A UTF-8 BOM is accepted
// because Notepad on older Windows versions may add one.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	cfg := DefaultConfig()
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, errors.New("配置文件是空的")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("配置不是合法的 JSON：%w", err)
	}
	if err := cfg.Normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Normalize trims user input, applies defaults, and rejects values that would
// make the subscription URL or request headers invalid.
func (c *Config) Normalize() error {
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	c.Topic = strings.TrimSpace(c.Topic)
	c.Token = strings.TrimSpace(c.Token)
	if c.ServerURL == "" {
		c.ServerURL = "https://ntfy.sh"
	}
	if c.Token != "" && strings.ContainsAny(c.Token, "\r\n") {
		return errors.New("token 不能包含换行")
	}

	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return fmt.Errorf("server_url 无效：%w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("server_url 必须以 https:// 或 http:// 开头")
	}
	if u.Host == "" {
		return errors.New("server_url 缺少服务器地址")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("server_url 不能带查询参数或 # 片段")
	}
	if c.Topic == "" {
		return errors.New("topic 还没填写")
	}
	if strings.ContainsAny(c.Topic, "/?#") {
		return errors.New("topic 不能包含 /、? 或 #")
	}
	return nil
}

// StreamURL is the ntfy JSON subscription endpoint. since may be a Unix
// timestamp or a message ID; an empty since lets ntfy use its default.
func (c Config) StreamURL(since string) string {
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return ""
	}
	u = u.JoinPath(c.Topic, "json")
	if since != "" {
		q := u.Query()
		q.Set("since", since)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// ExampleConfig is written next to the executable on first run.
func ExampleConfig() []byte {
	data, _ := json.MarshalIndent(DefaultConfig(), "", "  ")
	return append(data, '\n')
}
