package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/store"
)

const sessionCookieName = "eai_session"

func (s *Server) currentUser(r *http.Request) (store.User, bool) {
	if s.db == nil {
		return store.User{}, false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return store.User{}, false
	}
	u, err := s.db.GetSessionUser(r.Context(), auth.HashToken(c.Value))
	if err != nil {
		return store.User{}, false
	}
	return u, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		SetupToken string `json:"setup_token,omitempty"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	if !strings.Contains(req.Email, "@") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid email required"})
		return
	}

	count, err := s.db.CountUsers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "registration failed"})
		return
	}
	if count == 0 && s.cfg.SetupToken != "" && req.SetupToken != s.cfg.SetupToken {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "valid setup_token required for first admin"})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	user, err := s.db.CreateUser(r.Context(), req.Email, hash, count == 0)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "account already exists or invalid"})
		return
	}

	plainTok, tokHash, err := auth.GenerateToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
		return
	}
	exp := time.Now().Add(30 * 24 * time.Hour)
	if err := s.db.CreateSession(r.Context(), tokHash, user.ID, exp); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
		return
	}
	_ = s.db.RecordAuditEvent(r.Context(), store.AuditEvent{
		UserID:       &user.ID,
		ActorType:    "user",
		Action:       "auth.register",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
	})

	s.setSessionCookie(w, plainTok, exp)
	writeJSON(w, http.StatusCreated, user)
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	if s.redis != nil && !s.redis.AllowRate(r.Context(), "login:"+r.RemoteAddr, 20, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}

	user, err := s.db.GetUserByEmail(r.Context(), req.Email)
	if err != nil || !auth.VerifyPassword(req.Password, user.PasswordHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	plainTok, tokHash, err := auth.GenerateToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
		return
	}
	exp := time.Now().Add(30 * 24 * time.Hour)
	if err := s.db.CreateSession(r.Context(), tokHash, user.ID, exp); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
		return
	}
	_ = s.db.RecordAuditEvent(r.Context(), store.AuditEvent{
		UserID:       &user.ID,
		ActorType:    "user",
		Action:       "auth.login",
		ResourceType: "session",
		ResourceID:   user.ID.String(),
	})

	s.setSessionCookie(w, plainTok, exp)
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if s.db != nil {
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			_ = s.db.RevokeSession(r.Context(), auth.HashToken(c.Value))
		}
	}
	s.setSessionCookie(w, "", time.Unix(0, 0))
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (s *Server) handleAuthForgotPassword(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}

	// Always return a generic 200 acknowledgement to prevent account enumeration.
	if user, err := s.db.GetUserByEmail(r.Context(), req.Email); err == nil {
		if plainTok, tokHash, err := auth.GenerateToken(); err == nil {
			if err := s.db.CreatePasswordReset(r.Context(), tokHash, user.ID, time.Now().Add(time.Hour)); err == nil && s.mailer != nil {
				resetURL := "http://127.0.0.1:5210/reset-password?token=" + plainTok
				if mailErr := s.mailer.SendPasswordReset(user.Email, resetURL); mailErr != nil {
					s.logger.Warn("password_reset_mail_failed", "error", mailErr)
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "if the account exists, a reset email was sent to Mailpit"})
}

func (s *Server) handleAuthResetPassword(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	userID, err := s.db.ConsumePasswordReset(r.Context(), auth.HashToken(req.Token), newHash)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid or expired reset token"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "password reset failed"})
		return
	}
	_ = s.db.RecordAuditEvent(r.Context(), store.AuditEvent{
		UserID:       &userID,
		ActorType:    "user",
		Action:       "auth.password_reset",
		ResourceType: "user",
		ResourceID:   userID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "password_updated"})
}
