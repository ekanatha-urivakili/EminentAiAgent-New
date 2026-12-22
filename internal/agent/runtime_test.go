package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/policy"
)

func TestAgentRun_FreesGPULaneOnHITLApprovalAndEnforcesTaint(t *testing.T) {
	ctrl := admission.NewController(4)

	turn := 0
	modelStep := func(_ context.Context, _ *RunSnapshot, history []StepRecord) (StepProposal, error) {
		turn++
		switch turn {
		case 1:
			// Step 1: External web fetch (marks run tainted).
			return StepProposal{Tool: "web.fetch", Args: json.RawMessage(`{"url":"https://example.com"}`), TokensUsed: 100}, nil
		case 2:
			// Step 2: Mutating write_file after taint -> MUST ask even though write_file is in remembered Allow!
			return StepProposal{Tool: "write_file", Args: json.RawMessage(`{"path":"out.txt","content":"hi"}`), TokensUsed: 100}, nil
		default:
			return StepProposal{FinalAnswer: "Completed safely after approval."}, nil
		}
	}

	execTool := func(_ context.Context, tool string, _ json.RawMessage) (string, bool, error) {
		if tool == "web.fetch" {
			return "external page text", true, nil // externalTaint = true
		}
		return "file written", false, nil
	}

	// Remembered Allow for both web.fetch and write_file.
	remembered := []policy.Rule{
		{Tool: "web.fetch", Effect: policy.EffectAllow},
		{Tool: "write_file", Effect: policy.EffectAllow},
	}

	run := StartRun("fetch and write", 10, ctrl, modelStep, execTool, remembered)

	// Wait until run pauses at AwaitingApproval on write_file due to taint escalation.
	deadline := time.Now().Add(2 * time.Second)
	var snap RunSnapshot
	for time.Now().Before(deadline) {
		snap = run.Snapshot()
		if snap.State == StateAwaitingApproval && snap.PendingApproval != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap.State != StateAwaitingApproval || snap.PendingApproval == nil {
		t.Fatalf("expected StateAwaitingApproval due to taint, got %+v", snap)
	}
	if !snap.PendingApproval.TaintForced {
		t.Fatalf("expected TaintForced=true on pending approval, got %+v", snap.PendingApproval)
	}

	// CRITICAL INVARIANT: GPU lane MUST be free while awaiting human approval!
	chatCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	lease, err := ctrl.Acquire(chatCtx, admission.PriorityInteractive)
	if err != nil {
		t.Fatalf("GPU lane was NOT freed during AwaitingApproval: %v", err)
	}
	lease.Release()

	// Approve exact step & digest and verify completion.
	if err := run.Decide(snap.PendingApproval.StepID, snap.PendingApproval.ActionDigest, true); err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	run.Wait()

	final := run.Snapshot()
	if final.State != StateDone || final.FinalAnswer != "Completed safely after approval." {
		t.Fatalf("expected StateDone, got %+v", final)
	}
}
