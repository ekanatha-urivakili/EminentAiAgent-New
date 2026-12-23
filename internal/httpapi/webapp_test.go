package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
)

const samplesFile = "../../web/src/api/samples.json"

// shape replaces every value with the name of its type, and a list with its first element.
func shape(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			out[k] = shape(x)
		}
		return out
	case []any:
		if len(v) == 0 {
			return "empty list"
		}
		return []any{shape(v[0])}
	case nil:
		return "null"
	default:
		return reflect.TypeOf(v).String()
	}
}

// The web app describes these replies by hand in web/src/api/types.ts, and its own test compares
// samples.json with that. This test compares samples.json with the gateway, so neither can drift.
// After a change on purpose: UPDATE_SAMPLES=1 go test -run TestWebApp_Samples ./internal/httpapi
func TestWebApp_SamplesMatchTheGateway(t *testing.T) {
	c, board, _, _, db, _ := newJobServer(t)
	get := func(path string) obj {
		t.Helper()
		code, out := c.do("GET", path, nil)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	_, made := c.do("POST", "/api/conversations", obj{"title": ""})
	conv := made["conversation"].(obj)
	branch := conv["active_branch_id"].(string)
	_, file := c.do("POST", "/api/files", obj{"name": "notes.txt", "data": "aGVsbG8=", "temporary": false})
	c.do("POST", "/api/files", obj{"name": "space.txt", "data": "aGVsbG8=", "kind": "space"})
	c.do("POST", "/api/projects", obj{"name": "Trip", "description": "Japan", "instructions": "Be brief"})
	c.do("POST", "/api/notifications", obj{"title": "Book the train", "body": "before May"})
	_, temporary := c.do("POST", "/api/files", obj{"name": "notes.txt", "data": "aGVsbG8=", "temporary": true})
	started := c.turn(branch, obj{"content": "hello sample", "file_ids": []any{file["id"]}})
	c.thread(branch)
	// Again, so that the reply has two versions and a rating.
	msgs, _ := c.thread(branch)
	if code, out := c.do("POST", "/api/messages/"+msgs[1]["id"].(string)+"/regenerate", obj{"branch_id": branch}); code != http.StatusAccepted {
		t.Fatalf("regenerate: %d %v", code, out)
	}
	msgs, _ = c.thread(branch)
	c.do("PUT", "/api/messages/"+msgs[1]["id"].(string)+"/feedback", obj{"value": 1})
	_, thread := c.thread(branch)

	// A search with a result, after one that Reed refused.
	c.must("PUT", "/api/jobs/settings", jobSettings(obj{"enabled": true, "time": "10:00", "time_zone": "Europe/London"}))
	c.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	c.must("PUT", "/api/jobs/cv", obj{"name": "cv.txt", "data": "aGVsbG8="})
	board.set(nil, reedJob("1", "Go engineer"), reedJob("2", "Baker"))
	run := c.must("POST", "/api/jobs/runs", obj{})
	_, link := c.do("POST", "/api/conversations/"+conv["id"].(string)+"/share", nil)
	if _, err := db.Pool.Exec(t.Context(), `INSERT INTO passkeys (id, credential_id, user_id, public_key, name, last_used_at) SELECT gen_random_uuid(), 'x', id, 'x', 'Mac', now() FROM users`); err != nil {
		t.Fatal(err)
	}

	got := obj{
		"jobs": get("/api/jobs"), "jobRun": get("/api/jobs/runs/" + run["id"].(string)), "inbox": get("/api/inbox"), "logs": get("/api/logs"),
		"usage": get("/api/usage"), "mfa": get("/api/auth/mfa"), "shared": get("/api/shared/" + link["token"].(string)), "health": get("/api/health"),
		"me": get("/api/auth/me"), "conversations": get("/api/conversations"), "conversation": get("/api/conversations/" + conv["id"].(string)),
		"thread": thread, "started": started, "file": file, "models": get("/api/models"), "skills": get("/api/skills"),
		"temporaryFile": temporary, "projects": get("/api/projects"), "plugins": get("/api/plugins"),
		"agents": get("/api/agents"), "search": get("/api/search?q=sample"), "notifications": get("/api/notifications"),
		"workspace": get("/api/workspace"), "spaceFiles": get("/api/files?kind=space"),
		"share": get("/api/conversations/" + conv["id"].(string) + "/share"),
	}
	if os.Getenv("UPDATE_SAMPLES") != "" {
		raw, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(samplesFile, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(samplesFile)
	if err != nil {
		t.Fatal(err)
	}
	var want obj
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	// Through JSON once more, so that both sides use the same types.
	raw, _ = json.Marshal(got)
	got = obj{}
	_ = json.Unmarshal(raw, &got)
	for name := range want {
		if a, b := shape(got[name]), shape(want[name]); !reflect.DeepEqual(a, b) {
			t.Errorf("%s changed. The gateway sends\n%v\nand the web app expects\n%v", name, a, b)
		}
	}
}
