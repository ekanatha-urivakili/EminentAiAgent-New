package chat

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

type fakeRecorder struct {
	finished chan Result
	err      error
	gate     chan struct{} // when set, Finish waits for it
}

func (f *fakeRecorder) Checkpoint(context.Context, Snapshot) error { return nil }
func (f *fakeRecorder) Finish(ctx context.Context, r Result) (any, error) {
	if f.gate != nil {
		<-f.gate
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	f.finished <- r
	return map[string]string{"message_id": "m1"}, f.err
}

func terminal(t *testing.T, g *Generation) (Event, map[string]any) {
	t.Helper()
	g.Wait()
	events, _, _, _ := g.Ring.Subscribe(0)
	last := events[len(events)-1]
	data := map[string]any{}
	_ = json.Unmarshal(last.Data, &data)
	return last, data
}

func TestRecorder_SavesBeforeDoneAndFreesTheLane(t *testing.T) {
	ctrl := admission.NewController(4)
	m := NewManager(funcStreamer(func(_ context.Context, emit func(ollama.ChatChunk) error) error {
		return emit(ollama.ChatChunk{Message: ollama.Message{Content: "answer"}, Done: true, EvalCount: 7})
	}), ctrl, time.Minute, 16)
	rec := &fakeRecorder{finished: make(chan Result, 1), gate: make(chan struct{})}
	req := request("a", "", "hi")
	req.ID, req.Recorder = "gen-1", rec
	g, _, err := m.Start(req)
	if err != nil || g.ID != "gen-1" {
		t.Fatalf("start: %v %v", g, err)
	}

	// While the save is stuck, the lane must already be free and no client may have seen "done".
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lease, err := ctrl.Acquire(ctx, admission.PriorityInteractive)
	if err != nil {
		t.Fatal("the inference lane is held while saving")
	}
	lease.Release()
	if s := g.Snapshot(); s.Status == StatusCompleted {
		t.Error("completed before the reply was saved")
	}
	close(rec.gate)
	r := <-rec.finished
	if r.Status != StatusCompleted || r.Content != "answer" || r.OutputTokens != 7 {
		t.Errorf("recorded %+v", r)
	}
	ev, data := terminal(t, g)
	if ev.Type != "done" || data["saved"].(map[string]any)["message_id"] != "m1" {
		t.Errorf("terminal event %s %v", ev.Type, data)
	}
}

func TestRecorder_CancelStillSavesThePartial(t *testing.T) {
	streaming := make(chan struct{})
	m := NewManager(funcStreamer(func(ctx context.Context, emit func(ollama.ChatChunk) error) error {
		_ = emit(ollama.ChatChunk{Message: ollama.Message{Content: "part"}})
		close(streaming)
		<-ctx.Done()
		return ctx.Err()
	}), admission.NewController(4), time.Minute, 16)
	rec := &fakeRecorder{finished: make(chan Result, 1)}
	req := request("a", "", "hi")
	req.Recorder = rec
	g, _, _ := m.Start(req)
	<-streaming
	m.Cancel("a", g.ID)
	if r := <-rec.finished; r.Status != StatusCancelled || r.Content != "part" {
		t.Errorf("recorded %+v", r)
	}
	if ev, _ := terminal(t, g); ev.Type != "cancelled" {
		t.Errorf("terminal event %s", ev.Type)
	}
	if err := m.Drain(context.Background()); err != nil {
		t.Error(err)
	}
}

func TestRecorder_FailedSaveIsReportedAsAnError(t *testing.T) {
	m := NewManager(funcStreamer(func(_ context.Context, emit func(ollama.ChatChunk) error) error {
		return emit(ollama.ChatChunk{Message: ollama.Message{Content: "x"}, Done: true})
	}), admission.NewController(4), time.Minute, 16)
	req := request("a", "", "hi")
	req.Recorder = &fakeRecorder{finished: make(chan Result, 1), err: errors.New("db down")}
	g, _, _ := m.Start(req)
	if ev, data := terminal(t, g); ev.Type != "error" || data["error"] != "the reply could not be saved" {
		t.Errorf("terminal event %s %v", ev.Type, data)
	}
}
