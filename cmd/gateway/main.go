package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/httpapi"
	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		runHealthcheck()
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	var db *store.DB
	if cfg.PostgresDSN != "" {
		openCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var err error
		db, err = store.Open(openCtx, cfg.PostgresDSN)
		if err != nil {
			cancel()
			logger.Error("postgres_connect_failed", "error", err)
			os.Exit(1)
		}
		if err := db.Migrate(openCtx); err != nil {
			cancel()
			db.Close()
			logger.Error("postgres_migrate_failed", "error", err)
			os.Exit(1)
		}
		cancel()
		defer db.Close()
		logger.Info("postgres_ready_and_migrated")
	}

	rdb := redisx.New(cfg.RedisAddr, cfg.RedisPassword)
	defer func() { _ = rdb.Close() }()

	mailer := mail.NewClient(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPFrom)
	ollamaClient := ollama.NewClient(cfg.OllamaBaseURL)
	ctrl := admission.NewController(cfg.MaxQueueDepth)
	mgr := chat.NewManager(ollamaClient, ctrl, cfg.MaxStreamDuration, cfg.RingMaxEvents)
	handler := httpapi.NewServer(cfg, logger, mgr, ctrl, ollamaClient).WithPersistence(db, rdb, mailer)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("gateway_starting", "addr", cfg.Addr, "default_model", cfg.DefaultModel)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("gateway_listen_failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("gateway_shutting_down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("gateway_shutdown_error", "error", err)
		os.Exit(1)
	}
}

func runHealthcheck() {
	cfg := config.Load()
	addr := cfg.Addr
	if len(addr) > 0 && addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/livez")
	if err != nil || resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	os.Exit(0)
}
