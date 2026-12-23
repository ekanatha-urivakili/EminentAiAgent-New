package legacy

import (
	"testing"
	"time"
)

func at(minute int) time.Time { return time.Date(2026, 5, 1, 10, minute, 0, 0, time.UTC) }

func TestBuild_MergesCopiedBranches(t *testing.T) {
	msg := func(id, parent string, role, minute int, text string) message {
		return message{ID: id, Parent: parent, Role: role, Content: text, Created: at(minute)}
	}
	c := conversation{ID: "c", Created: at(0), branches: []*branch{
		{ID: "copy", Created: at(9), msgs: []message{ // the old app gave copies new ids, and kept the parents of the originals
			msg("x1", "", 1, 1, "Question"), msg("x2", "u1", 2, 2, "First answer"), msg("x3", "", 1, 10, "Another way"), msg("x4", "x3", 2, 11, "Newest"),
		}},
		{ID: "main", Created: at(0), msgs: []message{
			msg("s", "", 0, 0, "You are helpful"), msg("a2", "U1", 2, 5, "Second answer"), msg("u1", "", 1, 1, "Question"),
			msg("a1", "u1", 2, 2, "First answer"), msg("u2", "", 1, 6, "Thanks"), msg("a3", "u2", 2, 7, " "),
		}},
	}}
	got := c.build()
	parent := map[string]string{}
	text := map[string]string{}
	for _, n := range got.nodes {
		text[n.ID.String()] = n.Content
		if n.ParentID != nil {
			if text[n.ParentID.String()] == "" {
				t.Errorf("%q comes before its parent", n.Content)
			}
			parent[n.Content] = text[n.ParentID.String()]
		} else {
			parent[n.Content] = ""
		}
	}
	want := map[string]string{
		"Question": "", "First answer": "Question", "Second answer": "Question", "Thanks": "Second answer",
		"Another way": "First answer", "Newest": "Another way",
	}
	if len(got.nodes) != len(want) || got.skipped != 2 || text[got.head.String()] != "Newest" || !got.updated.Equal(at(11)) {
		t.Errorf("got %d nodes, %d skipped, head %q, %s", len(got.nodes), got.skipped, text[got.head.String()], got.updated)
	}
	for content, p := range want {
		if parent[content] != p {
			t.Errorf("%q follows %q, want %q", content, parent[content], p)
		}
	}
}

func TestWhen(t *testing.T) {
	for _, s := range []string{"2026-05-01 10:00:00", "2026-05-01 10:00:00.0000000", "2026-05-01T10:00:00Z", "2026-05-01T12:00:00+02:00"} {
		if got := when(s); !got.Equal(at(0)) {
			t.Errorf("%s: got %s", s, got)
		}
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{"../../etc/passwd": "passwd", `C:\a\b.png`: "b.png", "x](http://e)": "e", "a\nb.pdf": "ab.pdf", "": "file"} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
