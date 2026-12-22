package httpapi

import (
	"context"
	"encoding/base32"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/webauthn/webauthntest"
)

const (
	mfaEmail    = "mfa@example.com"
	mfaPassword = "correct horse"
)

// newMFAServer returns the localhost address, because passkeys do not work on an IP address.
func newMFAServer(t *testing.T) (*store.DB, string) {
	t.Helper()
	db := openTestDB(t)
	vault, err := crypto.NewVault([]byte("a test key with enough bytes"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128)
	ts := httptest.NewServer(NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil).WithVault(vault))
	t.Cleanup(ts.Close)
	return db, strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
}

func registerMFA(t *testing.T, base, email string) *client {
	t.Helper()
	c := newClient(t, base)
	if code, out := c.do("POST", "/api/auth/register", obj{"email": email, "password": mfaPassword}); code != http.StatusCreated {
		t.Fatalf("register: %d %v", code, out)
	}
	return c
}

// passwordStep signs in with the password and returns the second step that the server asks for.
func passwordStep(t *testing.T, c *client) map[string]any {
	t.Helper()
	code, out := c.do("POST", "/api/auth/login", obj{"email": mfaEmail, "password": mfaPassword})
	step, ok := out["mfa"].(map[string]any)
	if code != http.StatusAccepted || !ok {
		t.Fatalf("password step: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/auth/me", nil); code != http.StatusUnauthorized {
		t.Fatalf("the password alone opened a session: %d", code)
	}
	return step
}

func enableTOTP(t *testing.T, c *client) (secret []byte, recovery []any) {
	t.Helper()
	code, out := c.do("POST", "/api/auth/mfa/totp/setup", obj{})
	if code != http.StatusOK || len(out["qr"].([]any)) == 0 {
		t.Fatalf("setup: %d %v", code, out)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(out["key"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := c.do("POST", "/api/auth/mfa/totp/enable", obj{"code": "000000"}); code != http.StatusBadRequest {
		t.Fatalf("a wrong code turned the authenticator on: %d", code)
	}
	code, out = c.do("POST", "/api/auth/mfa/totp/enable", obj{"code": auth.TOTPNow(secret, time.Now().Add(-30*time.Second))})
	recovery, _ = out["recovery_codes"].([]any)
	if code != http.StatusOK || len(recovery) != 10 {
		t.Fatalf("enable: %d %v", code, out)
	}
	return secret, recovery
}

func TestMFA_AuthenticatorAndRecoveryCodes(t *testing.T) {
	db, base := newMFAServer(t)
	secret, recovery := enableTOTP(t, registerMFA(t, base, mfaEmail))

	var sealed []byte
	if err := db.Pool.QueryRow(context.Background(), `SELECT totp_secret FROM user_mfa`).Scan(&sealed); err != nil || strings.Contains(string(sealed), string(secret)) {
		t.Fatalf("the secret is stored in the clear: %v", err)
	}

	c := newClient(t, base)
	step := passwordStep(t, c)
	finish := func(ticket any, code string) int {
		status, _ := c.do("POST", "/api/auth/login/code", obj{"ticket": ticket, "code": code})
		return status
	}
	if got := finish(step["ticket"], "123"); got != http.StatusUnauthorized {
		t.Errorf("wrong code got %d", got)
	}
	code := auth.TOTPNow(secret, time.Now())
	if got := finish(step["ticket"], code); got != http.StatusOK {
		t.Fatalf("right code got %d", got)
	}
	if status, _ := c.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatalf("no session after the second step: %d", status)
	}
	if got := finish(step["ticket"], code); got != http.StatusUnauthorized {
		t.Errorf("a finished ticket worked again: %d", got)
	}
	if got := finish(passwordStep(t, newClient(t, base))["ticket"], code); got != http.StatusUnauthorized {
		t.Errorf("a used code worked again: %d", got)
	}

	one := strings.ToUpper(recovery[0].(string))
	if got := finish(passwordStep(t, newClient(t, base))["ticket"], one); got != http.StatusOK {
		t.Errorf("recovery code got %d", got)
	}
	if got := finish(passwordStep(t, newClient(t, base))["ticket"], one); got != http.StatusUnauthorized {
		t.Errorf("a used recovery code worked again: %d", got)
	}

	if status, _ := c.do("DELETE", "/api/auth/mfa/totp", nil); status != http.StatusOK {
		t.Fatalf("remove got %d", status)
	}
	if _, out := c.do("GET", "/api/auth/mfa", nil); out["totp"] != false || out["recovery_left"] != 0.0 {
		t.Errorf("left behind after removal: %v", out)
	}
	if status, _ := newClient(t, base).do("POST", "/api/auth/login", obj{"email": mfaEmail, "password": mfaPassword}); status != http.StatusOK {
		t.Errorf("password sign-in after removal got %d", status)
	}
}

// Every ticket allows five tries, so the limit that matters is the one per account.
func TestMFA_LocksCodesAfterTooManyGuesses(t *testing.T) {
	db, base := newMFAServer(t)
	secret, recovery := enableTOTP(t, registerMFA(t, base, mfaEmail))
	u, err := db.GetUserByEmail(context.Background(), mfaEmail)
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(t, base)
	step := passwordStep(t, c)
	for range 5 {
		c.do("POST", "/api/auth/login/code", obj{"ticket": step["ticket"], "code": "999999x"})
	}
	if status, out := c.do("POST", "/api/auth/login/code", obj{"ticket": step["ticket"], "code": auth.TOTPNow(secret, time.Now())}); status != http.StatusUnauthorized || out["code"] != "expired" {
		t.Errorf("sixth try on one ticket got %d %v", status, out)
	}
	for range 5 {
		if err := db.CodeFailed(context.Background(), u.ID); err != nil {
			t.Fatal(err)
		}
	}
	step = passwordStep(t, c)
	for _, code := range []any{auth.TOTPNow(secret, time.Now()), recovery[0]} {
		if status, _ := c.do("POST", "/api/auth/login/code", obj{"ticket": step["ticket"], "code": code}); status != http.StatusTooManyRequests {
			t.Errorf("a locked account accepted a code: %d", status)
		}
	}
}

func TestMFA_ChangesNeedARecentPassword(t *testing.T) {
	db, base := newMFAServer(t)
	c := registerMFA(t, base, mfaEmail)
	if _, err := db.Pool.Exec(context.Background(), `UPDATE sessions SET created_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	calls := [][2]string{
		{"POST", "/api/auth/mfa/totp/setup"}, {"POST", "/api/auth/mfa/totp/enable"}, {"DELETE", "/api/auth/mfa/totp"},
		{"POST", "/api/auth/mfa/recovery-codes"}, {"POST", "/api/auth/passkeys/options"}, {"POST", "/api/auth/passkeys"},
		{"DELETE", "/api/auth/passkeys/0196f3e2-0000-7000-8000-00000000000a"},
	}
	for _, call := range calls {
		if status, out := c.do(call[0], call[1], obj{}); status != http.StatusForbidden || out["code"] != "reauth" {
			t.Errorf("%v got %d %v", call, status, out)
		}
		if status, _ := newClient(t, base).do(call[0], call[1], obj{}); status != http.StatusUnauthorized {
			t.Errorf("%v without a session got %d", call, status)
		}
	}
	if status, _ := c.do("POST", "/api/auth/reauth", obj{"password": "wrong password"}); status != http.StatusForbidden {
		t.Errorf("wrong password got %d", status)
	}
	if status, _ := c.do("POST", "/api/auth/reauth", obj{"password": mfaPassword}); status != http.StatusOK {
		t.Errorf("right password got %d", status)
	}
	if status, _ := c.do("POST", "/api/auth/mfa/totp/setup", obj{}); status != http.StatusOK {
		t.Errorf("setup after the password got %d", status)
	}
}

func unb64(t *testing.T, v any) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(v.(string))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func addPasskey(t *testing.T, c *client, key *webauthntest.Key) {
	t.Helper()
	status, opts := c.do("POST", "/api/auth/passkeys/options", obj{})
	if status != http.StatusOK || opts["rp_id"] != "localhost" {
		t.Fatalf("options: %d %v", status, opts)
	}
	client, authData, spki := key.Create(c.base, unb64(t, opts["challenge"]))
	status, out := c.do("POST", "/api/auth/passkeys", obj{"ticket": opts["ticket"], "name": "Mac", "client_data_json": client, "authenticator_data": authData, "public_key": spki})
	if status != http.StatusCreated {
		t.Fatalf("add passkey: %d %v", status, out)
	}
}

func usePasskey(t *testing.T, c *client, key *webauthntest.Key, step map[string]any) int {
	t.Helper()
	client, authData, sig := key.Get(c.base, unb64(t, step["challenge"]))
	status, _ := c.do("POST", "/api/auth/login/passkey", obj{"ticket": step["ticket"], "credential_id": key.ID, "client_data_json": client, "authenticator_data": authData, "signature": sig})
	return status
}

func TestMFA_Passkeys(t *testing.T) {
	_, base := newMFAServer(t)
	owner, other := registerMFA(t, base, mfaEmail), registerMFA(t, base, "other@example.com")
	key, otherKey := webauthntest.New("localhost"), webauthntest.New("localhost")
	addPasskey(t, owner, key)
	addPasskey(t, other, otherKey)

	// As the second step, only a passkey of the same account counts.
	c := newClient(t, base)
	step := passwordStep(t, c)
	if got := usePasskey(t, c, otherKey, step); got != http.StatusUnauthorized {
		t.Errorf("another account's passkey got %d", got)
	}
	if got := usePasskey(t, c, key, step); got != http.StatusOK {
		t.Fatalf("own passkey got %d", got)
	}
	if got := usePasskey(t, c, key, step); got != http.StatusUnauthorized {
		t.Errorf("a finished ticket worked again: %d", got)
	}

	// Without a password, the passkey decides which account is opened.
	c = newClient(t, base)
	_, step = c.do("POST", "/api/auth/login/passkey/options", obj{})
	if got := usePasskey(t, c, key, step); got != http.StatusOK {
		t.Fatalf("sign-in without a password got %d", got)
	}
	if _, me := c.do("GET", "/api/auth/me", nil); me["email"] != mfaEmail {
		t.Errorf("signed in as %v", me["email"])
	}

	_, mfa := owner.do("GET", "/api/auth/mfa", nil)
	id := mfa["passkeys"].([]any)[0].(map[string]any)["id"].(string)
	if status, _ := other.do("DELETE", "/api/auth/passkeys/"+id, nil); status != http.StatusNotFound {
		t.Errorf("deleting another user's passkey got %d", status)
	}
	if status, _ := owner.do("DELETE", "/api/auth/passkeys/"+id, nil); status != http.StatusOK {
		t.Errorf("deleting the own passkey got %d", status)
	}

	ip := newClient(t, strings.Replace(base, "localhost", "127.0.0.1", 1))
	if status, out := ip.do("POST", "/api/auth/login/passkey/options", obj{}); status != http.StatusBadRequest || out["code"] != "passkey_host" {
		t.Errorf("an IP address got %d %v", status, out)
	}
}

func TestMFA_NewPasswordEndsPendingSignIns(t *testing.T) {
	_, base := newMFAServer(t)
	owner := registerMFA(t, base, mfaEmail)
	secret, _ := enableTOTP(t, owner)
	c := newClient(t, base)
	step := passwordStep(t, c)
	if status, out := owner.do("POST", "/api/auth/change-password", obj{"current_password": mfaPassword, "new_password": "a new password"}); status != http.StatusOK {
		t.Fatalf("change: %d %v", status, out)
	}
	if status, _ := c.do("POST", "/api/auth/login/code", obj{"ticket": step["ticket"], "code": auth.TOTPNow(secret, time.Now())}); status != http.StatusUnauthorized {
		t.Errorf("a sign-in with the old password was finished: %d", status)
	}
}
