package ollama

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatStream_NeverSendsNumCtxAndParsesNDJSON(t *testing.T) {
	var capturedBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		capturedBody = string(b)

		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, `{"model":"qwen3.5:4b","message":{"role":"assistant","thinking":"plan"},"done":false}`+"\n")
		_, _ = io.WriteString(w, `{"model":"qwen3.5:4b","message":{"role":"assistant","content":"Hello "},"done":false}`+"\n")
		_, _ = io.WriteString(w, `{"model":"qwen3.5:4b","message":{"role":"assistant","content":"world"},"done":true,"eval_count":2}`+"\n")
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	var thinking, content strings.Builder
	var evalCount int

	err := client.ChatStream(context.Background(), ChatRequest{
		Model:    "qwen3.5:4b",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(c ChatChunk) error {
		thinking.WriteString(c.Message.Thinking)
		content.WriteString(c.Message.Content)
		if c.Done {
			evalCount = c.EvalCount
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStream failed: %v", err)
	}
	if strings.Contains(capturedBody, "num_ctx") {
		t.Fatalf("wire contract violation: num_ctx must never be sent, got: %s", capturedBody)
	}
	if !strings.Contains(capturedBody, `"think":false`) {
		t.Fatalf("expected default think:false in wire payload, got: %s", capturedBody)
	}
	if thinking.String() != "plan" || content.String() != "Hello world" || evalCount != 2 {
		t.Fatalf("unexpected decoded stream: thinking=%q content=%q eval=%d", thinking.String(), content.String(), evalCount)
	}
}
