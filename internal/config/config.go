package config

import (
	"crypto/rand"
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
	HostBridgeToken   string // empty disables native images and voice
	DataKey           string // seals authenticator secrets; empty disables authenticator apps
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
	DocsSocket        string // doc-runner; empty disables PDF and Word attachments
	AllowedOrigins    []string

	CarouselNewsRegion string
	CarouselXToken     string
	CarouselXLocation  string

	// ImageBackendURL points at a native image server (stable-diffusion.cpp sd-server).
	// Empty runs images through the host bridge, which starts sd-server only while it is needed.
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

	publicURL := strings.TrimRight(envOr("PUBLIC_URL", "http://localhost:5210"), "/")
	// The gateway also accepts the origin a request was addressed to, so no other port is listed.
	origins := []string{publicURL}
	if u, err := url.Parse(publicURL); err == nil && u.Port() != "" {
		origins = append(origins, "http://127.0.0.1:"+u.Port(), "http://localhost:"+u.Port())
	}

	return Config{
		Addr:              envOr("APP_ADDR", ":8080"),
		DefaultModel:      envOr("DEFAULT_MODEL", "qwen3.5:4b"),
		OllamaBaseURL:     strings.TrimRight(envOr("OLLAMA_BASE_URL", "http://127.0.0.1:11434"), "/"),
		HostBridgeURL:     strings.TrimRight(envOr("HOST_BRIDGE_URL", "http://127.0.0.1:5211"), "/"),
		HostBridgeToken:   secretOrEnv("HOST_BRIDGE_TOKEN_FILE", "HOST_BRIDGE_TOKEN"),
		DataKey:           secretOrEnv("DATA_KEY_FILE", "DATA_KEY"),
		PostgresDSN:       pgDSN,
		RedisAddr:         strings.TrimSpace(os.Getenv("REDIS_ADDR")),
		RedisPassword:     secretOrEnv("REDIS_PASSWORD_FILE", "REDIS_PASSWORD"),
		SMTPHost:          envOr("SMTP_HOST", "mailpit"),
		SMTPPort:          envOr("SMTP_PORT", "1025"),
		SMTPFrom:          envOr("SMTP_FROM", "no-reply@eminentai.local"),
		SetupToken:        setupToken(),
		MaxQueueDepth:     8,
		MaxStreamDuration: 10 * time.Minute,
		HeartbeatInterval: 15 * time.Second,
		RingMaxEvents:     2048,
		PublicURL:         publicURL,
		WorkspaceSocket:   strings.TrimSpace(os.Getenv("WORKSPACE_RUNNER_SOCK")),
		DocsSocket:        strings.TrimSpace(os.Getenv("DOC_RUNNER_SOCK")),
		AllowedOrigins:    origins,
		ImageBackendURL:   strings.TrimRight(os.Getenv("IMAGE_BACKEND_URL"), "/"),

		CarouselNewsRegion: envOr("CAROUSEL_NEWS_REGION", "GB"),
		CarouselXToken:     envOr("CAROUSEL_X_BEARER_TOKEN", ""),
		CarouselXLocation:  envOr("CAROUSEL_X_WOEID", ""),
	}
}

// setupToken fails closed: when a token file is configured but yields nothing, first-admin setup is
// locked with a random token instead of being open to anyone.
func setupToken() string {
	token := secretOrEnv("SETUP_TOKEN_FILE", "SETUP_TOKEN")
	if token == "" && strings.TrimSpace(os.Getenv("SETUP_TOKEN_FILE")) != "" {
		slog.Error("setup_token_missing", "detail", "SETUP_TOKEN_FILE is set but has no usable token; first admin setup is locked")
		return rand.Text()
	}
	return token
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
