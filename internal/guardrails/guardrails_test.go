package guardrails

import (
	"errors"
	"testing"
	"time"
)

func TestVerifyCitations_SeparatesValidAndFabricated(t *testing.T) {
	allowed := map[string]struct{}{
		"doc1":        {},
		"file_a:L10":  {},
	}
	answer := "Postgres uses SCRAM [src:doc1] and see [src:file_a:L10], unlike [src:hallucinated_99]."
	valid, invalid := VerifyCitations(answer, allowed)

	if len(valid) != 2 {
		t.Fatalf("expected 2 valid citations, got %v", valid)
	}
	if len(invalid) != 1 || invalid[0] != "hallucinated_99" {
		t.Fatalf("expected 1 fabricated citation 'hallucinated_99', got %v", invalid)
	}
}

func TestDecodeStrictJSON_RejectsUnknownFields(t *testing.T) {
	type plan struct {
		Title string `json:"title"`
	}
	var p plan
	if err := DecodeStrictJSON([]byte(`{"title":"ok","injected":true}`), &p); err == nil {
		t.Fatal("expected error for unknown JSON field, got nil")
	}
}

func TestRunBudget_HaltsIdenticalToolLoop(t *testing.T) {
	b := NewRunBudget(15, 60000, 10*time.Minute)
	args := []byte(`{"path":"README.md"}`)
	if err := b.RecordStep("read_file", args, 500, time.Second); err != nil {
		t.Fatalf("step 1 unexpected err: %v", err)
	}
	if err := b.RecordStep("read_file", args, 500, time.Second); err != nil {
		t.Fatalf("step 2 unexpected err: %v", err)
	}
	if err := b.RecordStep("read_file", args, 500, time.Second); !errors.Is(err, ErrToolLoop) {
		t.Fatalf("step 3 expected ErrToolLoop, got %v", err)
	}
}
