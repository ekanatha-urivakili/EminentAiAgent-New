package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/qr"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/webauthn"
)

const (
	challengeTTL    = 5 * time.Minute
	reauthWindow    = 10 * time.Minute
	sessionTTL      = 30 * 24 * time.Hour
	maxPasskeyRunes = 60
	passkeyBodySize = 32 << 10
)

// passkeyResponse is what the browser returns for both ceremonies. Bytes travel as base64.
type passkeyResponse struct {
	Ticket            string `json:"ticket"`
	Name              string `json:"name,omitempty"`
	CredentialID      []byte `json:"credential_id,omitempty"`
	ClientDataJSON    []byte `json:"client_data_json"`
	AuthenticatorData []byte `json:"authenticator_data"`
	PublicKey         []byte `json:"public_key,omitempty"`
	Signature         []byte `json:"signature,omitempty"`
}

// passkeyHost returns the relying party id for this request. Browsers refuse IP addresses, so passkeys
// need the localhost address of the app.
func passkeyHost(r *http.Request) (string, bool) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	_, err := netip.ParseAddr(host)
	return host, err != nil
}

func (s *Server) passkeyExpect(r *http.Request, challenge []byte) webauthn.Expect {
	host, _ := passkeyHost(r)
	return webauthn.Expect{RPID: host, Challenge: challenge, OriginOK: func(o string) bool { return s.originAllowed(strings.ToLower(o), r.Host) }}
}

// newChallenge stores a pending step and returns the ticket that names it.
func (s *Server) newChallenge(ctx context.Context, userID *uuid.UUID, purpose string) (ticket string, challenge []byte, err error) {
	ticket, hash, err := auth.GenerateToken()
	if err != nil {
		return "", nil, err
	}
	challenge = make([]byte, 32)
	_, _ = rand.Read(challenge)
	return ticket, challenge, s.db.CreateChallenge(ctx, hash, userID, purpose, challenge, challengeTTL)
}

// startSession signs the user in on this browser.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user store.User, status int, action string) {
	token, hash, err := auth.GenerateToken()
	if err == nil {
		err = s.db.CreateSession(r.Context(), hash, user.ID, time.Now().Add(sessionTTL))
	}
	if err != nil {
		s.logger.Error("session_create_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
		return
	}
	s.auditUser(r.Context(), user.ID, action)
	s.setSessionCookie(w, r, token, time.Now().Add(sessionTTL))
	writeJSON(w, status, user)
}

func (s *Server) auditUser(ctx context.Context, userID uuid.UUID, action string) {
	s.audit(ctx, store.AuditEvent{UserID: &userID, ActorType: "user", Action: action, ResourceType: "user", ResourceID: userID.String()})
}

// ---- Sign-in ----

// askSecondStep answers a correct password with a ticket for the second step instead of a session.
func (s *Server) askSecondStep(w http.ResponseWriter, r *http.Request, user store.User, mfa store.MFA) {
	ticket, challenge, err := s.newChallenge(r.Context(), &user.ID, store.ChallengeLogin)
	if err != nil {
		s.writeStoreError(w, err, "", "start the second step")
		return
	}
	host, usable := passkeyHost(r)
	ids := [][]byte{}
	for _, p := range mfa.Passkeys {
		ids = append(ids, p.CredentialID)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"mfa": map[string]any{
		"ticket": ticket, "totp": mfa.TOTP, "recovery": mfa.RecoveryLeft > 0,
		"passkey": len(ids) > 0, "passkey_usable": usable,
		"challenge": challenge, "rp_id": host, "credential_ids": ids,
	}})
}

// handleLoginCode finishes a sign-in with an authenticator or recovery code.
func (s *Server) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) || !s.allowRate(w, r, "login:"+s.clientIP(r), 20) {
		return
	}
	var req struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	ctx, ticket := r.Context(), auth.HashToken(req.Ticket)
	ch, err := s.db.TryChallenge(ctx, ticket, store.ChallengeLogin)
	if err != nil || ch.UserID == nil {
		s.writeExpiredStep(w, err)
		return
	}
	switch err := s.checkCode(ctx, *ch.UserID, req.Code); {
	case errors.Is(err, store.ErrCodeLocked):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that code is not correct"})
		return
	case err != nil:
		s.writeStoreError(w, err, "", "check the code")
		return
	}
	if err := s.db.FinishChallenge(ctx, ticket); err != nil {
		s.writeExpiredStep(w, err)
		return
	}
	user, err := s.db.GetUser(ctx, *ch.UserID)
	if err != nil {
		s.writeStoreError(w, err, "account not found", "sign in")
		return
	}
	s.startSession(w, r, user, http.StatusOK, "auth.login_mfa")
}

// checkCode consumes an authenticator or recovery code. It returns store.ErrNotFound for a wrong one.
func (s *Server) checkCode(ctx context.Context, userID uuid.UUID, raw string) error {
	sealed, err := s.db.GetTOTP(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err // also when locked, so that recovery codes cannot be guessed meanwhile
	}
	code, recovery := auth.ParseCode(raw)
	switch {
	case recovery != nil:
		err = s.db.UseRecoveryCode(ctx, userID, recovery)
	case code != "" && err == nil && sealed.Confirmed:
		var step int64
		if step, err = s.matchTOTP(userID, sealed, code); err == nil {
			err = s.db.UseTOTPStep(ctx, userID, step)
		}
	default:
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		if failErr := s.db.CodeFailed(ctx, userID); failErr != nil {
			return failErr // an attempt that is not counted must not be allowed either
		}
	}
	return err
}

// matchTOTP returns the time step of a correct code, or store.ErrNotFound.
func (s *Server) matchTOTP(userID uuid.UUID, sealed store.TOTP, code string) (int64, error) {
	if s.vault == nil {
		return 0, errors.New("the data key is not configured")
	}
	secret, err := s.vault.Decrypt(sealed.Nonce, sealed.Secret, totpAAD(userID))
	if err != nil {
		return 0, err
	}
	step, ok := auth.VerifyTOTP(secret, code, time.Now(), sealed.LastStep)
	if !ok {
		return 0, store.ErrNotFound
	}
	return step, nil
}

// totpAAD binds a sealed secret to its account, so that it cannot be moved to another row.
func totpAAD(userID uuid.UUID) []byte { return []byte("totp:" + userID.String()) }

func (s *Server) writeExpiredStep(w http.ResponseWriter, err error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeStoreError(w, err, "", "continue the sign-in")
		return
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this sign-in expired, start again", "code": "expired"})
}

// handlePasskeyLoginOptions starts a sign-in without a password.
func (s *Server) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) || !s.allowRate(w, r, "login:"+s.clientIP(r), 20) {
		return
	}
	host, ok := passkeyHost(r)
	if !ok {
		s.writePasskeyHost(w)
		return
	}
	ticket, challenge, err := s.newChallenge(r.Context(), nil, store.ChallengePasskeyLogin)
	if err != nil {
		s.writeStoreError(w, err, "", "start the sign-in")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ticket": ticket, "challenge": challenge, "rp_id": host})
}

func (s *Server) writePasskeyHost(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "passkeys need the localhost address of this app", "code": "passkey_host"})
}

// handlePasskeyLogin signs in with a passkey, either alone or as the second step after a password. A
// passkey counts as both factors, because the device checks a fingerprint, a face or its passcode.
func (s *Server) handlePasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if !s.requireDB(w) || !s.allowRate(w, r, "login:"+s.clientIP(r), 20) {
		return
	}
	var req passkeyResponse
	if !decodeBody(w, r, passkeyBodySize, &req) {
		return
	}
	ctx, ticket := r.Context(), auth.HashToken(req.Ticket)
	ch, err := s.db.TryChallenge(ctx, ticket, store.ChallengeLogin, store.ChallengePasskeyLogin)
	if err != nil {
		s.writeExpiredStep(w, err)
		return
	}
	refuse := func() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that passkey is not registered for this account"})
	}
	key, user, err := s.db.FindPasskey(ctx, req.CredentialID)
	if errors.Is(err, store.ErrNotFound) || err == nil && ch.UserID != nil && *ch.UserID != key.UserID {
		refuse()
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "", "sign in")
		return
	}
	count, err := webauthn.Verify(s.passkeyExpect(r, ch.Challenge), key.PublicKey, key.SignCount, req.ClientDataJSON, req.AuthenticatorData, req.Signature)
	if err != nil {
		s.logger.Warn("passkey_refused", "error", err)
		refuse()
		return
	}
	if err := s.db.FinishChallenge(ctx, ticket); err != nil {
		s.writeExpiredStep(w, err)
		return
	}
	if err := s.db.PasskeyUsed(ctx, key.ID, count); err != nil {
		s.writeStoreError(w, err, "", "sign in")
		return
	}
	s.startSession(w, r, user, http.StatusOK, "auth.login_passkey")
}

// ---- Setup ----

// requireConfirmed resolves the user and insists on a recent password, so that an open browser is not
// enough to change how the account is protected.
func (s *Server) requireConfirmed(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "mfa:"+u.ID.String(), 30) {
		return u, false
	}
	fresh, err := s.db.SessionConfirmed(r.Context(), sessionHash(r), reauthWindow)
	if err != nil {
		s.writeStoreError(w, err, "", "check the session")
		return u, false
	}
	if !fresh {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "enter your password again", "code": "reauth"})
	}
	return u, fresh
}

func (s *Server) handleReauth(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "change-password:"+u.ID.String(), 5) {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "the password is not correct"})
		return
	}
	if err := s.db.ConfirmSession(r.Context(), sessionHash(r)); err != nil {
		s.writeStoreError(w, err, "", "confirm the password")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "confirmed"})
}

func (s *Server) handleGetMFA(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	m, err := s.db.GetMFA(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "load security settings")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totp": m.TOTP, "passkeys": m.Passkeys, "recovery_left": m.RecoveryLeft, "totp_available": s.vault != nil,
	})
}

// handleTOTPSetup creates a secret. It takes effect once handleTOTPEnable sees a code from it.
func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	if s.vault == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the data key is not configured: run host/install.sh"})
		return
	}
	secret := auth.NewTOTPSecret()
	uri := auth.TOTPURI(secret, u.Email)
	rows, err := qr.Encode(uri)
	if err != nil { // the key can still be typed
		rows = nil
	}
	nonce, sealed, err := s.vault.Encrypt(secret, totpAAD(u.ID))
	if err == nil {
		err = s.db.SetPendingTOTP(r.Context(), u.ID, nonce, sealed)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "an authenticator app is already set up, remove it first"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "", "set up the authenticator app")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": auth.TOTPKey(secret), "uri": uri, "qr": rows})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeBody(w, r, 1024, &req) {
		return
	}
	ctx := r.Context()
	sealed, err := s.db.GetTOTP(ctx, u.ID)
	if err != nil || sealed.Confirmed {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "start the setup again"})
		return
	}
	code, _ := auth.ParseCode(req.Code)
	step, err := s.matchTOTP(u.ID, sealed, code)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that code is not correct. Check the time on your phone and try the next code."})
		return
	case err != nil:
		s.writeStoreError(w, err, "", "check the code")
		return
	}
	codes, hashes := auth.NewRecoveryCodes()
	fresh, err := s.db.ConfirmTOTP(ctx, u.ID, step, hashes)
	if err != nil {
		s.writeStoreError(w, err, "start the setup again", "turn on the authenticator app")
		return
	}
	s.auditUser(ctx, u.ID, "auth.totp_enable")
	writeRecoveryCodes(w, http.StatusOK, codes, fresh)
}

// writeRecoveryCodes shows new codes once. Codes that already exist stay valid and are not shown again.
func writeRecoveryCodes(w http.ResponseWriter, status int, codes []string, fresh bool) {
	if !fresh {
		codes = nil
	}
	writeJSON(w, status, map[string]any{"status": "ok", "recovery_codes": codes})
}

func (s *Server) handleTOTPRemove(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	if err := s.db.RemoveTOTP(r.Context(), u.ID); err != nil {
		s.writeStoreError(w, err, "", "remove the authenticator app")
		return
	}
	s.auditUser(r.Context(), u.ID, "auth.totp_remove")
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

func (s *Server) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	m, err := s.db.GetMFA(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "load security settings")
		return
	}
	if !m.Enabled() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "set up an authenticator app or a passkey first"})
		return
	}
	codes, hashes := auth.NewRecoveryCodes()
	if err := s.db.ReplaceRecoveryCodes(r.Context(), u.ID, hashes); err != nil {
		s.writeStoreError(w, err, "", "create recovery codes")
		return
	}
	s.auditUser(r.Context(), u.ID, "auth.recovery_codes")
	writeRecoveryCodes(w, http.StatusOK, codes, true)
}

func (s *Server) handlePasskeyOptions(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	host, ok := passkeyHost(r)
	if !ok {
		s.writePasskeyHost(w)
		return
	}
	m, err := s.db.GetMFA(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "load security settings")
		return
	}
	ticket, challenge, err := s.newChallenge(r.Context(), &u.ID, store.ChallengePasskeyRegister)
	if err != nil {
		s.writeStoreError(w, err, "", "start the passkey setup")
		return
	}
	exclude := [][]byte{}
	for _, p := range m.Passkeys {
		exclude = append(exclude, p.CredentialID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket": ticket, "challenge": challenge, "rp_id": host, "algorithm": webauthn.ES256,
		"user_id": u.ID[:], "user_name": u.Email, "exclude": exclude,
	})
}

func (s *Server) handlePasskeyCreate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	var req passkeyResponse
	if !decodeBody(w, r, passkeyBodySize, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Passkey"
	}
	if utf8.RuneCountInString(name) > maxPasskeyRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the name can have up to 60 characters"})
		return
	}
	ctx, ticket := r.Context(), auth.HashToken(req.Ticket)
	ch, err := s.db.TryChallenge(ctx, ticket, store.ChallengePasskeyRegister)
	if err == nil && (ch.UserID == nil || *ch.UserID != u.ID) {
		err = store.ErrNotFound
	}
	if err == nil {
		err = s.db.FinishChallenge(ctx, ticket)
	}
	if err != nil {
		s.writeStoreError(w, err, "the passkey setup expired, start again", "add the passkey")
		return
	}
	cred, err := webauthn.Register(s.passkeyExpect(r, ch.Challenge), req.ClientDataJSON, req.AuthenticatorData, req.PublicKey)
	if err != nil {
		s.logger.Warn("passkey_refused", "error", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": webauthn.ErrInvalid.Error()})
		return
	}
	codes, hashes := auth.NewRecoveryCodes()
	_, fresh, err := s.db.AddPasskey(ctx, store.Passkey{
		UserID: u.ID, CredentialID: cred.ID, PublicKey: cred.PublicKey, SignCount: cred.SignCount, Name: name,
	}, hashes)
	if errors.Is(err, store.ErrTooManyPasskeys) || errors.Is(err, store.ErrPasskeyExists) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "", "add the passkey")
		return
	}
	s.auditUser(ctx, u.ID, "auth.passkey_add")
	writeRecoveryCodes(w, http.StatusCreated, codes, fresh)
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireConfirmed(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "passkey")
	if !ok {
		return
	}
	if err := s.db.RemovePasskey(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "passkey not found", "remove the passkey")
		return
	}
	s.auditUser(r.Context(), u.ID, "auth.passkey_remove")
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}
