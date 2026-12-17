package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeAndStreamURL(t *testing.T) {
	cfg := Config{ServerURL: " https://ntfy.example.com/base/ ", Topic: " mail-hub ", Token: " tk "}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if cfg.ServerURL != "https://ntfy.example.com/base" || cfg.Topic != "mail-hub" || cfg.Token != "tk" {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}
	got := cfg.StreamURL("abc123")
	want := "https://ntfy.example.com/base/mail-hub/json?since=abc123"
	if got != want {
		t.Fatalf("StreamURL = %q, want %q", got, want)
	}
}

func TestStreamURLEscapesTopic(t *testing.T) {
	cfg := Config{ServerURL: "https://ntfy.sh", Topic: "我的 验证码"}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	got := cfg.StreamURL("")
	if !strings.Contains(got, "/%E6%88%91%E7%9A%84%20%E9%AA%8C%E8%AF%81%E7%A0%81/json") {
		t.Fatalf("topic was not escaped: %s", got)
	}
}

func TestNormalizeRejectsBadValues(t *testing.T) {
	cases := []Config{
		{ServerURL: "ftp://ntfy.sh", Topic: "x"},
		{ServerURL: "https://ntfy.sh?x=1", Topic: "x"},
		{ServerURL: "https://ntfy.sh", Topic: ""},
		{ServerURL: "https://ntfy.sh", Topic: "a/b"},
		{ServerURL: "https://ntfy.sh", Topic: "x", Token: "a\nb"},
	}
	for _, cfg := range cases {
		if err := cfg.Normalize(); err == nil {
			t.Fatalf("Normalize(%+v) succeeded, want error", cfg)
		}
	}
}

func TestLoadConfigWithBOMAndExtraFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := "\xef\xbb\xbf" + `{"server_url":"https://ntfy.sh","topic":"t","token":"k","priority":4,"tags":["mail"]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Topic != "t" || cfg.Token != "k" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadConfigInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("LoadConfig accepted invalid JSON")
	}
}

func TestExampleConfigRoundTrips(t *testing.T) {
	var cfg Config
	if err := json.Unmarshal(ExampleConfig(), &cfg); err != nil {
		t.Fatalf("ExampleConfig is not valid JSON: %v", err)
	}
	if cfg.ServerURL != "https://ntfy.sh" {
		t.Fatalf("example server_url = %q", cfg.ServerURL)
	}
}
