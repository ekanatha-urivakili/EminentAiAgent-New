package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// ErrIdempotencyMismatch is returned when a key is reused with a different request body.
var ErrIdempotencyMismatch = errors.New("idempotency key was already used with a different request")

// defaultRetention keeps finished generations replayable for reconnecting clients before eviction.
const defaultRetention = 10 * time.Minute

// StartRequest defines the input to start a streamed generation.
type StartRequest struct {
	OwnerID            string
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

	ownerID     string
	decision    routing.Decision
	fingerprint [sha256.Size]byte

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
	retention   time.Duration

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
		retention:   defaultRetention,
		gens:        make(map[string]*Generation),
		idem:        make(map[string]string),
	}
}

// Start creates (or returns an existing idempotent) generation and launches its owner goroutine.
// Idempotency keys are scoped to the owner and bound to the request contents.
func (m *Manager) Start(req StartRequest) (*Generation, routing.Decision, error) {
	lastUserText := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			lastUserText = req.Messages[i].Content
			break
		}
	}
	decision := routing.Route(lastUserText, req.ManualIntent, req.HasImageAttachment)

	raw, err := json.Marshal(req)
	if err != nil {
		return nil, decision, err
	}
	fingerprint := sha256.Sum256(raw)
	idemKey := ""
	if req.IdempotencyKey != "" {
		idemKey = req.OwnerID + "\x00" + req.IdempotencyKey
	}

	// Lookup and insert share one critical section, so concurrent retries cannot both start work.
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.gens[m.idem[idemKey]]; ok && idemKey != "" {
		if existing.fingerprint != fingerprint {
			return nil, decision, ErrIdempotencyMismatch
		}
		return existing, existing.decision, nil
	}

	id := newID()
	workerCtx, cancel := context.WithTimeout(context.Background(), m.maxDuration)
	gen := &Generation{
		ID:          id,
		Ring:        NewReplayRing(m.ringCap),
		ownerID:     req.OwnerID,
		decision:    decision,
		fingerprint: fingerprint,
		status:      StatusQueued,
		cancel:      cancel,
		doneCh:      make(chan struct{}),
	}
	m.gens[id] = gen
	if idemKey != "" {
		m.idem[idemKey] = id
	}

	gen.Ring.Publish(id, "queued", map[string]any{"status": StatusQueued})
	gen.Ring.Publish(id, "route", decision)

	go func() {
		m.run(workerCtx, gen, req, decision)
		time.AfterFunc(m.retention, func() { m.evict(id, idemKey) })
	}()
	return gen, decision, nil
}

func (m *Manager) evict(id, idemKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.gens, id)
	if idemKey != "" && m.idem[idemKey] == id {
		delete(m.idem, idemKey)
	}
}

// Shutdown cancels every active generation so SSE subscribers drain promptly.
func (m *Manager) Shutdown() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, g := range m.gens {
		g.cancel()
	}
}

// Get retrieves a generation by ID. Generations owned by someone else are reported as missing.
func (m *Manager) Get(ownerID, id string) (*Generation, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.gens[id]
	if !ok || g.ownerID != ownerID {
		return nil, false
	}
	return g, true
}

// Cancel idempotently requests cancellation of an active generation.
func (m *Manager) Cancel(ownerID, id string) (Snapshot, bool) {
	g, ok := m.Get(ownerID, id)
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
			g.appendDelta("thinking", &g.thinking, chunk.Message.Thinking)
		}
		if chunk.Message.Content != "" {
			g.appendDelta("token", &g.content, chunk.Message.Content)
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

// appendDelta publishes a delta and records it in the snapshot as one step. Otherwise a snapshot
// could miss text that its checkpoint sequence claims to include.
func (g *Generation) appendDelta(eventType string, dst *strings.Builder, delta string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ev, _ := g.Ring.Publish(g.ID, eventType, map[string]string{"delta": delta})
	dst.WriteString(delta)
	g.lastSeq = ev.Seq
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
