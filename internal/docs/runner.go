package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type reply struct {
	Result
	Error string `json:"error,omitempty"` // a key of codes, or "internal"
}

// NewHandler serves extraction inside the doc-runner container, one document at a time.
func NewHandler(logger *slog.Logger) http.Handler {
	lane := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /v1/extract", func(w http.ResponseWriter, r *http.Request) {
		select {
		case lane <- struct{}{}:
			defer func() { <-lane }()
		case <-r.Context().Done():
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxFileBytes))
		var res Result
		if err == nil {
			res, err = extract(r.Context(), raw)
		}
		out := reply{Result: res}
		if err != nil {
			out = reply{Error: "internal"}
			for code, known := range codes {
				if errors.Is(err, known) {
					out.Error = code
				}
			}
			if out.Error == "internal" {
				logger.Error("extract_failed", "error", err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	return mux
}

func extract(ctx context.Context, raw []byte) (Result, error) {
	kind, err := Kind(raw)
	if err != nil {
		return Result{}, err
	}
	switch kind {
	case PDF:
		return readPDF(ctx, raw)
	case DOCX:
		return readDOCX(raw)
	}
	return Result{}, ErrUnsupported
}

// Client asks the doc-runner for the text of a document over a Unix socket.
type Client struct{ http *http.Client }

// NewClient returns a client for the runner listening on socketPath.
func NewClient(socketPath string) *Client {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	return &Client{http: &http.Client{
		Timeout: 3 * parseTimeout, // room to wait for documents ahead of this one
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		}},
	}}
}

// Extract returns the text of a PDF or Word file. The runner handles hostile input, so its answer is
// bounded and cleaned again here.
func (c *Client) Extract(ctx context.Context, raw []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://doc-runner/v1/extract", bytes.NewReader(raw))
	if err != nil {
		return Result{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	var out reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 7*MaxTextBytes)).Decode(&out); err != nil { // JSON escapes can grow text sixfold
		return Result{}, fmt.Errorf("%w: status %d: %w", ErrUnavailable, resp.StatusCode, err)
	}
	if known := codes[out.Error]; known != nil {
		return Result{}, known
	}
	if out.Error != "" {
		return Result{}, fmt.Errorf("%w: runner error", ErrUnavailable)
	}
	return clean(out.Text, out.Truncated)
}

// Healthy reports whether the runner answers.
func (c *Client) Healthy(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://doc-runner/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}
