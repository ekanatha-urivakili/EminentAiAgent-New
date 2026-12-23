package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/applog"
	"github.com/eminentai/eminentai-local/internal/buffer"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/hostbridge"
	"github.com/eminentai/eminentai-local/internal/httpapi"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/jobrunner"
	"github.com/eminentai/eminentai-local/internal/jobs"
	"github.com/eminentai/eminentai-local/internal/llm"
	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/redact"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/voice"
	"github.com/eminentai/eminentai-local/internal/webtools"
	"github.com/eminentai/eminentai-local/internal/workspace"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		runHealthcheck()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "import-legacy" {
		if err := runImport(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "Import stopped:", err)
			os.Exit(1)
		}
		return
	}

	logs := applog.New(500)
	logger := slog.New(redact.NewLogHandler(logs.Handler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))))
	slog.SetDefault(logger)
	cfg := config.Load()
	if err := cfg.Check(); err != nil {
		logger.Error("configuration_invalid", "error", err)
		os.Exit(1)
	}
	models, err := llm.New(cfg)
	if err != nil {
		logger.Error("configuration_invalid", "error", err)
		os.Exit(1)
	}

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
		interrupted, err := db.RecoverInterrupted(openCtx)
		if err != nil {
			cancel()
			db.Close()
			logger.Error("generation_recovery_failed", "error", err)
			os.Exit(1)
		}
		cancel()
		defer db.Close()
		if interrupted > 0 {
			logger.Info("interrupted_generations_recovered", "count", interrupted)
		}
		logger.Info("postgres_ready_and_migrated")
	}

	rdb := redisx.New(cfg.RedisAddr, cfg.RedisPassword)
	defer func() { _ = rdb.Close() }()

	mailer := mail.NewClient(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPFrom)
	ctrl := admission.NewController(cfg.MaxQueueDepth)
	mgr := chat.NewManager(models, ctrl, cfg.MaxStreamDuration, cfg.RingMaxEvents)
	handler := httpapi.NewServer(cfg, logger, mgr, ctrl, models).WithPersistence(db, rdb, mailer).WithLogs(logs)
	bridge := hostbridge.New(cfg.HostBridgeURL, cfg.HostBridgeToken)
	if cfg.OllamaBaseURL == "" && cfg.ImageBackendURL == "" && bridge == nil {
		ctrl.SetLanes(cfg.CloudConcurrency) // nothing here uses the GPU
	}
	switch {
	case cfg.ImageBackendURL != "":
		handler.WithImages(image.NewSDServerAdapter(cfg.ImageBackendURL, ctrl))
	case bridge != nil:
		handler.WithImages(image.NewBridgeAdapter(bridge, ctrl, models.ReleaseModels))
	}
	if bridge != nil {
		handler.WithVoice(voice.NewWhisperClient(bridge.EngineURL(hostbridge.EngineWhisper), bridge.HTTPClient(2*time.Minute)), func(ctx context.Context) bool {
			engines, err := bridge.Engines(ctx)
			return err == nil && engines[hostbridge.EngineWhisper].Installed
		})
	}
	var vault *crypto.Vault
	if cfg.DataKey != "" {
		var err error
		vault, err = crypto.NewVault([]byte(cfg.DataKey))
		if err != nil {
			logger.Error("data_key_invalid", "error", err)
			os.Exit(1)
		}
		handler.WithVault(vault)
		if db != nil {
			handler.WithBuffer(buffer.New())
		}
	}

	var searches *jobrunner.Runner
	if db != nil {
		var digests jobrunner.Mailer
		if cfg.MailOn {
			digests = mailer
		}
		searches = jobrunner.New(db, jobs.NewReed(), vault, digests, cfg.PublicURL+"/app/jobs", logger)
		handler.WithJobs(searches).WithInbox(mail.NewInbox(cfg.MailpitURL))
	}

	if cfg.DocsSocket != "" {
		handler.WithDocuments(docs.NewClient(cfg.DocsSocket))
	}

	var runs *agents.Manager
	if cfg.WorkspaceSocket != "" {
		folders := workspace.NewClient(cfg.WorkspaceSocket)
		runs = agents.NewManager(models, cfg.DefaultModel, ctrl, folders, webtools.Fetch, auditStep(db, logger))
		handler.WithAgents(runs, folders)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	servers := []*http.Server{srv}
	if cfg.TLSCertFile != "" {
		servers = append(servers, &http.Server{
			Addr:              cfg.TLSAddr,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       90 * time.Second,
			TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelDebug), // every phone without the certificate would log a line
		})
	}

	// Ending active work closes the SSE streams. Otherwise Shutdown would wait on them until it times out.
	srv.RegisterOnShutdown(func() {
		mgr.Shutdown()
		if runs != nil {
			runs.Shutdown()
		}
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	for _, server := range servers {
		go func() {
			logger.Info("gateway_starting", "addr", server.Addr, "https", server != srv, "default_model", cfg.DefaultModel)
			var err error
			if server == srv {
				err = server.ListenAndServe()
			} else {
				err = server.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("gateway_listen_failed", "addr", server.Addr, "error", err)
				os.Exit(1)
			}
		}()
	}

	go func() { _, _ = models.ListModels(ctx) }() // fills the cache, so that the first chat does not wait for it
	if db != nil {
		go purgeExpired(ctx, db, logger)
		go searches.Loop(ctx)
	}

	<-ctx.Done()
	logger.Info("gateway_shutting_down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Together, because each waits for its own open connections and they share the ten seconds.
	stopped := make(chan error, len(servers))
	for _, server := range servers {
		go func() { stopped <- server.Shutdown(shutdownCtx) }()
	}
	var shutdownErr error
	for range servers {
		shutdownErr = errors.Join(shutdownErr, <-stopped)
	}
	// Replies nobody was watching are still being saved, and the database closes after this.
	if err := mgr.Drain(shutdownCtx); err != nil {
		logger.Error("generation_drain_error", "error", err)
	}
	if shutdownErr != nil {
		logger.Error("gateway_shutdown_error", "error", shutdownErr)
		os.Exit(1)
	}
}

// purgeExpired removes dead sessions, reset links and unsent files at startup and then hourly.
func purgeExpired(ctx context.Context, db *store.DB, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		purgeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := db.PurgeExpiredAuth(purgeCtx); err != nil && ctx.Err() == nil {
			logger.Warn("auth_purge_failed", "error", err)
		}
		if err := db.PurgeUnsentFiles(purgeCtx); err != nil && ctx.Err() == nil {
			logger.Warn("file_purge_failed", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// auditStep records every agent tool decision in the append-only audit log.
func auditStep(db *store.DB, logger *slog.Logger) agents.StepObserver {
	if db == nil {
		return nil
	}
	return func(ownerID, agentID string, st agent.StepRecord, tainted bool) {
		ev := store.AuditEvent{
			ActorType: "agent", Action: "agent.tool." + st.Tool, ResourceType: "agent_step", ResourceID: st.ID,
			PromptVersion: agentID, PolicyDecision: st.Decision, Tainted: tainted, OutcomeSummary: st.Result,
		}
		if uid, err := uuid.Parse(ownerID); err == nil {
			ev.UserID = &uid
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.RecordAuditEvent(ctx, ev); err != nil {
			logger.Error("audit_event_failed", "action", ev.Action, "error", err)
		}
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
