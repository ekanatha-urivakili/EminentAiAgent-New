package image

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
)

// Request describes a validated infographic or image generation job.
type Request struct {
	Prompt string `json:"prompt"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Steps  int    `json:"steps"`
}

// Engine isolates the unstable native stable-diffusion.cpp HTTP API behind a stable Go interface.
type Engine interface {
	Generate(ctx context.Context, req Request) ([]byte, error)
}

// SDServerAdapter talks to native stable-diffusion.cpp (sd-server) under an exclusive GPU lane.
type SDServerAdapter struct {
	baseURL string
	ctrl    *admission.Controller
	client  *http.Client
}

// NewSDServerAdapter creates an exclusive-lane adapter for native sd-server.
func NewSDServerAdapter(baseURL string, ctrl *admission.Controller) *SDServerAdapter {
	return &SDServerAdapter{
		baseURL: strings.TrimRight(baseURL, "/"),
		ctrl:    ctrl,
		client:  &http.Client{Timeout: 5 * time.Minute},
	}
}

// Generate acquires the exclusive image GPU lane and submits a bounded job to sd-server.
func (a *SDServerAdapter) Generate(ctx context.Context, req Request) ([]byte, error) {
	if req.Width <= 0 || req.Width > 1024 {
		req.Width = 768
	}
	if req.Height <= 0 || req.Height > 1024 {
		req.Height = 768
	}
	if req.Steps <= 0 || req.Steps > 20 {
		req.Steps = 4
	}

	lease, err := a.ctrl.Acquire(ctx, admission.PriorityImage)
	if err != nil {
		return nil, fmt.Errorf("acquire image gpu lane: %w", err)
	}
	defer lease.Release()

	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/sdcpp/v1/img_gen", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("sd-server request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("sd-server status %d: %s", resp.StatusCode, bytes.TrimSpace(errBytes))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 20<<20)) // 20 MiB cap
}
