package routing

import "testing"

func TestRoute_DeterministicRules(t *testing.T) {
	tests := []struct {
		name       string
		text       string
		manual     Intent
		hasImage   bool
		wantIntent Intent
		wantSource string
	}{
		{"manual override wins", "write a python script", IntentArchitecture, false, IntentArchitecture, "manual"},
		{"vision attachment", "what is this?", "", true, IntentVision, "attachment"},
		{"image request emits confirm", "Can you create an infographic about Go concurrency?", "", false, IntentImageConfirm, "rule"},
		{"code fence", "Fix this:\n```go\nfunc main() {}\n```", "", false, IntentCode, "rule"},
		{"architecture prompt", "Design an HLD and sequence diagram for SSE replay", "", false, IntentArchitecture, "rule"},
		{"ordinary chat", "What is the capital of France?", "", false, IntentGeneral, "default"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Route(tc.text, tc.manual, tc.hasImage)
			if got.Intent != tc.wantIntent || got.RouteSource != tc.wantSource {
				t.Fatalf("Route() = (%s, %s), want (%s, %s)", got.Intent, got.RouteSource, tc.wantIntent, tc.wantSource)
			}
		})
	}
}
