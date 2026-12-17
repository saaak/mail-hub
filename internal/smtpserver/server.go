// Package smtpserver provides the built-in SMTP capture inbox. Any local
// service can deliver to port 1025 without credentials. Captured messages go
// through the same extraction and push pipeline as IMAP mail.
package smtpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"github.com/google/uuid"

	"mailhub/internal/config"
	"mailhub/internal/pipeline"
)

type Server struct {
	srv    *smtp.Server
	logger *slog.Logger
}

func New(cfg config.Config, proc *pipeline.Processor, logger *slog.Logger) *Server {
	maxBytes := cfg.SMTP.MaxMessageMB << 20
	be := &backend{proc: proc, logger: logger, maxBytes: maxBytes}
	srv := smtp.NewServer(be)
	srv.Addr = cfg.SMTP.Listen
	srv.Domain = cfg.SMTP.Hostname
	srv.MaxMessageBytes = maxBytes
	srv.MaxRecipients = 50
	srv.MaxLineLength = 1 << 20
	srv.ReadTimeout = 60 * time.Second
	srv.WriteTimeout = 60 * time.Second
	// Local services often use AUTH with dummy credentials over plaintext.
	// Accept any PLAIN credentials so they do not need special configuration.
	srv.AllowInsecureAuth = true
	return &Server{srv: srv, logger: logger}
}

func (s *Server) ListenAndServe() error { return s.srv.ListenAndServe() }
func (s *Server) Close() error          { return s.srv.Close() }

type backend struct {
	proc     *pipeline.Processor
	logger   *slog.Logger
	maxBytes int64
}

func (b *backend) NewSession(_ *smtp.Conn) (smtp.Session, error) {
	return &session{backend: b}, nil
}

type session struct {
	backend *backend
	from    string
	to      []string
}

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.from = from
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.to = append(s.to, to)
	return nil
}

func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(r, s.backend.maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > s.backend.maxBytes {
		return errors.New("message too large")
	}
	rm := pipeline.RawMail{
		Source:      "smtp",
		AccountID:   pipeline.CaptureAccountID,
		AccountName: pipeline.CaptureAccountName,
		DedupeKey:   "smtp:" + uuid.NewString(),
		FromHint:    s.from,
		ToHint:      strings.Join(s.to, ", "),
		Raw:         raw,
	}
	s.from, s.to = "", nil
	// Answer DATA immediately and process (parse, extract, push) in the
	// background so a slow model never blocks the sending service.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := s.backend.proc.Process(ctx, rm); err != nil && s.backend.logger != nil {
			s.backend.logger.Warn("process captured message failed", "error", err)
		}
	}()
	return nil
}

func (s *session) Reset() {
	s.from, s.to = "", nil
}

func (s *session) Logout() error { return nil }

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *session) Auth(mech string) (sasl.Server, error) {
	if mech != sasl.Plain {
		return nil, smtp.ErrAuthUnsupported
	}
	return sasl.NewPlainServer(func(identity, username, password string) error {
		return nil
	}), nil
}
