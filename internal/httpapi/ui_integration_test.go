package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// raw performs a request and returns the status, content type and body, for non-JSON responses.
func (c *client) raw(method, path string, body []byte) (int, string, []byte) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(string(body)))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), data
}

// TestUI_AccountEndpoints walks the web UI's account-scoped routes and checks that one account can
// never read or change another account's data.
func TestUI_AccountEndpoints(t *testing.T) {
	db := openTestDB(t)
	ts := newTestServer(t, db)
	alice, bob, anon := newClient(t, ts.URL), newClient(t, ts.URL), newClient(t, ts.URL)
	for _, c := range []struct {
		c     *client
		email string
	}{{alice, "alice@x.io"}, {bob, "bob@x.io"}} {
		if code, u := c.c.do("POST", "/api/auth/register", obj{"email": c.email, "password": "password1"}); code != http.StatusCreated {
			t.Fatalf("register %s: %d %v", c.email, code, u)
		}
	}

	// Anonymous callers get 401 on every account route.
	if code, _, _ := anon.raw("GET", "/api/settings", nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous settings got %d", code)
	}

	// ---- settings ----
	if code, _ := alice.do("PUT", "/api/settings", obj{
		"preferences": obj{"theme": "midnight", "accent": "violet"},
		"profile":     obj{"display_name": "Alice"},
	}); code != http.StatusOK {
		t.Fatalf("save settings got %d", code)
	}
	for name, body := range map[string]obj{
		"unknown document": {"secrets": obj{"k": "v"}},
		"non-object":       {"profile": "Alice"},
		"long name":        {"profile": obj{"display_name": strings.Repeat("n", 81)}},
		"oversized":        {"preferences": obj{"blob": strings.Repeat("x", 9<<10)}},
		"empty":            {},
	} {
		if code, _ := alice.do("PUT", "/api/settings", body); code != http.StatusBadRequest {
			t.Errorf("settings %s: got %d, want 400", name, code)
		}
	}
	if _, out := alice.do("GET", "/api/settings", nil); !strings.Contains(string(mustJSON(t, out)), `"midnight"`) {
		t.Errorf("settings did not round-trip: %v", out)
	}
	if _, out := bob.do("GET", "/api/settings", nil); strings.Contains(string(mustJSON(t, out)), "Alice") {
		t.Errorf("bob can see alice's profile: %v", out)
	}

	// ---- conversation and messages ----
	_, created := alice.do("POST", "/api/conversations", obj{"title": "Trip plan"})
	conv := created["conversation"].(map[string]any)
	branch := created["branch"].(map[string]any)["id"].(string)
	convID := conv["id"].(string)

	_, userMsg := alice.do("POST", "/api/branches/"+branch+"/messages", obj{"role": "user", "content": "hello"})
	rev := int64(userMsg["revision"].(float64))
	_, asst := alice.do("POST", "/api/branches/"+branch+"/messages", obj{"role": "assistant", "content": "hi there", "expected_revision": rev})
	assistantID := asst["message"].(map[string]any)["id"].(string)

	if code, out := alice.do("PUT", "/api/messages/"+assistantID+"/feedback", obj{"value": 1}); code != http.StatusOK || out["feedback"] != float64(1) {
		t.Fatalf("like got %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/messages/"+assistantID+"/feedback", obj{"value": -1}); code != http.StatusNotFound {
		t.Errorf("bob rated alice's message: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/messages/"+assistantID+"/feedback", obj{"value": 2}); code != http.StatusBadRequest {
		t.Errorf("out-of-range feedback got %d", code)
	}
	_, history := alice.do("GET", "/api/branches/"+branch+"/messages", nil)
	msgs := history["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["feedback"] != float64(1) {
		t.Errorf("feedback not returned with history: %v", last)
	}
	if code, _ := alice.do("PUT", "/api/messages/"+assistantID+"/feedback", obj{"value": 0}); code != http.StatusOK {
		t.Errorf("clearing feedback got %d", code)
	}

	if code, _ := alice.do("PATCH", "/api/conversations/"+convID, obj{"title": "  Renamed  "}); code != http.StatusOK {
		t.Errorf("rename got %d", code)
	}
	if _, out := alice.do("GET", "/api/conversations", nil); !strings.Contains(string(mustJSON(t, out)), `"Renamed"`) {
		t.Errorf("rename not persisted: %v", out)
	}
	if code, _ := alice.do("PATCH", "/api/conversations/"+convID, obj{"title": "   "}); code != http.StatusBadRequest {
		t.Errorf("blank title got %d", code)
	}
	if code, _ := bob.do("PATCH", "/api/conversations/"+convID, obj{"archived": true}); code != http.StatusNotFound {
		t.Errorf("bob archived alice's conversation: %d", code)
	}
	if code, _ := alice.do("PATCH", "/api/conversations/"+convID, obj{"active_branch_id": uuid.NewString()}); code != http.StatusNotFound {
		t.Errorf("foreign branch switch got %d", code)
	}

	// ---- uploads ----
	png := base64.StdEncoding.EncodeToString(pngHeader)
	code, _, _ := alice.raw("POST", "/api/uploads", mustJSON(t, obj{"data": "data:image/png;base64," + png}))
	if code != http.StatusCreated {
		t.Fatalf("upload got %d", code)
	}
	_, up := alice.do("POST", "/api/uploads", obj{"data": png})
	upID := up["id"].(string)
	if up["media_type"] != "image/png" {
		t.Fatalf("sniffed type %v", up["media_type"])
	}
	if code, _ := alice.do("POST", "/api/uploads", obj{"data": base64.StdEncoding.EncodeToString([]byte("<svg><script>x</script></svg>"))}); code != http.StatusUnsupportedMediaType {
		t.Errorf("svg upload got %d, want 415", code)
	}
	if code, ct, body := alice.raw("GET", "/api/uploads/"+upID, nil); code != http.StatusOK || ct != "image/png" || len(body) != len(pngHeader) {
		t.Errorf("owner fetch: %d %q %d bytes", code, ct, len(body))
	}
	if code, _, _ := bob.raw("GET", "/api/uploads/"+upID, nil); code != http.StatusNotFound {
		t.Errorf("bob fetched alice's upload: %d", code)
	}

	// Alice's image in her own conversation, then bob references it in a conversation of his own.
	imgRef := "![photo](/api/uploads/" + upID + ")"
	alice.do("POST", "/api/branches/"+branch+"/messages", obj{"role": "user", "content": imgRef, "expected_revision": rev + 1})

	// ---- sharing ----
	if code, _ := alice.do("POST", "/api/conversations/"+convID+"/share", nil); code != http.StatusCreated {
		t.Fatalf("share got %d", code)
	}
	_, shared := alice.do("POST", "/api/conversations/"+convID+"/share", nil)
	token := shared["token"].(string)
	if code, _ := bob.do("POST", "/api/conversations/"+convID+"/share", nil); code != http.StatusNotFound {
		t.Errorf("bob shared alice's conversation: %d", code)
	}
	if _, st := alice.do("GET", "/api/conversations/"+convID+"/share", nil); st["shared"] != true {
		t.Errorf("share status %v", st)
	}

	// Anyone with the token can read it, without an account.
	code, ct, body := anon.raw("GET", "/api/shared/"+token, nil)
	if code != http.StatusOK || !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("public read got %d %q", code, ct)
	}
	if strings.Contains(string(body), "/api/uploads/") || strings.Contains(string(body), convID) || strings.Contains(string(body), "alice@x.io") {
		t.Errorf("share leaks owner or id details: %s", body)
	}
	if !strings.Contains(string(body), "/api/shared/"+token+"/uploads/"+upID) {
		t.Errorf("image not rewritten to the share route: %s", body)
	}
	if code, ct, img := anon.raw("GET", "/api/shared/"+token+"/uploads/"+upID, nil); code != http.StatusOK || ct != "image/png" || len(img) == 0 {
		t.Errorf("shared image got %d %q", code, ct)
	}
	if code, _, _ := anon.raw("GET", "/api/shared/nope/uploads/"+upID, nil); code != http.StatusNotFound {
		t.Errorf("unknown token image got %d", code)
	}

	// Bob's own conversation references alice's upload id. The share must not serve it.
	_, bobConv := bob.do("POST", "/api/conversations", obj{"title": "mine"})
	bobBranch := bobConv["branch"].(map[string]any)["id"].(string)
	bob.do("POST", "/api/branches/"+bobBranch+"/messages", obj{"role": "user", "content": "![x](/api/uploads/" + upID + ")"})
	_, bobShare := bob.do("POST", "/api/conversations/"+bobConv["conversation"].(map[string]any)["id"].(string)+"/share", nil)
	if code, _, _ := anon.raw("GET", "/api/shared/"+bobShare["token"].(string)+"/uploads/"+upID, nil); code != http.StatusNotFound {
		t.Errorf("foreign upload served through a share: %d", code)
	}

	// Re-sharing rotates the token, so the old link stops working.
	_, rotated := alice.do("POST", "/api/conversations/"+convID+"/share", nil)
	if code, _, _ := anon.raw("GET", "/api/shared/"+token, nil); code != http.StatusNotFound {
		t.Errorf("old token still live after rotation: %d", code)
	}
	if code, _, _ := anon.raw("GET", "/api/shared/"+rotated["token"].(string), nil); code != http.StatusOK {
		t.Errorf("new token not live: %d", code)
	}

	// Revoking closes the link.
	if code, _ := alice.do("DELETE", "/api/conversations/"+convID+"/share", nil); code != http.StatusOK {
		t.Errorf("revoke got %d", code)
	}
	if code, _, _ := anon.raw("GET", "/api/shared/"+rotated["token"].(string), nil); code != http.StatusNotFound {
		t.Errorf("revoked link still served: %d", code)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Deleting one message keeps the rest of the chat, removes its images and never touches another account.
func TestUI_DeleteOneMessage(t *testing.T) {
	ts := newTestServer(t, openTestDB(t))
	alice, bob := register(t, ts.URL, "alice@x.io"), register(t, ts.URL, "bob@x.io")
	_, branch := alice.newConversation("Trip")
	_, up := alice.do("POST", "/api/uploads", obj{"data": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngHeader)})
	imageURL := up["url"].(string)

	add := func(role, content string) string {
		t.Helper()
		code, out := alice.do("POST", "/api/branches/"+branch+"/messages", obj{"role": role, "content": content})
		if code != http.StatusCreated {
			t.Fatalf("append: %d %v", code, out)
		}
		return out["message"].(obj)["id"].(string)
	}
	thread := func() string {
		t.Helper()
		_, out := alice.do("GET", "/api/branches/"+branch+"/messages", nil)
		var texts []string
		for _, m := range out["messages"].([]any) {
			texts = append(texts, m.(obj)["content"].(string))
		}
		return strings.Join(texts, "|")
	}
	first := add("user", "one")
	middle := add("assistant", "![two]("+imageURL+")")
	last := add("user", "three")

	if code, _ := bob.do("DELETE", "/api/messages/"+middle, nil); code != http.StatusNotFound {
		t.Fatalf("bob deleted alice's message: %d", code)
	}
	for _, step := range []struct{ id, want string }{{middle, "one|three"}, {last, "one"}, {first, ""}} {
		if code, out := alice.do("DELETE", "/api/messages/"+step.id, nil); code != http.StatusOK {
			t.Fatalf("delete: %d %v", code, out)
		}
		if got := thread(); got != step.want {
			t.Fatalf("thread is %q, want %q", got, step.want)
		}
	}
	if code, _, _ := alice.raw("GET", imageURL, nil); code != http.StatusNotFound {
		t.Errorf("image of a deleted message is still served: %d", code)
	}
}
