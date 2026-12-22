package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/applog"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/redisx"
)

func TestLogs_ShowEachAccountOnlyWhatItMaySee(t *testing.T) {
	db := openTestDB(t)
	logs := applog.New(20)
	logger := slog.New(logs.Handler(slog.NewTextHandler(io.Discard, nil)))
	ctrl := admission.NewController(4)
	ts := httptest.NewServer(NewServer(config.Load(), logger, chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128), ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil).WithLogs(logs))
	t.Cleanup(ts.Close)

	if status, _ := newClient(t, ts.URL).do("GET", "/api/logs", nil); status != http.StatusUnauthorized {
		t.Fatalf("signed out got %d", status)
	}
	admin := registerMFA(t, ts.URL, "admin@example.com") // the first account is the admin
	member := registerMFA(t, ts.URL, "member@example.com")
	if status, _ := admin.do("POST", "/api/auth/logout-others", obj{}); status != http.StatusOK {
		t.Fatalf("logout others got %d", status)
	}
	logger.Error("image_generation_failed", "error", "engine detail")
	logger.Warn("password_reset_mail_failed", "error", "mail detail")

	read := func(c *client) (map[string]any, string) {
		status, out := c.do("GET", "/api/logs", nil)
		if status != http.StatusOK {
			t.Fatalf("logs got %d", status)
		}
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return out, string(raw)
	}
	out, raw := read(member)
	if out["admin"] != false || !strings.Contains(raw, "image_generation_failed") {
		t.Errorf("the member cannot see that an image failed: %s", raw)
	}
	for _, hidden := range []string{"detail", "password_reset_mail_failed", "auth.logout_others"} {
		if strings.Contains(raw, hidden) {
			t.Errorf("the member can see %q: %s", hidden, raw)
		}
	}
	if !strings.Contains(raw, "auth.register") {
		t.Errorf("the member's own activity is missing: %s", raw)
	}
	out, raw = read(admin)
	if out["admin"] != true || !strings.Contains(raw, "engine detail") || !strings.Contains(raw, "password_reset_mail_failed") || !strings.Contains(raw, "auth.logout_others") {
		t.Errorf("the admin does not see everything: %s", raw)
	}
}
