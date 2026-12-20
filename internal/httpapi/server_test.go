package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

type stubStreamer struct {
	delay time.Duration
}

func (s stubStreamer) ChatStream(ctx context.Context, _ ollama.ChatRequest, onChunk func(ollama.ChatChunk) error) error {
	tokens := []string{"Hello ", "from ", "Go"}
	for i, tok := range tokens {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.delay):
		}
		if err := onChunk(ollama.ChatChunk{
			Message: ollama.Message{Role: "assistant", Content: tok},
			Done:    i == len(tokens)-1,
		}); err != nil {
			return err
		}
	}
	return nil
}

type stubHealth struct{}

func (stubHealth) Health(context.Context) error { return nil }

func TestServer_OriginCSRFAndSSEStreaming(t *testing.T) {
	cfg := config.Load()
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{delay: 5 * time.Millisecond}, ctrl, time.Minute, 128)
	srv := NewServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, stubHealth{})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Untrusted Origin must be rejected on POST.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/chat/generations", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("csrf request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin, got %d", resp.StatusCode)
	}

	// 2. Start generation with Idempotency-Key and stream SSE events.
	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	req1, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/chat/generations", bytes.NewReader(body))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("Idempotency-Key", "idem-123")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("start generation failed: %v", err)
	}
	var started struct {
		ID        string `json:"id"`
		EventsURL string `json:"events_url"`
	}
	_ = json.NewDecoder(resp1.Body).Decode(&started)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusAccepted || started.ID == "" {
		t.Fatalf("unexpected start response: status=%d id=%q", resp1.StatusCode, started.ID)
	}

	// Repeat with same Idempotency-Key returns same generation ID.
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/chat/generations", bytes.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Idempotency-Key", "idem-123")
	resp2, _ := http.DefaultClient.Do(req2)
	var repeated struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&repeated)
	resp2.Body.Close()
	if repeated.ID != started.ID {
		t.Fatalf("idempotency failed: got %q, want %q", repeated.ID, started.ID)
	}

	// Subscribe to SSE and verify tokens + done arrive.
	sseResp, err := http.Get(ts.URL + started.EventsURL)
	if err != nil {
		t.Fatalf("sse subscribe failed: %v", err)
	}
	rawSSE, _ := io.ReadAll(sseResp.Body)
	sseResp.Body.Close()
	sseText := string(rawSSE)
	if !strings.Contains(sseText, "event: token") || !strings.Contains(sseText, "event: done") {
		t.Fatalf("expected token and done SSE events, got:\n%s", sseText)
	}
}
