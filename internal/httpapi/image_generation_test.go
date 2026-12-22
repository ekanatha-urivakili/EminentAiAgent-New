package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/remix"
)

const notebookRequest = "for Top 10 OWASP API and Web issues and how to resolve them in ASP.NET Core, C#, React, Vite, TypeScript, HTML and CSS website and RESTful APIs? give me 5images with human writing in a notebook with lines in the background."

type textPageModel struct {
	stubHealth
	calls int
}

func (m *textPageModel) ChatStream(_ context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	m.calls++
	if m.calls == 1 {
		return emit(ollama.ChatChunk{Message: ollama.Message{Content: `{"pages":[]}`}})
	}
	if req.Model != "chosen-model" || !strings.Contains(req.Messages[1].Content, "ASP.NET Core") {
		return fmt.Errorf("missing selected model or user request")
	}
	pages := make([]remix.TextPage, 5)
	for i := range pages {
		pages[i] = remix.TextPage{Title: fmt.Sprintf("Notebook page %d", i+1), Lines: []string{"Check authorization on the server."}}
	}
	raw, err := json.Marshal(obj{"pages": pages})
	if err != nil {
		return err
	}
	return emit(ollama.ChatChunk{Message: ollama.Message{Content: string(raw)}})
}

func streamImages(t *testing.T, model HealthChecker, engine image.Engine, payload obj) (int, []obj) {
	t.Helper()
	s := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil, admission.NewController(4), model).WithImages(engine)
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/images/generations", strings.NewReader(string(mustJSON(t, payload))))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", linesType)
	w := httptest.NewRecorder()
	s.handleImageGeneration(w, req)
	return w.Code, readLines(t, w.Body.Bytes())
}

func TestImageGeneration_StreamsEveryRequestedImage(t *testing.T) {
	var prompts []string
	engine := engineFunc(func(req image.Request) ([]byte, error) {
		prompts = append(prompts, req.Prompt)
		return pngHeader, nil
	})
	code, lines := streamImages(t, stubHealth{}, engine, obj{"prompt": "Give me 5images of a red fox"})
	if code != http.StatusOK || len(prompts) != 5 || lines[len(lines)-1]["done"] != true {
		t.Fatalf("got status %d, %d prompts, lines %v", code, len(prompts), lines)
	}
	for i, p := range prompts {
		if strings.Contains(p, "5images") || !strings.Contains(p, fmt.Sprintf("variation %d of 5", i+1)) {
			t.Errorf("unexpected prompt %q", p)
		}
	}
	pictures := 0
	for _, line := range lines {
		if p, ok := line["picture"].(map[string]any); ok {
			if p["index"] != float64(pictures) {
				t.Errorf("unexpected picture index %v", p["index"])
			}
			pictures++
		}
	}
	if pictures != 5 {
		t.Fatalf("got %d images", pictures)
	}
}

func TestImageGeneration_NotebookStreamsFiveTextPages(t *testing.T) {
	model := &textPageModel{}
	prompt := "Create 5 images with handwritten notes about configuring ASP.NET Core."
	code, lines := streamImages(t, model, nil, obj{"prompt": prompt, "chat_model": "chosen-model", "render_text": true})
	if code != http.StatusOK || model.calls != 2 || len(lines) != 7 || lines[6]["done"] != true {
		t.Fatalf("got status %d, %d model calls, lines %v", code, model.calls, lines)
	}
	for i, line := range lines[1:6] {
		if line["index"] != float64(i) || line["notebook"] != true || line["text_page"] == nil {
			t.Errorf("unexpected notebook page %v", line)
		}
	}
}

func TestImageGeneration_OWASPReferenceRequests(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		pages  int
		risks  int
	}{
		{notebookRequest, 5, 20},
		{"for Top 10 OWASP Web issues list", 1, 10},
	} {
		code, lines := streamImages(t, stubHealth{}, nil, obj{"prompt": tc.prompt, "render_text": true})
		if code != http.StatusOK || len(lines) != tc.pages+1 || lines[tc.pages]["done"] != true {
			t.Fatalf("got status %d, lines %v", code, lines)
		}
		risks := map[string]bool{}
		for _, line := range lines[:tc.pages] {
			page := line["text_page"].(map[string]any)
			for _, text := range page["lines"].([]any) {
				if id, _, ok := strings.Cut(text.(string), " · "); ok {
					risks[id] = true
				}
			}
		}
		if len(risks) != tc.risks {
			t.Errorf("got %d distinct risks, want %d", len(risks), tc.risks)
		}
	}
}
