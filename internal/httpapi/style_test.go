package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

// stylist is a chat model that describes every example the same way.
type stylist struct {
	fakeModel
	reply string
}

func (m *stylist) ChatStream(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	_ = m.fakeModel.ChatStream(ctx, req, func(ollama.ChatChunk) error { return nil })
	return emit(ollama.ChatChunk{Message: ollama.Message{Content: m.reply}, Done: true})
}

const paperCut = `{"medium":"paper cut","palette":"teal, coral","light":"soft","lines":"hard edges","texture":"grain","mood":"calm"}`

// clipEngine draws pictures like engineFunc, and GIFs.
type clipEngine struct {
	engineFunc
	prompts []string
}

func (*clipEngine) CanVideo(context.Context) bool { return true }
func (*clipEngine) Video(context.Context, string, func(image.Progress)) ([]byte, error) {
	return nil, image.ErrNoVideo
}
func (e *clipEngine) GIFs(_ context.Context, prompts []string, onProgress func(image.Progress), onGIF func(int, []byte) error) error {
	e.prompts = prompts
	for i := range prompts {
		onProgress(image.Progress{Stage: image.StageDrawing, Percent: 100 * (i + 1) / len(prompts)})
		if err := onGIF(i, []byte("GIF89a")); err != nil {
			return err
		}
	}
	return nil
}

func kinds(lines []obj) string {
	var out []string
	for _, l := range lines {
		for k := range l {
			out = append(out, k)
		}
	}
	return strings.Join(out, " ")
}

func TestStyle_IsReadOnceAndSharedByTheSet(t *testing.T) {
	var reqs []image.Request
	model := &stylist{reply: paperCut}
	example := base64.StdEncoding.EncodeToString(pngHeader)
	code, lines := streamImages(t, model, engineFunc(func(r image.Request) ([]byte, error) { reqs = append(reqs, r); return pngHeader, nil }),
		obj{"prompt": "3 images of a red bicycle", "style_images": []string{example, example}, "chat_model": "full", "render_text": true})
	if code != http.StatusOK || len(reqs) != 3 || len(model.reqs) != 1 || !strings.HasPrefix(kinds(lines), "progress style ") {
		t.Fatalf("got %d, %d pictures, %d model calls, %s", code, len(reqs), len(model.reqs), kinds(lines))
	}
	for _, r := range reqs {
		if !strings.HasPrefix(r.Prompt, "a single image of a red bicycle\nStyle: paper cut. Colors: teal, coral.") || len(r.Source) != 0 {
			t.Errorf("drew %q from %d bytes", r.Prompt, len(r.Source))
		}
	}
}

func TestStyle_RefusesBeforeAnythingRuns(t *testing.T) {
	example := base64.StdEncoding.EncodeToString(pngHeader)
	engine := engineFunc(func(image.Request) ([]byte, error) { t.Error("the engine ran"); return nil, nil })
	for name, body := range map[string]obj{
		"no vision":     {"chat_model": "blind", "style_images": []string{example}},
		"five examples": {"chat_model": "full", "style_images": []string{example, example, example, example, example}},
		"not a picture": {"chat_model": "full", "style_images": []string{"PHN2Zy8+"}},
		"also an edit":  {"chat_model": "full", "style_images": []string{example}, "image": example},
	} {
		body["prompt"] = "a fox"
		model := &stylist{reply: paperCut}
		if code, _ := streamImages(t, model, engine, body); code != http.StatusBadRequest || len(model.reqs) != 0 {
			t.Errorf("%s: got %d after %d model calls", name, code, len(model.reqs))
		}
	}
	_, lines := streamImages(t, &stylist{reply: "no idea"}, engine, obj{"prompt": "a fox", "style_images": []string{example}, "chat_model": "full"})
	if message, _ := lines[len(lines)-1]["error"].(string); !strings.Contains(message, "style") {
		t.Errorf("got %v", lines)
	}
}

func TestGIFs_CountAndStyle(t *testing.T) {
	example := base64.StdEncoding.EncodeToString(pngHeader)
	engine := &clipEngine{}
	c := newRemixServer(t, &stylist{reply: paperCut}, engine)
	_, ct, body := c.raw("POST", "/api/gifs/generations", mustJSON(t, obj{"prompt": "two looping gifs of a cat waving", "style_images": []string{example}, "chat_model": "full"}))
	lines := readLines(t, body)
	if ct != linesType || kinds(lines) != "progress style progress picture progress picture done" {
		t.Fatalf("got %s %s", ct, kinds(lines))
	}
	if src := lines[3]["picture"].(map[string]any)["image"].(string); !strings.HasPrefix(src, "data:image/gif;base64,") {
		t.Errorf("got %s", src)
	}
	if len(engine.prompts) != 2 || !strings.HasPrefix(engine.prompts[1], "a scene of a cat waving\nStyle: paper cut.") {
		t.Errorf("drew %q", engine.prompts)
	}
	for _, prompt := range []string{"", "4 gifs of a cat", "0 gifs"} {
		if code, _, _ := c.raw("POST", "/api/gifs/generations", mustJSON(t, obj{"prompt": prompt})); code != http.StatusBadRequest {
			t.Errorf("%q: got %d", prompt, code)
		}
	}
	if code, _, _ := newRemixServer(t, &stylist{}, engineFunc(nil)).raw("POST", "/api/gifs/generations", []byte(`{"prompt":"x"}`)); code != http.StatusServiceUnavailable {
		t.Errorf("without the video model: got %d", code)
	}
}
