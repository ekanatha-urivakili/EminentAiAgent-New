package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

type funcStreamer func(ctx context.Context, emit func(ollama.ChatChunk) error) error

func (f funcStreamer) ChatStream(ctx context.Context, _ ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	return f(ctx, emit)
}

func request(owner, key, text string) StartRequest {
	return StartRequest{OwnerID: owner, IdempotencyKey: key, Messages: []ollama.Message{{Role: "user", Content: text}}}
}

func TestManager_IdempotencyIsAtomicScopedAndBoundToBody(t *testing.T) {
	block := funcStreamer(func(ctx context.Context, _ func(ollama.ChatChunk) error) error { <-ctx.Done(); return ctx.Err() })
	m := NewManager(block, admission.NewController(64), time.Minute, 16)
	defer m.Shutdown()

	var mu sync.Mutex
	var wg sync.WaitGroup
	ids := map[string]bool{}
	for range 32 {
		wg.Go(func() {
			g, _, err := m.Start(request("alice", "k", "hi"))
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[g.ID] = true
		})
	}
	wg.Wait()
	if len(ids) != 1 {
		t.Fatalf("concurrent retries started %d generations", len(ids))
	}
	if _, _, err := m.Start(request("alice", "k", "different")); !errors.Is(err, ErrIdempotencyMismatch) {
		t.Errorf("reused key with a new body: %v", err)
	}
	bob, _, err := m.Start(request("bob", "k", "hi"))
	if err != nil || ids[bob.ID] {
		t.Errorf("keys must be scoped per owner: %v", err)
	}
	if _, ok := m.Get("alice", bob.ID); ok {
		t.Error("alice can read bob's generation")
	}
	if _, ok := m.Cancel("alice", bob.ID); ok {
		t.Error("alice can cancel bob's generation")
	}
}

func TestManager_FailsIncompleteStreamsAndEvictsFinished(t *testing.T) {
	m := NewManager(funcStreamer(func(_ context.Context, emit func(ollama.ChatChunk) error) error {
		_ = emit(ollama.ChatChunk{Message: ollama.Message{Content: "partial"}})
		return ollama.ErrIncompleteStream
	}), admission.NewController(4), time.Minute, 16)
	m.retention = 20 * time.Millisecond
	g, _, err := m.Start(request("a", "k", "hi"))
	if err != nil {
		t.Fatal(err)
	}
	g.Wait()
	if s := g.Snapshot(); s.Status != StatusFailed || s.Content != "partial" {
		t.Fatalf("got %+v", s)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		m.mu.RLock()
		n := len(m.gens) + len(m.idem)
		m.mu.RUnlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("finished generations are never evicted")
		}
	}
}

func TestRing_FreshSubscriberSeesGap(t *testing.T) {
	r := NewReplayRing(4)
	for range 10 {
		r.Publish("x", "token", strings.Repeat("a", 3))
	}
	replay, gap, _, unsub := r.Subscribe(0)
	defer unsub()
	if !gap || len(replay) != 4 {
		t.Fatalf("gap=%v replay=%d", gap, len(replay))
	}
}
