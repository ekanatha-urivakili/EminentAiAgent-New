package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
)

func waitPending(t *testing.T, r *Run, notStep string) *PendingApproval {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if p := r.Snapshot().PendingApproval; p != nil && p.StepID != notStep {
			return p
		}
	}
	t.Fatal("no pending approval")
	return nil
}

func TestDecide_RequiresDigestAndNeverLeaksToNextStep(t *testing.T) {
	turn, executed := 0, 0
	model := func(context.Context, *RunSnapshot, []StepRecord) (StepProposal, error) {
		turn++
		switch turn {
		case 1:
			return StepProposal{Tool: "write_file", Args: json.RawMessage(`{"path":"a"}`)}, nil
		case 2:
			return StepProposal{Tool: "write_file", Args: json.RawMessage(`{"path":"b"}`)}, nil
		}
		return StepProposal{FinalAnswer: "done"}, nil
	}
	exec := func(context.Context, string, json.RawMessage) (string, bool, error) {
		executed++
		return "ok", false, nil
	}
	r := StartRun("g", 5, admission.NewController(2), model, exec, nil)

	first := waitPending(t, r, "")
	if err := r.Decide(first.StepID, "", true); err == nil {
		t.Fatal("an approval without a digest must be refused")
	}
	if err := r.Decide(first.StepID, first.ActionDigest, false); err != nil {
		t.Fatal(err)
	}
	second := waitPending(t, r, first.StepID)
	if err := r.Decide(first.StepID, first.ActionDigest, true); err == nil {
		t.Fatal("a stale approval must not apply to a later step")
	}
	if err := r.Decide(second.StepID, second.ActionDigest, false); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if executed != 0 {
		t.Fatalf("rejected tools ran %d times", executed)
	}
	if s := r.Snapshot(); s.State != StateDone {
		t.Fatalf("state %s", s.State)
	}
}

func TestRun_LoopDetectorIgnoresFormattingAndToolErrorsAreBounded(t *testing.T) {
	turn := 0
	model := func(context.Context, *RunSnapshot, []StepRecord) (StepProposal, error) {
		turn++
		return StepProposal{Tool: "read_file", Args: json.RawMessage(`{"path":` + strings.Repeat(" ", turn) + `"a"}`)}, nil
	}
	exec := func(context.Context, string, json.RawMessage) (string, bool, error) {
		return "", true, errors.New(strings.Repeat("x", 100_000))
	}
	r := StartRun("g", 20, admission.NewController(2), model, exec, nil)
	r.Wait()
	s := r.Snapshot()
	if len(s.Steps) != 2 || !strings.Contains(s.HaltReason, "loop") {
		t.Fatalf("loop not caught: steps=%d reason=%q", len(s.Steps), s.HaltReason)
	}
	if res := s.Steps[0].Result; len(res) > 9000 || !strings.HasPrefix(res, "<untrusted_data") {
		t.Fatalf("external error text must be bounded and wrapped, got %d bytes", len(res))
	}
}

func TestRun_CancelDuringModelStepIsReportedAsCancelled(t *testing.T) {
	started := make(chan struct{})
	model := func(ctx context.Context, _ *RunSnapshot, _ []StepRecord) (StepProposal, error) {
		close(started)
		<-ctx.Done()
		return StepProposal{}, ctx.Err()
	}
	r := StartRun("g", 5, admission.NewController(2), model, nil, nil)
	<-started
	r.Cancel()
	r.Wait()
	if s := r.Snapshot(); s.State != StateHalted || s.HaltReason != "cancelled" {
		t.Fatalf("state=%s reason=%q", s.State, s.HaltReason)
	}
}
