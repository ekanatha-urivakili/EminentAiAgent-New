package policy

import (
	"encoding/json"
	"testing"
)

func TestEvaluate_TaintOverridesRememberedAllowOnWrites(t *testing.T) {
	remembered := []Rule{{Tool: "write_file", Effect: EffectAllow}}
	args := json.RawMessage(`{"path":"notes.md","content":"hello"}`)

	// Untainted run honors remembered Allow rule.
	clean := Evaluate("write_file", args, false, remembered)
	if clean.Effect != EffectAllow {
		t.Fatalf("expected allow for untainted write_file, got %+v", clean)
	}

	// Tainted run MUST escalate back to Ask.
	tainted := Evaluate("write_file", args, true, remembered)
	if tainted.Effect != EffectAsk || !tainted.TaintOverride {
		t.Fatalf("expected taint override to Ask, got %+v", tainted)
	}

	// delete_path ALWAYS asks even if remembered Allow is passed.
	del := Evaluate("delete_path", json.RawMessage(`{"path":"a.txt"}`), false, []Rule{{Tool: "delete_path", Effect: EffectAllow}})
	if del.Effect != EffectAsk {
		t.Fatalf("expected delete_path to always ask, got %+v", del)
	}
}

func TestComputeActionDigest_CanonicalJSONOrder(t *testing.T) {
	d1 := ComputeActionDigest("write_file", json.RawMessage(`{"b":2,"a":1}`))
	d2 := ComputeActionDigest("write_file", json.RawMessage(`{"a": 1, "b": 2}`))
	if d1 != d2 {
		t.Fatalf("canonical action digest mismatch: %s vs %s", d1, d2)
	}
}
