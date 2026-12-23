package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/redisx"
)

type engineFunc func(image.Request) ([]byte, error)

func (f engineFunc) Generate(_ context.Context, reqs []image.Request, onProgress func(image.Progress), onImage func(int, []byte) error) error {
	for i, req := range reqs {
		if onProgress != nil {
			onProgress(image.Progress{Stage: image.StageDrawing, Step: 1, Steps: 4, Percent: 50})
		}
		img, err := f(req)
		if err != nil {
			return err
		}
		if err := onImage(i, img); err != nil {
			return err
		}
	}
	return nil
}

func newImageServer(t *testing.T, e image.Engine) *client {
	t.Helper()
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128)
	srv := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{}).WithImages(e)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return newClient(t, ts.URL)
}

func (f engineFunc) Models(context.Context) []image.Model { return []image.Model{{ID: "fake"}} }

// register creates an account and returns its signed-in client.
func register(t *testing.T, base, email string) *client {
	t.Helper()
	c := newClient(t, base)
	if code, out := c.do("POST", "/api/auth/register", obj{"email": email, "password": "password1"}); code != http.StatusCreated {
		t.Fatalf("register %s: %d %v", email, code, out)
	}
	return c
}

// newConversation returns the conversation id and its branch id.
func (c *client) newConversation(title string) (string, string) {
	c.t.Helper()
	code, out := c.do("POST", "/api/conversations", obj{"title": title})
	if code != http.StatusCreated {
		c.t.Fatalf("create conversation: %d %v", code, out)
	}
	return out["conversation"].(obj)["id"].(string), out["branch"].(obj)["id"].(string)
}

func TestServer_OriginMustMatchTheAddressedHost(t *testing.T) {
	ts := newTestServer(t, nil)
	for origin, want := range map[string]int{
		ts.URL:                  http.StatusOK, // the page this gateway serves, on whatever port
		"http://127.0.0.1:5210": http.StatusOK, // the default PUBLIC_URL
		"http://localhost:8080": http.StatusForbidden,
		"https://evil.example":  http.StatusForbidden,
		"null":                  http.StatusForbidden,
	} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/logout", nil)
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("origin %s: got %d, want %d", origin, resp.StatusCode, want)
		}
	}
}

func TestServer_WithoutDatabaseSharesAreUnavailableAndModeIsLocal(t *testing.T) {
	c := newClient(t, newTestServer(t, nil).URL)
	for _, path := range []string{"/api/auth/me", "/api/shared/abc", "/api/shared/abc/uploads/" + uuid.NewString()} {
		if code, out := c.do("GET", path, nil); code != http.StatusServiceUnavailable || out["mode"] != "local" {
			t.Errorf("%s: got %d %v", path, code, out)
		}
	}
}

func TestImages_LongContextIsTrimmedNotRefused(t *testing.T) {
	var got image.Request
	c := newImageServer(t, engineFunc(func(r image.Request) ([]byte, error) { got = r; return pngHeader, nil }))
	context := strings.Repeat("語", 6000) + "LATEST" // 18 KB, as the web UI can send for non-Latin chats
	code, ct, body := c.raw("POST", "/api/images/generations", mustJSON(t, obj{"prompt": "a fox", "context": context}))
	if code != http.StatusOK || ct != "image/png" {
		t.Fatalf("got %d %q %s", code, ct, body)
	}
	if !strings.Contains(got.Prompt, "LATEST") || !strings.HasSuffix(got.Prompt, "a fox") || len(got.Prompt) > maxImageContextBytes+200 {
		t.Errorf("context was not trimmed to its tail: %d bytes", len(got.Prompt))
	}
}

func TestImages_BackendProblemsAreReported(t *testing.T) {
	for name, tc := range map[string]struct {
		out  []byte
		err  error
		want int
	}{
		"not an image": {[]byte("<html><script>x</script>"), nil, http.StatusBadGateway},
		"busy":         {nil, fmt.Errorf("lane: %w", admission.ErrQueueFull), http.StatusServiceUnavailable},
		"timeout":      {nil, context.DeadlineExceeded, http.StatusGatewayTimeout},
	} {
		c := newImageServer(t, engineFunc(func(image.Request) ([]byte, error) { return tc.out, tc.err }))
		if code, ct, _ := c.raw("POST", "/api/images/generations", []byte(`{"prompt":"x"}`)); code != tc.want || ct != "application/json" {
			t.Errorf("%s: got %d %q, want %d", name, code, ct, tc.want)
		}
	}
}

func TestAPI_DatabaseOutageIsNotASignOut(t *testing.T) {
	db := openTestDB(t)
	alice := register(t, newTestServer(t, db).URL, "alice@x.io")
	db.Close()
	for _, path := range []string{"/api/auth/me", "/api/conversations", "/api/observability"} {
		code, out := alice.do("GET", path, nil)
		if code != http.StatusServiceUnavailable || out["mode"] != nil {
			t.Errorf("%s: got %d %v, want 503 without a local mode", path, code, out)
		}
	}
}

func TestAPI_JobScoreNeedsAnAccount(t *testing.T) {
	ts := newTestServer(t, openTestDB(t))
	body := obj{"criteria": obj{"required_skills": []string{"go"}}, "listing": obj{"title": "Go developer"}}
	if code, _ := newClient(t, ts.URL).do("POST", "/api/jobs/score", body); code != http.StatusUnauthorized {
		t.Errorf("anonymous got %d", code)
	}
	if code, out := register(t, ts.URL, "a@x.io").do("POST", "/api/jobs/score", body); code != http.StatusOK || out["score"] != 100.0 {
		t.Errorf("signed in got %d %v", code, out)
	}
}

func TestAPI_ConversationPagingAndLookup(t *testing.T) {
	ts := newTestServer(t, openTestDB(t))
	alice, bob := register(t, ts.URL, "alice@x.io"), register(t, ts.URL, "bob@x.io")
	var last string
	for i := range 5 {
		last, _ = alice.newConversation(fmt.Sprint("chat ", i))
	}
	seen := map[string]bool{}
	for offset := 0; offset < 6; offset += 2 {
		_, out := alice.do("GET", fmt.Sprintf("/api/conversations?limit=2&offset=%d", offset), nil)
		page := out["conversations"].([]any)
		if want := min(2, 5-offset); len(page) != want {
			t.Errorf("offset %d returned %d, want %d", offset, len(page), want)
		}
		for _, c := range page {
			seen[c.(obj)["id"].(string)] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("paging reached %d of 5 conversations", len(seen))
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=x", "offset=-1"} {
		if code, _ := alice.do("GET", "/api/conversations?"+q, nil); code != http.StatusBadRequest {
			t.Errorf("%s: got %d", q, code)
		}
	}
	if code, out := alice.do("GET", "/api/conversations/"+last, nil); code != http.StatusOK || out["conversation"].(obj)["title"] != "chat 4" {
		t.Errorf("lookup got %d %v", code, out)
	}
	if code, _ := bob.do("GET", "/api/conversations/"+last, nil); code != http.StatusNotFound {
		t.Errorf("bob read alice's conversation: %d", code)
	}
}

func TestAPI_TextLimitsAndUnstorableText(t *testing.T) {
	alice := register(t, newTestServer(t, openTestDB(t)).URL, "alice@x.io")
	_, branch := alice.newConversation("t")
	messages := "/api/branches/" + branch + "/messages"

	// 100 KiB of quotes doubles in size as JSON. It is within the content limit and must round-trip.
	quotes := strings.Repeat(`"`, 100<<10)
	if code, out := alice.do("POST", messages, obj{"content": quotes}); code != http.StatusCreated || out["message"].(obj)["content"] != quotes {
		t.Errorf("escaped content got %d", code)
	}
	if code, _ := alice.do("POST", messages, obj{"content": strings.Repeat("a", 129<<10)}); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized content got %d", code)
	}

	long := strings.Repeat("t", maxTitleRunes+1)
	for name, tc := range map[string]struct {
		method, path string
		body         any
	}{
		"nul in message":  {"POST", messages, obj{"content": "a\x00b"}},
		"nul in title":    {"POST", "/api/conversations", obj{"title": "a\x00b"}},
		"nul in settings": {"PUT", "/api/settings", obj{"preferences": obj{"theme": "a\x00b"}}},
		"nul in search":   {"GET", "/api/search?q=a%00b", nil},
		"nul in filter":   {"GET", "/api/conversations?q=a%00b", nil},
		"long title":      {"POST", "/api/conversations", obj{"title": long}},
		"long fork name":  {"POST", "/api/branches/" + branch + "/fork", obj{"message_id": uuid.NewString(), "name": long}},
	} {
		if code, out := alice.do(tc.method, tc.path, tc.body); code != http.StatusBadRequest {
			t.Errorf("%s: got %d %v, want 400", name, code, out)
		}
	}
}

func TestAPI_DeletingAConversationDeletesItsImages(t *testing.T) {
	alice := register(t, newTestServer(t, openTestDB(t)).URL, "alice@x.io")
	upload := func() string {
		_, up := alice.do("POST", "/api/uploads", obj{"data": base64.StdEncoding.EncodeToString(pngHeader)})
		return up["url"].(string)
	}
	private, reused, unrelated := upload(), upload(), upload()
	first, firstBranch := alice.newConversation("first")
	_, secondBranch := alice.newConversation("second")
	alice.do("POST", "/api/branches/"+firstBranch+"/messages", obj{"content": "![a](" + private + ") ![b](" + reused + ")"})
	alice.do("POST", "/api/branches/"+secondBranch+"/messages", obj{"content": "![b](" + reused + ")"})

	if code, _ := alice.do("DELETE", "/api/conversations/"+first, nil); code != http.StatusOK {
		t.Fatalf("delete got %d", code)
	}
	for name, tc := range map[string]struct {
		url  string
		want int
	}{"only used there": {private, 404}, "used elsewhere": {reused, 200}, "never sent": {unrelated, 200}} {
		if code, _, _ := alice.raw("GET", tc.url, nil); code != tc.want {
			t.Errorf("image %s: got %d, want %d", name, code, tc.want)
		}
	}
}

func TestAPI_PasswordResetRevokesSessionsAndOtherLinks(t *testing.T) {
	db := openTestDB(t)
	ts := newTestServer(t, db)
	alice := register(t, ts.URL, "alice@x.io")
	ctx := context.Background()
	user, err := db.GetUserByEmail(ctx, "alice@x.io")
	if err != nil {
		t.Fatal(err)
	}
	var links []string
	for range 2 {
		plain, hash, err := auth.GenerateToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CreatePasswordReset(ctx, hash, user.ID, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		links = append(links, plain)
	}
	anon := newClient(t, ts.URL)
	reset := func(token, password string) int {
		code, _ := anon.do("POST", "/api/auth/reset-password", obj{"token": token, "new_password": password})
		return code
	}
	if code := reset(links[0], "new-password"); code != http.StatusOK {
		t.Fatalf("reset got %d", code)
	}
	if code := reset(links[0], "attacker-pass"); code != http.StatusBadRequest {
		t.Errorf("used link got %d", code)
	}
	if code := reset(links[1], "attacker-pass"); code != http.StatusBadRequest {
		t.Errorf("an older link can still change the password: %d", code)
	}
	if code, _ := alice.do("GET", "/api/auth/me", nil); code != http.StatusUnauthorized {
		t.Errorf("old session still valid: %d", code)
	}
	if code, _ := anon.do("POST", "/api/auth/login", obj{"email": "alice@x.io", "password": "new-password"}); code != http.StatusOK {
		t.Errorf("login with the new password got %d", code)
	}
}

func TestStore_ConcurrentSettingsSavesDoNotDeadlock(t *testing.T) {
	db := openTestDB(t)
	alice := register(t, newTestServer(t, db).URL, "alice@x.io")
	user, err := db.GetUserByEmail(context.Background(), "alice@x.io")
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]json.RawMessage{"preferences": json.RawMessage(`{}`), "profile": json.RawMessage(`{}`)}
	errs := make(chan error, 200)
	for range cap(errs) {
		go func() { errs <- db.PutSettings(context.Background(), user.ID, docs) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := alice.do("GET", "/api/settings", nil); code != http.StatusOK {
		t.Errorf("settings got %d", code)
	}
}

func TestImages_PhotoIsPassedToTheEngineToEdit(t *testing.T) {
	var got image.Request
	c := newImageServer(t, engineFunc(func(r image.Request) ([]byte, error) { got = r; return pngHeader, nil }))
	photo := base64.StdEncoding.EncodeToString(pngHeader)
	code, _, body := c.raw("POST", "/api/images/generations", mustJSON(t, obj{"prompt": "make it blue", "image": photo, "width": 576, "height": 768}))
	if code != http.StatusOK || !bytes.Equal(got.Source, pngHeader) || got.Width != 576 || got.Height != 768 {
		t.Fatalf("got %d %s: source %d bytes, %dx%d", code, body, len(got.Source), got.Width, got.Height)
	}
	for name, bad := range map[string]string{"not base64": "%%%", "not a photo": base64.StdEncoding.EncodeToString([]byte("<svg></svg>"))} {
		got = image.Request{}
		code, _, _ := c.raw("POST", "/api/images/generations", mustJSON(t, obj{"prompt": "x", "image": bad}))
		if code < 400 || code >= 500 || got.Prompt != "" {
			t.Errorf("%s: got %d, engine called: %v", name, code, got.Prompt != "")
		}
	}
}

// videoFunc is an image engine that can also make video.
type videoFunc struct {
	engineFunc
	clip func(context.Context, string) ([]byte, error)
}

func (videoFunc) CanVideo(context.Context) bool { return true }
func (v videoFunc) Video(ctx context.Context, prompt string, _ func(image.Progress)) ([]byte, error) {
	return v.clip(ctx, prompt)
}
func (videoFunc) GIFs(context.Context, []string, func(image.Progress), func(int, []byte) error) error {
	return image.ErrNoVideo
}

// A clip is stored for its owner, sent in ranges and never shown to another account.
func TestAPI_VideoIsStoredForItsOwner(t *testing.T) {
	was := lineKeepAlive
	lineKeepAlive = time.Millisecond
	t.Cleanup(func() { lineKeepAlive = was })
	webm := []byte("\x1aE\xdf\xa3 clip")
	engine := videoFunc{clip: func(context.Context, string) ([]byte, error) {
		time.Sleep(20 * time.Millisecond) // long enough for keep-alive newlines before the result
		return webm, nil
	}}
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128)
	srv := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{}).WithPersistence(openTestDB(t), redisx.New("", ""), nil).WithImages(engine)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	alice, bob := register(t, ts.URL, "alice@x.io"), register(t, ts.URL, "bob@x.io")

	code, _, body := alice.raw("POST", "/api/videos/generations", mustJSON(t, obj{"prompt": "a fox"}))
	var out struct{ URL, Error string }
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK || out.URL == "" || body[0] != '\n' {
		t.Fatalf("got %d %q %v", code, body, err)
	}
	if code, ct, got := alice.raw("GET", out.URL, nil); code != http.StatusOK || ct != "video/webm" || !bytes.Equal(got, webm) {
		t.Errorf("owner got %d %q %d bytes", code, ct, len(got))
	}
	if code, _, _ := bob.raw("GET", out.URL, nil); code != http.StatusNotFound {
		t.Errorf("another account got %d", code)
	}
}
