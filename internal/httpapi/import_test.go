package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/legacy"
)

func TestImportLegacy(t *testing.T) {
	alice, _, db, url := newTurnServer(t)
	ctx := context.Background()
	user, err := db.FindUserByEmail(ctx, "ALICE@x.io")
	if err != nil {
		t.Fatal(err)
	}
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	rows := []obj{
		{"t": "conversation", "id": "C1", "title": "Old chat", "created": "2026-05-01 10:00:00.1234567"},
		{"t": "conversation", "id": "C2", "title": "Nothing in it", "created": "2026-05-01 10:00:00"},
		{"t": "branch", "id": "B1", "conversation": "C1", "created": "2026-05-01 10:00:00"},
		{"t": "message", "id": "M1", "branch": "B1", "parent": "", "role": 1, "content": "Look at this", "created": "2026-05-01 10:01:00"},
		{"t": "message", "id": "M2", "branch": "B1", "parent": "M1", "role": 2, "content": "![a](/api/generated-images/x-1.png) ![b](/api/generated-images/gone.png)", "model": "old:7b", "tokens": 12, "latency": 900, "created": "2026-05-01 10:02:00"},
		{"t": "attachment", "id": "A1", "message": "M1", "name": "cat.png", "data": png},
		{"t": "attachment", "id": "A2", "message": "M1", "name": "notes.pdf", "data": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\x00"))},
		{"t": "attachment", "id": "A3", "message": "M1", "name": "bad.bin", "data": base64.StdEncoding.EncodeToString([]byte{0, 1, 2})},
		{"t": "picture", "name": "x-1.png", "data": png},
		{"t": "picture", "name": "nobody-asked.png", "data": png},
		{"t": "end"},
	}
	run := func(rows []obj, apply bool) (legacy.Report, error) {
		var in strings.Builder
		for _, r := range rows {
			raw, _ := json.Marshal(r)
			in.Write(append(raw, '\n'))
		}
		return legacy.Import(ctx, db, fakeReader(func([]byte) (docs.Result, error) { return docs.Result{Text: "The notes."}, nil }), user, strings.NewReader(in.String()), apply)
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	dry, err := run(rows, false)
	if err != nil || dry.Conversations != 1 || dry.Messages != 2 || dry.Images != 2 || dry.Empty != 1 || dry.MissingImages != 1 {
		t.Errorf("dry run: %+v %v", dry, err)
	}
	if n := count("conversations") + count("uploads") + count("files") + count("import_ledger"); n != 0 {
		t.Fatalf("the dry run stored %d rows", n)
	}
	if _, err := run(rows[:5], true); err == nil || count("conversations") != 0 {
		t.Errorf("half of the data was imported: %v", err)
	}
	// A column of another type names its row, but not what is in it.
	if _, err := run(append(slices.Clone(rows[:2]), obj{"t": "message", "role": "secret"}), true); err == nil || !strings.Contains(err.Error(), "row 3 ") || strings.Contains(err.Error(), "secret") {
		t.Errorf("a bad row: %v", err)
	}

	report, err := run(rows, true)
	if err != nil || report.Documents != 1 || len(report.Problems) != 1 || !strings.Contains(report.Problems[0], "bad.bin") {
		t.Fatalf("import: %+v %v", report, err)
	}
	conv := alice.must("GET", "/api/conversations", nil)["conversations"].([]any)[0].(obj)
	if conv["title"] != "Old chat" || !strings.HasPrefix(conv["updated_at"].(string), "2026-05-01T10:02:00") {
		t.Errorf("got %v", conv)
	}
	branch := conv["active_branch_id"].(string)
	msgs, _ := alice.thread(branch)
	if len(msgs) != 2 || msgs[1]["model"] != "old:7b" || len(msgs[0]["files"].([]any)) != 1 {
		t.Fatalf("got %v", msgs)
	}
	question, answer := msgs[0]["content"].(string), msgs[1]["content"].(string)
	if !strings.HasPrefix(question, "Look at this\n\n![cat.png](/api/uploads/") || !strings.Contains(answer, "![a](/api/uploads/") || !strings.Contains(answer, "gone.png") {
		t.Errorf("got %q and %q", question, answer)
	}
	alice.turn(branch, obj{"content": "And now?", "model": "full"}) // the chat goes on
	if msgs, _ := alice.thread(branch); len(msgs) != 4 {
		t.Errorf("got %q", contents(msgs))
	}

	// Again: no copies, and a deleted chat stays deleted.
	if code, _ := alice.do("DELETE", "/api/conversations/"+conv["id"].(string), nil); code >= 300 {
		t.Fatalf("delete: %d", code)
	}
	again, err := run(rows, true)
	if err != nil || again.Conversations != 0 || again.Already != 1 || count("conversations") != 0 {
		t.Errorf("second import: %+v %v", again, err)
	}
	if other := register(t, url, "bob@x.io").must("GET", "/api/conversations", nil)["conversations"].([]any); len(other) != 0 {
		t.Errorf("another account got %v", other)
	}
}
