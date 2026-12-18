package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailhub/internal/config"
	"mailhub/internal/extract"
	"mailhub/internal/store"
)

func TestAISettingsRoundTripAndLiveApply(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mailhub.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ai := extract.NewAIClient(cfgBaseURL(), "", "old", 5*time.Second, 1000)
	ai.Configure(false, cfgBaseURL(), "", "old", 5*time.Second, 1000)
	s := &Server{cfg: config.Default(), store: st, ai: ai}

	rec := httptest.NewRecorder()
	s.getSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var got settingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AI.Enabled {
		t.Fatal("AI should default to disabled")
	}

	body := `{"ai":{"enabled":true,"base_url":"http://127.0.0.1:8317/v1/","api_key":"sk-test","model":"test-model","timeout_sec":30,"max_chars":4000}}`
	rec = httptest.NewRecorder()
	s.putSettings(rec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.AI.Enabled || got.AI.BaseURL != "http://127.0.0.1:8317/v1" || got.AI.Model != "test-model" {
		t.Fatalf("unexpected AI settings: %+v", got.AI)
	}
	if !ai.Enabled() {
		t.Fatal("AI client was not enabled after saving settings")
	}
	if raw, ok, err := st.Setting(store.AISettingKey); err != nil || !ok || !strings.Contains(raw, "test-model") {
		t.Fatalf("AI setting not persisted: ok=%v err=%v raw=%q", ok, err, raw)
	}

	bad := `{"ai":{"enabled":true,"base_url":"http://127.0.0.1:8317/v1","model":""}}`
	rec = httptest.NewRecorder()
	s.putSettings(rec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(bad)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid AI settings status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "模型") {
		t.Fatalf("missing validation message: %s", rec.Body.String())
	}
}

func cfgBaseURL() string { return "http://127.0.0.1:8317/v1" }
