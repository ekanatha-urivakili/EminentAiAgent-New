package config

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime configuration for the Go gateway.
type Config struct {
	Addr              string
	DefaultModel      string
	OllamaBaseURL     string // empty when Ollama is switched off
	HostBridgeURL     string
	HostBridgeToken   string // empty disables native images and voice
	DataKey           string // seals authenticator secrets; empty disables authenticator apps
	PostgresDSN       string
	RedisAddr         string
	RedisPassword     string
	SMTPHost          string
	SMTPPort          string
	SMTPFrom          string
	MailOn            bool   // SMTP_HOST is set, so something receives the mail
	MailpitURL        string // where the local mail server shows what it received; empty hides the inbox
	SetupToken        string
	MaxQueueDepth     int
	MaxStreamDuration time.Duration
	HeartbeatInterval time.Duration
	RingMaxEvents     int
	PublicURL         string // browser-facing base URL, used in reset links
	WorkspaceSocket   string
	WorkspaceRoot     string // the folder of the Mac that workspace-runner sees; shown to the admin, never opened here
	DocsSocket        string // doc-runner; empty disables PDF and Word attachments
	AllowedOrigins    []string

	// The gateway's own https address, for phones on the same network. Without a certificate it is off.
	TLSAddr     string
	TLSCertFile string
	TLSKeyFile  string
	ExtraURLs   []string // further addresses of this gateway, next to PublicURL; Check wants them to use https

	CarouselNewsRegion string
	CarouselXToken     string
	CarouselXLocation  string

	// ImageBackendURL points at a native image server (stable-diffusion.cpp sd-server).
	// Empty runs images through the host bridge, which starts sd-server only while it is needed.
	ImageBackendURL string

	ModelAPIs          []ModelAPI
	CloudModels        []string // allow-list of provider/model names; empty offers everything the key can use
	CloudContextTokens int      // most context sent to a cloud model, which also bounds the cost of a turn
	CloudConcurrency   int      // replies at once when no local engine shares this machine

	Public         bool   // people reach the gateway from outside this machine
	OpenSignup     bool   // false asks for SETUP_TOKEN on every new account, not only the first
	ClientIPHeader string // set by the proxy in front; empty uses the connection's address
}

// Protocols a ModelAPI can speak.
const (
	ProtocolAnthropic = "anthropic" // Messages API
	ProtocolOpenAI    = "openai"    // Responses API
	ProtocolCompat    = "compat"    // Chat Completions, as copied by most other providers
)

// ModelAPI is a cloud model provider that has a key. Its models are named ID/model.
type ModelAPI struct {
	ID       string
	Name     string // shown to people
	Protocol string
	BaseURL  string
	Key      string
	KeyVar   string // where the key comes from, for error messages
	Default  string // model to start with when DEFAULT_MODEL is empty
}

var knownModelAPIs = []ModelAPI{
	{ID: "anthropic", Name: "Anthropic", Protocol: ProtocolAnthropic, BaseURL: "https://api.anthropic.com/v1", KeyVar: "ANTHROPIC_API_KEY", Default: "claude-opus-5-6"},
	{ID: "openai", Name: "OpenAI", Protocol: ProtocolOpenAI, BaseURL: "https://api.openai.com/v1", KeyVar: "OPENAI_API_KEY", Default: "gpt-6.2-sol"},
	{ID: "gemini", Name: "Google Gemini", Protocol: ProtocolCompat, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", KeyVar: "GEMINI_API_KEY"},
	{ID: "openrouter", Name: "OpenRouter", Protocol: ProtocolCompat, BaseURL: "https://openrouter.ai/api/v1", KeyVar: "OPENROUTER_API_KEY"},
}

// modelAPIs returns the providers that have a key. MODEL_API_* adds any other OpenAI-compatible service.
func modelAPIs() []ModelAPI {
	var out []ModelAPI
	for _, api := range knownModelAPIs {
		if api.Key = secretOrEnv(api.KeyVar+"_FILE", api.KeyVar); api.Key != "" {
			out = append(out, api)
		}
	}
	if base := strings.TrimRight(envOr("MODEL_API_BASE_URL", ""), "/"); base != "" {
		name := envOr("MODEL_API_NAME", "custom")
		out = append(out, ModelAPI{
			ID: strings.ToLower(name), Name: name, Protocol: ProtocolCompat, BaseURL: base,
			Key: secretOrEnv("MODEL_API_KEY_FILE", "MODEL_API_KEY"), KeyVar: "MODEL_API_KEY",
		})
	}
	return out
}

// ollamaURL is empty when Ollama is off: on request, or on Railway, which has none unless it is named.
// A key alone never switches it off, so a key in someone's shell cannot move local chats to a cloud.
func ollamaURL() string {
	raw := envOr("OLLAMA_BASE_URL", "")
	if strings.EqualFold(raw, "off") || raw == "" && onRailway() {
		return ""
	}
	if raw == "" {
		raw = "http://127.0.0.1:11434"
	}
	return strings.TrimRight(raw, "/")
}

func defaultModel(ollama string, apis []ModelAPI, allowed []string) string {
	if m := envOr("DEFAULT_MODEL", ""); m != "" {
		return m
	}
	if ollama != "" {
		return "qwen3.5:4b"
	}
	if len(allowed) > 0 {
		return allowed[0]
	}
	if len(apis) > 0 && apis[0].Default != "" {
		return apis[0].ID + "/" + apis[0].Default
	}
	return ""
}

func onRailway() bool { return envOr("RAILWAY_ENVIRONMENT_ID", "") != "" }

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// Check finds settings that would leave a gateway on the internet open to anyone, or without a model.
func (c Config) Check() error {
	if c.Public && c.PostgresDSN == "" {
		return errors.New("the gateway is reachable from outside this machine, so accounts are required: set DATABASE_URL")
	}
	for _, raw := range c.ExtraURLs {
		if u, err := url.Parse(raw); err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" {
			return errors.New("every address in EXTRA_PUBLIC_URLS must look like https://chat.example.com")
		}
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("TLS_CERT_FILE and TLS_KEY_FILE belong together: set both or none")
	}
	if c.OllamaBaseURL == "" && len(c.ModelAPIs) == 0 {
		return errors.New("no model is configured: set a key such as ANTHROPIC_API_KEY or OPENAI_API_KEY, or OLLAMA_BASE_URL")
	}
	if c.DefaultModel == "" {
		return errors.New("set DEFAULT_MODEL to provider/model, for example openrouter/vendor/model")
	}
	return nil
}

// Load reads configuration from environment variables and file-backed Docker secrets.
func Load() Config {
	pgHost := envOr("POSTGRES_HOST", "")
	pgDSN := envOr("POSTGRES_DSN", "")
	if pgDSN == "" && pgHost == "" {
		pgDSN = envOr("DATABASE_URL", "") // the name hosting platforms use
	}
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

	addr, platformURL := ":8080", "http://localhost:5210"
	if port := envOr("PORT", ""); port != "" && onRailway() {
		addr = ":" + port
	}
	railwayURL := ""
	if domain := envOr("RAILWAY_PUBLIC_DOMAIN", ""); domain != "" {
		railwayURL = "https://" + domain
		platformURL = railwayURL
	}
	publicURL := strings.TrimRight(envOr("PUBLIC_URL", platformURL), "/")
	// The gateway also accepts the origin a request was addressed to, so no other port is listed.
	origins := []string{publicURL}
	if railwayURL != "" && railwayURL != publicURL {
		origins = append(origins, railwayURL)
	}
	if u, err := url.Parse(publicURL); err == nil && u.Port() != "" {
		origins = append(origins, "http://127.0.0.1:"+u.Port(), "http://localhost:"+u.Port())
	}

	public := onRailway() || !isLoopbackURL(publicURL)
	var extra []string
	for _, raw := range list("EXTRA_PUBLIC_URLS") {
		raw = strings.TrimRight(raw, "/")
		extra = append(extra, raw)
		public = public || !isLoopbackURL(raw)
	}
	origins = append(origins, extra...)
	proxyHeader := ""
	if onRailway() {
		proxyHeader = "X-Real-IP" // Railway's edge sets it on every request
	}
	ollama, apis, allowed := ollamaURL(), modelAPIs(), list("CLOUD_MODELS")

	return Config{
		Addr:              envOr("APP_ADDR", addr),
		DefaultModel:      defaultModel(ollama, apis, allowed),
		OllamaBaseURL:     ollama,
		HostBridgeURL:     strings.TrimRight(envOr("HOST_BRIDGE_URL", "http://127.0.0.1:5211"), "/"),
		HostBridgeToken:   secretOrEnv("HOST_BRIDGE_TOKEN_FILE", "HOST_BRIDGE_TOKEN"),
		DataKey:           secretOrEnv("DATA_KEY_FILE", "DATA_KEY"),
		PostgresDSN:       pgDSN,
		RedisAddr:         envOr("REDIS_ADDR", envOr("REDIS_URL", "")),
		RedisPassword:     secretOrEnv("REDIS_PASSWORD_FILE", "REDIS_PASSWORD"),
		SMTPHost:          envOr("SMTP_HOST", "mailpit"),
		SMTPPort:          envOr("SMTP_PORT", "1025"),
		SMTPFrom:          envOr("SMTP_FROM", "no-reply@eminentai.local"),
		MailOn:            envOr("SMTP_HOST", "") != "",
		MailpitURL:        strings.TrimRight(envOr("MAILPIT_URL", ""), "/"),
		SetupToken:        setupToken(public),
		MaxQueueDepth:     8,
		MaxStreamDuration: 10 * time.Minute,
		HeartbeatInterval: 15 * time.Second,
		RingMaxEvents:     2048,
		PublicURL:         publicURL,
		WorkspaceSocket:   strings.TrimSpace(os.Getenv("WORKSPACE_RUNNER_SOCK")),
		WorkspaceRoot:     envOr("WORKSPACE_HOST_ROOT", ""),
		DocsSocket:        strings.TrimSpace(os.Getenv("DOC_RUNNER_SOCK")),
		AllowedOrigins:    origins,
		TLSAddr:           envOr("TLS_ADDR", ":8443"),
		TLSCertFile:       envOr("TLS_CERT_FILE", ""),
		TLSKeyFile:        envOr("TLS_KEY_FILE", ""),
		ExtraURLs:         extra,
		ImageBackendURL:   strings.TrimRight(os.Getenv("IMAGE_BACKEND_URL"), "/"),

		CarouselNewsRegion: envOr("CAROUSEL_NEWS_REGION", "GB"),
		CarouselXToken:     envOr("CAROUSEL_X_BEARER_TOKEN", ""),
		CarouselXLocation:  envOr("CAROUSEL_X_WOEID", ""),

		ModelAPIs:          apis,
		CloudModels:        allowed,
		CloudContextTokens: positiveInt("CLOUD_CONTEXT_TOKENS", 128_000),
		CloudConcurrency:   positiveInt("CLOUD_CONCURRENCY", 8),
		Public:             public,
		OpenSignup:         envOr("OPEN_SIGNUP", strconv.FormatBool(!public)) == "true",
		ClientIPHeader:     envOr("CLIENT_IP_HEADER", proxyHeader),
	}
}

// list reads a comma-separated variable.
func list(key string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(key), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func positiveInt(key string, fallback int) int {
	raw := envOr(key, "")
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		slog.Warn("setting_ignored", "env", key, "detail", "it must be a positive whole number")
		return fallback
	}
	return n
}

// setupToken fails closed: when a token file is configured but yields nothing, first-admin setup is
// locked with a random token instead of being open to anyone. The same goes for a public address, where
// a stranger could otherwise claim the admin account first.
func setupToken(public bool) string {
	token := secretOrEnv("SETUP_TOKEN_FILE", "SETUP_TOKEN")
	if token == "" && public {
		slog.Error("setup_token_missing", "detail", "the gateway is reachable from outside this machine and SETUP_TOKEN is empty; new accounts are locked")
		return rand.Text()
	}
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
