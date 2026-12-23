// Package mcp is a small client for remote MCP servers: the Streamable HTTP transport, tool calls, and
// OAuth for a public client. Server addresses are fixed in the code, never taken from a user or a model.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

const (
	protocolVersion = "2025-06-18"
	maxReply        = 2 << 20
)

var (
	ErrUnauthorized = errors.New("mcp: the server did not accept the access token")
	ErrRateLimited  = errors.New("mcp: too many requests")
)

// ToolError is a refusal by the tool itself. Its text comes from the server: show it only to the person
// who asked, and do not log it.
type ToolError struct{ Text string }

func (ToolError) Error() string { return "mcp: the tool reported an error" }

// Session is one initialized connection to a server.
type Session struct {
	url, token string
	http       *http.Client
	id         string // given by the server, may be empty
	version    string
	next       atomic.Int64
}

// Connect starts a session. The client must not follow redirects, which could carry the token elsewhere.
func Connect(ctx context.Context, client *http.Client, serverURL, token string) (*Session, error) {
	s := &Session{url: serverURL, token: token, http: client}
	var info struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	err := s.request(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "eminentai-local", "version": "1"},
	}, &info)
	if err != nil {
		return nil, err
	}
	s.version = info.ProtocolVersion
	resp, err := s.post(ctx, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return s, nil
}

// Call runs a tool and decodes the JSON in its first text block into dst. The reply is untrusted data.
func (s *Session) Call(ctx context.Context, tool string, args, dst any) error {
	var out struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := s.request(ctx, "tools/call", map[string]any{"name": tool, "arguments": args}, &out); err != nil {
		return err
	}
	text := ""
	for _, c := range out.Content {
		if c.Type == "text" {
			text = c.Text
			break
		}
	}
	if out.IsError {
		return ToolError{Text: text}
	}
	if dst == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(text), dst); err != nil {
		return fmt.Errorf("mcp: %s sent a reply that could not be read", tool)
	}
	return nil
}

func (s *Session) request(ctx context.Context, method string, params, dst any) error {
	id := s.next.Add(1)
	resp, err := s.post(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if v := resp.Header.Get("Mcp-Session-Id"); v != "" {
		s.id = v
	}
	reply, err := readReply(resp, id)
	if err != nil {
		return err
	}
	if reply.Error != nil {
		return ToolError{Text: reply.Error.Message}
	}
	if err := json.Unmarshal(reply.Result, dst); err != nil {
		return fmt.Errorf("mcp: %s: unexpected result", method)
	}
	return nil
}

func (s *Session) post(ctx context.Context, message any) (*http.Response, error) {
	raw, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.id != "" {
		req.Header.Set("Mcp-Session-Id", s.id)
	}
	if s.version != "" {
		req.Header.Set("MCP-Protocol-Version", s.version)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", withoutURL(err))
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		err = ErrUnauthorized
	case resp.StatusCode == http.StatusTooManyRequests:
		err = ErrRateLimited
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		err = fmt.Errorf("mcp: status %d", resp.StatusCode)
	}
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// readReply finds the answer to request id in a JSON body or in an event stream, which can carry other
// messages first.
func readReply(resp *http.Response, id int64) (rpcReply, error) {
	var out rpcReply
	matches := func(raw []byte) bool {
		out = rpcReply{}
		return json.Unmarshal(raw, &out) == nil && string(out.ID) == fmt.Sprint(id) && (out.Result != nil || out.Error != nil)
	}
	body := io.LimitReader(resp.Body, maxReply)
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "text/event-stream" {
		raw, err := io.ReadAll(body)
		if err != nil {
			return out, fmt.Errorf("mcp: read reply: %w", err)
		}
		if matches(raw) {
			return out, nil
		}
		return out, errors.New("mcp: the server sent no answer")
	}
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, maxReply)
	var data []byte
	for lines.Scan() {
		if value, ok := strings.CutPrefix(lines.Text(), "data:"); ok {
			data = append(append(data, strings.TrimPrefix(value, " ")...), '\n')
			continue
		}
		if lines.Text() == "" && len(data) > 0 {
			if matches(data) {
				return out, nil
			}
			data = nil
		}
	}
	if len(data) > 0 && matches(data) {
		return out, nil
	}
	return out, errors.New("mcp: the stream ended without an answer")
}

// withoutURL drops the address from a transport error, because it can hold a token.
func withoutURL(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
