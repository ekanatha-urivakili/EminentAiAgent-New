package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/redisx"
)

// These replies were recorded from Mailpit 1.21.8. Its search finds parts of addresses.
const (
	mailForAlice  = `{"ID":"DFVP9QFynaVj8dcuycMAth","From":{"Name":"","Address":"no-reply@x.io"},"To":[{"Name":"","Address":"alice@x.io"}],"Cc":[],"Subject":"Reset","Created":"2026-12-23T22:34:20.613Z","Snippet":"http://h/#reset=TOKEN"`
	mailForMalice = `{"ID":"AAVP9QFynaVj8dcuycMAth","From":{"Name":"","Address":"no-reply@x.io"},"To":[{"Name":"","Address":"malice@x.io"}],"Cc":[],"Subject":"Secret","Created":"2026-12-23T22:34:20.613Z","Snippet":"other"`
)

func TestInbox_ShowsOnlyOwnMailAndWantsThePassword(t *testing.T) {
	var deleted []string
	mailpit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/search":
			_, _ = io.WriteString(w, `{"total":2,"messages":[`+mailForMalice+`},`+mailForAlice+`}]}`)
		case strings.HasSuffix(r.URL.Path, "/message/DFVP9QFynaVj8dcuycMAth"):
			_, _ = io.WriteString(w, mailForAlice+`,"Text":"Use http://h/#reset=TOKEN\r\n","HTML":""}`)
		case strings.HasSuffix(r.URL.Path, "/message/AAVP9QFynaVj8dcuycMAth"):
			_, _ = io.WriteString(w, mailForMalice+`,"Text":"other","HTML":""}`)
		case r.Method == http.MethodDelete:
			body, _ := io.ReadAll(r.Body)
			deleted = append(deleted, string(body))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mailpit.Close()
	db, model, ctrl := openTestDB(t), &fakeModel{}, admission.NewController(8)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(NewServer(config.Load(), log, chat.NewManager(model, ctrl, time.Minute, 128), ctrl, model).
		WithPersistence(db, redisx.New("", ""), nil).WithInbox(mail.NewInbox(mailpit.URL)))
	defer ts.Close()
	alice := register(t, ts.URL, "alice@x.io")

	out := alice.must("GET", "/api/inbox", nil)
	mails := out["mails"].([]any)
	if len(mails) != 1 || mails[0].(obj)["subject"] != "Reset" || out["available"] != true {
		t.Fatalf("got %v", out)
	}
	for key, value := range mails[0].(obj) {
		if s, _ := value.(string); strings.Contains(s, "TOKEN") {
			t.Errorf("the list shows the reset link in %q", key)
		}
	}

	if _, err := db.Pool.Exec(t.Context(), `UPDATE sessions SET created_at = now() - interval '1 day', reauth_at = NULL`); err != nil {
		t.Fatal(err)
	}
	own := "/api/inbox/DFVP9QFynaVj8dcuycMAth"
	if code, out := alice.do("GET", own, nil); code != http.StatusForbidden || out["code"] != "reauth" {
		t.Errorf("reading without the password: %d %v", code, out)
	}
	alice.must("POST", "/api/auth/reauth", obj{"password": "password1"})
	if m := alice.must("GET", own, nil); m["text"] != "Use http://h/#reset=TOKEN\n" {
		t.Errorf("got %v", m)
	}
	for _, method := range []string{"GET", "DELETE"} {
		for _, id := range []string{"AAVP9QFynaVj8dcuycMAth", "..%2Fmessages", "nothing-here"} {
			if code, _ := alice.do(method, "/api/inbox/"+id, nil); code != http.StatusNotFound {
				t.Errorf("%s %s: %d", method, id, code)
			}
		}
	}
	alice.must("DELETE", own, nil)
	if len(deleted) != 1 || deleted[0] != `{"IDs":["DFVP9QFynaVj8dcuycMAth"]}` {
		t.Errorf("got %v", deleted)
	}
}
