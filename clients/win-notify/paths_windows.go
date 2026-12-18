package main

import (
	"bytes"
	_ "embed"
	"net/url"
	"os"
	"path/filepath"
)

//go:embed assets/icon.png
var iconPNG []byte

func appDataDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "mailhub-notify")
}

func prepareToastIcon(dir string) string {
	path := filepath.Join(dir, "icon.png")
	if err := os.MkdirAll(dir, 0o700); err == nil {
		if existing, err := os.ReadFile(path); err != nil || !bytes.Equal(existing, iconPNG) {
			_ = os.WriteFile(path, iconPNG, 0o600)
		}
	}
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	u := &url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	return u.String()
}
