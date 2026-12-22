package image

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
)

// fakeServer follows sd-server's documented job contract: submit returns 202, then the job is polled.
type fakeServer struct {
	final     string // JSON of the terminal job; empty means the job never finishes
	submitted atomic.Value
	polls     atomic.Int32
	cancelled atomic.Bool
}

func (f *fakeServer) start(t *testing.T) (*SDServerAdapter, *admission.Controller) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sdcpp/v1/img_gen", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.submitted.Store(body)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"job_1","status":"queued"}`))
	})
	mux.HandleFunc("GET /sdcpp/v1/jobs/job_1", func(w http.ResponseWriter, _ *http.Request) {
		if f.polls.Add(1) < 3 || f.final == "" {
			_, _ = w.Write([]byte(`{"id":"job_1","status":"generating","result":null,"error":null}`))
			return
		}
		_, _ = w.Write([]byte(f.final))
	})
	mux.HandleFunc("POST /sdcpp/v1/jobs/job_1/cancel", func(w http.ResponseWriter, _ *http.Request) {
		f.cancelled.Store(true)
		_, _ = w.Write([]byte(`{"id":"job_1","status":"generating"}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	ctrl := admission.NewController(2)
	a := NewSDServerAdapter(ts.URL+"/", ctrl)
	a.pollInterval = time.Millisecond
	return a, ctrl
}

// laneIsFree fails the test when the GPU lane was not released.
func laneIsFree(t *testing.T, ctrl *admission.Controller) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := ctrl.Acquire(ctx, admission.PriorityInteractive)
	if err != nil {
		t.Fatalf("gpu lane still held: %v", err)
	}
	lease.Release()
}

// one draws a single picture.
func one(ctx context.Context, a *SDServerAdapter, req Request) (img []byte, err error) {
	err = a.Generate(ctx, []Request{req}, nil, func(_ int, raw []byte) error { img = raw; return nil })
	return img, err
}

func TestGenerate_SubmitsPollsAndDecodes(t *testing.T) {
	f := &fakeServer{final: `{"id":"job_1","status":"completed","result":{"output_format":"png","images":[{"index":0,"b64_json":"aW1hZ2U="}]},"error":null}`}
	a, ctrl := f.start(t)
	img, err := one(context.Background(), a, Request{Prompt: "a fox", Width: 9999, Height: 512, Steps: 6})
	if err != nil || string(img) != "image" {
		t.Fatalf("got %q %v", img, err)
	}
	body := f.submitted.Load().(map[string]any)
	steps := body["sample_params"].(map[string]any)["sample_steps"]
	if body["prompt"] != "a fox" || body["width"] != 768.0 || body["height"] != 512.0 || steps != 6.0 {
		t.Errorf("unexpected submission %v", body)
	}
	laneIsFree(t, ctrl)
}

func TestGenerate_ReportsFailedAndEmptyJobs(t *testing.T) {
	for final, want := range map[string]string{
		`{"id":"job_1","status":"failed","error":{"code":"x","message":"out of memory"}}`: "out of memory",
		`{"id":"job_1","status":"cancelled"}`:                                             "cancelled",
		`{"id":"job_1","status":"completed","result":{"images":[]}}`:                      "without an image",
		`{"id":"job_1","status":"completed","result":{"images":[{"b64_json":"%%"}]}}`:     "decode",
	} {
		a, ctrl := (&fakeServer{final: final}).start(t)
		if _, err := one(context.Background(), a, Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", final, err)
		}
		laneIsFree(t, ctrl)
	}
}

func TestGenerate_CancelsTheJobWhenTheCallerLeaves(t *testing.T) {
	f := &fakeServer{}
	a, ctrl := f.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := one(ctx, a, Request{Prompt: "x"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	if !f.cancelled.Load() {
		t.Error("the abandoned job keeps running on the GPU")
	}
	laneIsFree(t, ctrl)
}

func TestGenerate_SendsThePhotoToEdit(t *testing.T) {
	f := &fakeServer{final: `{"id":"job_1","status":"completed","result":{"images":[{"b64_json":"aW1hZ2U="}]},"error":null}`}
	a, _ := f.start(t)
	if _, err := one(context.Background(), a, Request{Prompt: "blue", Width: 577, Height: 100, Source: []byte("photo")}); err != nil {
		t.Fatal(err)
	}
	body := f.submitted.Load().(map[string]any)
	refs, _ := body["ref_images"].([]any)
	if len(refs) != 1 || refs[0] != "cGhvdG8=" || body["width"] != 576.0 || body["height"] != 768.0 {
		t.Errorf("unexpected submission %v", body)
	}
}
