package core

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Config is the local receiver configuration. The Windows client listens on
// Port for HTTP pushes from mail-hub and requires Token on every push.
type Config struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

const (
	DefaultPort = 18025
	MinPort     = 1024
	MaxPort     = 65535
)

// DefaultConfig returns the baseline configuration. Token is generated
// separately because it is random per installation.
func DefaultConfig() Config {
	return Config{Port: DefaultPort}
}

// GenerateToken returns a random 128-bit access token in hex.
func GenerateToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成访问令牌失败：%w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Normalize trims user input, applies defaults, and rejects values that would
// make the listener address or the access token invalid.
func (c *Config) Normalize() error {
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.Port < MinPort || c.Port > MaxPort {
		return fmt.Errorf("端口需在 %d–%d 之间", MinPort, MaxPort)
	}
	c.Token = strings.TrimSpace(c.Token)
	if c.Token == "" {
		return errors.New("访问令牌不能为空")
	}
	if len(c.Token) > 200 {
		return errors.New("访问令牌过长")
	}
	for _, r := range c.Token {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("访问令牌不能包含空白或控制字符")
		}
	}
	return nil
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

// ExampleConfig is written on first run. It contains a freshly generated token
// so the client can start listening immediately and show the user what to put
// into mail-hub.
func ExampleConfig() []byte {
	cfg := DefaultConfig()
	if token, err := GenerateToken(); err == nil {
		cfg.Token = token
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	return append(data, '\n')
}

// SaveConfig validates the configuration and writes it to path. The file is
// written to a temporary file in the same directory and then renamed over the
// old one, so a crash or power loss cannot leave a half-written config behind.
func SaveConfig(path string, cfg Config) error {
	if err := cfg.Normalize(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("无法在配置目录写入：%w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("无法保存配置：%w", err)
	}
	return nil
}
