// Command doc-runner reads the text of PDF and Word files for the gateway. It listens on a Unix socket
// only and is meant to run without network, mounts or secrets.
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

	"github.com/eminentai/eminentai-local/internal/docs"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	sock := os.Getenv("DOC_RUNNER_SOCK")
	if sock == "" {
		sock = "/run/eai-docs/docs.sock"
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if docs.NewClient(sock).Healthy(ctx) != nil {
			os.Exit(1)
		}
		return
	}

	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err == nil {
		err = os.Chmod(sock, 0o660)
	}
	if err != nil {
		logger.Error("unix_listen_failed", "socket", sock, "error", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: docs.NewHandler(logger), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		logger.Info("doc_runner_listening", "socket", sock)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("doc_runner_error", "error", err)
			os.Exit(1)
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
