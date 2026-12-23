package httpapi

import (
	"bytes"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/buffer"
	"github.com/eminentai/eminentai-local/internal/buffer/buffertest"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/redisx"
)

func TestBuffer_ConnectPostRefreshAndDisconnect(t *testing.T) {
	db := openTestDB(t)
	vault, err := crypto.NewVault([]byte("a test key with enough bytes"))
	if err != nil {
		t.Fatal(err)
	}
	fake := buffertest.Start(t)
	ctrl := admission.NewController(4)
	var logs bytes.Buffer
	ts := httptest.NewServer(NewServer(config.Load(), slog.New(slog.NewTextHandler(&logs, nil)), chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128), ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil).WithVault(vault).WithBuffer(buffer.NewForTest(fake.URL, http.DefaultClient)))
	t.Cleanup(ts.Close)

	ana, bob := newClient(t, ts.URL), newClient(t, ts.URL)
	must := func(c *client, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, out := c.do(method, path, body)
		if code != want {
			t.Fatalf("%s %s: got %d %v, want %d", method, path, code, out, want)
		}
		return out
	}
	must(ana, "POST", "/api/auth/register", obj{"email": "ana@example.com", "password": mfaPassword}, http.StatusCreated)
	must(bob, "POST", "/api/auth/register", obj{"email": "bob@example.com", "password": mfaPassword}, http.StatusCreated)
	plugin := func(c *client) map[string]any {
		t.Helper()
		for _, p := range must(c, "GET", "/api/plugins", nil, http.StatusOK)["plugins"].([]any) {
			if p := p.(map[string]any); p["name"] == "Buffer" {
				return p
			}
		}
		t.Fatal("Buffer is not in the list")
		return nil
	}
	upload := func(c *client) string {
		t.Helper()
		return must(c, "POST", "/api/uploads", obj{"data": base64.StdEncoding.EncodeToString(pngHeader)}, http.StatusCreated)["id"].(string)
	}

	must(ana, "GET", "/api/buffer/channels", nil, http.StatusConflict)
	if plugin(ana)["connected"] != false {
		t.Error("connected before signing in")
	}

	// Someone else's redirect must not end up in this account, and a code works once.
	fake.ExpiresIn = 1 // so that the first use has to refresh
	code, state := fake.Approve(t, must(ana, "POST", "/api/buffer/connect", nil, http.StatusOK)["url"].(string))
	must(bob, "POST", "/api/buffer/complete", obj{"code": code, "state": state}, http.StatusBadRequest)
	must(ana, "POST", "/api/buffer/complete", obj{"code": code, "state": "guess"}, http.StatusBadRequest)
	must(ana, "POST", "/api/buffer/complete", obj{"code": code, "state": state}, http.StatusOK)
	must(ana, "POST", "/api/buffer/complete", obj{"code": code, "state": state}, http.StatusBadRequest)
	if p := plugin(ana); p["connected"] != true || p["enabled"] != true {
		t.Errorf("got %v", p)
	}
	var stored []byte
	if err := db.Pool.QueryRow(t.Context(), `SELECT ciphertext FROM connector_secrets`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("refresh-")) {
		t.Errorf("the grant is stored in the clear, %v", err)
	}

	fake.ExpiresIn = 3600
	if got := must(ana, "GET", "/api/buffer/channels", nil, http.StatusOK)["channels"].([]any); len(got) != 3 || got[0].(map[string]any)["name"] != "My Instagram" || got[2].(map[string]any)["usable"] != false {
		t.Errorf("got %v", got)
	}

	mine, theirs := upload(ana), upload(bob)
	post := obj{"channel_id": "ig", "text": "Hi", "mode": "draft", "ai_made": true, "pictures": []obj{{"id": mine, "alt": "a fox"}}}
	must(ana, "POST", "/api/buffer/posts", post, http.StatusCreated)
	must(bob, "POST", "/api/buffer/posts", post, http.StatusConflict)
	with := func(key string, value any) obj {
		out := obj{}
		for k, v := range post {
			out[k] = v
		}
		out[key] = value
		return out
	}
	must(ana, "POST", "/api/buffer/posts", with("pictures", []obj{{"id": theirs}}), http.StatusNotFound)
	must(ana, "POST", "/api/buffer/posts", with("mode", "shareNow"), http.StatusBadRequest)
	must(ana, "POST", "/api/buffer/posts", with("channel_id", "old"), http.StatusUnprocessableEntity)
	must(ana, "POST", "/api/buffer/posts", with("text", strings.Repeat("x", buffer.MaxText+1)), http.StatusBadRequest)

	// The policy is enforced here, whatever the page shows.
	path := "/api/plugins/" + plugin(ana)["id"].(string)
	must(ana, "PATCH", path, obj{"policy_profile": "read_only"}, http.StatusOK)
	must(ana, "GET", "/api/buffer/channels", nil, http.StatusOK)
	must(ana, "POST", "/api/buffer/posts", post, http.StatusForbidden)
	must(ana, "PATCH", path, obj{"policy_profile": "ask", "enabled": false}, http.StatusOK)
	must(ana, "POST", "/api/buffer/posts", post, http.StatusForbidden)
	must(ana, "PATCH", path, obj{"enabled": true}, http.StatusOK)

	fake.Refuse = "secret detail from Buffer"
	if out := must(ana, "POST", "/api/buffer/posts", post, http.StatusUnprocessableEntity); !strings.Contains(out["error"].(string), fake.Refuse) {
		t.Errorf("got %v", out)
	}
	if len(fake.Posts) != 1 || len(fake.Uploads) != 2 {
		t.Errorf("got %d posts and %d uploads", len(fake.Posts), len(fake.Uploads))
	}

	disconnected := func(how string) {
		t.Helper()
		must(ana, "GET", "/api/buffer/channels", nil, http.StatusConflict)
		if plugin(ana)["connected"] != false {
			t.Errorf("still connected after %s", how)
		}
	}
	must(ana, "DELETE", "/api/buffer", nil, http.StatusOK)
	disconnected("disconnecting")

	// A connection that was removed at Buffer must offer Connect again.
	code, state = fake.Approve(t, must(ana, "POST", "/api/buffer/connect", nil, http.StatusOK)["url"].(string))
	must(ana, "POST", "/api/buffer/complete", obj{"code": code, "state": state}, http.StatusOK)
	fake.Revoked = true
	disconnected("revoking")
	for _, secret := range []string{"secret", "access-", "refresh-", "code-1"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log holds %q: %s", secret, logs.String())
		}
	}
}

func TestBuffer_NeedsAnAccountAndTheVault(t *testing.T) {
	_, ts := newLocalServer(t)
	resp, err := http.Post(ts.URL+"/api/buffer/connect", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, _ = io.Copy(io.Discard, resp.Body); resp.StatusCode < 400 {
		t.Errorf("got %d", resp.StatusCode)
	}
}
