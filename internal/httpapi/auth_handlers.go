package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/store"
)

const sessionCookieName = "eai_session"

// requireDB writes 503 and returns false when the gateway runs without a database. "mode" tells the
// web UI that this is the single-user setup, not an outage.
func (s *Server) requireDB(w http.ResponseWriter) bool {
	if s.db != nil {
		return true
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable", "mode": "local"})
	return false
}

// requireUser resolves the signed-in account. A database failure is reported as 503 and not as 401,
// so a short outage does not look like an expired session.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	c, err := r.Cookie(sessionCookieName)
	if s.db == nil || err != nil || strings.TrimSpace(c.Value) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return store.User{}, false
	}
	u, err := s.db.GetSessionUser(r.Context(), auth.HashToken(c.Value))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return store.User{}, false
	}
	if err != nil {
		s.logger.Error("session_lookup_failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not verify the session, try again shortly"})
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
	u, ok := s.requireUser(w, r)
	return u.ID.String(), ok
}

// allowRate applies a per-minute limit and writes the 429 response when it is exceeded.
func (s *Server) allowRate(w http.ResponseWriter, r *http.Request, key string, limit int) bool {
	if s.redis.AllowRate(r.Context(), key, limit, time.Minute) {
		return true
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
	return false
}

// clientIP drops the ephemeral port: keying on RemoteAddr gives every connection a fresh limit. Behind a
// proxy every request has the proxy's address, so the header that the proxy sets is used instead. Nothing
// sits in front of the gateway's own https address, so there the header is only what the caller made up.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.ClientIPHeader != "" && r.TLS == nil {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(s.cfg.ClientIPHeader))); ip != nil {
			return ip.String()
		}
	}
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

// overHTTPS tells whether the browser reached this address over https. A proxy or tunnel ends https before
// the gateway, so the configured addresses count too. Safari drops Secure cookies on http://localhost,
// which is why one setting for all addresses is not enough.
func (s *Server) overHTTPS(r *http.Request) bool {
	_, listed := s.origins["https://"+strings.ToLower(r.Host)]
	return r.TLS != nil || listed || strings.HasPrefix(s.cfg.PublicURL, "https://")
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.overHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
	})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	if u, ok := s.requireUser(w, r); ok {
		writeJSON(w, http.StatusOK, u)
	}
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	if !s.allowRate(w, r, "register:"+s.clientIP(r), 10) {
		return
	}
	var req struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		SetupToken string `json:"setup_token,omitempty"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid email required"})
		return
	}
	setupAllowed := s.cfg.SetupToken == "" ||
		subtle.ConstantTimeCompare([]byte(req.SetupToken), []byte(s.cfg.SetupToken)) == 1
	// Checked before anything is looked up, so a stranger cannot learn which accounts exist.
	if !setupAllowed && !s.cfg.OpenSignup {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "valid setup_token required to create an account"})
		return
	}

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

	s.startSession(w, r, user, http.StatusCreated, "auth.register")
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	if !s.allowRate(w, r, "login:"+s.clientIP(r), 20) {
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, 4096, &req) {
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

	mfa, err := s.db.GetMFA(r.Context(), user.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "sign in")
		return
	}
	if mfa.Enabled() {
		s.askSecondStep(w, r, user, mfa)
		return
	}
	s.startSession(w, r, user, http.StatusOK, "auth.login")
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.setSessionCookie(w, r, "", time.Unix(0, 0))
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

// sessionHash identifies the caller's own session. requireUser has already checked the cookie.
func sessionHash(r *http.Request) []byte {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return auth.HashToken("")
	}
	return auth.HashToken(c.Value)
}

// handleAuthChangePassword replaces the password and signs out every other session.
func (s *Server) handleAuthChangePassword(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "change-password:"+u.ID.String(), 5) {
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	if !auth.VerifyPassword(req.CurrentPassword, u.PasswordHash) {
		// Not 401: the session is fine, and the page would treat 401 as signed out.
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "the current password is not correct"})
		return
	}
	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	err = s.db.ChangePassword(r.Context(), u.ID, u.PasswordHash, newHash, sessionHash(r))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the password was changed somewhere else, sign in again"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "", "change password")
		return
	}
	s.audit(r.Context(), store.AuditEvent{
		UserID: &u.ID, ActorType: "user", Action: "auth.password_change", ResourceType: "user", ResourceID: u.ID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "password_updated"})
}

// handleAuthLogoutOthers signs the caller out everywhere else.
func (s *Server) handleAuthLogoutOthers(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	n, err := s.db.RevokeOtherSessions(r.Context(), u.ID, sessionHash(r))
	if err != nil {
		s.writeStoreError(w, err, "", "sign out other sessions")
		return
	}
	s.audit(r.Context(), store.AuditEvent{
		UserID: &u.ID, ActorType: "user", Action: "auth.logout_others", ResourceType: "user", ResourceID: u.ID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]int64{"revoked": n})
}

func (s *Server) handleAuthForgotPassword(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) {
		return
	}
	if !s.allowRate(w, r, "forgot:"+s.clientIP(r), 5) {
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if !decodeBody(w, r, 4096, &req) {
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
	writeJSON(w, http.StatusOK, map[string]string{"status": "if the account exists, a reset email was sent"})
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
	if !s.requireDB(w) {
		return
	}
	if !s.allowRate(w, r, "reset:"+s.clientIP(r), 10) {
		return
	}
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if !decodeBody(w, r, 4096, &req) {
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
		s.logger.Error("password_reset_failed", "error", err)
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
