package remix

import (
	"errors"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/admission"
)

const goodStyle = `{"medium":"paper cut","palette":"teal,\n coral","light":"soft","lines":"hard edges.","texture":"grain","mood":""}`

func TestReadStyle_RepairsOnceAndKeepsTheSubjectFirst(t *testing.T) {
	m := &scripted{replies: []string{`{"medium":""}`, goodStyle}}
	s, err := ReadStyle(t.Context(), m, admission.NewController(2), "vision", []string{"cGlj"})
	if err != nil {
		t.Fatal(err)
	}
	want := "A red bicycle\nStyle: paper cut. Colors: teal, coral. Light: soft. Lines and shapes: hard edges. Texture: grain."
	if got := s.Prompt(" A red bicycle "); got != want {
		t.Errorf("got %q", got)
	}
	if len(m.reqs) != 2 || len(m.reqs[1].Messages) != 4 ||
		m.reqs[1].Messages[1].Role != "user" || m.reqs[1].Messages[2].Role != "assistant" || m.reqs[1].Messages[3].Role != "user" ||
		len(m.reqs[1].Messages[1].Images) != 1 || m.reqs[0].Model != "vision" {
		t.Errorf("unexpected requests %+v", m.reqs)
	}
}

func TestReadStyle_GivesUpAndLimitsLength(t *testing.T) {
	ctrl := admission.NewController(2)
	if _, err := ReadStyle(t.Context(), &scripted{replies: []string{"no", "{}"}}, ctrl, "m", nil); !errors.Is(err, ErrNoStyle) {
		t.Errorf("got %v", err)
	}
	long := strings.Replace(goodStyle, "paper cut", strings.Repeat("x", 5000), 1)
	s, err := ReadStyle(t.Context(), &scripted{replies: []string{long}}, ctrl, "m", nil)
	if err != nil || len(s.Medium) > maxStyleField+4 {
		t.Errorf("got %d characters, %v", len(s.Medium), err)
	}
}
