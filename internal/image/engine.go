package image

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
	"net/url"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/hostbridge"
)

const (
	maxImageBytes       = 20 << 20 // decoded image
	maxJobResponseBytes = maxImageBytes*4/3 + 64<<10
	defaultPollInterval = 500 * time.Millisecond
	cancelTimeout       = 5 * time.Second
)

// Request describes a validated infographic or image generation job.
type Request struct {
	Model  string // an ID from Models; empty picks the first
	Prompt string
	Width  int
	Height int
	Steps  int
	Source []byte // a PNG or JPEG to change as the prompt says; empty draws from the prompt alone
}

// Engine isolates the unstable native stable-diffusion.cpp HTTP API behind a stable Go interface.
type Engine interface {
	// Generate draws the pictures one after the other and passes each on as soon as it is ready, with
	// its index. An error from onImage ends the job. onProgress may be nil.
	Generate(ctx context.Context, reqs []Request, onProgress func(Progress), onImage func(int, []byte) error) error
	Models(ctx context.Context) []Model
}

// SDServerAdapter talks to native stable-diffusion.cpp (sd-server) under an exclusive GPU lane.
// Generation is asynchronous there: a job is submitted, then polled until it is terminal. See
// https://github.com/leejet/stable-diffusion.cpp/blob/master/examples/server/api.md
type SDServerAdapter struct {
	baseURL      string
	ctrl         *admission.Controller
	client       *http.Client
	pollInterval time.Duration

	// The fields below are set when the server is started on demand through the host bridge.
	bridge  *hostbridge.Client
	release func(ctx context.Context) error // frees the memory of the chat models first
}

// NewSDServerAdapter creates an exclusive-lane adapter for native sd-server.
func NewSDServerAdapter(baseURL string, ctrl *admission.Controller) *SDServerAdapter {
	return &SDServerAdapter{
		baseURL:      strings.TrimRight(baseURL, "/"),
		ctrl:         ctrl,
		client:       &http.Client{Timeout: 30 * time.Second}, // per call; the caller's context bounds the job
		pollInterval: defaultPollInterval,
	}
}

// NewBridgeAdapter runs sd-server through the host bridge, only for the time of each image. release
// frees the memory of loaded chat models, because both do not fit into 16 GB together.
func NewBridgeAdapter(bridge *hostbridge.Client, ctrl *admission.Controller, release func(ctx context.Context) error) *SDServerAdapter {
	return &SDServerAdapter{
		baseURL:      bridge.EngineURL(hostbridge.EngineImages),
		ctrl:         ctrl,
		client:       bridge.HTTPClient(90 * time.Second), // the first call also starts the engine
		pollInterval: defaultPollInterval,
		bridge:       bridge,
		release:      release,
	}
}

type sampleParams struct {
	SampleSteps int `json:"sample_steps"`
}

type submitBody struct {
	Model        *modelChoice `json:"model,omitempty"`
	Prompt       string       `json:"prompt"`
	Width        int          `json:"width"`
	Height       int          `json:"height"`
	SampleParams sampleParams `json:"sample_params"`
	OutputFormat string       `json:"output_format"`
	RefImages    []string     `json:"ref_images,omitempty"` // base64
}

type job struct {
	ID     string `json:"id"`
	Status string `json:"status"` // queued | generating | completed | failed | cancelled
	Result *struct {
		B64JSON string `json:"b64_json"` // a video job returns one file here
		Images  []struct {
			B64JSON string `json:"b64_json"`
		} `json:"images"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Progress engineProgress `json:"progress"`
}

// Generate holds the exclusive GPU lane for the whole set, so that the engine and its model load once.
// If ctx ends first, the job is cancelled so that it does not keep the GPU busy.
func (a *SDServerAdapter) Generate(ctx context.Context, reqs []Request, onProgress func(Progress), onImage func(int, []byte) error) error {
	bodies := make([]submitBody, len(reqs))
	for i, req := range reqs { // every request is checked before the chat model is unloaded
		body, err := a.imageJob(ctx, req)
		if err != nil {
			return err
		}
		bodies[i] = body
	}
	t := newTracker(imageSpans, max(len(reqs), 1), onProgress)
	return a.withEngine(ctx, t, func() error {
		for i, body := range bodies {
			t.next(i)
			done, err := a.run(ctx, "/sdcpp/v1/img_gen", body, maxJobResponseBytes, t)
			if err != nil {
				return err
			}
			img, err := decodeImage(done)
			if err != nil {
				return err
			}
			if err := onImage(i, img); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *SDServerAdapter) imageJob(ctx context.Context, req Request) (submitBody, error) {
	req.Width, req.Height = side(req.Width), side(req.Height)
	var choice *modelChoice
	if a.bridge != nil {
		m, err := pick(a.Models(ctx), req.Model)
		if err != nil {
			return submitBody{}, err
		}
		if len(req.Source) > 0 && !m.Edits {
			return submitBody{}, ErrCannotEdit
		}
		choice = m.choice()
		if req.Steps <= 0 {
			req.Steps = m.Steps
		}
	}
	if req.Steps <= 0 || req.Steps > 20 {
		req.Steps = 4
	}

	var refs []string
	if len(req.Source) > 0 {
		refs = []string{base64.StdEncoding.EncodeToString(req.Source)}
	}
	return submitBody{
		RefImages: refs,
		Model:     choice,
		Prompt:    req.Prompt, Width: req.Width, Height: req.Height,
		SampleParams: sampleParams{SampleSteps: req.Steps}, OutputFormat: "png",
	}, nil
}

// withEngine runs work while it holds the exclusive GPU lane, with the chat models out of memory.
func (a *SDServerAdapter) withEngine(ctx context.Context, t *tracker, work func() error) error {
	t.stage(StageWaiting)
	lease, err := a.ctrl.Acquire(ctx, admission.PriorityImage)
	if err != nil {
		return fmt.Errorf("acquire image gpu lane: %w", err)
	}
	defer lease.Release()
	t.stage(StageLoading)
	if a.bridge != nil {
		if err := a.release(ctx); err != nil { // the job may still fit, so this is not fatal
			slog.Warn("chat_model_release_failed", "error", err)
		}
		// The engine must be gone before the lane is free, or the chat model reloads next to it.
		defer func() {
			if err := a.bridge.Stop(context.WithoutCancel(ctx), hostbridge.EngineImages); err != nil {
				slog.Warn("image_engine_stop_failed", "error", err)
			}
		}()
	}
	return work()
}

// run submits one job and returns it once it has completed. The caller holds the GPU lane.
func (a *SDServerAdapter) run(ctx context.Context, path string, body any, maxResponse int64, t *tracker) (job, error) {
	current, err := a.call(ctx, http.MethodPost, path, body, maxResponse)
	if err != nil {
		return job{}, err
	}
	if current.ID == "" {
		return job{}, errors.New("sd-server did not return a job id")
	}
	jobPath := "/sdcpp/v1/jobs/" + url.PathEscape(current.ID)

	ticker := time.NewTicker(a.pollInterval)
	defer ticker.Stop()
	for {
		t.update(current.Progress)
		switch current.Status {
		case "completed":
			return current, nil
		case "failed", "cancelled":
			detail := "no details"
			if current.Error != nil && current.Error.Message != "" {
				detail = current.Error.Message
			}
			return job{}, fmt.Errorf("sd-server job %s: %s", current.Status, detail)
		}
		select {
		case <-ctx.Done():
			a.cancelJob(ctx, jobPath)
			return job{}, ctx.Err()
		case <-ticker.C:
		}
		if current, err = a.call(ctx, http.MethodGet, jobPath, nil, maxResponse); err != nil {
			a.cancelJob(ctx, jobPath)
			return job{}, err
		}
	}
}

// side bounds one edge of the picture. The models work in steps of 16 pixels.
func side(n int) int {
	if n < 256 || n > 1024 {
		return 768
	}
	return n / 16 * 16
}

// cancelJob is best effort and runs even though ctx may already be done.
func (a *SDServerAdapter) cancelJob(ctx context.Context, jobPath string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
	defer cancel()
	_, _ = a.call(ctx, http.MethodPost, jobPath+"/cancel", nil, maxJobResponseBytes)
}

func (a *SDServerAdapter) call(ctx context.Context, method, path string, payload any, maxResponse int64) (job, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return job{}, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, body)
	if err != nil {
		return job{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return job{}, fmt.Errorf("sd-server request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return job{}, fmt.Errorf("sd-server status %d: %s", resp.StatusCode, bytes.TrimSpace(errBytes))
	}
	var out job
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&out); err != nil {
		return job{}, fmt.Errorf("decode sd-server response: %w", err)
	}
	return out, nil
}

func decodeImage(j job) ([]byte, error) {
	if j.Result == nil || len(j.Result.Images) == 0 {
		return nil, errors.New("sd-server completed the job without an image")
	}
	img, err := base64.StdEncoding.DecodeString(j.Result.Images[0].B64JSON)
	if err != nil {
		return nil, fmt.Errorf("decode sd-server image: %w", err)
	}
	if len(img) == 0 || len(img) > maxImageBytes {
		return nil, fmt.Errorf("sd-server image size %d is out of bounds", len(img))
	}
	return img, nil
}
