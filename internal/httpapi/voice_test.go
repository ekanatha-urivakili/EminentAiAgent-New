package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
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
)

type transcriberFunc func() (string, error)

func (f transcriberFunc) Transcribe(context.Context, string, []byte) (string, error) { return f() }

func wav(rate uint32, samples int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, rate*2)
	b = append(b, 2, 0, 16, 0, 'd', 'a', 't', 'a')
	b = binary.LittleEndian.AppendUint32(b, uint32(samples*2))
	return append(b, make([]byte, samples*2)...)
}

func newLocalServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	ctrl := admission.NewController(4)
	s := NewServer(config.Config{HeartbeatInterval: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)), chat.NewManager(stubStreamer{}, ctrl, time.Minute, 16), ctrl, stubHealth{})
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, ts
}

func TestTranscribe(t *testing.T) {
	s, ts := newLocalServer(t)
	post := func(body []byte) (int, string) {
		resp, err := http.Post(ts.URL+"/api/voice/transcriptions", "audio/wav", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, _ := post(wav(16000, 1600)); code != http.StatusServiceUnavailable {
		t.Errorf("without an engine got %d", code)
	}
	var fail error
	s.WithVoice(transcriberFunc(func() (string, error) { return "hello there", fail }), func(context.Context) bool { return true })
	if code, body := post(wav(16000, 1600)); code != http.StatusOK || !strings.Contains(body, "hello there") {
		t.Errorf("got %d %s", code, body)
	}
	for name, bad := range map[string][]byte{"text": []byte("hello"), "wrong rate": wav(44100, 100), "empty": wav(16000, 0), "cut off": wav(16000, 100)[:60]} {
		if code, _ := post(bad); code != http.StatusBadRequest {
			t.Errorf("%s got %d", name, code)
		}
	}
	fail = errors.New("dial tcp 192.168.65.254:5211: refused")
	if code, body := post(wav(16000, 1600)); code != http.StatusBadGateway || strings.Contains(body, "192.168") {
		t.Errorf("failure got %d %s", code, body)
	}
	if lease, err := s.ctrl.Acquire(t.Context(), admission.PriorityInteractive); err != nil {
		t.Error("the inference lane is still held")
	} else {
		lease.Release()
	}
}

// The read deadline of the request body used to end every request that took longer, such as an image.
func TestImageGeneration_OutlivesTheBodyDeadline(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 100 * time.Millisecond
	defer func() { bodyReadTimeout = old }()
	s, ts := newLocalServer(t)
	s.WithImages(slowEngine{})
	resp, err := http.Post(ts.URL+"/api/images/generations", "application/json", strings.NewReader(`{"prompt":"a fox"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("got %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

type slowEngine struct{}

func (slowEngine) Models(context.Context) []image.Model { return nil }

func (slowEngine) Generate(ctx context.Context, _ []image.Request, _ func(image.Progress), onImage func(int, []byte) error) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(400 * time.Millisecond):
		return onImage(0, pngHeader)
	}
}

func TestListSkills(t *testing.T) {
	_, ts := newLocalServer(t)
	resp, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Skills []map[string]any }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Skills) < 5 || out.Skills[0]["id"] != "architecture" {
		t.Fatalf("got %v %v", out, err)
	}
	if _, leaked := out.Skills[0]["Guidance"]; leaked {
		t.Error("the prompt text is sent to the page")
	}
}

// The microphone must not record when the engine is missing, so "voice" may not follow from the configuration alone.
func TestListModels_VoiceNeedsAnInstalledEngine(t *testing.T) {
	for _, installed := range []bool{true, false} {
		ctrl := admission.NewController(4)
		s := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), chat.NewManager(stubStreamer{}, ctrl, time.Minute, 128), ctrl, stubHealth{})
		s.WithVoice(transcriberFunc(func() (string, error) { return "", nil }), func(context.Context) bool { return installed })
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/models", nil)
		s.ServeHTTP(rec, req)
		if want := fmt.Sprintf(`"voice":%v`, installed); !strings.Contains(rec.Body.String(), want) {
			t.Errorf("want %s in %d %s", want, rec.Code, rec.Body)
		}
	}
}
