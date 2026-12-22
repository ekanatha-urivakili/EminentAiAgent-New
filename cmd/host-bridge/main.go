package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Strict allow-list of managed native AI engine labels (never arbitrary commands).
var managedEngines = map[string]string{
	"ollama":  "com.eminentai.ollama",
	"whisper": "com.eminentai.whisper",
	"sd":      "com.eminentai.sdserver",
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	addr := os.Getenv("BRIDGE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:5211"
	}
	token := strings.TrimSpace(os.Getenv("BRIDGE_TOKEN"))
	if token == "" {
		if b, err := os.ReadFile("./secrets/bridge_token"); err == nil {
			token = strings.TrimSpace(string(b))
		}
	}

	if token == "" {
		logger.Error("bridge_token is not configured")
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"os":      runtime.GOOS,
			"arch":    runtime.GOARCH,
			"engines": []string{"ollama", "whisper", "sd"},
		})
	})

	mux.HandleFunc("GET /v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bridge_alloc_bytes": ms.Alloc,
			"num_cpu":            runtime.NumCPU(),
			"gpu_utilization":    nil, // Reported as null when unavailable rather than hardcoded 0
		})
	})

	mux.HandleFunc("POST /v1/engines/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		name := r.PathValue("name")
		action := r.PathValue("action")
		label, ok := managedEngines[name]
		if !ok || (action != "start" && action != "stop") {
			http.Error(w, "unknown engine or action", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		status := "accepted"
		if err := controlEngine(r.Context(), label, action); err != nil {
			logger.Error("engine_control_failed", "engine", name, "action", action, "error", err)
			w.WriteHeader(http.StatusBadGateway)
			status = "failed: the launchd service may not be installed"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"engine": name,
			"label":  label,
			"action": action,
			"status": status,
		})
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("host_bridge_listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("host_bridge_error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

// controlEngine starts or stops a fixed launchd service owned by the current user.
// label always comes from managedEngines, never from the request.
func controlEngine(ctx context.Context, label, action string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("engine control requires macOS launchd")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	args := []string{"kickstart", target}
	if action == "stop" {
		args = []string{"kill", "SIGTERM", target}
	}
	out, err := exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func authorized(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}
