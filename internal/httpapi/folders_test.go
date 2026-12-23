package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/workspace"
)

// agentScript gives the agents their next steps.
type agentScript struct {
	mu    sync.Mutex
	steps []ollama.Message
}

func (a *agentScript) set(steps ...ollama.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.steps = steps
}
func (a *agentScript) ContextLength(context.Context, string) (int, error) { return 4096, nil }
func (a *agentScript) ChatStream(_ context.Context, _ ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.steps) == 0 {
		return errors.New("no more steps")
	}
	next := a.steps[0]
	a.steps = a.steps[1:]
	return emit(ollama.ChatChunk{Message: next, Done: true, EvalCount: 1})
}

func useTool(tool, args string) ollama.Message {
	return ollama.Message{ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: tool, Arguments: json.RawMessage(args)}}}}
}

// newFolderServer has a runner on a real socket. stop turns the runner off.
func newFolderServer(t *testing.T, db *store.DB, hostRoot string) (url, dir string, script *agentScript, stop func()) {
	t.Helper()
	dir = t.TempDir()
	sb, err := workspace.NewSandbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sb.Close() })
	sockDir, err := os.MkdirTemp("", "ws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	ln, err := net.Listen("unix", filepath.Join(sockDir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	runner := &http.Server{Handler: workspace.NewHandler(sb)}
	go func() { _ = runner.Serve(ln) }()
	t.Cleanup(func() { _ = runner.Close() })

	cfg := config.Load()
	cfg.WorkspaceRoot = hostRoot
	script = &agentScript{}
	ctrl := admission.NewController(4)
	folders := workspace.NewClient(ln.Addr().String())
	runs := agents.NewManager(script, "test", ctrl, folders, nil, nil)
	t.Cleanup(runs.Shutdown)
	mgr := chat.NewManager(stubStreamer{delay: time.Millisecond}, ctrl, time.Minute, 128)
	ts := httptest.NewServer(NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil).WithAgents(runs, folders))
	t.Cleanup(ts.Close)
	return ts.URL, dir, script, func() { _ = runner.Close() }
}

func waitRun(t *testing.T, c *client, id any, states ...string) obj {
	t.Helper()
	var run obj
	for range 500 {
		_, run = c.do("GET", "/api/agent/runs/"+id.(string), nil)
		for _, s := range states {
			if run["state"] == s {
				return run
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the run did not reach %v: %v", states, run)
	return nil
}

func TestFolders_PermissionIsAskedForAndEnforced(t *testing.T) {
	db := openTestDB(t)
	url, dir, script, stop := newFolderServer(t, db, "/Users/me/Projects")
	for name, content := range map[string]string{"shop/main.go": "package shop", "diary/today.txt": "private words"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	admin := register(t, url, "admin@work.io") // the first account is the admin
	other := register(t, url, "other@work.io")

	code, info := admin.do("GET", "/api/workspace", nil)
	if code != 200 || info["status"] != "ready" || info["root"] != "/Users/me/Projects" || info["can_manage"] != true || len(info["folders"].([]any)) != 0 {
		t.Fatalf("workspace: %d %v", code, info)
	}
	// Nothing is open before it was allowed, not even to the admin.
	code, out := admin.do("POST", "/api/agent/runs", obj{"agent": "explorer", "goal": "look"})
	if code != http.StatusBadRequest || out["code"] != "folder_required" {
		t.Fatalf("run without a folder: %d %v", code, out)
	}

	code, out = admin.do("GET", "/api/workspace/browse", nil)
	if code != 200 || len(out["folders"].([]any)) != 2 {
		t.Fatalf("browse: %d %v", code, out)
	}
	for path, want := range map[string]int{"../": 403, "missing": 404, "": 400} {
		if code, out := admin.do("POST", "/api/workspace/folders", obj{"path": path, "access": "read"}); code != want {
			t.Errorf("allow %q: %d %v, want %d", path, code, out, want)
		}
	}
	if code, _ := admin.do("POST", "/api/workspace/folders", obj{"path": "shop", "access": "all"}); code != 400 {
		t.Errorf("unknown access: %d", code)
	}
	code, out = admin.do("POST", "/api/workspace/folders", obj{"path": "./shop/", "access": "read"})
	if code != 201 {
		t.Fatalf("allow: %d %v", code, out)
	}
	folder := out["folder"].(obj)
	id := folder["id"].(string)
	if folder["path"] != "shop" || folder["name"] != "shop" || folder["access"] != "read" {
		t.Fatalf("folder: %v", folder)
	}

	// Another account sees and changes nothing.
	if _, info := other.do("GET", "/api/workspace", nil); info["can_manage"] != false || info["root"] != "" || len(info["folders"].([]any)) != 0 {
		t.Errorf("another account sees %v", info)
	}
	for _, c := range []struct {
		method, path string
		body         obj
		want         int
	}{
		{"GET", "/api/workspace/browse", nil, 403},
		{"POST", "/api/workspace/folders", obj{"path": "shop", "access": "write"}, 403},
		{"PATCH", "/api/workspace/folders/" + id, obj{"access": "write"}, 403},
		{"DELETE", "/api/workspace/folders/" + id, nil, 404},
		{"POST", "/api/agent/runs", obj{"agent": "explorer", "goal": "look", "folder": id}, 404},
	} {
		if code, out := other.do(c.method, c.path, c.body); code != c.want {
			t.Errorf("%s %s from another account: %d %v, want %d", c.method, c.path, code, out, c.want)
		}
	}

	// An agent reads in the folder, and not next to it.
	script.set(useTool("read_file", `{"path":"main.go"}`), useTool("read_file", `{"path":"../diary/today.txt"}`), ollama.Message{Content: "done"})
	code, run := admin.do("POST", "/api/agent/runs", obj{"agent": "explorer", "goal": "look", "folder": id})
	if code != http.StatusAccepted || run["folder"] != "shop" {
		t.Fatalf("start: %d %v", code, run)
	}
	steps := waitRun(t, admin, run["id"], "done")["steps"].([]any)
	if first, second := steps[0].(obj)["result"].(string), steps[1].(obj)["result"].(string); !strings.Contains(first, "package shop") || strings.Contains(second, "private words") {
		t.Fatalf("steps: %q, %q", first, second)
	}

	// Writing needs the folder's permission, and then still each approval.
	write := obj{"agent": "engineer", "goal": "change it", "folder": id}
	if code, out := admin.do("POST", "/api/agent/runs", write); code != http.StatusConflict || out["code"] != "read_only" {
		t.Fatalf("write in a read only folder: %d %v", code, out)
	}
	if code, out := admin.do("PATCH", "/api/workspace/folders/"+id, obj{"access": "write"}); code != 200 || out["folder"].(obj)["access"] != "write" {
		t.Fatalf("allow changes: %d %v", code, out)
	}
	approve := func(run obj) {
		t.Helper()
		p := run["pending_approval"].(obj)
		if code, out := admin.do("POST", "/api/agent/runs/"+run["id"].(string)+"/approvals/"+p["step_id"].(string), obj{"action_digest": p["action_digest"], "approved": true}); code != 200 {
			t.Fatalf("approve: %d %v", code, out)
		}
	}
	script.set(useTool("write_file", `{"path":"new.go","content":"package shop // new"}`), ollama.Message{Content: "done"})
	_, run = admin.do("POST", "/api/agent/runs", write)
	run = waitRun(t, admin, run["id"], "awaiting_approval")
	if _, err := os.Stat(filepath.Join(dir, "shop/new.go")); err == nil {
		t.Fatal("written before the approval")
	}
	notes := func() []any { return admin.must("GET", "/api/notifications", nil)["notifications"].([]any) }
	for deadline := time.Now().Add(5 * time.Second); len(notes()) == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if got := notes(); len(got) != 1 || got[0].(obj)["resource_id"] != run["id"] || !strings.Contains(got[0].(obj)["body"].(string), "write_file") || strings.Contains(got[0].(obj)["body"].(string), "package shop") {
		t.Errorf("notes about the approval: %v", got)
	}
	admin.must("PUT", "/api/settings", obj{"notifications": obj{"agent_approvals": false}})
	approve(run)
	waitRun(t, admin, run["id"], "done")
	if got, _ := os.ReadFile(filepath.Join(dir, "shop/new.go")); string(got) != "package shop // new" {
		t.Fatalf("written: %q", got)
	}

	// A permission that is taken back stops a run that already waits for its approval.
	script.set(useTool("write_file", `{"path":"late.go","content":"x"}`), ollama.Message{Content: "done"})
	_, run = admin.do("POST", "/api/agent/runs", write)
	run = waitRun(t, admin, run["id"], "awaiting_approval")
	if code, _ := admin.do("PATCH", "/api/workspace/folders/"+id, obj{"access": "read"}); code != 200 {
		t.Fatal("could not make it read only")
	}
	approve(run)
	waitRun(t, admin, run["id"], "done", "halted")
	if got := notes(); len(got) != 1 {
		t.Errorf("a note although they are switched off: %v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "shop/late.go")); err == nil {
		t.Fatal("written after the folder became read only")
	}

	// Without the runner the page and a new run say so, and the permission can still be removed.
	stop()
	if _, info := admin.do("GET", "/api/workspace", nil); info["status"] != "offline" || !strings.Contains(info["detail"].(string), ".start.sh") {
		t.Errorf("offline: %v", info)
	}
	if code, out := admin.do("POST", "/api/agent/runs", obj{"agent": "explorer", "goal": "look", "folder": id}); code != 503 || out["code"] != "workspace_offline" {
		t.Errorf("run without the runner: %d %v", code, out)
	}
	if code, _ := admin.do("DELETE", "/api/workspace/folders/"+id, nil); code != 200 {
		t.Errorf("remove: %d", code)
	}
}

// The same relative path is another folder after WORKSPACE_ROOT changed, so the permission must not move along.
func TestFolders_PermissionDoesNotFollowToAnotherRoot(t *testing.T) {
	db := openTestDB(t)
	url, _, _, _ := newFolderServer(t, db, "/Users/me/one-project")
	c := register(t, url, "admin@work.io")
	code, out := c.do("POST", "/api/workspace/folders", obj{"path": ".", "access": "write"})
	if code != 201 || out["folder"].(obj)["name"] != "one-project" {
		t.Fatalf("allow: %d %v", code, out)
	}
	id := out["folder"].(obj)["id"]

	url, _, _, _ = newFolderServer(t, db, "/Users/me")
	c = newClient(t, url)
	if code, out := c.do("POST", "/api/auth/login", obj{"email": "admin@work.io", "password": "password1"}); code != 200 {
		t.Fatalf("login: %d %v", code, out)
	}
	if _, info := c.do("GET", "/api/workspace", nil); len(info["folders"].([]any)) != 0 {
		t.Errorf("the permission moved to another folder: %v", info)
	}
	if code, _ := c.do("POST", "/api/agent/runs", obj{"agent": "engineer", "goal": "x", "folder": id}); code != 404 {
		t.Errorf("run with the old permission: %d", code)
	}
}

func TestFolders_WithoutARunner(t *testing.T) {
	c := register(t, newTestServer(t, openTestDB(t)).URL, "admin@work.io")
	if code, info := c.do("GET", "/api/workspace", nil); code != 200 || info["status"] != "off" {
		t.Errorf("workspace: %d %v", code, info)
	}
	if code, out := c.do("GET", "/api/workspace/browse", nil); code != 503 || out["code"] != "workspace_off" {
		t.Errorf("browse: %d %v", code, out)
	}
}
