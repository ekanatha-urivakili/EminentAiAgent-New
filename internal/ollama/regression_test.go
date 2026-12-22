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

func TestChatStream_SurfacesMidStreamErrorAndTruncation(t *testing.T) {
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
	defer srv.Close()
	run := func() error {
		return NewClient(srv.URL).ChatStream(context.Background(), ChatRequest{}, func(ChatChunk) error { return nil })
	}
	body = `{"message":{"content":"a"}}` + "\n" + `{"error":"out of memory"}` + "\n"
	if err := run(); err == nil || !strings.Contains(err.Error(), "out of memory") {
		t.Errorf("mid-stream error lost: %v", err)
	}
	body = `{"message":{"content":"a"}}` + "\n"
	if err := run(); !errors.Is(err, ErrIncompleteStream) {
		t.Errorf("truncated stream reported as %v", err)
	}
}
