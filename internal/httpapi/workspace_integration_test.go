package httpapi

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

// TestWorkspace_DBBackedEndpoints verifies that Projects, Space files, Plugins, Notifications (Dot),
// Usage summary, and extended Settings all persist in PostgreSQL and enforce owner isolation (404).
func TestWorkspace_DBBackedEndpoints(t *testing.T) {
	db := openTestDB(t)
	ts := newTestServer(t, db)
	alice, bob := newClient(t, ts.URL), newClient(t, ts.URL)

	for _, c := range []struct {
		c     *client
		email string
	}{{alice, "alice@work.io"}, {bob, "bob@work.io"}} {
		if code, u := c.c.do("POST", "/api/auth/register", obj{"email": c.email, "password": "password1"}); code != http.StatusCreated {
			t.Fatalf("register %s: %d %v", c.email, code, u)
		}
	}

	// ---- Projects & conversation assignment ----
	code, createdProj := alice.do("POST", "/api/projects", obj{
		"name":         "LifeKeel",
		"description":  "Product roadmap",
		"instructions": "Keep answers concise.",
	})
	if code != http.StatusCreated {
		t.Fatalf("create project got %d %v", code, createdProj)
	}
	projID := createdProj["project"].(map[string]any)["id"].(string)

	if code, _ := bob.do("GET", "/api/projects/"+projID, nil); code != http.StatusNotFound {
		t.Errorf("bob read alice's project: got %d, want 404", code)
	}
	if code, _ := alice.do("PATCH", "/api/projects/"+projID, obj{"name": "LifeKeel v2"}); code != http.StatusOK {
		t.Fatalf("patch project got %d", code)
	}

	// Create a conversation inside the project and filter by project_id.
	code, createdConv := alice.do("POST", "/api/conversations", obj{"title": "Sprint 1", "project_id": projID})
	if code != http.StatusCreated {
		t.Fatalf("create project conversation got %d %v", code, createdConv)
	}
	convID := createdConv["conversation"].(map[string]any)["id"].(string)
	if createdConv["conversation"].(map[string]any)["project_id"] != projID {
		t.Errorf("conversation project_id mismatch: %v", createdConv)
	}
	_, filtered := alice.do("GET", "/api/conversations?project_id="+projID, nil)
	if len(filtered["conversations"].([]any)) != 1 {
		t.Errorf("expected 1 project conversation, got %v", filtered)
	}

	// Clear project_id via PATCH.
	if code, patched := alice.do("PATCH", "/api/conversations/"+convID, obj{"project_id": ""}); code != http.StatusOK || patched["conversation"].(map[string]any)["project_id"] != nil {
		t.Errorf("clear project_id failed: %d %v", code, patched)
	}

	// ---- Space files ----
	txtB64 := base64.StdEncoding.EncodeToString([]byte("Q4 architecture notes for LifeKeel"))
	code, spaceFile := alice.do("POST", "/api/files", obj{
		"name":       "notes.txt",
		"data":       txtB64,
		"kind":       "space",
		"project_id": projID,
	})
	if code != http.StatusCreated {
		t.Fatalf("create space file got %d %v", code, spaceFile)
	}
	fileID := spaceFile["id"].(string)

	_, listedFiles := alice.do("GET", "/api/files?kind=space&project_id="+projID, nil)
	if len(listedFiles["files"].([]any)) != 1 {
		t.Errorf("expected 1 space file, got %v", listedFiles)
	}
	if code, _ := bob.do("DELETE", "/api/files/"+fileID, nil); code != http.StatusNotFound {
		t.Errorf("bob deleted alice's file: got %d, want 404", code)
	}

	// ---- Plugins (seeded into DB on first read, then mutated and persisted) ----
	code, plugs := alice.do("GET", "/api/plugins", nil)
	if code != http.StatusOK || len(plugs["plugins"].([]any)) == 0 {
		t.Fatalf("list plugins got %d %v", code, plugs)
	}
	firstPlug := plugs["plugins"].([]any)[0].(map[string]any)
	plugID := firstPlug["id"].(string)
	if code, updated := alice.do("PATCH", "/api/plugins/"+plugID, obj{"enabled": false, "policy_profile": "read_only"}); code != http.StatusOK || updated["plugin"].(map[string]any)["enabled"] != false {
		t.Errorf("patch plugin failed: %d %v", code, updated)
	}
	if code, _ := bob.do("PATCH", "/api/plugins/"+plugID, obj{"enabled": true}); code != http.StatusNotFound {
		t.Errorf("bob patched alice's plugin: got %d, want 404", code)
	}

	// Custom plugin create + duplicate conflict + delete.
	code, customPlug := alice.do("POST", "/api/plugins", obj{
		"name":           "Custom MCP",
		"transport":      "streamable_http",
		"policy_profile": "ask",
		"enabled":        true,
		"config":         obj{"description": "My custom tool"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create custom plugin got %d %v", code, customPlug)
	}
	customPlugID := customPlug["plugin"].(map[string]any)["id"].(string)
	if code, _ := alice.do("POST", "/api/plugins", obj{"name": "Custom MCP", "transport": "stdio"}); code != http.StatusConflict {
		t.Errorf("duplicate plugin name got %d, want 409", code)
	}
	if code, _ := alice.do("DELETE", "/api/plugins/"+customPlugID, nil); code != http.StatusOK {
		t.Errorf("delete custom plugin got %d", code)
	}

	// ---- Notifications (Dot) ----
	code, createdNotif := alice.do("POST", "/api/notifications", obj{
		"title": "Buffer post ready",
		"body":  "Carousel PDF generated.",
		"kind":  "info",
	})
	if code != http.StatusCreated {
		t.Fatalf("create notification got %d %v", code, createdNotif)
	}
	notifID := createdNotif["notification"].(map[string]any)["id"].(string)
	_, notifList := alice.do("GET", "/api/notifications", nil)
	if notifList["unread"] != float64(1) {
		t.Errorf("expected 1 unread notification, got %v", notifList)
	}
	if code, _ := bob.do("PATCH", "/api/notifications/"+notifID+"/read", obj{"read": true}); code != http.StatusNotFound {
		t.Errorf("bob marked alice's notification: got %d, want 404", code)
	}
	if code, _ := alice.do("PATCH", "/api/notifications/"+notifID+"/read", obj{"read": true}); code != http.StatusOK {
		t.Errorf("mark notification read got %d", code)
	}
	_, notifList2 := alice.do("GET", "/api/notifications", nil)
	if notifList2["unread"] != float64(0) {
		t.Errorf("expected 0 unread notifications after mark read, got %v", notifList2)
	}
	if code, _ := alice.do("DELETE", "/api/notifications/"+notifID, nil); code != http.StatusOK {
		t.Errorf("delete notification got %d", code)
	}

	// ---- Extended Settings (appearance + notifications + voice) ----
	code, _ = alice.do("PUT", "/api/settings", obj{
		"preferences":   obj{"color_mode": "light", "high_contrast": "on", "bg_color": "#FCFCFC", "fg_color": "#0D0D0D"},
		"notifications": obj{"agent_approvals": true, "completion_toasts": false},
		"voice":         obj{"voice_name": "Samantha", "rate": 1.15},
	})
	if code != http.StatusOK {
		t.Fatalf("save extended settings got %d", code)
	}
	_, savedSettings := alice.do("GET", "/api/settings", nil)
	rawSettings := string(mustJSON(t, savedSettings))
	if !strings.Contains(rawSettings, "#FCFCFC") || !strings.Contains(rawSettings, "Samantha") {
		t.Errorf("extended settings did not round-trip: %s", rawSettings)
	}

	// ---- Usage summary ----
	code, usage := alice.do("GET", "/api/usage", nil)
	if code != http.StatusOK {
		t.Fatalf("usage got %d %v", code, usage)
	}
	u := usage["usage"].(map[string]any)
	if u["conversations"] != float64(1) || u["projects"] != float64(1) || u["space_files"] != float64(1) {
		t.Errorf("unexpected usage summary: %v", u)
	}

	// Clean up space file and project.
	if code, _ := alice.do("DELETE", "/api/files/"+fileID, nil); code != http.StatusOK {
		t.Errorf("delete space file got %d", code)
	}
	if code, _ := alice.do("DELETE", "/api/projects/"+projID, nil); code != http.StatusOK {
		t.Errorf("delete project got %d", code)
	}
}
