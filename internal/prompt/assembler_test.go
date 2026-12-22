package prompt

import (
	"encoding/json"
	"testing"
)

func TestAssemble_PrefixIsByteIdenticalAcrossTurnsAndToolOrders(t *testing.T) {
	toolsA := []ToolDef{
		{Name: "write_file", Description: "Write file", Parameters: json.RawMessage(`{"type":"object"}`)},
		{Name: "read_file", Description: "Read file", Parameters: json.RawMessage(`{"type":"object"}`)},
	}
	toolsB := []ToolDef{
		{Name: "read_file", Description: "Read file", Parameters: json.RawMessage(`{"type":"object"}`)},
		{Name: "write_file", Description: "Write file", Parameters: json.RawMessage(`{"type":"object"}`)},
	}

	hist1 := []HistoryTurn{
		{Role: "user", Content: "Hello", PromptSuffix: "Be concise"},
		{Role: "assistant", Content: "Hi there"},
	}

	msgs1, ver1 := Assemble(toolsA, hist1, "Turn 2", "")
	msgs2, ver2 := Assemble(toolsB, append(hist1, HistoryTurn{Role: "user", Content: "Turn 2"}, HistoryTurn{Role: "assistant", Content: "Answer 2"}), "Turn 3", "")

	if ver1 != ver2 {
		t.Fatalf("prompt version drifted despite identical tools: %s vs %s", ver1, ver2)
	}
	// Every message in msgs1 must match msgs2 byte-for-byte at the same index (KV prefix reuse).
	for i := range msgs1 {
		if msgs1[i].Role != msgs2[i].Role || msgs1[i].Content != msgs2[i].Content {
			t.Fatalf("prefix mismatch at index %d:\n  turn1=%+v\n  turn2=%+v", i, msgs1[i], msgs2[i])
		}
	}
}
