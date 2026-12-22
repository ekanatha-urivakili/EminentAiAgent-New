package remix

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

// scripted answers each call with the next reply.
type scripted struct {
	replies []string
	reqs    []ollama.ChatRequest
}

func (s *scripted) ChatStream(_ context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	s.reqs = append(s.reqs, req)
	return emit(ollama.ChatChunk{Message: ollama.Message{Content: s.replies[len(s.reqs)-1]}, Done: true})
}

func reply(t *testing.T, change func(*Plan)) string {
	t.Helper()
	p := Plan{Content: "Drink water", Style: "paper cut art", Description: "Stay fresh. #water", Pictures: []Picture{
		{Title: "One", Scene: "A glass on\n a table", Words: `Drink "more" water`, Caption: "First"}, {Title: "Two", Scene: "A river", Caption: "Second"},
	}}
	if change != nil {
		change(&p)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMakePlan_RepairsOnceThenFails(t *testing.T) {
	short := reply(t, func(p *Plan) { p.Pictures = p.Pictures[:1] })
	ctrl := admission.NewController(2)
	in := Input{Model: "m", Wish: "paper cut", References: []string{"aQ=="}, Count: 2}

	m := &scripted{replies: []string{short, reply(t, nil)}}
	plan, err := MakePlan(t.Context(), m, ctrl, in)
	if err != nil || len(plan.Pictures) != 2 || len(m.reqs) != 2 {
		t.Fatalf("got %+v %v after %d calls", plan, err, len(m.reqs))
	}
	first := m.reqs[0].Messages
	if user := first[len(first)-1]; len(user.Images) != 1 || !strings.Contains(user.Content, "exactly 2 new pictures") || !strings.Contains(user.Content, "paper cut") {
		t.Errorf("asked %+v", user)
	}

	for name, bad := range map[string]string{
		"too few":       short,
		"cut off":       reply(t, nil)[:80],
		"unknown field": `{"tool":"shell"}`,
		"no style":      reply(t, func(p *Plan) { p.Style = " " }),
		"no scene":      reply(t, func(p *Plan) { p.Pictures[1].Scene = "" }),
	} {
		m := &scripted{replies: []string{bad, bad}}
		_, err := MakePlan(t.Context(), m, ctrl, in)
		if !errors.Is(err, ErrNoPlan) || len(m.reqs) != 2 {
			t.Errorf("%s: got %v after %d calls", name, err, len(m.reqs))
		}
		if err != nil && strings.Contains(err.Error(), "water") {
			t.Errorf("%s: the error, which is logged, quotes the reply: %v", name, err)
		}
	}
	if lease, err := ctrl.Acquire(t.Context(), admission.PriorityInteractive); err != nil {
		t.Error("the gpu lane is still held")
	} else {
		lease.Release()
	}
}

func TestPlan_PromptKeepsOneStyleAndTheWords(t *testing.T) {
	plan, err := parse(reply(t, nil), 2)
	if err != nil {
		t.Fatal(err)
	}
	one, two := plan.Prompt(0), plan.Prompt(1)
	if !strings.Contains(one, "A glass on a table") || !strings.Contains(one, `"Drink 'more' water"`) || !strings.Contains(two, "No text") {
		t.Errorf("got %q and %q", one, two)
	}
	if !strings.Contains(one, "paper cut art") || !strings.Contains(two, "paper cut art") {
		t.Error("the pictures do not share the style")
	}
}
