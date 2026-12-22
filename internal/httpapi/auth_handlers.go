package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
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

// requireOwner resolves the caller for owner-scoped in-memory resources. Without a database there
// are no accounts, so the loopback-only gateway runs in single-user mode.
func (s *Server) requireOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.db == nil {
		return "local", true
	}
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return "", false
	}
	return u.ID.String(), true
}

// allowRate applies a per-minute limit and writes the 429 response when it is exceeded.
func (s *Server) allowRate(w http.ResponseWriter, r *http.Request, key string, limit int) bool {
	if s.redis.AllowRate(r.Context(), key, limit, time.Minute) {
		return true
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
	return false
}

// clientIP drops the ephemeral port: keying on RemoteAddr gives every connection a fresh limit.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(email)
	return email, err == nil && addr.Address == email && len(email) <= 254
}

func (s *Server) audit(ctx context.Context, ev store.AuditEvent) {
	if s.db == nil {
		return
	}
	if err := s.db.RecordAuditEvent(ctx, ev); err != nil {
		s.logger.Error("audit_event_failed", "action", ev.Action, "error", err)
	}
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
	if !s.allowRate(w, r, "register:"+clientIP(r), 10) {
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
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid email required"})
		return
	}
	setupAllowed := s.cfg.SetupToken == "" ||
		subtle.ConstantTimeCompare([]byte(req.SetupToken), []byte(s.cfg.SetupToken)) == 1

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	user, err := s.db.CreateUser(r.Context(), email, hash, setupAllowed)
	switch {
	case errors.Is(err, store.ErrSetupRequired):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "valid setup_token required for first admin"})
		return
	case errors.Is(err, store.ErrEmailTaken):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "account already exists"})
		return
	case err != nil:
		s.logger.Error("registration_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "registration failed"})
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
	s.audit(r.Context(), store.AuditEvent{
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
	if !s.allowRate(w, r, "login:"+clientIP(r), 20) {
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

	email, _ := normalizeEmail(req.Email)
	if !s.allowRate(w, r, "login-account:"+email, 10) {
		return
	}
	user, err := s.db.GetUserByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger.Error("login_lookup_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "login failed"})
		return
	}
	if err != nil {
		auth.VerifyDummy(req.Password)
	}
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
	s.audit(r.Context(), store.AuditEvent{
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
	s.setSessionCookie(w, "", time.Unix(0, 0))
	if s.db != nil {
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			if err := s.db.RevokeSession(r.Context(), auth.HashToken(c.Value)); err != nil {
				// The server-side session is still live, so do not claim the logout succeeded.
				s.logger.Error("session_revoke_failed", "error", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "logout failed"})
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (s *Server) handleAuthForgotPassword(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	if !s.allowRate(w, r, "forgot:"+clientIP(r), 5) {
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

	// Always return a generic 200 acknowledgement to prevent account enumeration. The work runs in
	// the background so response time does not reveal whether the account exists either.
	if email, ok := normalizeEmail(req.Email); ok {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
		go func() {
			defer cancel()
			if err := s.sendPasswordReset(ctx, email); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.logger.Warn("password_reset_mail_failed", "error", err)
			}
		}()
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "if the account exists, a reset email was sent to Mailpit"})
}

func (s *Server) sendPasswordReset(ctx context.Context, email string) error {
	if s.mailer == nil {
		return errors.New("mailer not configured")
	}
	user, err := s.db.GetUserByEmail(ctx, email)
	if err != nil {
		return err
	}
	plainTok, tokHash, err := auth.GenerateToken()
	if err != nil {
		return err
	}
	if err := s.db.CreatePasswordReset(ctx, tokHash, user.ID, time.Now().Add(time.Hour)); err != nil {
		return err
	}
	// A fragment is never sent to a server, so the token stays out of access logs and referrers.
	return s.mailer.SendPasswordReset(ctx, user.Email, s.cfg.PublicURL+"/#reset="+plainTok)
}

func (s *Server) handleAuthResetPassword(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
		return
	}
	if !s.allowRate(w, r, "reset:"+clientIP(r), 10) {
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
	s.audit(r.Context(), store.AuditEvent{
		UserID:       &userID,
		ActorType:    "user",
		Action:       "auth.password_reset",
		ResourceType: "user",
		ResourceID:   userID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "password_updated"})
}
