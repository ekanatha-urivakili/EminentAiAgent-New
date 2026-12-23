// Package buffertest is a stand-in for Buffer: OAuth with PKCE, the MCP server and the upload service. Its
// replies have the shapes of the real service, recorded in December 2026.
package buffertest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Fake records what a client did. Read its fields only after the requests have ended.
type Fake struct {
	URL string

	mu        sync.Mutex
	challenge string // of the last authorization
	refreshes int

	ExpiresIn  int    // of new tokens, in seconds
	UploadHost string // answered for uploads instead of its own address
	Refuse     string // error text of create_post
	Revoked    bool   // the user removed the app in Buffer
	Kind       string // type of the Instagram channel
	Uploads    [][]byte
	Posts      []map[string]any
	Sessions   int
}

// Start runs a fake with one Instagram, one LinkedIn and one disconnected channel.
func Start(t *testing.T) *Fake {
	t.Helper()
	f := &Fake{ExpiresIn: 3600, Kind: "business"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reg", f.register)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("POST /mcp", f.mcp)
	mux.HandleFunc("PUT /uploads/{id}", f.upload)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	f.URL = ts.URL
	return f
}

// Approve does what the user does on the consent page. It returns the code and the state of the redirect.
func (f *Fake) Approve(t *testing.T, authorize string) (code, state string) {
	t.Helper()
	u, err := url.Parse(authorize)
	q := u.Query()
	if err != nil || q.Get("client_id") != "client-1" || q.Get("code_challenge_method") != "S256" || q.Get("resource") != f.URL+"/mcp" {
		t.Fatalf("unexpected authorization request %s %v", authorize, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.challenge = q.Get("code_challenge")
	return "code-1", q.Get("state")
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *Fake) register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Redirects []string `json:"redirect_uris"`
		Auth      string   `json:"token_endpoint_auth_method"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Redirects) != 1 || !strings.HasSuffix(body.Redirects[0], "/connect/buffer") || body.Auth != "none" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_client_metadata"})
		return
	}
	reply(w, http.StatusCreated, map[string]string{"client_id": "client-1"})
}

func (f *Fake) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	valid := false
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		valid = r.PostFormValue("code") == "code-1" && base64.RawURLEncoding.EncodeToString(sum[:]) == f.challenge
		f.challenge = "used"
	case "refresh_token": // each refresh token works once
		if valid = r.PostFormValue("refresh_token") == fmt.Sprintf("refresh-%d", f.refreshes); valid {
			f.refreshes++
		}
	}
	if !valid {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"access_token": fmt.Sprintf("access-%d", f.refreshes), "refresh_token": fmt.Sprintf("refresh-%d", f.refreshes),
		"token_type": "Bearer", "expires_in": f.ExpiresIn,
	})
}

func (f *Fake) mcp(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Revoked || r.Header.Get("Authorization") != fmt.Sprintf("Bearer access-%d", f.refreshes) {
		reply(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized", "httpCode": 401})
		return
	}
	var req struct {
		ID     *int64 `json:"id"`
		Method string `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		reply(w, http.StatusBadRequest, nil)
		return
	}
	if req.Method == "initialize" {
		f.Sessions++
		w.Header().Set("Mcp-Session-Id", "session-1")
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2025-06-18"}})
		return
	}
	if r.Header.Get("Mcp-Session-Id") != "session-1" || r.Header.Get("MCP-Protocol-Version") != "2025-06-18" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "no session"})
		return
	}
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, failed := f.tool(req.Params.Name, req.Params.Arguments)
	text, _ := json.Marshal(result)
	if failed != "" {
		text = []byte(failed)
	}
	answer, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
		"isError": failed != "", "content": []map[string]string{{"type": "text", "text": string(text)}, {"type": "text", "text": `{"rateLimit":[]}`}},
	}})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\nevent: message\ndata: %s\n\n", answer)
}

func (f *Fake) tool(name string, args map[string]any) (result any, failed string) {
	switch name {
	case "get_account":
		return map[string]any{"organizations": []any{map[string]any{"organizationId": "org-1", "name": "My organization"}}}, ""
	case "list_channels":
		return []any{
			map[string]any{"id": "ig", "name": "me", "displayName": "My Instagram", "service": "instagram", "type": f.Kind},
			map[string]any{"id": "li", "name": "My LinkedIn", "service": "linkedin", "type": "profile"},
			map[string]any{"id": "old", "name": "Gone", "service": "twitter", "type": "profile", "isDisconnected": true},
		}, ""
	case "upload_asset":
		host := f.URL
		if f.UploadHost != "" {
			host = f.UploadHost
		}
		id := fmt.Sprintf("asset-%d", len(f.Uploads)+1)
		return map[string]any{"id": id, "status": "processing", "upload": map[string]any{"method": "PUT", "url": host + "/uploads/" + id + "?token=secret"}}, ""
	case "list_assets":
		assets := []any{}
		for _, id := range args["ids"].([]any) {
			assets = append(assets, map[string]any{"id": id, "type": "image", "status": "ready"})
		}
		return map[string]any{"assets": assets}, ""
	case "create_post":
		if f.Refuse != "" {
			return nil, f.Refuse
		}
		f.Posts = append(f.Posts, args)
		return map[string]any{"id": "post-1"}, ""
	}
	return nil, "unknown tool"
}

func (f *Fake) upload(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil || r.Header.Get("Authorization") != "" { // the token is only for the MCP server
		reply(w, http.StatusBadRequest, nil)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Uploads = append(f.Uploads, slices.Clone(raw))
	reply(w, http.StatusOK, map[string]string{"status": "ready"})
}
