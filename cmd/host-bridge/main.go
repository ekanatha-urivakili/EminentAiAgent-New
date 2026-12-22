package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/eminentai/eminentai-local/internal/hostbridge"
	"github.com/eminentai/eminentai-local/internal/hostengine"
)

// engineSpecs is the fixed list of programs that this helper may run. Nothing in it comes from a request.
func engineSpecs(home string) map[string]hostengine.Spec {
	models := filepath.Join(home, "models")
	whisperModel := filepath.Join(models, "whisper", "ggml-small-q5_1.bin")
	return map[string]hostengine.Spec{
		// The gateway picks the image model per job, by file name inside the model folder.
		hostbridge.EngineImages: {
			Command: firstFile(filepath.Join(home, "bin", "sd-server")),
			Args: []string{"--model-dir", models, "--listen-ip", "127.0.0.1", "--listen-port", "5212",
				"--lora-model-dir", filepath.Join(models, "loras"), "--offload-to-cpu", "--attn-type", "off,diffusion=flash",
				// The default output folder is the current one, which is the project. Prompts stay out of the files.
				"--output-dir", filepath.Join(os.TempDir(), "eminentai-images"), "--disable-image-metadata"},
			Port:  5212,
			Allow: []string{"POST /sdcpp/v1/img_gen", "POST /sdcpp/v1/vid_gen", "GET /sdcpp/v1/jobs/*", "POST /sdcpp/v1/jobs/*"},
			Idle:  30 * time.Second, Startup: 60 * time.Second,
		},
		hostbridge.EngineWhisper: {
			Command: firstFile(filepath.Join(home, "bin", "whisper-server"), "/opt/homebrew/bin/whisper-server", "/usr/local/bin/whisper-server"),
			Args:    []string{"--host", "127.0.0.1", "--port", "5213", "--model", whisperModel, "--language", "auto", "--no-timestamps", "--suppress-nst"},
			Files:   []string{whisperModel},
			Port:    5213,
			Allow:   []string{"POST /inference"},
			Idle:    60 * time.Second, Startup: 60 * time.Second,
		},
	}
}

// firstFile returns the first path that exists, or the last one so that errors can name it.
func firstFile(paths ...string) string {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return paths[len(paths)-1]
}

// modelFiles lists downloaded image model files, relative to the model folder.
func modelFiles(home string) []string {
	files := []string{}
	for _, dir := range []string{"diffusion_models", "text_encoders", "vae", "vae_approx", "loras"} {
		entries, _ := os.ReadDir(filepath.Join(home, "models", dir))
		for _, e := range entries {
			if name := e.Name(); !e.IsDir() && (strings.HasSuffix(name, ".gguf") || strings.HasSuffix(name, ".safetensors")) {
				files = append(files, dir+"/"+name)
			}
		}
	}
	return files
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

	home := os.Getenv("ENGINE_HOME")
	if home == "" {
		home = filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "EminentAI")
	}
	engines := map[string]*hostengine.Engine{}
	for name, spec := range engineSpecs(home) {
		engines[name] = hostengine.New(spec)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		status := map[string]hostbridge.EngineStatus{}
		for name, e := range engines {
			status[name] = hostbridge.EngineStatus{Installed: e.Installed(), Running: e.Running()}
		}
		sd := status[hostbridge.EngineImages]
		sd.Files = modelFiles(home)
		status[hostbridge.EngineImages] = sd
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "engines": status})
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

	mux.HandleFunc("POST /v1/engines/{name}/stop", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		e, ok := engines[r.PathValue("name")]
		if !ok {
			http.Error(w, "unknown engine", http.StatusNotFound)
			return
		}
		e.Stop()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"stopped"}`))
	})

	mux.HandleFunc("/v1/engines/{name}/proxy/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		name := r.PathValue("name")
		e, ok := engines[name]
		if !ok {
			http.Error(w, "unknown engine", http.StatusNotFound)
			return
		}
		http.StripPrefix("/v1/engines/"+name+"/proxy", e).ServeHTTP(w, r)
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
	for _, e := range engines {
		e.Stop()
	}
}

func authorized(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}
