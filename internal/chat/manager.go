package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/routing"
)

// Status represents the durable lifecycle state of a generation.
type Status string

const (
	StatusQueued          Status = "queued"
	StatusRunning         Status = "running"
	StatusCancelRequested Status = "cancel_requested"
	StatusCompleted       Status = "completed"
	StatusCancelled       Status = "cancelled"
	StatusFailed          Status = "failed"
	StatusInterrupted     Status = "interrupted"
)

// Streamer abstracts Ollama streaming for clean unit testing and dependency injection.
type Streamer interface {
	ChatStream(ctx context.Context, req ollama.ChatRequest, onChunk func(ollama.ChatChunk) error) error
}

// StartRequest defines the input to start a streamed generation.
type StartRequest struct {
	Model              string
	Messages           []ollama.Message
	ManualIntent       routing.Intent
	HasImageAttachment bool
	Think              bool
	IdempotencyKey     string
}

// Snapshot captures the committed partial or terminal state of a generation.
type Snapshot struct {
	ID            string `json:"id"`
	Status        Status `json:"status"`
	Content       string `json:"content"`
	Thinking      string `json:"thinking,omitempty"`
	CheckpointSeq int64  `json:"checkpoint_seq"`
	Error         string `json:"error,omitempty"`
}

// Generation owns an independent worker context and replay ring.
// Subscriber disconnect NEVER cancels the generation; only explicit Cancel or timeout does.
type Generation struct {
	ID   string
	Ring *ReplayRing

	mu       sync.RWMutex
	status   Status
	content  strings.Builder
	thinking strings.Builder
	lastSeq  int64
	errMsg   string
	cancel   context.CancelFunc
	doneCh   chan struct{}
}

// Snapshot returns a thread-safe copy of the current generation state.
func (g *Generation) Snapshot() Snapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return Snapshot{
		ID:            g.ID,
		Status:        g.status,
		Content:       g.content.String(),
		Thinking:      g.thinking.String(),
		CheckpointSeq: g.lastSeq,
		Error:         g.errMsg,
	}
}

// Wait blocks until the generation reaches a terminal state.
func (g *Generation) Wait() {
	<-g.doneCh
}

// Manager coordinates active generations, idempotency, admission, and explicit cancellation.
type Manager struct {
	streamer    Streamer
	admission   *admission.Controller
	maxDuration time.Duration
	ringCap     int

	mu   sync.RWMutex
	gens map[string]*Generation
	idem map[string]string
}

// NewManager creates a Generation Manager backed by an admission controller and Ollama streamer.
func NewManager(streamer Streamer, ctrl *admission.Controller, maxDuration time.Duration, ringCap int) *Manager {
	if maxDuration <= 0 {
		maxDuration = 10 * time.Minute
	}
	return &Manager{
		streamer:    streamer,
		admission:   ctrl,
		maxDuration: maxDuration,
		ringCap:     ringCap,
		gens:        make(map[string]*Generation),
		idem:        make(map[string]string),
	}
}

// Start creates (or returns an existing idempotent) generation and launches its owner goroutine.
func (m *Manager) Start(req StartRequest) (*Generation, routing.Decision) {
	lastUserText := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			lastUserText = req.Messages[i].Content
			break
		}
	}
	decision := routing.Route(lastUserText, req.ManualIntent, req.HasImageAttachment)

	if req.IdempotencyKey != "" {
		m.mu.RLock()
		if existingID, ok := m.idem[req.IdempotencyKey]; ok {
			if existing, ok := m.gens[existingID]; ok {
				m.mu.RUnlock()
				return existing, decision
			}
		}
		m.mu.RUnlock()
	}

	id := newID()
	workerCtx, cancel := context.WithTimeout(context.Background(), m.maxDuration)
	gen := &Generation{
		ID:     id,
		Ring:   NewReplayRing(m.ringCap),
		status: StatusQueued,
		cancel: cancel,
		doneCh: make(chan struct{}),
	}

	m.mu.Lock()
	m.gens[id] = gen
	if req.IdempotencyKey != "" {
		m.idem[req.IdempotencyKey] = id
	}
	m.mu.Unlock()

	gen.Ring.Publish(id, "queued", map[string]any{"status": StatusQueued})
	gen.Ring.Publish(id, "route", decision)

	go m.run(workerCtx, gen, req, decision)
	return gen, decision
}

// Get retrieves a generation by ID.
func (m *Manager) Get(id string) (*Generation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.gens[id]
	return g, ok
}

// Cancel idempotently requests cancellation of an active generation.
func (m *Manager) Cancel(id string) (Snapshot, bool) {
	g, ok := m.Get(id)
	if !ok {
		return Snapshot{}, false
	}

	g.mu.Lock()
	if g.status == StatusQueued || g.status == StatusRunning {
		g.status = StatusCancelRequested
		cancel := g.cancel
		g.mu.Unlock()
		cancel()
	} else {
		g.mu.Unlock()
	}
	return g.Snapshot(), true
}

func (m *Manager) run(ctx context.Context, g *Generation, req StartRequest, decision routing.Decision) {
	defer close(g.doneCh)
	defer g.Ring.Close()
	defer g.cancel()

	lease, err := m.admission.Acquire(ctx, admission.PriorityInteractive)
	if err != nil {
		m.finish(g, err)
		return
	}
	defer lease.Release()

	g.mu.Lock()
	if g.status == StatusCancelRequested {
		g.mu.Unlock()
		m.finish(g, context.Canceled)
		return
	}
	g.status = StatusRunning
	g.mu.Unlock()

	thinkFlag := req.Think
	msgs := make([]ollama.Message, len(req.Messages))
	copy(msgs, req.Messages)
	if decision.StyleHint != "" && len(msgs) > 0 && msgs[len(msgs)-1].Role == "user" {
		// Append intent hint to the end of the user turn to keep the system preamble byte-stable.
		msgs[len(msgs)-1].Content += "\n\n[Guidance: " + decision.StyleHint + "]"
	}

	chatReq := ollama.ChatRequest{
		Model:    req.Model,
		Messages: msgs,
		Stream:   true,
		Think:    &thinkFlag,
	}

	err = m.streamer.ChatStream(ctx, chatReq, func(chunk ollama.ChatChunk) error {
		if chunk.Message.Thinking != "" {
			ev, _ := g.Ring.Publish(g.ID, "thinking", map[string]string{"delta": chunk.Message.Thinking})
			g.mu.Lock()
			g.thinking.WriteString(chunk.Message.Thinking)
			g.lastSeq = ev.Seq
			g.mu.Unlock()
		}
		if chunk.Message.Content != "" {
			ev, _ := g.Ring.Publish(g.ID, "token", map[string]string{"delta": chunk.Message.Content})
			g.mu.Lock()
			g.content.WriteString(chunk.Message.Content)
			g.lastSeq = ev.Seq
			g.mu.Unlock()
		}
		if chunk.Done {
			g.mu.Lock()
			g.status = StatusCompleted
			g.mu.Unlock()
			g.Ring.Publish(g.ID, "done", map[string]any{
				"status":         StatusCompleted,
				"prompt_tokens":  chunk.PromptEvalCount,
				"output_tokens":  chunk.EvalCount,
				"load_ns":        chunk.LoadDuration,
				"prompt_eval_ns": chunk.PromptEvalDuration,
				"eval_ns":        chunk.EvalDuration,
				"total_ns":       chunk.TotalDuration,
			})
		}
		return nil
	})
	if err != nil {
		m.finish(g, err)
	}
}

func (m *Manager) finish(g *Generation, err error) {
	g.mu.Lock()
	if g.status == StatusCompleted {
		g.mu.Unlock()
		return
	}
	switch {
	case errors.Is(err, context.Canceled) || g.status == StatusCancelRequested:
		g.status = StatusCancelled
		g.mu.Unlock()
		g.Ring.Publish(g.ID, "cancelled", map[string]any{"status": StatusCancelled})
	case errors.Is(err, context.DeadlineExceeded):
		g.status = StatusInterrupted
		g.errMsg = "generation timed out"
		g.mu.Unlock()
		g.Ring.Publish(g.ID, "error", map[string]any{"status": StatusInterrupted, "error": "generation timed out"})
	default:
		g.status = StatusFailed
		g.errMsg = err.Error()
		g.mu.Unlock()
		g.Ring.Publish(g.ID, "error", map[string]any{"status": StatusFailed, "error": err.Error()})
	}
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
