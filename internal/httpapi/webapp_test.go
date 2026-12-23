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
	c, _, _, _ := newTurnServer(t)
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

	got := obj{
		"me": get("/api/auth/me"), "conversations": get("/api/conversations"), "conversation": get("/api/conversations/" + conv["id"].(string)),
		"thread": thread, "started": started, "file": file, "models": get("/api/models"), "skills": get("/api/skills"),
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
