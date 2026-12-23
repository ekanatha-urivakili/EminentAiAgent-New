package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoad_SetupTokenFailsClosed(t *testing.T) {
	t.Setenv("SETUP_TOKEN", "")
	t.Setenv("SETUP_TOKEN_FILE", "")
	if got := Load().SetupToken; got != "" {
		t.Fatalf("no token configured, got %q", got)
	}

	// A configured but missing or blank file must lock setup, not open it to everyone.
	blank := filepath.Join(t.TempDir(), "blank")
	if err := os.WriteFile(blank, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "missing"), blank} {
		t.Setenv("SETUP_TOKEN_FILE", path)
		first, second := Load().SetupToken, Load().SetupToken
		if first == "" || first == second {
			t.Errorf("%s: setup is not locked with an unguessable token", path)
		}
	}

	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SETUP_TOKEN_FILE", file)
	if got := Load().SetupToken; got != "s3cret" {
		t.Errorf("got %q", got)
	}
}

func TestLoad_OriginsOnlyCoverThePublicPort(t *testing.T) {
	t.Setenv("PUBLIC_URL", "http://127.0.0.1:5999/")
	got := Load().AllowedOrigins
	if !slices.Contains(got, "http://127.0.0.1:5999") || !slices.Contains(got, "http://localhost:5999") {
		t.Errorf("public origin missing: %v", got)
	}
	if slices.Contains(got, "http://localhost:8080") {
		t.Errorf("unrelated local port is trusted: %v", got)
	}
}

func TestLoad_PostgresPasswordIsEscaped(t *testing.T) {
	t.Setenv("POSTGRES_DSN", "")
	t.Setenv("POSTGRES_HOST", "db")
	t.Setenv("POSTGRES_PASSWORD_FILE", "")
	t.Setenv("POSTGRES_PASSWORD", "p@ss/w:rd?")
	want := "postgres://eai_app:p%40ss%2Fw%3Ard%3F@db:5432/eminentai?sslmode=disable"
	if got := Load().PostgresDSN; got != want {
		t.Errorf("got %q", got)
	}
}

// clearEnv removes everything that decides where models run and who can reach the gateway.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"RAILWAY_ENVIRONMENT_ID", "RAILWAY_PUBLIC_DOMAIN", "PORT", "APP_ADDR", "PUBLIC_URL", "DATABASE_URL", "POSTGRES_DSN", "POSTGRES_HOST",
		"REDIS_ADDR", "REDIS_URL", "SETUP_TOKEN", "SETUP_TOKEN_FILE", "OPEN_SIGNUP", "CLIENT_IP_HEADER", "OLLAMA_BASE_URL", "DEFAULT_MODEL",
		"CLOUD_MODELS", "CLOUD_CONTEXT_TOKENS", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY",
		"MODEL_API_BASE_URL", "MODEL_API_KEY", "MODEL_API_NAME", "EXTRA_PUBLIC_URLS", "TLS_ADDR", "TLS_CERT_FILE", "TLS_KEY_FILE",
	} {
		t.Setenv(k, "")
	}
}

func TestLoad_KeyDoesNotMoveLocalChatsToTheCloud(t *testing.T) {
	clearEnv(t)
	t.Setenv("ANTHROPIC_API_KEY", "k")
	cfg := Load()
	if cfg.OllamaBaseURL == "" || cfg.DefaultModel != "qwen3.5:4b" || len(cfg.ModelAPIs) != 1 || cfg.Public || !cfg.OpenSignup || cfg.ClientIPHeader != "" {
		t.Errorf("a key alone changed the local defaults: %+v", cfg)
	}
	t.Setenv("OLLAMA_BASE_URL", "off")
	if cfg = Load(); cfg.OllamaBaseURL != "" || cfg.DefaultModel != "anthropic/claude-opus-5-6" || cfg.Check() != nil {
		t.Errorf("Ollama off: %q, %v", cfg.DefaultModel, cfg.Check())
	}
}

func TestLoad_Railway(t *testing.T) {
	clearEnv(t)
	t.Setenv("RAILWAY_ENVIRONMENT_ID", "env")
	t.Setenv("RAILWAY_PUBLIC_DOMAIN", "app.up.railway.app")
	t.Setenv("PORT", "4321")
	if Load().Check() == nil {
		t.Error("started without a database or a model")
	}
	t.Setenv("DATABASE_URL", "postgres://u:p@db/x")
	t.Setenv("REDIS_URL", "redis://r:6379")
	t.Setenv("OPENAI_API_KEY", "k")
	cfg := Load()
	if err := cfg.Check(); err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":4321" || cfg.PublicURL != "https://app.up.railway.app" || cfg.PostgresDSN == "" || cfg.RedisAddr == "" ||
		cfg.OllamaBaseURL != "" || cfg.DefaultModel != "openai/gpt-6.2-sol" || cfg.ClientIPHeader != "X-Real-IP" {
		t.Errorf("got %+v", cfg)
	}
	if !cfg.Public || cfg.OpenSignup || cfg.SetupToken == "" || cfg.SetupToken == Load().SetupToken {
		t.Error("without SETUP_TOKEN a stranger could claim the admin account")
	}
	t.Setenv("RAILWAY_PUBLIC_DOMAIN", "")
	if !Load().Public {
		t.Error("a missing domain made a hosted gateway look local")
	}
}

func TestLoad_CustomModelAPI(t *testing.T) {
	clearEnv(t)
	t.Setenv("OLLAMA_BASE_URL", "off")
	t.Setenv("MODEL_API_BASE_URL", "https://api.example.com/v1/")
	t.Setenv("MODEL_API_NAME", "Groq")
	t.Setenv("MODEL_API_KEY", "k")
	cfg := Load()
	if len(cfg.ModelAPIs) != 1 || cfg.ModelAPIs[0].ID != "groq" || cfg.ModelAPIs[0].BaseURL != "https://api.example.com/v1" {
		t.Fatalf("got %+v", cfg.ModelAPIs)
	}
	if cfg.Check() == nil {
		t.Error("a service without a known default needs DEFAULT_MODEL")
	}
	t.Setenv("CLOUD_MODELS", " groq/a , groq/b ")
	if cfg = Load(); cfg.DefaultModel != "groq/a" || len(cfg.CloudModels) != 2 || cfg.Check() != nil {
		t.Errorf("got %q, %v", cfg.DefaultModel, cfg.CloudModels)
	}
}

func TestLoad_ExtraAddresses(t *testing.T) {
	clearEnv(t)
	t.Setenv("EXTRA_PUBLIC_URLS", ",") // what compose sends when neither address is set
	if cfg := Load(); cfg.Public || len(cfg.ExtraURLs) != 0 || cfg.Check() != nil {
		t.Errorf("no address made the gateway public: %+v", cfg.ExtraURLs)
	}

	t.Setenv("POSTGRES_DSN", "postgres://u:p@db/x")
	t.Setenv("EXTRA_PUBLIC_URLS", "https://mac.local:5443/,https://chat.example.com")
	cfg := Load()
	if err := cfg.Check(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.AllowedOrigins, "https://mac.local:5443") || !slices.Contains(cfg.AllowedOrigins, "https://chat.example.com") {
		t.Errorf("origins: %v", cfg.AllowedOrigins)
	}
	if cfg.PublicURL != "http://localhost:5210" {
		t.Errorf("the address on this machine changed to %q", cfg.PublicURL)
	}
	if !cfg.Public || cfg.OpenSignup || cfg.SetupToken == "" {
		t.Error("others can reach this gateway, so new accounts must need the token")
	}

	for _, bad := range []string{"http://mac.local:5210", "chat.example.com", "https://chat.example.com/path"} {
		t.Setenv("EXTRA_PUBLIC_URLS", bad)
		if Load().Check() == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestCheck_CertificateNeedsItsKey(t *testing.T) {
	clearEnv(t)
	t.Setenv("TLS_CERT_FILE", "/run/secrets/tls_cert")
	if Load().Check() == nil {
		t.Error("a certificate without a key was accepted")
	}
}
