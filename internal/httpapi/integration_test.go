package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
)

// openTestDB connects to a disposable PostgreSQL given by TEST_POSTGRES_DSN. Never point it at real data.
func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set")
	}
	db, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	var wg sync.WaitGroup // concurrent migrators must not collide
	for range 3 {
		wg.Go(func() {
			if err := db.Migrate(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := db.Pool.Exec(context.Background(), `TRUNCATE users, work_items, audit_events CASCADE`); err != nil {
		t.Fatal(err)
	}
	return db
}

func newTestServer(t *testing.T, db *store.DB) *httptest.Server {
	t.Helper()
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{delay: time.Millisecond}, ctrl, time.Minute, 128)
	srv := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	// A private transport without keep-alives makes every request a new connection with a new
	// source port, as separate attackers would have; the shared default pool would reuse one socket.
	tr := &http.Transport{DisableKeepAlives: true}
	t.Cleanup(tr.CloseIdleConnections)
	return &client{t, base, &http.Client{Jar: jar, Timeout: 10 * time.Second, Transport: tr}}
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.base+path, bytes.NewReader(raw))
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

type obj = map[string]any

func TestServer_RejectsForeignHostAndBadInput(t *testing.T) {
	ts := newTestServer(t, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/health", nil)
	req.Host = "rebind.evil.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("foreign Host got %d", resp.StatusCode)
	}

	c := newClient(t, ts.URL)
	msg := func(role string) []obj { return []obj{{"role": role, "content": "hi"}} }
	for name, body := range map[string]obj{
		"tool role":      {"messages": msg("tool")},
		"unknown intent": {"messages": msg("user"), "manual_intent": "root"},
		"tool calls":     {"messages": []obj{{"role": "assistant", "content": "", "tool_name": "x"}}},
	} {
		if code, _ := c.do("POST", "/api/chat/generations", body); code != http.StatusBadRequest {
			t.Errorf("%s: got %d", name, code)
		}
	}
	long := strings.Repeat("a", 70<<10)
	if code, _ := c.do("POST", "/api/chat/generations", obj{"messages": []obj{{"role": "user", "content": long}, {"role": "user", "content": long}}}); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized history got %d", code)
	}
	if code, _ := c.do("GET", "/api/agent/runs", nil); code != http.StatusServiceUnavailable {
		t.Errorf("agents disabled got %d", code)
	}
}

func TestUI_ScriptMatchesCSPHash(t *testing.T) {
	if n := bytes.Count(indexHTML, []byte("<script")); n != 1 || !bytes.Contains(indexHTML, []byte("<script>")) {
		t.Fatalf("CSP pins exactly one inline script, found %d", n)
	}
	if strings.Contains(contentSecurityPolicy, "script-src 'self' 'unsafe-inline'") {
		t.Error("inline scripts are not restricted")
	}
}

func TestAPI_AuthOwnershipAndConversations(t *testing.T) {
	db := openTestDB(t)
	ts := newTestServer(t, db)
	anon, alice, bob := newClient(t, ts.URL), newClient(t, ts.URL), newClient(t, ts.URL)
	chatBody := obj{"messages": []obj{{"role": "user", "content": "hi"}}}

	if code, _ := anon.do("POST", "/api/chat/generations", chatBody); code != http.StatusUnauthorized {
		t.Fatalf("anonymous generation got %d", code)
	}

	// Racing registrations must produce exactly one admin.
	var mu sync.Mutex
	var wg sync.WaitGroup
	admins := 0
	for i, c := range []*client{alice, bob} {
		wg.Go(func() {
			code, u := c.do("POST", "/api/auth/register", obj{"email": []string{"Alice@x.io", "bob@x.io"}[i], "password": "password1"})
			if code != http.StatusCreated {
				t.Errorf("register got %d %v", code, u)
			}
			mu.Lock()
			defer mu.Unlock()
			if u["is_admin"] == true {
				admins++
			}
		})
	}
	wg.Wait()
	if admins != 1 {
		t.Fatalf("%d admins", admins)
	}
	if code, _ := anon.do("POST", "/api/auth/register", obj{"email": "alice@X.io", "password": "password1"}); code != http.StatusConflict {
		t.Errorf("duplicate email got %d", code)
	}
	if code, _ := anon.do("POST", "/api/auth/register", obj{"email": "a@b.c\r\nBcc: x@y.z", "password": "password1"}); code != http.StatusBadRequest {
		t.Errorf("header injection email got %d", code)
	}

	_, gen := alice.do("POST", "/api/chat/generations", chatBody)
	snap := "/api/generations/" + gen["id"].(string) + "/snapshot"
	if code, _ := alice.do("GET", snap, nil); code != http.StatusOK {
		t.Errorf("owner snapshot got %d", code)
	}
	if code, _ := bob.do("GET", snap, nil); code != http.StatusNotFound {
		t.Errorf("other user's snapshot got %d", code)
	}

	_, conv := alice.do("POST", "/api/conversations", obj{"title": "100% done"})
	branch := conv["branch"].(obj)["id"].(string)
	convID := conv["conversation"].(obj)["id"].(string)
	code, m := alice.do("POST", "/api/branches/"+branch+"/messages", obj{"content": "hello", "expected_revision": 1})
	if code != http.StatusCreated {
		t.Fatalf("append got %d %v", code, m)
	}
	msgID := m["message"].(obj)["id"].(string)
	for name, tc := range map[string]struct {
		c            *client
		method, path string
		body         any
		want         int
	}{
		"stale revision":       {alice, "POST", "/api/branches/" + branch + "/messages", obj{"content": "x", "expected_revision": 1}, 409},
		"forged summary":       {alice, "POST", "/api/branches/" + branch + "/messages", obj{"content": "x", "role": "summary"}, 400},
		"foreign branch read":  {bob, "GET", "/api/branches/" + branch + "/messages", nil, 404},
		"fork wrong branch":    {alice, "POST", "/api/branches/" + uuid.NewString() + "/fork", obj{"message_id": msgID}, 404},
		"fork":                 {alice, "POST", "/api/branches/" + branch + "/fork", obj{"message_id": msgID}, 201},
		"foreign conversation": {bob, "DELETE", "/api/conversations/" + convID, nil, 404},
	} {
		if code, out := tc.c.do(tc.method, tc.path, tc.body); code != tc.want {
			t.Errorf("%s: got %d %v, want %d", name, code, out, tc.want)
		}
	}
	if _, out := alice.do("GET", "/api/conversations?q=%25%25", nil); len(out["conversations"].([]any)) != 0 {
		t.Error("'%' must be matched literally in title search")
	}
	if code, _ := alice.do("DELETE", "/api/conversations/"+convID, nil); code != http.StatusOK {
		t.Errorf("delete got %d", code)
	}

	// The per-address limit must hold across new connections, which use new source ports.
	limited := false
	for range 25 {
		c := newClient(t, ts.URL)
		code, _ := c.do("POST", "/api/auth/login", obj{"email": uuid.NewString() + "@x.io", "password": "wrong-password"})
		limited = limited || code == http.StatusTooManyRequests
	}
	if !limited {
		t.Error("login is not rate limited across connections")
	}
}

func TestStore_WorkItemsStopAfterMaxAttempts(t *testing.T) {
	db, ctx := openTestDB(t), context.Background()
	if err := db.EnqueueWork(ctx, "k", "kind", obj{"a": 1}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if _, err := db.ClaimWork(ctx, time.Millisecond); err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := db.ClaimWork(ctx, time.Millisecond); err != store.ErrNotFound {
		t.Fatalf("a poison item was claimed again: %v", err)
	}
	var status string
	if err := db.Pool.QueryRow(ctx, `SELECT status FROM work_items`).Scan(&status); err != nil || status != "dead" {
		t.Fatalf("status %q %v", status, err)
	}
}

func TestStore_ExactlyOneFirstAdmin(t *testing.T) {
	db, ctx := openTestDB(t), context.Background()
	start := make(chan struct{})
	var mu sync.Mutex
	var wg sync.WaitGroup
	admins := 0
	for i := range 16 {
		wg.Go(func() {
			<-start // release all inserts at once to maximize overlap
			u, err := db.CreateUser(ctx, uuid.NewString()+"@x.io", "hash", true)
			if err != nil {
				t.Errorf("user %d: %v", i, err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if u.IsAdmin {
				admins++
			}
		})
	}
	close(start)
	wg.Wait()
	if admins != 1 {
		t.Fatalf("%d admins created", admins)
	}
	if _, err := db.CreateUser(ctx, "late@x.io", "hash", false); err != nil {
		t.Errorf("only the first user needs the setup token: %v", err)
	}
}
