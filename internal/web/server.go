// Package web is mail-hub's HTTP API and embedded single-page UI.
package web

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"mailhub/internal/config"
	"mailhub/internal/extract"
	"mailhub/internal/imapwatch"
	"mailhub/internal/pipeline"
	"mailhub/internal/store"
	"mailhub/internal/version"
)

//go:embed static
var staticEmbed embed.FS

type Server struct {
	cfg        config.Config
	store      *store.Store
	poller     *imapwatch.Poller
	dispatcher *pipeline.Dispatcher
	ai         *extract.AIClient
	logger     *slog.Logger
	static     fs.FS
	mux        *http.ServeMux
}

func New(cfg config.Config, st *store.Store, poller *imapwatch.Poller, dispatcher *pipeline.Dispatcher, ai *extract.AIClient, logger *slog.Logger) *Server {
	static, _ := fs.Sub(staticEmbed, "static")
	s := &Server{
		cfg:        cfg,
		store:      st,
		poller:     poller,
		dispatcher: dispatcher,
		ai:         ai,
		logger:     logger,
		static:     static,
		mux:        http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.withAuth(s.mux)
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	if s.cfg.Server.AuthUser == "" {
		return next
	}
	wantUser := []byte(s.cfg.Server.AuthUser)
	wantPass := []byte(s.cfg.Server.AuthPass)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok ||
			subtle.ConstantTimeCompare([]byte(u), wantUser) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), wantPass) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="mail-hub"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	m := s.mux

	m.HandleFunc("GET /healthz", s.handleHealth)
	m.HandleFunc("GET /{$}", s.handleIndex)
	m.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(s.static))))

	m.HandleFunc("GET /api/accounts", s.listAccounts)
	m.HandleFunc("POST /api/accounts", s.createAccount)
	m.HandleFunc("POST /api/accounts/test", s.testNewAccount)
	m.HandleFunc("PUT /api/accounts/{id}", s.updateAccount)
	m.HandleFunc("DELETE /api/accounts/{id}", s.deleteAccount)
	m.HandleFunc("POST /api/accounts/{id}/test", s.testAccount)
	m.HandleFunc("GET /api/capture", s.captureInfo)

	m.HandleFunc("GET /api/channels", s.listChannels)
	m.HandleFunc("POST /api/channels", s.createChannel)
	m.HandleFunc("PUT /api/channels/{id}", s.updateChannel)
	m.HandleFunc("DELETE /api/channels/{id}", s.deleteChannel)
	m.HandleFunc("POST /api/channels/{id}/test", s.testChannel)

	m.HandleFunc("GET /api/routes/{account}", s.getRoute)
	m.HandleFunc("PUT /api/routes/{account}", s.putRoute)

	m.HandleFunc("GET /api/messages", s.listMessages)
	m.HandleFunc("GET /api/messages/{id}", s.getMessage)
	m.HandleFunc("GET /api/messages/{id}/html", s.getMessageHTML)
	m.HandleFunc("GET /api/messages/{id}/raw", s.getMessageRaw)
	m.HandleFunc("DELETE /api/messages/{id}", s.deleteMessage)
	m.HandleFunc("POST /api/messages/{id}/repush", s.repushMessage)

	m.HandleFunc("GET /api/settings", s.getSettings)
	m.HandleFunc("PUT /api/settings", s.putSettings)
	m.HandleFunc("POST /api/settings/test", s.testProxy)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		http.Error(w, "index.html missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src 'self'")
	_, _ = w.Write(data)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	accounts, channels, messages, err := s.store.Stats()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"service":    "mail-hub",
		"version":    version.Version,
		"build_time": version.BuildTime,
		"accounts":   accounts,
		"channels":   channels,
		"messages":   messages,
		"time":       time.Now().Format(time.RFC3339),
	})
}

// ---------- JSON helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeBody(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
