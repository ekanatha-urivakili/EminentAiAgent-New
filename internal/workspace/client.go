package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// Client talks to the network_mode:none workspace-runner strictly over a shared Unix domain socket.
type Client struct {
	httpClient *http.Client
}

// NewClient constructs an HTTP-over-Unix-socket RPC client for workspace-runner.
func NewClient(socketPath string) *Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer.DialContext(ctx, "unix", socketPath)
				},
			},
		},
	}
}

func (c *Client) call(ctx context.Context, op string, payload rpcRequest) (rpcResponse, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return rpcResponse{}, fmt.Errorf("marshal workspace rpc: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/"+op, bytes.NewReader(raw))
	if err != nil {
		return rpcResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return rpcResponse{}, fmt.Errorf("workspace runner unavailable (start it with: docker compose --profile workspace up -d): %w", err)
	}
	defer resp.Body.Close()
	var out rpcResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRequestBytes)).Decode(&out); err != nil {
		return rpcResponse{}, fmt.Errorf("decode workspace runner response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return rpcResponse{}, errors.New(out.Error)
	}
	return out, nil
}

// ReadFile reads a workspace file.
func (c *Client) ReadFile(ctx context.Context, path string) (string, bool, error) {
	out, err := c.call(ctx, "read_file", rpcRequest{Path: path})
	return out.Content, out.Truncated, err
}

// ListDirectory lists a workspace directory.
func (c *Client) ListDirectory(ctx context.Context, path string) ([]string, error) {
	out, err := c.call(ctx, "list_directory", rpcRequest{Path: path})
	return out.Entries, err
}

// SearchFiles finds files by name.
func (c *Client) SearchFiles(ctx context.Context, path, query string) ([]string, error) {
	out, err := c.call(ctx, "search_files", rpcRequest{Path: path, Query: query})
	return out.Entries, err
}

// SearchContent finds matching lines.
func (c *Client) SearchContent(ctx context.Context, path, query string) ([]string, error) {
	out, err := c.call(ctx, "search_content", rpcRequest{Path: path, Query: query})
	return out.Entries, err
}

// WriteFile creates or replaces a workspace file.
func (c *Client) WriteFile(ctx context.Context, path, content string) error {
	_, err := c.call(ctx, "write_file", rpcRequest{Path: path, Content: content})
	return err
}

// Local runs the same operations against an in-process sandbox, for the command-line agent.
type Local struct{ Sandbox *Sandbox }

func (l Local) ReadFile(_ context.Context, path string) (string, bool, error) {
	return l.Sandbox.ReadFile(path)
}

func (l Local) ListDirectory(_ context.Context, path string) ([]string, error) {
	return l.Sandbox.ListDirectory(path)
}

func (l Local) SearchFiles(_ context.Context, path, query string) ([]string, error) {
	return l.Sandbox.SearchFiles(path, query)
}

func (l Local) SearchContent(_ context.Context, path, query string) ([]string, error) {
	return l.Sandbox.SearchContent(path, query)
}

func (l Local) WriteFile(_ context.Context, path, content string) error {
	return l.Sandbox.WriteFile(path, []byte(content))
}
