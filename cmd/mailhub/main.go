// mail-hub: a small self-hosted mailbox manager that extracts verification
// codes from incoming mail and pushes them to phone-friendly channels.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mailhub/internal/config"
	"mailhub/internal/extract"
	"mailhub/internal/imapwatch"
	"mailhub/internal/pipeline"
	"mailhub/internal/push"
	"mailhub/internal/smtpserver"
	"mailhub/internal/store"
	"mailhub/internal/version"
	"mailhub/internal/web"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to the YAML config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("mail-hub %s (%s)\n", version.Version, version.BuildTime)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("load config failed", "error", err)
		os.Exit(1)
	}
	st, err := store.Open(cfg.Storage.Path, cfg.Storage.Secret)
	if err != nil {
		logger.Error("open database failed", "path", cfg.Storage.Path, "error", err)
		os.Exit(1)
	}
	defer st.Close()

	proxyFn := func() string {
		if v, ok, err := st.Setting(store.ProxySettingKey); err == nil && ok {
			return v
		}
		return cfg.Proxy.URL
	}
	push.SetProxyProvider(proxyFn)

	var ai *extract.AIClient
	if cfg.AI.Enabled {
		ai = extract.NewAIClient(cfg.AI.BaseURL, cfg.AI.APIKey, cfg.AI.Model,
			time.Duration(cfg.AI.TimeoutSec)*time.Second, cfg.AI.MaxChars, proxyFn)
	}
	extractor := extract.New(ai, logger)
	dispatcher := pipeline.NewDispatcher(st, time.Duration(cfg.Push.TimeoutSec)*time.Second, cfg.Server.BaseURL, logger)
	proc := pipeline.NewProcessor(st, extractor, dispatcher, cfg.Storage.RetainMessages, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	poller := imapwatch.NewPoller(st, proc, logger,
		time.Duration(cfg.IMAP.TimeoutSec)*time.Second,
		time.Duration(cfg.IMAP.DefaultPollIntervalSec)*time.Second,
		proxyFn)
	go poller.Run(ctx)

	var smtpSrv *smtpserver.Server
	if cfg.SMTP.Enabled {
		smtpSrv = smtpserver.New(cfg, proc, logger)
		go func() {
			logger.Info("smtp capture listening", "addr", cfg.SMTP.Listen)
			if err := smtpSrv.ListenAndServe(); err != nil && ctx.Err() == nil {
				logger.Error("smtp capture server stopped", "error", err)
				stop()
			}
		}()
	}

	webSrv := web.New(cfg, st, poller, dispatcher, logger)
	httpSrv := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           webSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		logger.Info("mail-hub web ui listening", "addr", cfg.Server.Listen, "version", version.Version, "ai", cfg.AI.Enabled)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("web server stopped", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	if smtpSrv != nil {
		_ = smtpSrv.Close()
	}
}
