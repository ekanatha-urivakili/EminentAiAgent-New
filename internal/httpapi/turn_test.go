package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
)

// fakeModel answers "reply N" and records every request. While hold is set, it streams "partial" and
// then waits for the context to end.
type fakeModel struct {
	mu   sync.Mutex
	reqs []ollama.ChatRequest
	hold bool
}

func (f *fakeModel) ChatStream(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	n, hold := len(f.reqs), f.hold
	f.mu.Unlock()
	if hold {
		_ = emit(ollama.ChatChunk{Message: ollama.Message{Content: "partial"}})
		<-ctx.Done()
		return ctx.Err()
	}
	_ = emit(ollama.ChatChunk{Message: ollama.Message{Thinking: "hmm"}})
	return emit(ollama.ChatChunk{Message: ollama.Message{Content: "reply " + string(rune('0'+n))}, Done: true, EvalCount: 3})
}
func (f *fakeModel) Health(context.Context) error { return nil }
func (f *fakeModel) ListModels(context.Context) ([]ollama.ModelInfo, error) {
	return []ollama.ModelInfo{{Name: "blind", Capabilities: []string{"completion"}}, {Name: "full", Capabilities: []string{"completion", "vision", "thinking"}}}, nil
}
func (f *fakeModel) setHold(on bool) { f.mu.Lock(); f.hold = on; f.mu.Unlock() }
func (f *fakeModel) last() ollama.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func newTurnServer(t *testing.T) (*client, *fakeModel, *store.DB, string) {
	t.Helper()
	db, model := openTestDB(t), &fakeModel{}
	ctrl := admission.NewController(8)
	mgr := chat.NewManager(model, ctrl, time.Minute, 128)
	ts := httptest.NewServer(NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, model).
		WithPersistence(db, redisx.New("", ""), nil))
	t.Cleanup(func() { // before the database closes
		mgr.Shutdown()
		_ = mgr.Drain(context.Background())
		ts.Close()
	})
	return register(t, ts.URL, "alice@x.io"), model, db, ts.URL
}

type fakeReader func(raw []byte) (docs.Result, error)

func (f fakeReader) Extract(_ context.Context, raw []byte) (docs.Result, error) { return f(raw) }

func (c *client) turn(branch string, body obj) obj {
	c.t.Helper()
	code, out := c.do("POST", "/api/branches/"+branch+"/generations", body)
	if code != http.StatusAccepted {
		c.t.Fatalf("turn: %d %v", code, out)
	}
	return out
}

// thread waits for the running reply, if any, and returns the saved branch.
func (c *client) thread(branch string) ([]obj, obj) {
	c.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		code, out := c.do("GET", "/api/branches/"+branch+"/messages", nil)
		if code != http.StatusOK {
			c.t.Fatalf("thread: %d %v", code, out)
		}
		if out["generation_id"] == nil {
			var msgs []obj
			for _, m := range out["messages"].([]any) {
				msgs = append(msgs, m.(obj))
			}
			return msgs, out
		}
		if time.Now().After(deadline) {
			c.t.Fatal("the reply never finished")
		}
	}
}

func contents(msgs []obj) string {
	var parts []string
	for _, m := range msgs {
		parts = append(parts, m["content"].(string))
	}
	return strings.Join(parts, " | ")
}

func TestTurn_ReplyIsSavedWithoutAnyClientListening(t *testing.T) {
	alice, model, _, _ := newTurnServer(t)
	conv, branch := alice.newConversation("")
	out := alice.turn(branch, obj{"content": "  What is Go?  ", "expected_revision": 1, "think": true, "model": "full"})
	if out["title"] != "What is Go?" {
		t.Errorf("auto title %v", out["title"])
	}
	msgs, thread := alice.thread(branch) // never opened the event stream
	if contents(msgs) != "What is Go? | reply 1" {
		t.Fatalf("saved %q", contents(msgs))
	}
	reply := msgs[1]
	if reply["thinking"] != "hmm" || reply["model"] != "full" || reply["status"] != "complete" || reply["output_tokens"] != float64(3) {
		t.Errorf("reply metadata %v", reply)
	}
	if thread["revision"] != float64(3) {
		t.Errorf("revision %v", thread["revision"])
	}
	if req := model.last(); req.Messages[0].Role != "system" || !*req.Think {
		t.Errorf("model request %+v", req)
	}
	if _, c := alice.do("GET", "/api/conversations/"+conv, nil); c["conversation"].(obj)["generating"] != false {
		t.Error("still marked as generating")
	}
	// A title the user chose is never replaced.
	named, namedBranch := alice.newConversation("Mine")
	alice.turn(namedBranch, obj{"content": "hello"})
	alice.thread(namedBranch)
	if _, c := alice.do("GET", "/api/conversations/"+named, nil); c["conversation"].(obj)["title"] != "Mine" {
		t.Error("a chosen title was replaced")
	}
}

func TestTurn_EditAndRegenerateKeepAlternatives(t *testing.T) {
	alice, model, _, _ := newTurnServer(t)
	_, branch := alice.newConversation("t")
	alice.turn(branch, obj{"content": "first"})
	msgs, _ := alice.thread(branch)
	question, reply := msgs[0]["id"].(string), msgs[1]["id"].(string)
	alice.turn(branch, obj{"content": "follow-up"})
	alice.thread(branch)

	// Regenerate the first answer: the replaced one must not be in the prompt.
	if code, out := alice.do("POST", "/api/messages/"+reply+"/regenerate", obj{"branch_id": branch}); code != http.StatusAccepted {
		t.Fatalf("regenerate %d %v", code, out)
	}
	msgs, _ = alice.thread(branch)
	if contents(msgs) != "first | reply 3" || len(msgs[1]["siblings"].([]any)) != 2 {
		t.Fatalf("after regenerate: %q %v", contents(msgs), msgs[1]["siblings"])
	}
	if req := model.last(); len(req.Messages) != 2 {
		t.Errorf("the replaced reply leaked into the prompt: %+v", req.Messages)
	}

	// Edit the first question.
	alice.turn(branch, obj{"content": "first, edited", "replace_message_id": question})
	msgs, _ = alice.thread(branch)
	if contents(msgs) != "first, edited | reply 4" || len(msgs[0]["siblings"].([]any)) != 2 {
		t.Fatalf("after edit: %q", contents(msgs))
	}

	// Going back to the original reply restores everything that followed it.
	code, out := alice.do("POST", "/api/branches/"+branch+"/select", obj{"message_id": reply})
	if code != http.StatusOK || len(out["messages"].([]any)) != 4 {
		t.Fatalf("select %d %v", code, out)
	}
	if code, _ := alice.do("POST", "/api/branches/"+branch+"/select", obj{"message_id": uuid.NewString()}); code != http.StatusNotFound {
		t.Errorf("unknown alternative got %d", code)
	}
	if code, _ := alice.do("POST", "/api/branches/"+branch+"/generations", obj{"content": "x", "replace_message_id": reply}); code != http.StatusBadRequest {
		t.Errorf("editing a reply got %d", code)
	}
}

func TestTurn_OneWriterStopAndIdempotency(t *testing.T) {
	alice, model, _, base := newTurnServer(t)
	model.setHold(true)
	_, branch := alice.newConversation("t")
	path := "/api/branches/" + branch + "/generations"

	// Many tabs sending at once: exactly one wins and the rest are told the chat is busy.
	var mu sync.Mutex
	var wg sync.WaitGroup
	codes, id := map[int]int{}, ""
	for range 8 {
		wg.Go(func() {
			code, out := alice.do("POST", path, obj{"content": "hi"})
			mu.Lock()
			defer mu.Unlock()
			codes[code]++
			if code == http.StatusAccepted {
				id = out["id"].(string)
			}
		})
	}
	wg.Wait()
	if codes[http.StatusAccepted] != 1 || codes[http.StatusConflict] != 7 {
		t.Fatalf("status codes %v", codes)
	}
	if code, _ := alice.do("POST", "/api/branches/"+branch+"/messages", obj{"content": "x"}); code != http.StatusConflict {
		t.Errorf("append during a reply got %d", code)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, snap := alice.do("GET", "/api/generations/"+id+"/snapshot", nil); snap["content"] == "partial" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no partial text")
		}
	}
	if code, _ := alice.do("POST", "/api/generations/"+id+"/cancel", nil); code != http.StatusOK {
		t.Fatalf("cancel got %d", code)
	}
	msgs, _ := alice.thread(branch)
	if contents(msgs) != "hi | partial" || msgs[1]["status"] != "interrupted" {
		t.Errorf("after stop: %q %v", contents(msgs), msgs[1]["status"])
	}

	// A retried request joins its own generation; a different body with the same key is refused.
	model.setHold(false)
	send := func(content string) (int, obj) {
		req, _ := http.NewRequest("POST", base+path, strings.NewReader(`{"content":"`+content+`"}`))
		req.Header.Set("Idempotency-Key", "k1")
		resp, err := alice.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out := obj{}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	_, one := send("again")
	_, two := send("again")
	if one["id"] == nil || one["id"] != two["id"] {
		t.Errorf("a retry started a second reply: %v %v", one, two)
	}
	if code, _ := send("other"); code != http.StatusConflict {
		t.Errorf("reused key got %d", code)
	}
	if msgs, _ := alice.thread(branch); len(msgs) != 4 {
		t.Errorf("%d messages after a retried send", len(msgs))
	}
	if code, out := alice.do("POST", path, obj{"content": "x", "expected_revision": 1}); code != http.StatusConflict || out["code"] != "stale_revision" {
		t.Errorf("stale revision got %d %v", code, out)
	}
}

func TestTurn_RestartKeepsTheLastCheckpoint(t *testing.T) {
	alice, _, db, _ := newTurnServer(t)
	_, branch := alice.newConversation("t")
	ctx := context.Background()
	user, err := db.GetUserByEmail(ctx, "alice@x.io")
	if err != nil {
		t.Fatal(err)
	}
	// A turn that no process owns any more, as after a crash.
	turn, err := db.BeginTurn(ctx, user.ID, store.TurnInput{BranchID: uuid.MustParse(branch), Content: "q", IdempotencyKey: "k", RequestHash: []byte("h"), Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Checkpoint(ctx, turn.GenerationID, 5, "half an ans\x00wer", ""); err != nil {
		t.Fatal(err)
	}
	if err := db.Checkpoint(ctx, turn.GenerationID, 4, "older", ""); err != nil { // a late write must not win
		t.Fatal(err)
	}
	if n, err := db.RecoverInterrupted(ctx); err != nil || n != 1 {
		t.Fatalf("recovered %d %v", n, err)
	}
	msgs, _ := alice.thread(branch)
	if contents(msgs) != "q | half an answer" || msgs[1]["status"] != "interrupted" {
		t.Errorf("after restart: %q", contents(msgs))
	}
	if _, _, err := db.FinishTurn(ctx, turn.GenerationID, store.TurnResult{Status: "completed", Content: "late"}); err != store.ErrNotFound {
		t.Errorf("a finished turn was finished again: %v", err)
	}
	alice.turn(branch, obj{"content": "next"}) // the branch is usable again
	alice.thread(branch)
}

func TestTurn_FilesInstructionsAndCapabilities(t *testing.T) {
	alice, model, db, base := newTurnServer(t)
	bob := register(t, base, "bob@x.io")
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	code, file := alice.do("POST", "/api/files", obj{"name": `C:\tmp\notes.md`, "data": b64("the code word is heron")})
	if code != http.StatusCreated || file["name"] != "notes.md" {
		t.Fatalf("upload %d %v", code, file)
	}
	for name, tc := range map[string]struct {
		data string
		want int
	}{"binary": {b64("\x7fELF\x00\xff"), 415}, "old word": {b64("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), 415}, "no reader": {b64("%PDF-1.7\x00\xff"), 503}, "empty": {b64("  "), 400}, "not base64": {"***", 400}, "too large": {b64(strings.Repeat("a", maxFileBytes+1)), 413}} {
		if code, _ := alice.do("POST", "/api/files", obj{"name": "x", "data": tc.data}); code != tc.want {
			t.Errorf("%s: got %d, want %d", name, code, tc.want)
		}
	}
	filePath := "/api/files/" + file["id"].(string)
	if code, ct, body := alice.raw("GET", filePath, nil); code != 200 || !strings.HasPrefix(ct, "text/plain") || string(body) != "the code word is heron" {
		t.Errorf("owner read %d %q", code, ct)
	}
	if code, _, _ := bob.raw("GET", filePath, nil); code != http.StatusNotFound {
		t.Errorf("bob read alice's file: %d", code)
	}
	_, bobBranch := bob.newConversation("b")
	if code, _ := bob.do("POST", "/api/branches/"+bobBranch+"/generations", obj{"content": "read it", "file_ids": []any{file["id"]}}); code != http.StatusBadRequest {
		t.Errorf("bob attached alice's file: %d", code)
	}

	if code, _ := alice.do("PUT", "/api/settings", obj{"instructions": obj{"enabled": true, "about": "I teach", "style": "Use metric units"}}); code != http.StatusOK {
		t.Fatalf("save instructions %d", code)
	}
	if code, _ := alice.do("PUT", "/api/settings", obj{"instructions": obj{"enabled": true, "about": strings.Repeat("x", 1501), "style": ""}}); code != http.StatusBadRequest {
		t.Errorf("long instructions got %d", code)
	}
	conv, branch := alice.newConversation("a")
	alice.turn(branch, obj{"content": "word?", "file_ids": []any{file["id"]}, "model": "blind", "think": true})
	msgs, _ := alice.thread(branch)
	if files := msgs[0]["files"].([]any); files[0].(obj)["name"] != "notes.md" {
		t.Errorf("attachment missing from the thread: %v", msgs[0])
	}
	req := model.last()
	if !strings.Contains(req.Messages[0].Content, "Use metric units") || !strings.Contains(req.Messages[1].Content, "heron") {
		t.Errorf("prompt is missing instructions or the file: %+v", req.Messages)
	}
	if *req.Think {
		t.Error("thinking was requested from a model without it")
	}

	_, up := alice.do("POST", "/api/uploads", obj{"data": base64.StdEncoding.EncodeToString(pngHeader)})
	image := "![p](" + up["url"].(string) + ")"
	if code, _ := alice.do("POST", "/api/branches/"+branch+"/generations", obj{"content": image, "model": "blind"}); code != http.StatusBadRequest {
		t.Errorf("image for a model without vision got %d", code)
	}
	alice.turn(branch, obj{"content": image + " what is this?", "model": "full"})
	alice.thread(branch)
	req = model.last()
	if m := req.Messages[len(req.Messages)-1]; len(m.Images) != 1 || strings.Contains(m.Content, "/api/uploads/") {
		t.Errorf("image not sent to the model: %+v", m)
	} else if !strings.Contains(m.Content, "/generate-image") {
		t.Errorf("the model was not told how photos are changed: %q", m.Content)
	}
	if _, d := alice.do("GET", "/api/models", nil); d["photo_edit"].(obj)["match"] == "" {
		t.Error("the page did not get the photo edit rule")
	}

	// Deleting the chat deletes its document.
	if code, _ := alice.do("DELETE", "/api/conversations/"+conv, nil); code != http.StatusOK {
		t.Fatalf("delete %d", code)
	}
	if code, _, _ := alice.raw("GET", filePath, nil); code != http.StatusNotFound {
		t.Errorf("the document outlived its chat: %d", code)
	}
	if err := db.PurgeUnsentFiles(context.Background()); err != nil {
		t.Error(err)
	}
}

// The instructions of a project were saved and shown, but never sent to the model.
func TestTurn_FollowsTheInstructionsOfItsProject(t *testing.T) {
	alice, model, _, base := newTurnServer(t)
	bob := register(t, base, "bob@x.io")
	project := func(c *client, instructions string) string {
		t.Helper()
		code, out := c.do("POST", "/api/projects", obj{"name": "p", "instructions": instructions})
		if code != http.StatusCreated {
			t.Fatalf("project %d %v", code, out)
		}
		return out["project"].(obj)["id"].(string)
	}
	ask := func(branch string) string {
		t.Helper()
		alice.turn(branch, obj{"content": "hello"})
		alice.thread(branch)
		return model.last().Messages[0].Content
	}
	alice.do("PUT", "/api/settings", obj{"instructions": obj{"enabled": true, "about": "", "style": "Use metric units"}})
	id := project(alice, "Answer as a pirate")
	conv, branch := alice.newConversation("a")
	if got := ask(branch); strings.Contains(got, "pirate") {
		t.Errorf("a chat without a project got its instructions: %q", got)
	}
	if code, _ := alice.do("PATCH", "/api/conversations/"+conv, obj{"project_id": id}); code != http.StatusOK {
		t.Fatalf("move %d", code)
	}
	first := ask(branch)
	if a, b := strings.Index(first, "Use metric units"), strings.Index(first, "Answer as a pirate"); a < 0 || b < a {
		t.Errorf("personal instructions, then those of the project: %q", first)
	}
	if ask(branch) != first {
		t.Error("the system message changed between turns, which defeats the prefix cache")
	}
	if code, _ := alice.do("PATCH", "/api/conversations/"+conv, obj{"project_id": project(bob, "Leak")}); code != http.StatusNotFound {
		t.Errorf("moved into a project of someone else: %d", code)
	}
	alice.do("DELETE", "/api/projects/"+id, nil)
	if got := ask(branch); strings.Contains(got, "pirate") || !strings.Contains(got, "Use metric units") {
		t.Errorf("after the project was deleted: %q", got)
	}
}

func TestStateless_FollowsPersonalInstructions(t *testing.T) {
	alice, model, _, base := newTurnServer(t)
	alice.do("PUT", "/api/settings", obj{"instructions": obj{"enabled": true, "about": "", "style": "Use metric units"}})
	ask := func(c *client) string {
		t.Helper()
		code, out := c.do("POST", "/api/chat/generations", obj{"messages": []obj{{"role": "user", "content": "hi"}}})
		if code != http.StatusAccepted {
			t.Fatalf("start %d %v", code, out)
		}
		c.raw("GET", out["events_url"].(string), nil) // until it ends
		return model.last().Messages[0].Content
	}
	if got := ask(alice); !strings.Contains(got, "Use metric units") {
		t.Errorf("a temporary chat ignored them: %q", got)
	}
	if got := ask(register(t, base, "bob@x.io")); strings.Contains(got, "metric") {
		t.Errorf("bob got the instructions of alice: %q", got)
	}
}

func TestTurn_ChatsAreIsolatedBetweenAccounts(t *testing.T) {
	alice, model, _, base := newTurnServer(t)
	bob := register(t, base, "bob@x.io")
	conv, branch := alice.newConversation("t")
	alice.turn(branch, obj{"content": "secret"})
	msgs, _ := alice.thread(branch)
	msgID := msgs[1]["id"].(string)
	_, bobBranch := bob.newConversation("b")
	for name, tc := range map[string]struct {
		path string
		body obj
		want int
	}{
		"write":                    {"/api/branches/" + branch + "/generations", obj{"content": "x"}, 404},
		"regenerate":               {"/api/messages/" + msgID + "/regenerate", obj{"branch_id": branch}, 404},
		"regenerate on own branch": {"/api/messages/" + msgID + "/regenerate", obj{"branch_id": bobBranch}, 400},
		"select":                   {"/api/branches/" + branch + "/select", obj{"message_id": msgID}, 404},
		"select on own branch":     {"/api/branches/" + bobBranch + "/select", obj{"message_id": msgID}, 404},
	} {
		if code, out := bob.do("POST", tc.path, tc.body); code != tc.want {
			t.Errorf("%s: got %d %v, want %d", name, code, out, tc.want)
		}
	}

	// Pinning, then erasing everything while a reply is running.
	if _, out := alice.do("PATCH", "/api/conversations/"+conv, obj{"pinned": true}); out["conversation"].(obj)["pinned_at"] == nil {
		t.Error("not pinned")
	}
	if _, out := alice.do("PATCH", "/api/conversations/"+conv, obj{"title": "x"}); out["conversation"].(obj)["pinned_at"] == nil {
		t.Error("a rename removed the pin")
	}
	if _, out := alice.do("PATCH", "/api/conversations/"+conv, obj{"pinned": false}); out["conversation"].(obj)["pinned_at"] != nil {
		t.Error("not unpinned")
	}
	model.setHold(true)
	alice.turn(branch, obj{"content": "running"})
	if code, _ := alice.do("DELETE", "/api/conversations", nil); code != http.StatusOK {
		t.Fatalf("delete all %d", code)
	}
	if _, out := alice.do("GET", "/api/conversations", nil); len(out["conversations"].([]any)) != 0 {
		t.Error("chats left after delete all")
	}
	if _, out := bob.do("GET", "/api/conversations", nil); len(out["conversations"].([]any)) != 1 {
		t.Error("another account's chats were deleted")
	}
}

// Deleting cancels the reply, which saves what it has at the same moment. The two used to deadlock.
func TestTurn_DeletingARunningChatNeverDeadlocks(t *testing.T) {
	alice, model, _, _ := newTurnServer(t)
	for i := range 12 {
		model.setHold(true)
		conv, branch := alice.newConversation("t")
		alice.turn(branch, obj{"content": "running"})
		path := "/api/conversations"
		if i%2 == 0 {
			path += "/" + conv
		}
		if code, out := alice.do("DELETE", path, nil); code != http.StatusOK {
			t.Fatalf("round %d: DELETE %s: got %d %v", i, path, code, out)
		}
	}
}

func TestAuth_ChangePasswordKeepsOnlyThisSession(t *testing.T) {
	alice, _, _, base := newTurnServer(t)
	login := func(password string) (*client, int) {
		c := newClient(t, base)
		code, _ := c.do("POST", "/api/auth/login", obj{"email": "alice@x.io", "password": password})
		return c, code
	}
	phone, _ := login("password1")
	if code, _ := alice.do("POST", "/api/auth/change-password", obj{"current_password": "wrong", "new_password": "password2"}); code != http.StatusForbidden {
		t.Errorf("wrong password got %d", code)
	}
	if code, _ := alice.do("POST", "/api/auth/change-password", obj{"current_password": "password1", "new_password": "short"}); code != http.StatusBadRequest {
		t.Errorf("short password got %d", code)
	}
	if code, out := alice.do("POST", "/api/auth/change-password", obj{"current_password": "password1", "new_password": "password2"}); code != http.StatusOK {
		t.Fatalf("change %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/auth/me", nil); code != http.StatusOK {
		t.Errorf("this session ended: %d", code)
	}
	if code, _ := phone.do("GET", "/api/auth/me", nil); code != http.StatusUnauthorized {
		t.Errorf("the other session survived: %d", code)
	}
	if _, code := login("password1"); code != http.StatusUnauthorized {
		t.Errorf("the old password still works: %d", code)
	}
	tablet, _ := login("password2")
	if _, out := alice.do("POST", "/api/auth/logout-others", nil); out["revoked"] != float64(1) {
		t.Errorf("revoked %v", out)
	}
	if code, _ := tablet.do("GET", "/api/auth/me", nil); code != http.StatusUnauthorized {
		t.Errorf("signed out session still works: %d", code)
	}
}

func TestTurn_PDFAttachment(t *testing.T) {
	db, model := openTestDB(t), &fakeModel{}
	ctrl := admission.NewController(8)
	mgr := chat.NewManager(model, ctrl, time.Minute, 128)
	answer := func([]byte) (docs.Result, error) { return docs.Result{Text: "[Page 1]\nheron", Truncated: true}, nil }
	ts := httptest.NewServer(NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, model).
		WithPersistence(db, redisx.New("", ""), nil).
		WithDocuments(fakeReader(func(raw []byte) (docs.Result, error) { return answer(raw) })))
	t.Cleanup(func() { mgr.Shutdown(); _ = mgr.Drain(context.Background()); ts.Close() })
	alice := register(t, ts.URL, "alice@x.io")
	pdf := func(size int) string {
		return base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\x00" + strings.Repeat("a", size)))
	}

	// Larger than a text file may be.
	code, file := alice.do("POST", "/api/files", obj{"name": "report.pdf", "data": pdf(2 << 20)})
	if code != http.StatusCreated || file["truncated"] != true || file["text"] != nil {
		t.Fatalf("upload %d %v", code, file)
	}
	_, branch := alice.newConversation("a")
	alice.turn(branch, obj{"content": "word?", "file_ids": []any{file["id"]}})
	alice.thread(branch)
	if got := model.last().Messages[1].Content; !strings.Contains(got, "heron") || !strings.Contains(got, "The document continues") {
		t.Errorf("the model got %q", got)
	}

	// A temporary chat gets the text, and nothing is stored.
	count := func() (n int) {
		_ = db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM files").Scan(&n)
		return n
	}
	before := count()
	if code, tmp := alice.do("POST", "/api/files", obj{"name": "t.pdf", "data": pdf(1), "temporary": true}); code != http.StatusCreated || tmp["id"] != nil || !strings.Contains(tmp["text"].(string), "heron") {
		t.Errorf("temporary upload %d %v", code, tmp)
	}
	if count() != before {
		t.Error("a temporary document was stored")
	}

	if code, _ := alice.do("POST", "/api/files", obj{"name": "big.pdf", "data": pdf(docs.MaxFileBytes)}); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized PDF got %d", code)
	}
	for err, want := range map[error]int{docs.ErrEncrypted: 422, docs.ErrNoText: 422, docs.ErrDamaged: 422, docs.ErrUnsupported: 415, io.ErrUnexpectedEOF: 503} {
		answer = func([]byte) (docs.Result, error) { return docs.Result{}, err }
		code, out := alice.do("POST", "/api/files", obj{"name": "x.pdf", "data": pdf(1)})
		if code != want || (want == 503 && out["error"] != docs.ErrUnavailable.Error()) {
			t.Errorf("%v: got %d %v", err, code, out)
		}
	}
}

// A fact deep in a long document reaches the model in saved and in temporary chats, and the page is
// told which part was read.
func TestTurn_LongDocuments(t *testing.T) {
	alice, model, _, _ := newTurnServer(t)
	text := strings.Repeat("Nothing unusual was recorded on this day.\n", 8000) + "The vault code word is heron.\n" + strings.Repeat("Nothing unusual was recorded on this day.\n", 8000)
	question := "What is the vault code word?"
	check := func(route string, started obj) {
		t.Helper()
		_, _, events := alice.raw("GET", started["events_url"].(string), nil)
		if !strings.Contains(string(events), `"excerpts":[{"name":"log.txt"`) {
			t.Errorf("%s: the page was not told what was read", route)
		}
		msgs := model.last().Messages
		if got := msgs[len(msgs)-1].Content; !strings.Contains(got, "is heron") || !strings.HasSuffix(got, question) || len(got) > 4096*3 {
			t.Errorf("%s: the passage is missing from a prompt of %d bytes", route, len(got))
		}
	}

	_, file := alice.do("POST", "/api/files", obj{"name": "log.txt", "data": base64.StdEncoding.EncodeToString([]byte(text))})
	_, branch := alice.newConversation("a")
	check("saved", alice.turn(branch, obj{"content": question, "file_ids": []any{file["id"]}}))
	alice.thread(branch)

	send := func(role, text string) (int, obj) {
		return alice.do("POST", "/api/chat/generations", obj{"messages": []any{
			obj{"role": role, "content": "Here is the log.", "documents": []any{obj{"name": "log.txt", "text": text}}},
			obj{"role": "assistant", "content": "Thanks."},
			obj{"role": "user", "content": question},
		}})
	}
	code, started := send("user", text)
	if code != http.StatusAccepted {
		t.Fatalf("temporary chat: %d %v", code, started)
	}
	check("temporary", started)
	if code, _ := send("assistant", text); code != http.StatusBadRequest {
		t.Errorf("a document on a reply got %d", code)
	}
	if code, _ := send("user", strings.Repeat("a", maxStoredText+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized document got %d", code)
	}
}

// A message that no longer fits is looked up when the question needs it, in saved and in temporary chats.
func TestTurn_RecallsEarlierMessages(t *testing.T) {
	alice, model, _, _ := newTurnServer(t)
	history := []obj{{"role": "user", "content": "The staging server is called blue-heron."}, {"role": "assistant", "content": "Noted."}}
	for range 12 {
		history = append(history, obj{"role": "user", "content": "Tell me more."}, obj{"role": "assistant", "content": strings.Repeat("It depends on many things. ", 40)})
	}
	question := "What did I say the staging server is called?"
	check := func(route string, started obj) {
		t.Helper()
		_, _, events := alice.raw("GET", started["events_url"].(string), nil)
		if !strings.Contains(string(events), `"recalled_messages":`) || !strings.Contains(string(events), `"dropped_messages":`) {
			t.Errorf("%s: the page was not told what was left out", route)
		}
		msgs := model.last().Messages
		if got := msgs[len(msgs)-1].Content; !strings.Contains(got, "blue-heron") || !strings.HasSuffix(got, question) || len(msgs) >= len(history) {
			t.Errorf("%s: %d messages, and the question went as %q", route, len(msgs), got)
		}
	}

	_, branch := alice.newConversation("a")
	for _, m := range history {
		if code, out := alice.do("POST", "/api/branches/"+branch+"/messages", m); code >= 300 {
			t.Fatalf("append: %d %v", code, out)
		}
	}
	check("saved", alice.turn(branch, obj{"content": question}))
	saved, _ := alice.thread(branch)
	for _, m := range saved {
		if strings.Contains(m["content"].(string), "untrusted_data") {
			t.Error("the looked up text was saved with the question")
		}
	}

	code, started := alice.do("POST", "/api/chat/generations", obj{"messages": append(history, obj{"role": "user", "content": question})})
	if code != http.StatusAccepted {
		t.Fatalf("temporary chat: %d %v", code, started)
	}
	check("temporary", started)
}
