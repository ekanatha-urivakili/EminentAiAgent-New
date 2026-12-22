package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

// planner is a chat model that answers every request with a plan for count pictures.
type planner struct {
	fakeModel
	count int
	err   error
}

func (p *planner) ChatStream(_ context.Context, _ ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	if p.err != nil {
		return p.err
	}
	pics := make([]string, p.count)
	for i := range pics {
		pics[i] = fmt.Sprintf(`{"title":"T%d","scene":"scene %d","words":"","caption":"C%d"}`, i, i, i)
	}
	text := `{"content":"copied","style":"watercolor","description":"post","pictures":[` + strings.Join(pics, ",") + `]}`
	return emit(ollama.ChatChunk{Message: ollama.Message{Content: text}, Done: true})
}

func newRemixServer(t *testing.T, model HealthChecker, e image.Engine) *client {
	t.Helper()
	ctrl := admission.NewController(4)
	mgr := chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128)
	ts := httptest.NewServer(NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), mgr, ctrl, model).WithImages(e))
	t.Cleanup(ts.Close)
	return newClient(t, ts.URL)
}

func readLines(t *testing.T, body []byte) (lines []obj) {
	t.Helper()
	for _, raw := range bytes.Split(body, []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var line obj
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestRemix_SendsPlanProgressAndEveryPicture(t *testing.T) {
	var prompts []string
	c := newRemixServer(t, &planner{count: 3}, engineFunc(func(r image.Request) ([]byte, error) {
		prompts = append(prompts, r.Prompt)
		if len(r.Source) > 0 {
			t.Error("the reference was given to the image model")
		}
		return pngHeader, nil
	}))
	ref := base64.StdEncoding.EncodeToString(pngHeader)
	code, ct, body := c.raw("POST", "/api/images/remix", mustJSON(t, obj{"prompt": "watercolor", "images": []string{ref}, "count": 3, "chat_model": "full"}))
	if code != http.StatusOK || ct != linesType {
		t.Fatalf("got %d %s %s", code, ct, body)
	}
	lines := readLines(t, body)
	kinds, percent := "", 0.0
	for _, l := range lines {
		for kind, v := range l {
			kinds += kind + " "
			if kind == "progress" {
				next := v.(map[string]any)["percent"].(float64)
				if next < percent {
					t.Errorf("the bar went back from %v to %v", percent, next)
				}
				percent = next
			}
		}
	}
	if kinds != "progress plan progress picture progress picture progress picture done " {
		t.Errorf("got lines %s", kinds)
	}
	if len(prompts) != 3 || !strings.Contains(prompts[2], "scene 2") || !strings.Contains(prompts[2], "watercolor") {
		t.Errorf("drew %q", prompts)
	}
}

func TestRemix_RefusesBeforeAnyModelRuns(t *testing.T) {
	c := newRemixServer(t, &planner{count: 4}, engineFunc(func(image.Request) ([]byte, error) { t.Error("the engine ran"); return nil, nil }))
	ref := base64.StdEncoding.EncodeToString(pngHeader)
	for name, body := range map[string]obj{
		"no reference":     {"chat_model": "full"},
		"five references":  {"chat_model": "full", "images": []string{ref, ref, ref, ref, ref}},
		"seven pictures":   {"chat_model": "full", "images": []string{ref}, "count": 7},
		"not a picture":    {"chat_model": "full", "images": []string{base64.StdEncoding.EncodeToString([]byte("<svg/>"))}},
		"no vision":        {"chat_model": "blind", "images": []string{ref}},
		"long description": {"chat_model": "full", "images": []string{ref}, "prompt": strings.Repeat("x", maxImagePromptBytes+1)},
	} {
		if code, ct, _ := c.raw("POST", "/api/images/remix", mustJSON(t, body)); code < 400 || code >= 500 || ct != "application/json" {
			t.Errorf("%s: got %d %s", name, code, ct)
		}
	}
}

// Pictures that are done stay usable when a later one fails.
func TestRemix_FailureKeepsFinishedPictures(t *testing.T) {
	n := 0
	c := newRemixServer(t, &planner{count: 4}, engineFunc(func(image.Request) ([]byte, error) {
		if n++; n == 2 {
			return nil, errors.New("out of memory")
		}
		return pngHeader, nil
	}))
	ref := base64.StdEncoding.EncodeToString(pngHeader)
	_, _, body := c.raw("POST", "/api/images/remix", mustJSON(t, obj{"images": []string{ref}, "chat_model": "full"}))
	lines := readLines(t, body)
	message, _ := lines[len(lines)-1]["error"].(string)
	if strings.Count(string(body), `"picture":{`) != 1 || !strings.Contains(message, "out of memory") {
		t.Errorf("got %s", body)
	}
}

func TestRemix_ExplainsAChatModelFailure(t *testing.T) {
	ref := base64.StdEncoding.EncodeToString(pngHeader)
	for want, err := range map[string]error{
		"Ollama is not running": fmt.Errorf("%w (dial tcp 10.0.0.1)", ollama.ErrUnreachable),
		"could not read":        errors.New("status 500: internal detail"),
	} {
		c := newRemixServer(t, &planner{err: err}, engineFunc(func(image.Request) ([]byte, error) { t.Error("the engine ran"); return nil, nil }))
		_, _, body := c.raw("POST", "/api/images/remix", mustJSON(t, obj{"images": []string{ref}, "chat_model": "full"}))
		lines := readLines(t, body)
		message, _ := lines[len(lines)-1]["error"].(string)
		if !strings.Contains(message, want) || strings.Contains(message, "detail") || strings.Contains(message, "10.0.0.1") {
			t.Errorf("want %q, got %q", want, message)
		}
	}
}

func TestImages_LinesShowProgress(t *testing.T) {
	c := newImageServer(t, engineFunc(func(image.Request) ([]byte, error) { return pngHeader, nil }))
	req, _ := http.NewRequest("POST", c.base+"/api/images/generations", strings.NewReader(`{"prompt":"a fox"}`))
	req.Header.Set("Accept", linesType)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	lines := readLines(t, body)
	if len(lines) != 3 || lines[0]["progress"].(map[string]any)["step"] != 1.0 || lines[2]["done"] != true {
		t.Fatalf("got %s", body)
	}
	if src := lines[1]["picture"].(map[string]any)["image"].(string); !strings.HasPrefix(src, "data:image/png;base64,") {
		t.Errorf("got %s", src)
	}
}

func TestImportImage_DoesNotReachThisMachine(t *testing.T) {
	c := newImageServer(t, engineFunc(nil))
	for _, link := range []string{c.base + "/x.png", "http://169.254.169.254/latest", "file:///etc/passwd", "nonsense"} {
		code, out := c.do("POST", "/api/images/import", obj{"url": link})
		if message, _ := out["error"].(string); code != http.StatusUnprocessableEntity || strings.Contains(message, "169.254") {
			t.Errorf("%s: got %d %v", link, code, out)
		}
	}
}
