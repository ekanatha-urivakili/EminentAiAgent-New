package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/llm"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/policy"
)

// State represents the durable state of an agent run.
type State string

const (
	StateThinking         State = "thinking"
	StateAwaitingApproval State = "awaiting_approval"
	StateExecuting        State = "executing"
	StateDone             State = "done"
	StateHalted           State = "halted"
)

// StepProposal is returned by the LLM planner/model on each agent iteration.
type StepProposal struct {
	FinalAnswer string          `json:"final_answer,omitempty"`
	Tool        string          `json:"tool,omitempty"`
	Args        json.RawMessage `json:"args,omitempty"`
	TokensUsed  int             `json:"tokens_used,omitempty"`
}

// ModelStepFn abstracts one LLM reasoning turn (backed by Ollama or CloudWeGo Eino ChatModel).
type ModelStepFn func(ctx context.Context, run *RunSnapshot, history []StepRecord) (StepProposal, error)

// ToolExecFn executes an authorized tool inside its sandbox/MCP boundary.
// Returns (output, externalTaint, error).
type ToolExecFn func(ctx context.Context, tool string, args json.RawMessage) (string, bool, error)

// StepRecord captures one executed or denied agent step.
type StepRecord struct {
	ID           string          `json:"id"`
	Seq          int             `json:"seq"`
	Tool         string          `json:"tool"`
	Args         json.RawMessage `json:"args"`
	ActionDigest string          `json:"action_digest"`
	Decision     string          `json:"decision"`
	Result       string          `json:"result,omitempty"`
}

// PendingApproval binds a paused HITL step to its exact action digest.
type PendingApproval struct {
	StepID       string          `json:"step_id"`
	Tool         string          `json:"tool"`
	Args         json.RawMessage `json:"args"`
	ActionDigest string          `json:"action_digest"`
	Reason       string          `json:"reason"`
	TaintForced  bool            `json:"taint_forced"`
	ExpiresAt    time.Time       `json:"expires_at"`
}

// RunSnapshot is a thread-safe point-in-time view of an agent run.
type RunSnapshot struct {
	ID              string           `json:"id"`
	Goal            string           `json:"goal"`
	State           State            `json:"state"`
	Tainted         bool             `json:"tainted"`
	FinalAnswer     string           `json:"final_answer,omitempty"`
	HaltReason      string           `json:"halt_reason,omitempty"`
	PendingApproval *PendingApproval `json:"pending_approval,omitempty"`
	Steps           []StepRecord     `json:"steps"`
}

// Per-call ceilings, so a hung model or tool cannot outlive the run's wall-clock budget.
const (
	runActiveBudget  = 10 * time.Minute
	runTokenBudget   = 60000
	modelStepTimeout = 5 * time.Minute
	toolExecTimeout  = 60 * time.Second
	approvalTTL      = 5 * time.Minute
)

// Run owns the execution loop of one agent run with HITL interrupt/resume.
type Run struct {
	id         string
	goal       string
	admission  *admission.Controller
	budget     *guardrails.RunBudget
	modelStep  ModelStepFn
	execTool   ToolExecFn
	remembered []policy.Rule
	onStep     func(StepRecord, bool)
	onPause    func(runID string, pending PendingApproval)

	mu         sync.RWMutex
	state      State
	tainted    bool
	final      string
	haltReason string
	pending    *PendingApproval
	steps      []StepRecord
	// approvalCh is created per pending step, so a late decision can never authorize a later step.
	approvalCh chan bool

	doneCh chan struct{}
	cancel context.CancelFunc
}

// Option customizes a run at creation.
type Option func(*Run)

// WithStepObserver registers fn to receive each step once its outcome is known, for auditing.
// It is called synchronously from the run loop.
func WithStepObserver(fn func(step StepRecord, tainted bool)) Option {
	return func(r *Run) { r.onStep = fn }
}

// WithPauseObserver registers fn to hear when the run starts to wait for a person. It does not hold up the run.
func WithPauseObserver(fn func(runID string, pending PendingApproval)) Option {
	return func(r *Run) { r.onPause = fn }
}

// StartRun launches a new bounded agent run.
func StartRun(
	goal string,
	stepBudget int,
	ctrl *admission.Controller,
	modelStep ModelStepFn,
	execTool ToolExecFn,
	remembered []policy.Rule,
	opts ...Option,
) *Run {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Run{
		id:         uuid.NewString(),
		goal:       goal,
		admission:  ctrl,
		budget:     guardrails.NewRunBudget(stepBudget, runTokenBudget, runActiveBudget),
		modelStep:  modelStep,
		execTool:   execTool,
		remembered: remembered,
		state:      StateThinking,
		doneCh:     make(chan struct{}),
		cancel:     cancel,
	}
	for _, opt := range opts {
		opt(r)
	}
	go r.loop(ctx)
	return r
}

// Snapshot returns a safe copy of the run's current state.
func (r *Run) Snapshot() RunSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stepsCopy := make([]StepRecord, len(r.steps))
	copy(stepsCopy, r.steps)
	var pendCopy *PendingApproval
	if r.pending != nil {
		cp := *r.pending
		pendCopy = &cp
	}
	return RunSnapshot{
		ID:              r.id,
		Goal:            r.goal,
		State:           r.state,
		Tainted:         r.tainted,
		FinalAnswer:     r.final,
		HaltReason:      r.haltReason,
		PendingApproval: pendCopy,
		Steps:           stepsCopy,
	}
}

// Decide submits a human approval or rejection bound to the exact stepID and actionDigest.
func (r *Run) Decide(stepID, actionDigest string, approved bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	pend := r.pending
	if pend == nil || pend.StepID != stepID {
		return errors.New("no matching pending approval for step")
	}
	if pend.ActionDigest != actionDigest {
		return errors.New("action digest mismatch")
	}
	if time.Now().After(pend.ExpiresAt) {
		return errors.New("approval expired")
	}
	select {
	case r.approvalCh <- approved:
		return nil
	default:
		return errors.New("approval already submitted")
	}
}

// Cancel terminates the agent run cleanly.
func (r *Run) Cancel() {
	r.cancel()
}

// Done is closed when the run reaches Done or Halted.
func (r *Run) Done() <-chan struct{} {
	return r.doneCh
}

// Wait blocks until the run reaches Done or Halted.
func (r *Run) Wait() {
	<-r.doneCh
}

func (r *Run) loop(ctx context.Context) {
	defer close(r.doneCh)
	defer r.cancel()

	seq := 0
	for {
		if ctx.Err() != nil {
			r.halt("cancelled")
			return
		}

		// 1. Acquire GPU lane ONLY for the LLM reasoning call, then release BEFORE policy/approval/tool I/O!
		proposal, stepDur, err := r.runModelStep(ctx)
		if ctx.Err() != nil {
			r.halt("cancelled")
			return
		}
		if err != nil {
			var apiErr *llm.Error
			switch {
			case errors.As(err, &apiErr):
				r.halt(apiErr.UserMessage())
			case errors.Is(err, ollama.ErrUnreachable):
				r.halt(ollama.ErrUnreachable.Error())
			default:
				r.halt(fmt.Sprintf("model step failed: %v", err))
			}
			return
		}

		if proposal.Tool == "" {
			r.mu.Lock()
			r.state = StateDone
			r.final = proposal.FinalAnswer
			r.mu.Unlock()
			return
		}

		// 2. Enforce programmatic circuit breakers (step/token/wall-clock/3x loop).
		if err := r.budget.RecordStep(proposal.Tool, policy.CanonicalArgs(proposal.Args), proposal.TokensUsed, stepDur); err != nil {
			r.halt(err.Error())
			return
		}

		seq++
		stepID := uuid.NewString()

		// 3. Evaluate least-privilege policy & taint state (GPU lane is already FREE).
		r.mu.RLock()
		tainted := r.tainted
		r.mu.RUnlock()
		dec := policy.Evaluate(proposal.Tool, proposal.Args, tainted, r.remembered)

		rec := StepRecord{
			ID:           stepID,
			Seq:          seq,
			Tool:         proposal.Tool,
			Args:         proposal.Args,
			ActionDigest: dec.ActionDigest,
			Decision:     string(dec.Effect),
		}

		switch dec.Effect {
		case policy.EffectAllow:
		case policy.EffectAsk:
			// Pause for HITL approval while keeping GPU lane completely FREE.
			approvalCh := make(chan bool, 1)
			r.mu.Lock()
			r.approvalCh = approvalCh
			r.state = StateAwaitingApproval
			r.pending = &PendingApproval{
				StepID:       stepID,
				Tool:         proposal.Tool,
				Args:         proposal.Args,
				ActionDigest: dec.ActionDigest,
				Reason:       dec.Reason,
				TaintForced:  dec.TaintOverride,
				ExpiresAt:    time.Now().Add(approvalTTL),
			}
			pending := *r.pending
			r.mu.Unlock()
			if r.onPause != nil {
				go r.onPause(r.id, pending)
			}

			timer := time.NewTimer(approvalTTL)
			select {
			case <-ctx.Done():
				timer.Stop()
				r.halt("cancelled while awaiting approval")
				return
			case <-timer.C:
				r.clearPending()
				rec.Decision = "expired"
				rec.Result = "Approval timed out"
				r.appendStep(rec)
				continue
			case approved := <-approvalCh:
				timer.Stop()
				r.clearPending()
				if !approved {
					rec.Decision = "rejected"
					rec.Result = "Rejected by user"
					r.appendStep(rec)
					continue
				}
				rec.Decision = "approved"
			}
		default: // EffectDeny, and fail closed on anything unrecognized.
			rec.Result = "Denied by policy: " + dec.Reason
			r.appendStep(rec)
			continue
		}

		// 4. Execute authorized tool inside sandbox/MCP boundary.
		r.mu.Lock()
		r.state = StateExecuting
		r.mu.Unlock()

		toolStart := time.Now()
		toolCtx, cancelTool := context.WithTimeout(ctx, toolExecTimeout)
		out, externalTaint, execErr := r.execTool(toolCtx, proposal.Tool, proposal.Args)
		cancelTool()
		if execErr != nil {
			out = "Tool error: " + execErr.Error()
		}
		if externalTaint {
			r.mu.Lock()
			r.tainted = true
			r.mu.Unlock()
			out = guardrails.WrapUntrustedData(proposal.Tool, out)
		} else {
			out = guardrails.TruncateToolOutput(out)
		}
		rec.Result = out
		r.appendStep(rec)
		if err := r.budget.RecordActive(time.Since(toolStart)); err != nil {
			r.halt(err.Error())
			return
		}

		r.mu.Lock()
		r.state = StateThinking
		r.mu.Unlock()
	}
}

// runModelStep returns the proposal and the inference time, excluding time spent queued for the lane.
func (r *Run) runModelStep(ctx context.Context) (StepProposal, time.Duration, error) {
	lease, err := r.admission.Acquire(ctx, admission.PriorityAgent)
	if err != nil {
		return StepProposal{}, 0, err
	}
	defer lease.Release() // Guaranteed release before policy/HITL/tool execution.

	ctx, cancel := context.WithTimeout(ctx, modelStepTimeout)
	defer cancel()

	snap := r.Snapshot()
	start := time.Now()
	proposal, err := r.modelStep(ctx, &snap, snap.Steps)
	return proposal, time.Since(start), err
}

func (r *Run) appendStep(rec StepRecord) {
	r.mu.Lock()
	r.steps = append(r.steps, rec)
	tainted := r.tainted
	r.mu.Unlock()
	if r.onStep != nil {
		r.onStep(rec, tainted)
	}
}

func (r *Run) clearPending() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = nil
	r.state = StateThinking
}

func (r *Run) halt(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = StateHalted
	r.haltReason = reason
	r.pending = nil
}
