// Package hostbridge is the gateway's client for cmd/host-bridge, which runs native engines on the Mac.
package hostbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Names of the engines the bridge manages.
const (
	EngineImages  = "sd"
	EngineWhisper = "whisper"
)

// ErrOffline is safe to show to the user.
var ErrOffline = errors.New("the native engine helper is not running: start the app with ./.start.sh")

// EngineStatus describes one engine.
type EngineStatus struct {
	Installed bool     `json:"installed"`
	Running   bool     `json:"running"`
	Files     []string `json:"files,omitempty"` // model files, relative to the model folder
}

// Client talks to the bridge with its bearer token.
type Client struct {
	base  string
	token string
}

// New returns nil without a token, which switches native engines off.
func New(base, token string) *Client {
	if base == "" || token == "" {
		return nil
	}
	return &Client{base: strings.TrimRight(base, "/"), token: token}
}

// EngineURL is the base URL that reaches an engine through the bridge.
func (c *Client) EngineURL(name string) string { return c.base + "/v1/engines/" + name + "/proxy" }

// HTTPClient returns a client that authenticates every request to the bridge.
func (c *Client) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: bearer{token: c.token, next: &http.Transport{Proxy: nil, IdleConnTimeout: 30 * time.Second}}}
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// Engines reports what is installed, by engine name.
func (c *Client) Engines(ctx context.Context) (map[string]EngineStatus, error) {
	var out struct {
		Engines map[string]EngineStatus `json:"engines"`
	}
	err := c.call(ctx, http.MethodGet, "/v1/status", 2*time.Second, &out)
	return out.Engines, err
}

// Stop ends an engine and returns once its memory is free.
func (c *Client) Stop(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPost, "/v1/engines/"+name+"/stop", 10*time.Second, nil)
}

func (c *Client) call(ctx context.Context, method, path string, timeout time.Duration, dst any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTPClient(timeout).Do(req)
	if err != nil {
		return fmt.Errorf("%w (%w)", ErrOffline, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("host bridge status %d", resp.StatusCode)
	}
	if dst == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}
