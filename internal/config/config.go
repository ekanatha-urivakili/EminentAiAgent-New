package config

import (
	"fmt"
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
	AllowedOrigins    []string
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
		pgDSN = fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", pgUser, pgPass, pgHost, pgPort, pgDB)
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
		AllowedOrigins: []string{
			"http://127.0.0.1:5210",
			"http://localhost:5210",
			"http://127.0.0.1:5310",
			"http://localhost:5310",
			"http://127.0.0.1:8080",
			"http://localhost:8080",
		},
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
		if b, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return strings.TrimSpace(os.Getenv(directEnvKey))
}
