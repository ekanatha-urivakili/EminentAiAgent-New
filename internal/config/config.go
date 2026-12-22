package config

import (
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config holds runtime configuration for the Go gateway.
type Config struct {
	Addr              string
	DefaultModel      string
	OllamaBaseURL     string
	HostBridgeURL     string
	PostgresDSN       string
	RedisAddr         string
	RedisPassword     string
	SMTPHost          string
	SMTPPort          string
	SMTPFrom          string
	SetupToken        string
	MaxQueueDepth     int
	MaxStreamDuration time.Duration
	HeartbeatInterval time.Duration
	RingMaxEvents     int
	PublicURL         string // browser-facing base URL, used in reset links
	WorkspaceSocket   string
	AllowedOrigins    []string
	// ImageBackendURL points at a native image server (stable-diffusion.cpp sd-server).
	// Empty disables /generate-image.
	ImageBackendURL string
}

// Load reads configuration from environment variables and file-backed Docker secrets.
func Load() Config {
	pgHost := envOr("POSTGRES_HOST", "")
	pgDSN := strings.TrimSpace(os.Getenv("POSTGRES_DSN"))
	if pgDSN == "" && pgHost != "" {
		pgPort := envOr("POSTGRES_PORT", "5432")
		pgDB := envOr("POSTGRES_DB", "eminentai")
		pgUser := envOr("POSTGRES_USER", "eai_app")
		pgPass := secretOrEnv("POSTGRES_PASSWORD_FILE", "POSTGRES_PASSWORD")
		// Build through url.URL so special characters in the password cannot corrupt the DSN.
		pgDSN = (&url.URL{
			Scheme:   "postgres",
			User:     url.UserPassword(pgUser, pgPass),
			Host:     net.JoinHostPort(pgHost, pgPort),
			Path:     pgDB,
			RawQuery: "sslmode=disable",
		}).String()
	}

	publicURL := strings.TrimRight(envOr("PUBLIC_URL", "http://127.0.0.1:5210"), "/")
	origins := []string{
		publicURL,
		"http://127.0.0.1:5210",
		"http://localhost:5210",
		"http://127.0.0.1:5310",
		"http://localhost:5310",
		"http://127.0.0.1:8080",
		"http://localhost:8080",
	}
	if u, err := url.Parse(publicURL); err == nil && u.Port() != "" {
		origins = append(origins, "http://localhost:"+u.Port())
	}

	return Config{
		Addr:              envOr("APP_ADDR", ":8080"),
		DefaultModel:      envOr("DEFAULT_MODEL", "qwen3.5:4b"),
		OllamaBaseURL:     strings.TrimRight(envOr("OLLAMA_BASE_URL", "http://127.0.0.1:11434"), "/"),
		HostBridgeURL:     strings.TrimRight(envOr("HOST_BRIDGE_URL", "http://127.0.0.1:5211"), "/"),
		PostgresDSN:       pgDSN,
		RedisAddr:         strings.TrimSpace(os.Getenv("REDIS_ADDR")),
		RedisPassword:     secretOrEnv("REDIS_PASSWORD_FILE", "REDIS_PASSWORD"),
		SMTPHost:          envOr("SMTP_HOST", "mailpit"),
		SMTPPort:          envOr("SMTP_PORT", "1025"),
		SMTPFrom:          envOr("SMTP_FROM", "no-reply@eminentai.local"),
		SetupToken:        secretOrEnv("SETUP_TOKEN_FILE", "SETUP_TOKEN"),
		MaxQueueDepth:     8,
		MaxStreamDuration: 10 * time.Minute,
		HeartbeatInterval: 15 * time.Second,
		RingMaxEvents:     2048,
		PublicURL:         publicURL,
		WorkspaceSocket:   strings.TrimSpace(os.Getenv("WORKSPACE_RUNNER_SOCK")),
		AllowedOrigins:    origins,
		ImageBackendURL:   strings.TrimRight(os.Getenv("IMAGE_BACKEND_URL"), "/"),
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func secretOrEnv(fileEnvKey, directEnvKey string) string {
	if path := strings.TrimSpace(os.Getenv(fileEnvKey)); path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			return strings.TrimSpace(string(b))
		}
		slog.Warn("secret_file_unreadable", "env", fileEnvKey, "error", err)
	}
	return strings.TrimSpace(os.Getenv(directEnvKey))
}
