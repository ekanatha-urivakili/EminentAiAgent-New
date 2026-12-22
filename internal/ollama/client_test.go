package ollama

import (
	"context"
	"errors"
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

func TestChatStream_OfflineOllamaGivesAReadableError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	err := NewClient(url).ChatStream(context.Background(), ChatRequest{Model: "m"}, func(ChatChunk) error { return nil })
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v", err)
	}
}

func TestReleaseModels_UnloadsWhatIsResident(t *testing.T) {
	var released []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ps" {
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3.5:4b","context_length":4096}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		released = append(released, r.URL.Path+string(b))
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	if err := NewClient(srv.URL).ReleaseModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(released) != 1 || released[0] != `/api/generate{"keep_alive":0,"model":"qwen3.5:4b"}` {
		t.Errorf("got %q", released)
	}
}
