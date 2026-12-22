package policy

import (
	"encoding/json"
	"testing"
)

func TestEvaluate_TaintFailsClosedForNonReadOnlyTools(t *testing.T) {
	// "spreadsheet" contains "read", "budget" contains "get": name heuristics must not grant trust.
	for _, tool := range []string{"mcp.spreadsheet.update", "mcp.budget.delete", "mcp.x.delete_list", "web.fetch", "brand_new_tool"} {
		d := Evaluate(tool, nil, true, []Rule{{Tool: tool, Effect: EffectAllow}})
		if d.Effect != EffectAsk || !d.TaintOverride {
			t.Errorf("%s: tainted run got %+v, want ask with taint override", tool, d)
		}
	}
	if d := Evaluate("read_file", nil, true, nil); d.Effect != EffectAllow {
		t.Errorf("read_file should stay allowed when tainted, got %+v", d)
	}
}

func TestEvaluate_DenyWinsAndUnknownEffectIsIgnored(t *testing.T) {
	rules := []Rule{{Tool: "delete_path", Effect: EffectAllow}, {Tool: "delete_path", Effect: EffectDeny}}
	if d := Evaluate("delete_path", nil, false, rules); d.Effect != EffectDeny {
		t.Errorf("deny rule must win, got %+v", d)
	}
	if d := Evaluate("write_file", nil, false, []Rule{{Tool: "write_file", Effect: "bogus"}}); d.Effect != EffectAsk {
		t.Errorf("unknown effect must fall back to ask, got %+v", d)
	}
}

func TestComputeActionDigest_DistinguishesLargeIntegers(t *testing.T) {
	a := ComputeActionDigest("t", json.RawMessage(`{"id":9007199254740992}`))
	b := ComputeActionDigest("t", json.RawMessage(`{"id":9007199254740993}`))
	if a == b {
		t.Fatal("different integers produced the same approval digest")
	}
}
