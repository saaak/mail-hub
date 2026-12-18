package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeDefaultsAndTrims(t *testing.T) {
	cfg := Config{Port: 0, Token: "  abc123  "}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if cfg.Port != DefaultPort || cfg.Token != "abc123" {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}
}

func TestNormalizeRejectsBadValues(t *testing.T) {
	cases := []Config{
		{Port: 80, Token: "tok"},
		{Port: 70000, Token: "tok"},
		{Port: 18025, Token: ""},
		{Port: 18025, Token: "a b"},
		{Port: 18025, Token: "a\nb"},
	}
	for _, cfg := range cases {
		if err := cfg.Normalize(); err == nil {
			t.Fatalf("Normalize(%+v) succeeded, want error", cfg)
		}
	}
}

func TestGenerateToken(t *testing.T) {
	a, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || a == b {
		t.Fatalf("unexpected tokens: %q %q", a, b)
	}
}

func TestLoadConfigWithBOMAndExtraFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := "\xef\xbb\xbf" + `{"port":19000,"token":"t","old_field":"ignored"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Port != 19000 || cfg.Token != "t" {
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
	if cfg.Port != DefaultPort || cfg.Token == "" {
		t.Fatalf("example config = %+v", cfg)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("example config does not normalize: %v", err)
	}
}

func TestSaveConfigNormalizesAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	want := Config{Port: 19000, Token: " tok "}
	if err := SaveConfig(path, want); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.Port != 19000 || got.Token != "tok" {
		t.Fatalf("unexpected saved config: %+v", got)
	}
}

func TestSaveConfigRejectsInvalidWithoutWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := SaveConfig(path, Config{Port: 18025, Token: ""}); err == nil {
		t.Fatal("SaveConfig accepted an empty token")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid config created a file: %v", err)
	}
}
