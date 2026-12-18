package config

import (
	"fmt"
	"os"
	"strings"

	"mailhub/internal/netproxy"

	"gopkg.in/yaml.v3"
)

// Config is mail-hub's server-side configuration. Mailboxes, channels and
// routing live in SQLite and are managed from the web UI.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	SMTP    SMTPConfig    `yaml:"smtp"`
	IMAP    IMAPConfig    `yaml:"imap"`
	AI      AIConfig      `yaml:"ai"`
	Storage StorageConfig `yaml:"storage"`
	Push    PushConfig    `yaml:"push"`
	Proxy   ProxyConfig   `yaml:"proxy"`
}

type ServerConfig struct {
	// Listen is the web/API listen address, e.g. ":8025".
	Listen string `yaml:"listen"`
	// BaseURL is the address a phone can reach this UI at; used to build
	// click-through links in notifications. Optional.
	BaseURL string `yaml:"base_url"`
	// Optional HTTP Basic auth for the UI/API. /healthz is always public.
	AuthUser string `yaml:"auth_user"`
	AuthPass string `yaml:"auth_pass"`
}

type SMTPConfig struct {
	Enabled      bool   `yaml:"enabled"`
	Listen       string `yaml:"listen"`
	Hostname     string `yaml:"hostname"`
	MaxMessageMB int64  `yaml:"max_message_mb"`
}

type IMAPConfig struct {
	DefaultPollIntervalSec int `yaml:"default_poll_interval_sec"`
	TimeoutSec             int `yaml:"timeout_sec"`
}

type AIConfig struct {
	Enabled    bool   `yaml:"enabled" json:"enabled"`
	BaseURL    string `yaml:"base_url" json:"base_url"`
	APIKey     string `yaml:"api_key" json:"api_key"`
	Model      string `yaml:"model" json:"model"`
	TimeoutSec int    `yaml:"timeout_sec" json:"timeout_sec"`
	MaxChars   int    `yaml:"max_chars" json:"max_chars"`
}

type StorageConfig struct {
	Path           string `yaml:"path"`
	RetainMessages int    `yaml:"retain_messages"`
	// Secret encrypts mailbox passwords at rest. Env MAILHUB_SECRET wins.
	// Empty means passwords are stored as plaintext in SQLite.
	Secret string `yaml:"secret"`
}

type PushConfig struct {
	TimeoutSec int `yaml:"timeout_sec"`
}

type ProxyConfig struct {
	// URL is the default outbound proxy (http/https/socks5). The value saved
	// from the settings page overrides it; empty means a direct connection.
	URL string `yaml:"url"`
}

func Default() Config {
	return Config{
		Server: ServerConfig{Listen: ":8025"},
		SMTP: SMTPConfig{
			Enabled:      true,
			Listen:       ":1025",
			Hostname:     "mail-hub",
			MaxMessageMB: 25,
		},
		IMAP: IMAPConfig{DefaultPollIntervalSec: 60, TimeoutSec: 30},
		AI: AIConfig{
			Enabled:    false,
			BaseURL:    "http://127.0.0.1:8317/v1",
			Model:      "gemini-2.5-flash",
			TimeoutSec: 20,
			MaxChars:   6000,
		},
		Storage: StorageConfig{Path: "/app/data/mailhub.db", RetainMessages: 3000},
		Push:    PushConfig{TimeoutSec: 10},
	}
}

// Load reads a YAML config file, applies defaults for omitted fields and
// expands ${VAR} references. A missing file is an error; use Default() in
// tests or the -config flag with a real file.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	expanded := os.ExpandEnv(string(data))
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.normalize(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c *Config) normalize() error {
	if s := os.Getenv("MAILHUB_SECRET"); s != "" {
		c.Storage.Secret = s
	}
	c.Server.Listen = strings.TrimSpace(c.Server.Listen)
	if c.Server.Listen == "" {
		c.Server.Listen = ":8025"
	}
	c.Server.BaseURL = strings.TrimRight(strings.TrimSpace(c.Server.BaseURL), "/")
	if (c.Server.AuthUser == "") != (c.Server.AuthPass == "") {
		return fmt.Errorf("server.auth_user and server.auth_pass must be set together")
	}
	if c.IMAP.DefaultPollIntervalSec < 10 {
		c.IMAP.DefaultPollIntervalSec = 60
	}
	if c.IMAP.TimeoutSec < 5 {
		c.IMAP.TimeoutSec = 30
	}
	if c.Storage.Path == "" {
		return fmt.Errorf("storage.path must not be empty")
	}
	if c.Storage.RetainMessages < 100 {
		c.Storage.RetainMessages = 3000
	}
	if c.AI.TimeoutSec < 5 {
		c.AI.TimeoutSec = 20
	}
	if c.AI.MaxChars < 500 {
		c.AI.MaxChars = 6000
	}
	if c.AI.Enabled {
		if c.AI.BaseURL == "" {
			return fmt.Errorf("ai.enabled requires ai.base_url")
		}
		if c.AI.Model == "" {
			return fmt.Errorf("ai.enabled requires ai.model")
		}
	}
	if c.Push.TimeoutSec < 2 {
		c.Push.TimeoutSec = 10
	}
	if _, err := netproxy.Parse(c.Proxy.URL); err != nil {
		return fmt.Errorf("proxy.url: %w", err)
	}
	if c.SMTP.MaxMessageMB <= 0 {
		c.SMTP.MaxMessageMB = 25
	}
	if c.SMTP.Enabled && c.SMTP.Listen == "" {
		c.SMTP.Listen = ":1025"
	}
	return nil
}

// AIEnabled reports whether AI extraction is configured.
func (c Config) AIEnabled() bool { return c.AI.Enabled }
