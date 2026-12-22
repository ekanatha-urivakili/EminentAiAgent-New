package image

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/hostbridge"
)

// fakeBridge records the order of calls and answers like cmd/host-bridge in front of sd-server.
func fakeBridge(t *testing.T, files []string) (a *SDServerAdapter, ctrl *admission.Controller, calls func() []string, job func() map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var log []string
	var body map[string]any
	note := func(s string) { mu.Lock(); defer mu.Unlock(); log = append(log, s) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"engines": map[string]any{"sd": hostbridge.EngineStatus{Installed: true, Files: files}}})
	})
	mux.HandleFunc("POST /v1/engines/sd/proxy/sdcpp/v1/img_gen", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Unlock()
		note("generate")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"j","status":"completed","result":{"images":[{"b64_json":"aW1hZ2U="}]}}`))
	})
	mux.HandleFunc("POST /v1/engines/sd/stop", func(w http.ResponseWriter, _ *http.Request) { note("stop"); _, _ = w.Write([]byte(`{}`)) })
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	ctrl = admission.NewController(2)
	a = NewBridgeAdapter(hostbridge.New(ts.URL, "token"), ctrl, func(context.Context) error { note("release chat"); return nil })
	a.pollInterval = time.Millisecond
	return a, ctrl, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(log) }, func() map[string]any { mu.Lock(); defer mu.Unlock(); return body }
}

func TestBridge_FreesMemoryAroundTheChosenModel(t *testing.T) {
	a, ctrl, calls, job := fakeBridge(t, []string{textEncoder, catalog[0].diffusion, catalog[0].vae, catalog[1].diffusion, catalog[1].vae})
	img, err := one(t.Context(), a, Request{Model: "z-image-turbo", Prompt: "a fox"})
	if err != nil || string(img) != "image" {
		t.Fatalf("got %q %v", img, err)
	}
	if got := calls(); !slices.Equal(got, []string{"release chat", "generate", "stop"}) {
		t.Errorf("order was %v", got)
	}
	model := job()["model"].(map[string]any)
	files := model["models"].(map[string]any)
	steps := job()["sample_params"].(map[string]any)["sample_steps"]
	if model["recipe"] != "z-image-turbo" || files["diffusion_model"] != catalog[1].diffusion || files["vae"] != catalog[1].vae || steps != 8.0 {
		t.Errorf("submitted %v with %v steps", model, steps)
	}
	laneIsFree(t, ctrl)
}

func TestBridge_OffersOnlyCompleteModels(t *testing.T) {
	a, _, calls, _ := fakeBridge(t, []string{textEncoder, catalog[0].diffusion, catalog[0].vae, catalog[1].diffusion})
	if got := a.Models(t.Context()); len(got) != 1 || got[0].ID != "flux2-klein" {
		t.Errorf("got %v", got)
	}
	if _, err := one(t.Context(), a, Request{Model: "z-image-turbo", Prompt: "x"}); !errors.Is(err, ErrUnknownModel) || len(calls()) != 0 {
		t.Errorf("got %v after %v", err, calls())
	}

	none, _, _, _ := fakeBridge(t, nil)
	if _, err := one(t.Context(), none, Request{Prompt: "x"}); !errors.Is(err, ErrNotSetUp) {
		t.Errorf("without any model got %v", err)
	}
}

// Loading the model takes longer than drawing, so a set must not start the engine once per picture.
func TestBridge_SetUsesOneEngineStart(t *testing.T) {
	a, ctrl, calls, _ := fakeBridge(t, []string{textEncoder, catalog[0].diffusion, catalog[0].vae})
	var got []int
	reqs := []Request{{Prompt: "a"}, {Prompt: "b"}, {Prompt: "c"}}
	err := a.Generate(t.Context(), reqs, nil, func(i int, _ []byte) error { got = append(got, i); return nil })
	if err != nil || !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("got pictures %v, %v", got, err)
	}
	if got := calls(); !slices.Equal(got, []string{"release chat", "generate", "generate", "generate", "stop"}) {
		t.Errorf("order was %v", got)
	}
	laneIsFree(t, ctrl)

	stop := errors.New("the page went away")
	if err := a.Generate(t.Context(), reqs, nil, func(int, []byte) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("got %v", err)
	}
	if got := calls()[5:]; !slices.Equal(got, []string{"release chat", "generate", "stop"}) {
		t.Errorf("after an error the order was %v", got)
	}
}
