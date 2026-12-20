package httpapi

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/routing"
	"github.com/eminentai/eminentai-local/internal/store"
)

//go:embed ui.html
var phase1UI []byte

// HealthChecker abstracts dependency readiness checks.
type HealthChecker interface {
	Health(ctx context.Context) error
}

// Server wires all HTTP/SSE routes and security middleware.
type Server struct {
	cfg     config.Config
	logger  *slog.Logger
	manager *chat.Manager
	ctrl    *admission.Controller
	ollama  HealthChecker
	db      *store.DB
	redis   *redisx.Client
	mailer  *mail.Client
	mux     *http.ServeMux
	origins map[string]struct{}
}

// WithPersistence attaches PostgreSQL, transient Redis, and Mailpit SMTP to the server.
func (s *Server) WithPersistence(db *store.DB, rdb *redisx.Client, mailer *mail.Client) *Server {
	s.db = db
	s.redis = rdb
	s.mailer = mailer
	return s
}

// NewServer constructs a hardened same-origin HTTP/SSE gateway handler.
func NewServer(cfg config.Config, logger *slog.Logger, mgr *chat.Manager, ctrl *admission.Controller, ollamaHealth HealthChecker) *Server {
	origins := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, o := range cfg.AllowedOrigins {
		origins[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
	}
	s := &Server{
		cfg:     cfg,
		logger:  logger,
		manager: mgr,
		ctrl:    ctrl,
		ollama:  ollamaHealth,
		mux:     http.NewServeMux(),
		origins: origins,
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Security headers on every response.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'")

	// Enforce Origin allow-list on mutating requests (CSRF defense for localhost).
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		if origin := strings.ToLower(strings.TrimRight(r.Header.Get("Origin"), "/")); origin != "" {
			if _, ok := s.origins[origin]; !ok {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed"})
				return
			}
		}
	}

	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", s.handleUI)
	s.mux.HandleFunc("GET /livez", s.handleLivez)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	s.mux.HandleFunc("GET /api/health", s.handleReadyz)

	s.mux.HandleFunc("POST /api/chat/generations", s.handleStartGeneration)
	s.mux.HandleFunc("GET /api/generations/{id}/events", s.handleGenerationEvents)
	s.mux.HandleFunc("GET /api/generations/{id}/snapshot", s.handleGenerationSnapshot)
	s.mux.HandleFunc("POST /api/generations/{id}/cancel", s.handleGenerationCancel)

	// Phase 2 Auth & Mailpit routes
	s.mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	s.mux.HandleFunc("POST /api/auth/register", s.handleAuthRegister)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("POST /api/auth/forgot-password", s.handleAuthForgotPassword)
	s.mux.HandleFunc("POST /api/auth/reset-password", s.handleAuthResetPassword)

	// Phase 2 Conversation Tree & FTS routes
	s.mux.HandleFunc("GET /api/conversations", s.handleListConversations)
	s.mux.HandleFunc("POST /api/conversations", s.handleCreateConversation)
	s.mux.HandleFunc("DELETE /api/conversations/{id}", s.handleDeleteConversation)
	s.mux.HandleFunc("GET /api/branches/{id}/messages", s.handleGetBranchMessages)
	s.mux.HandleFunc("POST /api/branches/{id}/messages", s.handleAppendBranchMessage)
	s.mux.HandleFunc("POST /api/branches/{id}/fork", s.handleForkBranch)
	s.mux.HandleFunc("GET /api/search", s.handleSearchMessages)
}

func (s *Server) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(phase1UI)
}

func (s *Server) handleLivez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	ollamaStatus := "ok"
	if s.ollama != nil {
		if err := s.ollama.Health(ctx); err != nil {
			ollamaStatus = "unavailable"
		}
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

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ready",
		"postgres":      pgStatus,
		"redis":         redisStatus,
		"ollama":        ollamaStatus,
		"default_model": s.cfg.DefaultModel,
		"queue_depth":   s.ctrl.QueueDepth(),
	})
}

type startGenerationPayload struct {
	Model        string           `json:"model"`
	Messages     []ollama.Message `json:"messages"`
	ManualIntent routing.Intent   `json:"manual_intent,omitempty"`
	Think        bool             `json:"think,omitempty"`
}

func (s *Server) handleStartGeneration(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, guardrails.MaxInputBytes+4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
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

	// Screen the latest user message with deterministic input guardrails.
	lastMsg := payload.Messages[len(payload.Messages)-1]
	check, err := guardrails.CheckInput(lastMsg.Content)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
		return
	}
	if check.InjectionSuspected {
		s.logger.Warn("prompt_injection_signal_detected", "route", "chat_generation")
	}

	model := strings.TrimSpace(payload.Model)
	if model == "" {
		model = s.cfg.DefaultModel
	}

	hasImage := false
	for _, m := range payload.Messages {
		if len(m.Images) > 0 {
			hasImage = true
			break
		}
	}

	gen, decision := s.manager.Start(chat.StartRequest{
		Model:              model,
		Messages:           payload.Messages,
		ManualIntent:       payload.ManualIntent,
		HasImageAttachment: hasImage,
		Think:              payload.Think,
		IdempotencyKey:     strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})

	writeJSON(w, http.StatusAccepted, map[string]any{
		"id":         gen.ID,
		"events_url": "/api/generations/" + gen.ID + "/events",
		"route":      decision,
	})
}

func (s *Server) handleGenerationEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	gen, ok := s.manager.Get(id)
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

	if gap {
		snap := gen.Snapshot()
		if err := writeSSE(w, rc, snap.CheckpointSeq, "snapshot", snap); err != nil {
			return
		}
	}

	for _, ev := range replay {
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
			if err := writeRawSSE(w, rc, ev); err != nil {
				return
			}
		case <-ticker.C:
			// Heartbeats intentionally carry no event ID.
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (s *Server) handleGenerationSnapshot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	gen, ok := s.manager.Get(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "generation not found"})
		return
	}
	writeJSON(w, http.StatusOK, gen.Snapshot())
}

func (s *Server) handleGenerationCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, ok := s.manager.Cancel(id)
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
