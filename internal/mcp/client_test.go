package mcp

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func answer(contentType, body string) *http.Response {
	return &http.Response{Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestReadReply_FindsTheAnswerInJSONAndStreams(t *testing.T) {
	for name, tc := range map[string]struct {
		kind, body string
		ok         bool
	}{
		"json":            {"application/json; charset=utf-8", `{"id":2,"result":{}}`, true},
		"stream":          {"text/event-stream", "event: message\ndata: {\"id\":2,\"result\":{}}\n\n", true},
		"split data":      {"text/event-stream", "data: {\"id\":2,\ndata: \"result\":{}}\n\n", true},
		"no blank line":   {"text/event-stream", "data: {\"id\":2,\"result\":{}}", true},
		"other id":        {"application/json", `{"id":3,"result":{}}`, false},
		"no result":       {"application/json", `{"id":2}`, false},
		"other message":   {"text/event-stream", "data: {\"method\":\"ping\",\"id\":2}\n\n", false},
		"a page":          {"text/html", "<html>", false},
		"endless message": {"text/event-stream", "data: " + strings.Repeat("x", maxReply+10), false},
	} {
		if _, err := readReply(answer(tc.kind, tc.body), 2); (err == nil) != tc.ok {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestErrors_NeverHoldTheAddress(t *testing.T) {
	client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("refused") })}
	_, err := Connect(t.Context(), client, "https://mcp.example/?token=secret", "t")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefresh_NeedsARefreshToken(t *testing.T) {
	if _, err := (OAuth{}).Refresh(t.Context(), Grant{AccessToken: "a"}); !errors.Is(err, ErrGrantRejected) {
		t.Errorf("got %v", err)
	}
}
