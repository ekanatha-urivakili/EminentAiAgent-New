package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eminentai/eminentai-local/internal/workspace"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	sockPath := os.Getenv("RUNNER_SOCKET")
	if sockPath == "" {
		sockPath = "/run/eai-ipc/runner.sock"
	}
	wsRoot := os.Getenv("WORKSPACE_ROOT")
	if wsRoot == "" {
		logger.Error("WORKSPACE_ROOT must be set")
		os.Exit(1)
	}

	sb, err := workspace.NewSandbox(wsRoot)
	if err != nil {
		logger.Error("sandbox_init_failed", "error", err)
		os.Exit(1)
	}

	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		logger.Error("unix_listen_failed", "socket", sockPath, "error", err)
		os.Exit(1)
	}
	if err := os.Chmod(sockPath, 0o660); err != nil {
		logger.Error("socket_chmod_failed", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Handler:           workspace.NewHandler(sb),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("workspace_runner_listening", "socket", sockPath)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("workspace_runner_error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
