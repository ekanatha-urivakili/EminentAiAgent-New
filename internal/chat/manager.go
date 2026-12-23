package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/llm"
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

// Streamer abstracts model streaming for clean unit testing and dependency injection.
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

	// The fields below are set for turns that are saved in the database.
	ID       string            `json:"-"` // generation id; empty picks a random one
	Decision *routing.Decision `json:"-"` // already routed, with any style hint already in Messages
	Notice   any               `json:"-"` // published as a "context" event when not nil
	Recorder Recorder          `json:"-"`
}

// Recorder saves a generation outside the manager. Both methods run off the stream reader, so a slow
// database never delays tokens.
type Recorder interface {
	Checkpoint(ctx context.Context, s Snapshot) error
	// Finish commits the outcome before subscribers hear about it. Its return value is sent to them.
	Finish(ctx context.Context, r Result) (saved any, err error)
}

// Result is the terminal outcome of a generation.
type Result struct {
	Snapshot
	PromptTokens int
	OutputTokens int
	TTFT         time.Duration
	Total        time.Duration
}

const (
	checkpointInterval = 2 * time.Second
	recordTimeout      = 10 * time.Second
)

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

	started  time.Time
	mu       sync.RWMutex
	ttft     time.Duration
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
	workers     sync.WaitGroup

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
	if req.Decision != nil {
		decision = *req.Decision
	}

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

	id := req.ID
	if id == "" {
		id = newID()
	}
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
		started:     time.Now(),
	}
	m.gens[id] = gen
	if idemKey != "" {
		m.idem[idemKey] = id
	}

	gen.Ring.Publish(id, "queued", map[string]any{"status": StatusQueued})
	gen.Ring.Publish(id, "route", decision)
	if req.Notice != nil {
		gen.Ring.Publish(id, "context", req.Notice)
	}

	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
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

// Drain waits until every generation has been recorded, or ctx ends. Call it after Shutdown.
func (m *Manager) Drain(ctx context.Context) error {
	done := make(chan struct{})
	go func() { m.workers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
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

	stopCheckpoints := g.checkpoint(req.Recorder)
	final, err := m.stream(ctx, g, req, decision)
	stopCheckpoints()
	m.finish(g, req.Recorder, final, err)
}

// stream runs the model while holding the inference lane. The lane is free again when it returns, so
// saving the reply never blocks the next request.
func (m *Manager) stream(ctx context.Context, g *Generation, req StartRequest, decision routing.Decision) (final ollama.ChatChunk, err error) {
	lease, err := m.admission.Acquire(ctx, admission.PriorityInteractive)
	if err != nil {
		return final, err
	}
	defer lease.Release()

	g.mu.Lock()
	if g.status == StatusCancelRequested {
		g.mu.Unlock()
		return final, context.Canceled
	}
	g.status = StatusRunning
	g.mu.Unlock()
	g.Ring.Publish(g.ID, "progress", map[string]any{"status": StatusRunning})

	msgs := make([]ollama.Message, len(req.Messages))
	copy(msgs, req.Messages)
	if req.Decision == nil && decision.StyleHint != "" && len(msgs) > 0 && msgs[len(msgs)-1].Role == "user" {
		// Append intent hint to the end of the user turn to keep the system preamble byte-stable.
		msgs[len(msgs)-1].Content += "\n\n[Guidance: " + decision.StyleHint + "]"
	}

	err = m.streamer.ChatStream(ctx, ollama.ChatRequest{
		Model:    req.Model,
		Messages: msgs,
		Stream:   true,
		Think:    &req.Think,
	}, func(chunk ollama.ChatChunk) error {
		if chunk.Message.Thinking != "" {
			g.appendDelta("thinking", &g.thinking, chunk.Message.Thinking)
		}
		if chunk.Message.Content != "" {
			g.appendDelta("token", &g.content, chunk.Message.Content)
		}
		if chunk.Done {
			final = chunk
		}
		return nil
	})
	if err == nil && final.DoneReason == "length" {
		g.appendDelta("token", &g.content, cutOffNote)
	}
	return final, err
}

// cutOffNote is part of the reply, so that it is still there when the chat is opened again.
const cutOffNote = "\n\n*[The reply stops here because the model reached its output limit.]*"

// checkpoint saves the partial reply periodically until the returned function is called.
func (g *Generation) checkpoint(rec Recorder) (stop func()) {
	if rec == nil {
		return func() {}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(checkpointInterval)
		defer ticker.Stop()
		var saved int64
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				snap := g.Snapshot()
				if snap.CheckpointSeq == saved {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
				if err := rec.Checkpoint(ctx, snap); err != nil {
					slog.Warn("generation_checkpoint_failed", "generation", g.ID, "error", err)
				} else {
					saved = snap.CheckpointSeq
				}
				cancel()
			}
		}
	}()
	return func() { close(quit); <-done }
}

// appendDelta publishes a delta and records it in the snapshot as one step. Otherwise a snapshot
// could miss text that its checkpoint sequence claims to include.
func (g *Generation) appendDelta(eventType string, dst *strings.Builder, delta string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ttft == 0 {
		g.ttft = time.Since(g.started)
	}
	ev, _ := g.Ring.Publish(g.ID, eventType, map[string]string{"delta": delta})
	dst.WriteString(delta)
	g.lastSeq = ev.Seq
}

// finish decides the outcome, records it, and only then tells subscribers.
func (m *Manager) finish(g *Generation, rec Recorder, final ollama.ChatChunk, err error) {
	g.mu.RLock()
	cancelRequested, ttft := g.status == StatusCancelRequested, g.ttft
	g.mu.RUnlock()

	var apiErr *llm.Error
	status, errMsg := StatusCompleted, ""
	switch {
	case err == nil: // the model finished, even if a cancel arrived at the same moment
	case errors.Is(err, context.Canceled) || cancelRequested:
		status = StatusCancelled
	case errors.Is(err, context.DeadlineExceeded):
		status, errMsg = StatusInterrupted, "generation timed out"
	case errors.Is(err, ollama.ErrUnreachable):
		slog.Warn("ollama_unreachable", "generation", g.ID, "error", err)
		status, errMsg = StatusFailed, ollama.ErrUnreachable.Error()
	case errors.As(err, &apiErr):
		slog.Warn("model_api_failed", "generation", g.ID, "error", apiErr)
		status, errMsg = StatusFailed, apiErr.UserMessage()
	default:
		status, errMsg = StatusFailed, err.Error()
	}

	payload := map[string]any{}
	if rec != nil {
		snap := g.Snapshot()
		snap.Status, snap.Error = status, errMsg
		ctx, cancel := context.WithTimeout(context.Background(), recordTimeout) // outlives a cancelled turn
		saved, recErr := rec.Finish(ctx, Result{
			Snapshot:     snap,
			PromptTokens: final.PromptEvalCount,
			OutputTokens: final.EvalCount,
			TTFT:         ttft,
			Total:        time.Since(g.started),
		})
		cancel()
		if recErr != nil {
			slog.Error("generation_save_failed", "generation", g.ID, "error", recErr)
			status, errMsg = StatusFailed, "the reply could not be saved"
		} else {
			payload["saved"] = saved
		}
	}

	g.mu.Lock()
	g.status, g.errMsg = status, errMsg
	g.mu.Unlock()

	payload["status"] = status
	event := "error"
	switch status {
	case StatusCompleted:
		event = "done"
		payload["prompt_tokens"] = final.PromptEvalCount
		payload["output_tokens"] = final.EvalCount
		payload["load_ns"] = final.LoadDuration
		payload["prompt_eval_ns"] = final.PromptEvalDuration
		payload["eval_ns"] = final.EvalDuration
		payload["total_ns"] = final.TotalDuration
	case StatusCancelled:
		event = "cancelled"
	default:
		payload["error"] = errMsg
	}
	g.Ring.Publish(g.ID, event, payload)
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
