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

// ErrUnavailable means that the workspace-runner does not answer. It is safe to show to the user.
var ErrUnavailable = errors.New("the folder service is not running: on the Mac, run ./.start.sh in the EminentAI folder")

// Error is an answer of the runner that refuses a request. Its text is safe to show to the user.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// Client talks to the network_mode:none workspace-runner strictly over a shared Unix domain socket.
type Client struct {
	httpClient *http.Client
	root       string
}

// In returns a client for one folder of the workspace. The runner keeps every path inside it.
func (c *Client) In(folder string) *Client {
	return &Client{httpClient: c.httpClient, root: folder}
}

// FolderList is one level of the workspace, for a person who chooses a folder.
type FolderList struct {
	Path      string   `json:"path"` // clean and relative to the workspace; "." is the workspace itself
	Folders   []string `json:"folders"`
	Truncated bool     `json:"truncated"`
}

// ListFolders lists the folders in path.
func (c *Client) ListFolders(ctx context.Context, path string) (FolderList, error) {
	out, err := c.call(ctx, "list_folders", rpcRequest{Path: path})
	if out.Entries == nil {
		out.Entries = []string{}
	}
	return FolderList{Path: out.Path, Folders: out.Entries, Truncated: out.Truncated}, err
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
	payload.Root = c.root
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
		if ctx.Err() != nil {
			return rpcResponse{}, ctx.Err()
		}
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return rpcResponse{}, ErrUnavailable
		}
		return rpcResponse{}, fmt.Errorf("the folder service did not answer: %w", err)
	}
	defer resp.Body.Close()
	var out rpcResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRequestBytes)).Decode(&out); err != nil {
		return rpcResponse{}, fmt.Errorf("decode workspace runner response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return rpcResponse{}, &Error{Status: resp.StatusCode, Message: out.Error}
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
