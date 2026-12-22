package main

import (
	"io"
	"testing"
	"time"
)

func TestApprovalPrompt_IgnoresAnswersTypedEarlier(t *testing.T) {
	r, w := io.Pipe()
	lines := readLines(r)
	// Pipe writes return once the scanner has consumed them, so both lines precede the prompt.
	for _, s := range []string{"y\n", "y\n"} {
		if _, err := io.WriteString(w, s); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	discardTyped(lines)
	select {
	case got := <-lines:
		t.Fatalf("stale answer %q would approve a new action", got)
	case <-time.After(50 * time.Millisecond):
	}

	if _, err := io.WriteString(w, "n\n"); err != nil {
		t.Fatal(err)
	}
	if got := <-lines; got != "n" {
		t.Fatalf("got %q", got)
	}
	_ = w.Close()
	if got, open := <-lines; open || got != "" {
		t.Fatalf("closed input must read as a rejection, got %q %v", got, open)
	}
}
