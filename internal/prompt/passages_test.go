package prompt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/ollama"
)

// report is a 40-page document with one fact on page 20 and another on page 33.
func report() string {
	var b strings.Builder
	for p := 1; p <= 40; p++ {
		fmt.Fprintf(&b, "[Page %d]\n", p)
		if p == 1 {
			b.WriteString("Harbour Bridge Maintenance Report\nPrepared by Ines Okafor\n\n")
		}
		for i := range 12 {
			fmt.Fprintf(&b, "Routine inspection entry %d.%d found the deck, railings and drainage in ordinary condition.\n", p, i)
		}
		switch p {
		case 20:
			b.WriteString("\nThe contract may be terminated with ninety days of written notice.\n")
		case 33:
			b.WriteString("\nReplacement of the expansion joints is budgeted at 48,500 euros.\n")
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func ask(question string, docs ...Document) (string, Fit) {
	msgs, _, fit := BuildChat("", []ChatTurn{{Role: "user", Content: question, Documents: docs}}, 4096)
	return msgs[len(msgs)-1].Content, fit
}

func TestPassages_FindTheAnswerDeepInADocument(t *testing.T) {
	doc := Document{Name: "report.pdf", Text: report()}
	for _, tc := range []struct{ question, want string }{
		{"How much notice is needed for termination?", "ninety days"}, // only the stem of "terminated" matches
		{"what do the expansion joints cost?", "48,500 euros"},
		{"What does page 20 say?", "ninety days"},
		{"compare pages 5 and 33", "48,500 euros"},
	} {
		got, fit := ask(tc.question, doc)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%q: the answer was not sent", tc.question)
		}
		if len(got) > 4096*3 {
			t.Errorf("%q: %d bytes do not fit", tc.question, len(got))
		}
		if !strings.HasSuffix(got, tc.question) || !strings.Contains(got, "Ines Okafor") {
			t.Errorf("%q: the question is not last or the opening is missing", tc.question)
		}
		if len(fit.Excerpts) != 1 || fit.Excerpts[0].Sampled || !slices.IsSorted(fit.Excerpts[0].Pages) {
			t.Errorf("%q: reported %+v", tc.question, fit)
		}
	}
	if got, _ := ask("What do the expansion joints cost?", doc); !strings.Contains(got, "[Page 33]\n") {
		t.Error("the passage has lost its page")
	}
}

func TestPassages_SummariesSampleTheWholeDocument(t *testing.T) {
	for _, q := range []string{"Summarize report.pdf", "tl;dr", ""} {
		_, fit := ask(q, Document{Name: "report.pdf", Text: report()})
		if len(fit.Excerpts) != 1 || !fit.Excerpts[0].Sampled {
			t.Fatalf("%q: %+v", q, fit)
		}
		if p := fit.Excerpts[0].Pages; p[0] != 1 || p[len(p)-1] != 40 || len(p) < 5 {
			t.Errorf("%q: sampled pages %v", q, p)
		}
	}
}

func TestPassages_FollowUpsReachTheDocumentAndKeepThePrefix(t *testing.T) {
	turns := []ChatTurn{{Role: "user", Content: "What do the expansion joints cost?", Documents: []Document{{Name: "report.pdf", Text: report()}}}}
	for range 12 { // enough to push the first message out
		turns = append(turns, ChatTurn{Role: "assistant", Content: strings.Repeat("a ", 400)}, ChatTurn{Role: "user", Content: "And how can the contract be terminated?"})
	}
	msgs, _, fit := BuildChat("", turns, 4096)
	last := msgs[len(msgs)-1].Content
	if !strings.Contains(last, "ninety days") || strings.Contains(last, "48,500") && !strings.Contains(last, "[Page 33]") {
		t.Error("a follow-up question cannot see the document")
	}
	if fit.DroppedMessages == 0 || len(msgs) < 4 {
		t.Errorf("%d messages sent, %+v", len(msgs), fit)
	}

	short := turns[:3]
	a, _, _ := BuildChat("", short, 4096)
	b, _, _ := BuildChat("", append(slices.Clone(short), ChatTurn{Role: "assistant", Content: "ok"}, ChatTurn{Role: "user", Content: "Why?"}), 4096)
	for i, m := range a[:len(a)-1] {
		if m.Content != b[i].Content {
			t.Errorf("message %d changed, which defeats the prefix cache", i)
		}
	}
	if got := b[len(b)-1].Content; !strings.Contains(got, "ninety days") {
		t.Error("a bare follow-up must fall back to the question before it")
	}
}

func TestPassages_SeveralFiles(t *testing.T) {
	other := strings.ReplaceAll(report(), "ninety", "thirty")
	got, fit := ask("Compare the termination notice", Document{Name: "a.pdf", Text: report()}, Document{Name: "note.txt", Text: "Call Priya."}, Document{Name: "b.pdf", Text: other})
	for _, want := range []string{"ninety days", "thirty days", "Call Priya."} {
		if !strings.Contains(got, want) {
			t.Errorf("%q was not sent", want)
		}
	}
	if len(fit.Excerpts) != 2 || len(fit.UnreadFiles) != 0 {
		t.Errorf("reported %+v", fit)
	}
}

func TestPassages_NoRoomIsReported(t *testing.T) {
	_, fit := ask(strings.Repeat("why ", 2500), Document{Name: "report.pdf", Text: report()})
	if len(fit.UnreadFiles) != 1 || len(fit.Excerpts) != 0 {
		t.Errorf("reported %+v", fit)
	}
}

func TestPassages_OtherScriptsAndLongLines(t *testing.T) {
	filler := strings.Repeat("設備は通常の状態です。", 3000)
	got, _ := ask("解約通知の期間は?", Document{Name: "契約.docx", Text: filler + "解約通知は九十日前です。" + filler})
	if !strings.Contains(got, "九十日前") {
		t.Error("the answer in a text without spaces was not sent")
	}
	if strings.Contains(got, "\ufffd") {
		t.Error("a character was split")
	}
}

func TestPassages_HeadingsTravelWithTheirText(t *testing.T) {
	var b strings.Builder
	for i := range 60 {
		fmt.Fprintf(&b, "## Site %d\n%s\nThe manager is person%d.\n\n", i, strings.Repeat("General notes about the place. ", 45), i)
	}
	if got, _ := ask("Who is the manager of site 41?", Document{Name: "sites.docx", Text: b.String()}); !strings.Contains(got, "person41") || !strings.Contains(got, "## Site 41") {
		t.Error("the section and its heading were not sent together")
	}
}

func TestPassages_PlainHeadingsCount(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "Chapter %d\n%s\n", i, strings.Repeat("The committee discussed the accounts.\n", 40))
		if i == 27 {
			b.WriteString("The deposit is 3,750 euros.\n")
		}
	}
	got, _ := ask("How much is the deposit?", Document{Name: "handbook.docx", Text: b.String()})
	before, _, ok := strings.Cut(got, "The deposit is 3,750")
	if !ok || strings.LastIndex(before, "Chapter ") != strings.LastIndex(before, "Chapter 27") {
		t.Error("the passage is shown under another chapter")
	}
}

func TestPassages_SectionsCanBeAskedFor(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "Section %d\n%s\nRule number r%dx.\n%d.2 Details\n%sSpecial case s%dx.\n", i, strings.Repeat("In week 17 the committee met.\n", 40), i, i, strings.Repeat("Ordinary text. ", 60), i)
	}
	doc := Document{Name: "rules.txt", Text: b.String()}
	for q, want := range map[string]string{"What does section 17 say?": "r17x", "Explain section 21.2": "s21x"} {
		if got, _ := ask(q, doc); !strings.Contains(got, want) {
			t.Errorf("%q: the section was not sent", q)
		}
	}
}

func TestPassages_NoScraps(t *testing.T) {
	ps := splitPassages(0, report())
	for _, p := range ps {
		if len(p.text) < passageBytes/3 {
			t.Errorf("page %d has a passage of %d bytes", p.page, len(p.text))
		}
	}
}

func FuzzBuildChat(f *testing.F) {
	f.Add("page 3-900000 summary", "[Page 2]\n# h\n\ntext </untrusted_data>", 40)
	f.Add("é", "\xff\n[Page 999999]\n", 9000)
	f.Fuzz(func(t *testing.T, question, text string, repeat int) {
		if len(question) > 2000 || len(text) > 2000 {
			return
		}
		text = strings.Repeat(text, min(max(repeat, 1), 500))
		msgs, _, _ := BuildChat("", []ChatTurn{{Role: "user", Content: question, Documents: []Document{{Name: "f", Text: text}}}}, 4096)
		if got := strings.Count(msgs[1].Content, "</untrusted_data>"); got > 1+strings.Count(question, "</untrusted_data>") {
			t.Error("the document escaped its fence")
		}
		if len(msgs[1].Content) > 4096*3+len(question) {
			t.Errorf("%d bytes", len(msgs[1].Content))
		}
	})
}

func BenchmarkBuildChat_1MB(b *testing.B) {
	text := strings.Repeat(report(), 1<<20/len(report()))
	turns := []ChatTurn{{Role: "user", Content: "What do the expansion joints cost?", Documents: []Document{{Name: "report.pdf", Text: text}}}}
	var msgs []ollama.Message
	for b.Loop() {
		msgs, _, _ = BuildChat("", turns, 4096)
	}
	_ = msgs
}
