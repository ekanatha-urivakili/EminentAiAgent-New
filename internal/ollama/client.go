package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"time"
)

const (
	// maxNDJSONLineBytes bounds a single Ollama NDJSON chunk to prevent OOM on malformed payloads.
	maxNDJSONLineBytes = 4 << 20 // 4 MiB
)

// ErrIncompleteStream means the connection closed before Ollama sent its final "done" chunk.
var ErrIncompleteStream = errors.New("ollama stream ended before completion")

// ErrUnreachable is safe to show to the user, unlike the network error behind it.
var ErrUnreachable = errors.New("Ollama is not running. Open the Ollama app, then try again.")

// Message represents a single chat turn in Ollama's /api/chat payload.
type Message struct {
	Role     string   `json:"role"`
	Content  string   `json:"content"`
	Thinking string   `json:"thinking,omitempty"`
	Images   []string `json:"images,omitempty"`

	ToolCalls []ToolCall `json:"tool_calls,omitempty"` // set by the model on assistant turns
	ToolName  string     `json:"tool_name,omitempty"`  // set on "tool" turns that carry a result
}

// ToolCall is one native function call requested by the model.
type ToolCall struct {
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction names the function and carries its JSON object arguments.
type ToolCallFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Tool advertises a callable function to the model.
type Tool struct {
	Type     string       `json:"type"` // always "function"
	Function ToolFunction `json:"function"`
}

// ToolFunction describes a function and its JSON Schema parameters.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Options contains strictly prefix-cache-safe Ollama generation options.
// Note: num_ctx is intentionally omitted so the gateway can NEVER trigger a runner reload mid-chat.
type Options struct {
	Temperature *float64 `json:"temperature,omitempty"`
	Seed        *int     `json:"seed,omitempty"`
	NumPredict  *int     `json:"num_predict,omitempty"`
}

// ChatRequest is the wire payload sent to POST /api/chat.
type ChatRequest struct {
	Model     string          `json:"model"`
	Messages  []Message       `json:"messages"`
	Tools     []Tool          `json:"tools,omitempty"`
	Stream    bool            `json:"stream"`
	Think     *bool           `json:"think,omitempty"`
	Format    json.RawMessage `json:"format,omitempty"`
	KeepAlive string          `json:"keep_alive,omitempty"`
	Options   *Options        `json:"options,omitempty"`
}

// ChatChunk represents one NDJSON line returned by Ollama /api/chat.
type ChatChunk struct {
	Model              string  `json:"model"`
	CreatedAt          string  `json:"created_at"`
	Message            Message `json:"message"`
	Done               bool    `json:"done"`
	DoneReason         string  `json:"done_reason,omitempty"`
	TotalDuration      int64   `json:"total_duration,omitempty"`
	LoadDuration       int64   `json:"load_duration,omitempty"`
	PromptEvalCount    int     `json:"prompt_eval_count,omitempty"`
	PromptEvalDuration int64   `json:"prompt_eval_duration,omitempty"`
	EvalCount          int     `json:"eval_count,omitempty"`
	EvalDuration       int64   `json:"eval_duration,omitempty"`
	Error              string  `json:"error,omitempty"` // set when Ollama fails after streaming has started
}

// Client is a persistent-connection, zero-copy NDJSON client for native Ollama.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a reused-transport Ollama HTTP client.
func NewClient(baseURL string) *Client {
	transport := &http.Transport{
		Proxy: nil, // Localhost/host.docker.internal traffic must never hit corporate proxies.
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 60 * time.Second,
		}).DialContext,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    true, // Avoid gzip buffering on token-by-token NDJSON streams.
	}
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Transport: transport,
		},
	}
}

// Health verifies Ollama is reachable on its version endpoint.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/version", nil)
	if err != nil {
		return fmt.Errorf("ollama health request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("ollama unreachable: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama health status %d", resp.StatusCode)
	}
	return nil
}

// ChatStream streams NDJSON chunks from POST /api/chat and invokes onChunk per line.
func (c *Client) ChatStream(ctx context.Context, reqBody ChatRequest, onChunk func(ChatChunk) error) error {
	reqBody.Stream = true
	if reqBody.Think == nil {
		f := false
		reqBody.Think = &f
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal ollama chat request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build ollama chat request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/x-ndjson")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if opErr := (*net.OpError)(nil); errors.As(err, &opErr) && opErr.Op == "dial" {
			return fmt.Errorf("%w (%w)", ErrUnreachable, err)
		}
		return fmt.Errorf("ollama chat stream: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("ollama chat status %d: %s", resp.StatusCode, bytes.TrimSpace(errBody))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), maxNDJSONLineBytes)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var chunk ChatChunk
		if err := json.Unmarshal(line, &chunk); err != nil {
			return fmt.Errorf("decode ollama ndjson chunk: %w", err)
		}
		if chunk.Error != "" {
			return fmt.Errorf("ollama stream error: %s", chunk.Error)
		}
		if err := onChunk(chunk); err != nil {
			return err
		}
		if chunk.Done {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("read ollama ndjson stream: %w", err)
	}
	return ErrIncompleteStream
}

// ContextLength reports the context size of a loaded model, or 0 when it is not loaded.
// Callers size prompts to it because the gateway never overrides num_ctx per request.
func (c *Client) ContextLength(ctx context.Context, model string) (int, error) {
	loaded, err := c.loadedModels(ctx)
	if err != nil {
		return 0, err
	}
	for _, m := range loaded {
		if m.Name == model || m.Name == model+":latest" {
			return m.ContextLength, nil
		}
	}
	return 0, nil
}

type loadedModel struct {
	Name          string `json:"name"`
	ContextLength int    `json:"context_length"`
}

func (c *Client) loadedModels(ctx context.Context) ([]loadedModel, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/ps", nil)
	if err != nil {
		return nil, fmt.Errorf("build ollama ps request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama ps: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama ps status %d", resp.StatusCode)
	}
	var out struct {
		Models []loadedModel `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode ollama ps: %w", err)
	}
	return out.Models, nil
}

// ReleaseModels unloads every resident model, so that another engine can use the memory. The next chat
// loads its model again.
func (c *Client) ReleaseModels(ctx context.Context) error {
	loaded, err := c.loadedModels(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for _, m := range loaded {
		payload, err := json.Marshal(map[string]any{"model": m.Name, "keep_alive": 0})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/generate", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("release model: %w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("release model status %d", resp.StatusCode)
		}
	}
	return nil
}

// ModelInfo is one installed model from GET /api/tags. Capabilities are empty on older servers.
type ModelInfo struct {
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities,omitempty"`
	Provider     string   `json:"provider,omitempty"` // the company that runs a cloud model; empty for a local one
}

// ListModels returns installed models that can drive chat. Image-only models (for example
// x/flux2-klein) are left out because they cannot answer a chat request.
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/tags", nil)
	if err != nil {
		return nil, fmt.Errorf("build ollama tags request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama tags: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama tags status %d", resp.StatusCode)
	}
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode ollama tags: %w", err)
	}
	chatModels := make([]ModelInfo, 0, len(out.Models))
	for _, m := range out.Models {
		if len(m.Capabilities) > 0 && !slices.Contains(m.Capabilities, "completion") {
			continue
		}
		chatModels = append(chatModels, m)
	}
	return chatModels, nil
}
