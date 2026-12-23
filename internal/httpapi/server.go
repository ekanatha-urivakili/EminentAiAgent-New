package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/applog"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/diagrams"
	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/jobrunner"
	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/prompt"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/routing"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/webui"
	"github.com/eminentai/eminentai-local/internal/workspace"
)

//go:embed ui.html
var indexHTML []byte

// contentSecurityPolicy pins the one inline script by hash, so injected markup cannot run script.
var contentSecurityPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; script-src '" +
	inlineScriptHash(indexHTML) + "'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func inlineScriptHash(page []byte) string {
	_, rest, _ := bytes.Cut(page, []byte("<script>"))
	script, _, _ := bytes.Cut(rest, []byte("</script>"))
	sum := sha256.Sum256(script)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

const (
	maxImageBytes    = 8 << 20                                    // base64 image payload allowed per generation request
	maxStatelessBody = maxImageBytes + 2*guardrails.MaxInputBytes // also holds the documents of the chat
	sseWriteTimeout  = 15 * time.Second                           // drops SSE subscribers that stop reading
)

var bodyReadTimeout = 30 * time.Second // slow-body protection for mutating requests; changed in tests

// HealthChecker abstracts dependency readiness checks.
type HealthChecker interface {
	Health(ctx context.Context) error
}

// Server wires all HTTP/SSE routes and security middleware.
type Server struct {
	cfg        config.Config
	logger     *slog.Logger
	manager    *chat.Manager
	ctrl       *admission.Controller
	ollama     HealthChecker
	db         *store.DB
	redis      *redisx.Client
	mailer     *mail.Client
	agents     *agents.Manager
	folders    *workspace.Client // the runner that agents reach files through
	images     image.Engine
	voice      Transcriber
	voiceReady func(context.Context) bool
	vault      *crypto.Vault // seals authenticator secrets; nil disables authenticator apps
	buffer     *bufferLink   // posts to social channels; nil without a database and a vault
	jobs       *jobrunner.Runner
	inbox      *mail.Inbox // what the local mail server received; nil hides the page
	docs       DocumentReader
	logs       *applog.Log   // recent entries for the Logs page; nil shows only activity
	docLane    chan struct{} // bounds memory held by large uploads
	mux        *http.ServeMux
	origins    map[string]struct{}
	hosts      map[string]struct{}
}

// WithPersistence attaches PostgreSQL, transient Redis, and Mailpit SMTP to the server.
func (s *Server) WithPersistence(db *store.DB, rdb *redisx.Client, mailer *mail.Client) *Server {
	s.db = db
	s.redis = rdb
	s.mailer = mailer
	return s
}

// WithImages enables the /generate-image route with the given image engine.
func (s *Server) WithImages(e image.Engine) *Server {
	s.images = e
	return s
}

// WithVault enables authenticator apps. The vault seals their secrets.
func (s *Server) WithVault(v *crypto.Vault) *Server {
	s.vault = v
	return s
}

// DocumentReader turns a PDF or Word file into text.
type DocumentReader interface {
	Extract(ctx context.Context, raw []byte) (docs.Result, error)
}

// WithDocuments enables PDF and Word attachments.
func (s *Server) WithDocuments(d DocumentReader) *Server {
	s.docs = d
	return s
}

// WithAgents enables the agent routes. folders is the runner that holds the files.
func (s *Server) WithAgents(m *agents.Manager, folders *workspace.Client) *Server {
	s.agents, s.folders = m, folders
	m.OnPause(s.noteApproval)
	return s
}

// NewServer constructs a hardened same-origin HTTP/SSE gateway handler.
func NewServer(cfg config.Config, logger *slog.Logger, mgr *chat.Manager, ctrl *admission.Controller, ollamaHealth HealthChecker) *Server {
	origins := make(map[string]struct{}, len(cfg.AllowedOrigins))
	hosts := map[string]struct{}{"127.0.0.1": {}, "localhost": {}, "::1": {}}
	for _, o := range cfg.AllowedOrigins {
		origins[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
		if u, err := url.Parse(o); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = struct{}{}
		}
	}
	s := &Server{
		cfg:     cfg,
		logger:  logger,
		manager: mgr,
		ctrl:    ctrl,
		ollama:  ollamaHealth,
		mux:     http.NewServeMux(),
		docLane: make(chan struct{}, 2),
		origins: origins,
		hosts:   hosts,
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Security headers on every response.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)

	// A Host allow-list defeats DNS rebinding, where a hostile page resolves its own name to 127.0.0.1.
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	// A hosting platform checks /livez under a name of its own. That answer holds nothing worth protecting.
	if _, ok := s.hosts[strings.ToLower(strings.Trim(host, "[]"))]; !ok && r.URL.Path != "/livez" {
		writeJSON(w, http.StatusMisdirectedRequest, map[string]string{"error": "host not allowed"})
		return
	}

	// Enforce Origin allow-list on mutating requests (CSRF defense for localhost).
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		if origin := strings.ToLower(strings.TrimRight(r.Header.Get("Origin"), "/")); origin != "" {
			if !s.originAllowed(origin, r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed"})
				return
			}
		}
		// Set per request: a server-wide ReadTimeout would also cut off long-lived SSE streams.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyReadTimeout))
	}

	s.mux.ServeHTTP(w, r)
}

// originAllowed accepts the page the request was sent to and the configured public URL. Cookies are
// shared by every port on localhost, so another local site must not pass as this one.
func (s *Server) originAllowed(origin, host string) bool {
	if _, ok := s.origins[origin]; ok {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", s.handleUI)
	s.mux.HandleFunc("GET /c/{id}", s.handleUI)         // deep link to a chat; the page reads the id itself
	s.mux.HandleFunc("GET /connect/buffer", s.handleUI) // Buffer sends the browser back here
	s.mux.Handle("GET /app/", webui.Handler())
	s.mux.Handle("GET /app", http.RedirectHandler("/app/", http.StatusFound))
	s.mux.Handle("GET /diagrams/", diagrams.Handler("/diagrams/"))
	s.mux.HandleFunc("GET /carousel", s.handleCarouselUI)
	s.mux.HandleFunc("POST /api/carousel", s.handleCarousel)
	s.mux.HandleFunc("GET /livez", s.handleLivez)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /api/health", s.handleReadyz)

	s.mux.HandleFunc("POST /api/chat/generations", s.handleStartGeneration)
	s.mux.HandleFunc("POST /api/branches/{id}/generations", s.handleStartTurn)
	s.mux.HandleFunc("POST /api/messages/{id}/regenerate", s.handleRegenerate)
	s.mux.HandleFunc("POST /api/branches/{id}/select", s.handleSelectAlternative)
	s.mux.HandleFunc("GET /api/generations/{id}/events", s.handleGenerationEvents)
	s.mux.HandleFunc("GET /api/generations/{id}/snapshot", s.handleGenerationSnapshot)
	s.mux.HandleFunc("POST /api/generations/{id}/cancel", s.handleGenerationCancel)

	// Phase 2 Auth & Mailpit routes
	s.mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	s.mux.HandleFunc("POST /api/auth/register", s.handleAuthRegister)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("POST /api/auth/change-password", s.handleAuthChangePassword)
	s.mux.HandleFunc("POST /api/auth/logout-others", s.handleAuthLogoutOthers)
	s.mux.HandleFunc("POST /api/auth/forgot-password", s.handleAuthForgotPassword)
	s.mux.HandleFunc("POST /api/auth/reset-password", s.handleAuthResetPassword)

	// Second sign-in step: authenticator app, passkeys and recovery codes
	s.mux.HandleFunc("POST /api/auth/login/code", s.handleLoginCode)
	s.mux.HandleFunc("POST /api/auth/login/passkey/options", s.handlePasskeyLoginOptions)
	s.mux.HandleFunc("POST /api/auth/login/passkey", s.handlePasskeyLogin)
	s.mux.HandleFunc("POST /api/auth/reauth", s.handleReauth)
	s.mux.HandleFunc("GET /api/auth/mfa", s.handleGetMFA)
	s.mux.HandleFunc("POST /api/auth/mfa/totp/setup", s.handleTOTPSetup)
	s.mux.HandleFunc("POST /api/auth/mfa/totp/enable", s.handleTOTPEnable)
	s.mux.HandleFunc("DELETE /api/auth/mfa/totp", s.handleTOTPRemove)
	s.mux.HandleFunc("POST /api/auth/mfa/recovery-codes", s.handleRecoveryCodes)
	s.mux.HandleFunc("POST /api/auth/passkeys/options", s.handlePasskeyOptions)
	s.mux.HandleFunc("POST /api/auth/passkeys", s.handlePasskeyCreate)
	s.mux.HandleFunc("DELETE /api/auth/passkeys/{id}", s.handlePasskeyDelete)

	// Phase 2 Conversation Tree & FTS routes
	s.mux.HandleFunc("POST /api/images/generations", s.handleImageGeneration)
	s.mux.HandleFunc("POST /api/videos/generations", s.handleVideoGeneration)
	s.mux.HandleFunc("POST /api/gifs/generations", s.handleGIFGeneration)
	s.mux.HandleFunc("POST /api/images/import", s.handleImportImage)
	s.mux.HandleFunc("POST /api/images/remix", s.handleRemix)
	s.mux.HandleFunc("GET /api/models", s.handleListModels)
	s.mux.HandleFunc("GET /api/skills", s.handleListSkills)
	s.mux.HandleFunc("GET /api/logs", s.handleListLogs)
	s.mux.HandleFunc("POST /api/voice/transcriptions", s.handleTranscribe)

	s.mux.HandleFunc("GET /api/conversations", s.handleListConversations)
	s.mux.HandleFunc("POST /api/conversations", s.handleCreateConversation)
	s.mux.HandleFunc("DELETE /api/conversations", s.handleDeleteAllConversations)
	s.mux.HandleFunc("GET /api/conversations/{id}", s.handleGetConversation)
	s.mux.HandleFunc("DELETE /api/conversations/{id}", s.handleDeleteConversation)
	s.mux.HandleFunc("GET /api/branches/{id}/messages", s.handleGetBranchMessages)
	s.mux.HandleFunc("POST /api/branches/{id}/messages", s.handleAppendBranchMessage)
	s.mux.HandleFunc("POST /api/branches/{id}/fork", s.handleForkBranch)
	s.mux.HandleFunc("GET /api/search", s.handleSearchMessages)
	s.mux.HandleFunc("PATCH /api/conversations/{id}", s.handlePatchConversation)
	s.mux.HandleFunc("PUT /api/messages/{id}/feedback", s.handleMessageFeedback)
	s.mux.HandleFunc("DELETE /api/messages/{id}", s.handleDeleteMessage)

	// Web UI: preferences, profile, image uploads and public read-only shares
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("POST /api/uploads", s.handleCreateUpload)
	s.mux.HandleFunc("GET /api/uploads/{id}", s.handleGetUpload)
	s.mux.HandleFunc("GET /api/files", s.handleListFiles)
	s.mux.HandleFunc("POST /api/files", s.handleCreateFile)
	s.mux.HandleFunc("GET /api/files/{id}", s.handleGetFile)
	s.mux.HandleFunc("DELETE /api/files/{id}", s.handleDeleteFile)
	s.mux.HandleFunc("GET /api/conversations/{id}/share", s.handleGetShareStatus)
	s.mux.HandleFunc("POST /api/conversations/{id}/share", s.handleCreateShare)
	s.mux.HandleFunc("DELETE /api/conversations/{id}/share", s.handleDeleteShare)
	s.mux.HandleFunc("GET /api/shared/{token}", s.handleGetShared)
	s.mux.HandleFunc("GET /api/shared/{token}/uploads/{id}", s.handleGetSharedUpload)

	// Projects, Plugins, Notifications (Dot), and Usage (all DB-backed)
	s.mux.HandleFunc("GET /api/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /api/projects/{id}", s.handleGetProject)
	s.mux.HandleFunc("PATCH /api/projects/{id}", s.handlePatchProject)
	s.mux.HandleFunc("DELETE /api/projects/{id}", s.handleDeleteProject)
	s.mux.HandleFunc("GET /api/plugins", s.handleListPlugins)
	s.mux.HandleFunc("POST /api/plugins", s.handleCreatePlugin)
	s.mux.HandleFunc("PATCH /api/plugins/{id}", s.handlePatchPlugin)
	s.mux.HandleFunc("DELETE /api/plugins/{id}", s.handleDeletePlugin)
	s.mux.HandleFunc("POST /api/buffer/connect", s.handleBufferConnect)
	s.mux.HandleFunc("POST /api/buffer/complete", s.handleBufferComplete)
	s.mux.HandleFunc("GET /api/buffer/channels", s.handleBufferChannels)
	s.mux.HandleFunc("POST /api/buffer/posts", s.handleBufferPost)
	s.mux.HandleFunc("DELETE /api/buffer", s.handleBufferDisconnect)
	s.mux.HandleFunc("GET /api/notifications", s.handleListNotifications)
	s.mux.HandleFunc("POST /api/notifications", s.handleCreateNotification)
	s.mux.HandleFunc("PATCH /api/notifications/{id}/read", s.handleMarkNotificationRead)
	s.mux.HandleFunc("POST /api/notifications/read-all", s.handleMarkAllNotificationsRead)
	s.mux.HandleFunc("DELETE /api/notifications/{id}", s.handleDeleteNotification)
	s.mux.HandleFunc("GET /api/usage", s.handleUsageSummary)

	// Project folders: which ones agents may read, and in which they may propose changes
	s.mux.HandleFunc("GET /api/workspace", s.handleGetWorkspace)
	s.mux.HandleFunc("GET /api/workspace/browse", s.handleBrowseWorkspace)
	s.mux.HandleFunc("POST /api/workspace/folders", s.handleGrantFolder)
	s.mux.HandleFunc("PATCH /api/workspace/folders/{id}", s.handlePatchFolder)
	s.mux.HandleFunc("DELETE /api/workspace/folders/{id}", s.handleDeleteFolder)

	// Agent catalog, runs and human approvals
	s.mux.HandleFunc("GET /api/agents", s.handleListAgents)
	s.mux.HandleFunc("GET /api/agent/runs", s.handleListRuns)
	s.mux.HandleFunc("POST /api/agent/runs", s.handleStartRun)
	s.mux.HandleFunc("GET /api/agent/runs/{id}", s.handleGetRun)
	s.mux.HandleFunc("POST /api/agent/runs/{id}/cancel", s.handleCancelRun)
	s.mux.HandleFunc("POST /api/agent/runs/{id}/approvals/{stepId}", s.handleDecideRun)

	// Job search
	s.mux.HandleFunc("GET /api/jobs", s.handleGetJobs)
	s.mux.HandleFunc("PUT /api/jobs/settings", s.handlePutJobSettings)
	s.mux.HandleFunc("PUT /api/jobs/reed-key", s.handlePutJobKey)
	s.mux.HandleFunc("DELETE /api/jobs/reed-key", s.handleDeleteJobKey)
	s.mux.HandleFunc("PUT /api/jobs/cv", s.handlePutCV)
	s.mux.HandleFunc("POST /api/jobs/runs", s.handleStartJobRun)
	s.mux.HandleFunc("GET /api/jobs/runs/{id}", s.handleGetJobRun)
	s.mux.HandleFunc("GET /api/jobs/runs/{id}/report", s.handleJobReport)
	s.mux.HandleFunc("POST /api/jobs/import", s.handleImportJobs)
	s.mux.HandleFunc("PATCH /api/jobs/listings/{id}", s.handlePatchJob)

	// Mail that the local mail server received for this account
	s.mux.HandleFunc("GET /api/inbox", s.handleListInbox)
	s.mux.HandleFunc("GET /api/inbox/{id}", s.handleReadInbox)
	s.mux.HandleFunc("DELETE /api/inbox/{id}", s.handleDeleteInbox)

	// Connectors, Deterministic Job Scoring & Observability
	s.mux.HandleFunc("GET /api/connectors/catalog", s.handleConnectorsCatalog)
	s.mux.HandleFunc("POST /api/jobs/score", s.handleJobScore)
	s.mux.HandleFunc("GET /api/observability", s.handleObservability)
}

func (s *Server) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(indexHTML)
}

func (s *Server) handleLivez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	modelStatus, modelService := "ok", "Ollama"
	if s.ollama != nil {
		if err := s.ollama.Health(ctx); err != nil {
			modelStatus = "unavailable"
		}
	}
	if b, ok := s.ollama.(interface{ Backend() string }); ok {
		modelService = b.Backend()
	}
	pgStatus := "unconfigured"
	if s.db != nil {
		if err := s.db.Health(ctx); err != nil {
			pgStatus = "unavailable"
		} else {
			pgStatus = "ok"
		}
	}
	redisStatus := "degraded"
	if s.redis != nil && s.redis.Health(ctx) == nil {
		redisStatus = "ok"
	}

	// PostgreSQL is required. Model and Redis outages only degrade the service.
	code, status := http.StatusOK, "ready"
	if pgStatus == "unavailable" {
		code, status = http.StatusServiceUnavailable, "unavailable"
	} else if modelStatus != "ok" {
		status = "degraded"
	}
	writeJSON(w, code, map[string]any{
		"status":        status,
		"postgres":      pgStatus,
		"redis":         redisStatus,
		"ollama":        modelStatus, // the service named in model_service
		"model_service": modelService,
		"default_model": s.cfg.DefaultModel,
		"queue_depth":   s.ctrl.QueueDepth(),
	})
}

type startGenerationPayload struct {
	Model        string             `json:"model"`
	Messages     []statelessMessage `json:"messages"`
	ManualIntent routing.Intent     `json:"manual_intent,omitempty"`
	Think        bool               `json:"think,omitempty"`
}

// statelessMessage is one turn of a chat that the server does not store. Documents travel apart from
// the text, so that the gateway can choose what fits instead of refusing or overflowing.
type statelessMessage struct {
	ollama.Message
	Documents []statelessDocument `json:"documents,omitempty"`
}

type statelessDocument struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// fitStateless builds the prompt of a chat that is not saved the same way as for a saved one.
func (s *Server) fitStateless(ctx context.Context, req *chat.StartRequest, msgs []statelessMessage, instructions string) {
	var system []string
	if instructions != "" {
		system = append(system, instructions)
	}
	var turns []prompt.ChatTurn
	for _, m := range msgs {
		if m.Role == "system" {
			system = append(system, m.Content)
			continue
		}
		t := prompt.ChatTurn{Role: m.Role, Content: m.Content, Images: m.Images}
		for _, d := range m.Documents {
			t.Documents = append(t.Documents, prompt.Document{Name: cleanFileName(d.Name), Text: d.Text})
		}
		turns = append(turns, t)
	}
	newest := &turns[len(turns)-1]
	decision := routing.Route(newest.Content, req.ManualIntent, req.HasImageAttachment)
	if newest.Role == "user" {
		newest.PromptSuffix = decision.StyleHint
	}
	req.Decision = &decision
	built, _, fit := prompt.BuildChat(strings.Join(system, "\n"), turns, s.contextTokens(ctx, req.Model))
	req.Messages = built
	if !fit.Complete() {
		req.Notice = fit
	}
}

func (s *Server) handleStartGeneration(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "generate:"+owner, 60) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStatelessBody))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large or unreadable"})
		return
	}
	var payload startGenerationPayload
	if err := guardrails.DecodeStrictJSON(body, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	if len(payload.Messages) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "messages must not be empty"})
		return
	}

	switch payload.ManualIntent {
	case "", routing.IntentGeneral, routing.IntentCode, routing.IntentArchitecture, routing.IntentVision:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown manual_intent"})
		return
	}

	// Screen every client-supplied turn, since history is as untrusted as the latest message.
	textBytes, hasImage := 0, false
	messages := make([]ollama.Message, 0, len(payload.Messages))
	for _, m := range payload.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message role must be system, user or assistant"})
			return
		}
		if len(m.ToolCalls) > 0 || m.ToolName != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tool fields are not accepted in chat messages"})
			return
		}
		if len(m.Documents) > 0 && m.Role != "user" || len(m.Documents) > maxFilesPerTurn {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "documents belong to user messages, up to 5 each"})
			return
		}
		for _, d := range m.Documents {
			if len(d.Text) > maxStoredText {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "a document can have up to 1 MB of text"})
				return
			}
		}
		messages = append(messages, m.Message)
		textBytes += len(m.Content)
		hasImage = hasImage || len(m.Images) > 0
		check, err := guardrails.CheckInput(m.Content)
		if err != nil || textBytes > guardrails.MaxInputBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": guardrails.ErrInputTooLarge.Error()})
			return
		}
		if check.InjectionSuspected {
			s.logger.Warn("prompt_injection_signal_detected", "route", "chat_generation")
		}
	}

	model := strings.TrimSpace(payload.Model)
	if model == "" {
		model = s.cfg.DefaultModel
	}

	start := chat.StartRequest{
		OwnerID:            owner,
		Model:              model,
		Messages:           messages,
		ManualIntent:       payload.ManualIntent,
		HasImageAttachment: hasImage,
		Think:              payload.Think,
		IdempotencyKey:     strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	}
	if slices.ContainsFunc(messages, func(m ollama.Message) bool { return m.Role != "system" }) {
		instructions, err := s.personalInstructions(r.Context(), owner)
		if err != nil {
			s.writeStoreError(w, err, "", "load settings")
			return
		}
		s.fitStateless(r.Context(), &start, payload.Messages, instructions)
	}
	gen, decision, err := s.manager.Start(start)
	if errors.Is(err, chat.ErrIdempotencyMismatch) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to start generation"})
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"id":         gen.ID,
		"events_url": "/api/generations/" + gen.ID + "/events",
		"route":      decision,
	})
}

func (s *Server) handleGenerationEvents(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok {
		return
	}
	gen, ok := s.manager.Get(owner, r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "generation not found"})
		return
	}

	var lastSeq int64
	if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			lastSeq = parsed
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")

	rc := http.NewResponseController(w)
	replay, gap, liveCh, unsub := gen.Ring.Subscribe(lastSeq)
	defer unsub()

	var covered int64 // events already contained in the snapshot must not be replayed on top of it
	if gap {
		snap := gen.Snapshot()
		covered = snap.CheckpointSeq
		if err := writeSSE(w, rc, snap.CheckpointSeq, "snapshot", snap); err != nil {
			return
		}
	}

	for _, ev := range replay {
		if ev.Seq <= covered {
			continue
		}
		if err := writeRawSSE(w, rc, ev); err != nil {
			return
		}
	}

	ticker := time.NewTicker(s.cfg.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			// Subscriber disconnected: detach cleanly without cancelling the generation owner.
			return
		case ev, open := <-liveCh:
			if !open {
				return
			}
			if ev.Seq <= covered {
				continue
			}
			if err := writeRawSSE(w, rc, ev); err != nil {
				return
			}
		case <-ticker.C:
			// Heartbeats intentionally carry no event ID.
			_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func (s *Server) handleGenerationSnapshot(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok {
		return
	}
	gen, ok := s.manager.Get(owner, r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "generation not found"})
		return
	}
	writeJSON(w, http.StatusOK, gen.Snapshot())
}

func (s *Server) handleGenerationCancel(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok {
		return
	}
	snap, ok := s.manager.Cancel(owner, r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "generation not found"})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func writeRawSSE(w http.ResponseWriter, rc *http.ResponseController, ev chat.Event) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, payload); err != nil {
		return err
	}
	return rc.Flush()
}

func writeSSE(w http.ResponseWriter, rc *http.ResponseController, seq int64, eventType string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", seq, eventType, raw); err != nil {
		return err
	}
	return rc.Flush()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
