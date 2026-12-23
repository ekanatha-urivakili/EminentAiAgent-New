package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

const testKey = "secret-key-value"

// fake is a provider that records requests and answers each chat with the next reply.
type fake struct {
	mu      sync.Mutex
	list    string
	replies []func(http.ResponseWriter)
	bodies  []map[string]any
	header  http.Header
	path    string
	lists   int
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodGet {
		f.lists++
		if f.list == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, f.list)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.bodies, f.header, f.path = append(f.bodies, body), r.Header, r.URL.Path
	reply := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	reply(w)
}

func events(data ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		_, _ = io.WriteString(w, ": comment\r\n\r\n")
		for _, d := range data {
			_, _ = fmt.Fprintf(w, "event: x\ndata: %s\n\n", d)
		}
	}
}

func status(code int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(code); _, _ = io.WriteString(w, body) }
}

func newRouter(t *testing.T, protocol string, f *fake, change ...func(*config.Config)) *Router {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	old := retryDelay
	retryDelay = time.Millisecond
	t.Cleanup(func() { retryDelay = old })
	cfg := config.Config{
		DefaultModel: "p/m", CloudContextTokens: 100_000,
		ModelAPIs: []config.ModelAPI{{ID: "p", Name: "Provider", Protocol: protocol, BaseURL: srv.URL + "/v1", Key: testKey, KeyVar: "P_API_KEY"}},
	}
	for _, c := range change {
		c(&cfg)
	}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type result struct {
	text, thinking string
	calls          []ollama.ToolCall
	last           ollama.ChatChunk
}

func chat(r *Router, req ollama.ChatRequest) (result, error) {
	var out result
	err := r.ChatStream(context.Background(), req, func(c ollama.ChatChunk) error {
		out.text += c.Message.Content
		out.thinking += c.Message.Thinking
		out.calls = append(out.calls, c.Message.ToolCalls...)
		out.last = c
		return nil
	})
	return out, err
}

func ptr[T any](v T) *T { return &v }

func decode(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func wantJSON(t *testing.T, name string, got any, want string) {
	t.Helper()
	if !reflect.DeepEqual(got, decode(t, want)) {
		raw, _ := json.Marshal(got)
		t.Errorf("%s:\n got %s\nwant %s", name, raw, want)
	}
}

var pngB64 = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))

// agentRequest uses everything a request can hold.
func agentRequest() ollama.ChatRequest {
	return ollama.ChatRequest{
		Model: "p/m", Think: ptr(true),
		Format:  json.RawMessage(`{"type":"object","properties":{"minItems":{"type":"array","minItems":2,"maxItems":2,"items":{"type":"string"}}}}`),
		Options: &ollama.Options{Temperature: ptr(0.1), NumPredict: ptr(5)},
		Tools:   []ollama.Tool{{Type: "function", Function: ollama.ToolFunction{Name: "read", Description: "Reads", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		Messages: []ollama.Message{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "look", Images: []string{pngB64}},
			{Role: "assistant", Content: ""}, // stopped before its first word
			{Role: "assistant", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}}}},
			{Role: "tool", ToolName: "read", Content: "found"},
			{Role: "assistant", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "read"}}}},
			{Role: "tool", ToolName: "read", Content: "again"},
		},
	}
}

func TestAnthropic_RequestAndStream(t *testing.T) {
	f := &fake{
		list: `{"data":[{"id":"m","max_input_tokens":200000,"max_tokens":8000,"capabilities":{"image_input":{"supported":true},"thinking":{"types":{"adaptive":{"supported":true}}}}}]}`,
		replies: []func(http.ResponseWriter){events(
			`{"type":"message_start","message":{"usage":{"input_tokens":5,"cache_read_input_tokens":20,"cache_creation_input_tokens":3}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hmm"}}`,
			`{"type":"content_block_delta","delta":{"type":"signature_delta","signature":"x"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi"}}`,
			`{"type":"content_block_start","content_block":{"type":"tool_use","name":"read"}}`,
			`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
			`{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"\"b\"}"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"ping"}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`,
			`{"type":"message_stop"}`)},
	}
	out, err := chat(newRouter(t, config.ProtocolAnthropic, f), agentRequest())
	if err != nil || out.text != "Hi" || out.thinking != "hmm" || len(out.calls) != 1 || string(out.calls[0].Function.Arguments) != `{"path":"b"}` {
		t.Fatalf("got %+v, %v", out, err)
	}
	if !out.last.Done || out.last.PromptEvalCount != 28 || out.last.EvalCount != 7 {
		t.Errorf("last chunk %+v", out.last)
	}
	if f.path != "/v1/messages" || f.header.Get("x-api-key") != testKey || f.header.Get("anthropic-version") != anthropicVersion || f.header.Get("Authorization") != "" {
		t.Errorf("path %s, headers %v", f.path, f.header)
	}
	body := f.bodies[0]
	wantJSON(t, "messages", body["messages"], `[
		{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+pngB64+`"}},{"type":"text","text":"look"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"read","input":{"path":"a"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"found"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"call_2","name":"read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_2","content":"again"}]}]`)
	// The property that is called minItems has to survive.
	wantJSON(t, "output_config", body["output_config"], `{"effort":"high","format":{"type":"json_schema","schema":{"type":"object","properties":{"minItems":{"type":"array","items":{"type":"string"}}}}}}`)
	if body["system"] != "rules" || body["max_tokens"] != 8000.0 || body["model"] != "m" {
		t.Errorf("body %v", body)
	}
	for _, key := range []string{"temperature", "top_p", "top_k", "options"} {
		if _, ok := body[key]; ok {
			t.Errorf("%s is refused by this API version", key)
		}
	}
}

func TestAnthropic_StartsWithAUserMessage(t *testing.T) {
	msgs := anthropicMessages([]ollama.Message{{Role: "assistant", Content: "older"}, {Role: "user", Content: "q"}})
	if len(msgs) != 3 || msgs[0]["role"] != "user" {
		t.Errorf("got %v", msgs)
	}
}

func TestAnthropic_MergesConsecutiveSameRoleMessages(t *testing.T) {
	msgs := anthropicMessages([]ollama.Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: ""}, // deleted or empty
		{Role: "user", Content: "second"},
		{Role: "assistant", ToolCalls: []ollama.ToolCall{{Function: ollama.ToolCallFunction{Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}}}},
		{Role: "tool", ToolName: "read", Content: "file body"},
		{Role: "assistant", Content: ""}, // empty repair turn
		{Role: "user", Content: "That reply was rejected."},
		{Role: "assistant", Content: "part 1"},
		{Role: "assistant", Content: "part 2"},
	})
	raw, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON(t, "merged messages", decode(t, string(raw)), `[
		{"role":"user","content":[{"type":"text","text":"first"},{"type":"text","text":"second"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"read","input":{"path":"a"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"file body"},{"type":"text","text":"That reply was rejected."}]},
		{"role":"assistant","content":[{"type":"text","text":"part 1"},{"type":"text","text":"part 2"}]}
	]`)
}

func TestAnthropic_StopReasons(t *testing.T) {
	for reason, want := range map[string]string{"max_tokens": "length", "model_context_window_exceeded": "length", "refusal": "refusal"} {
		f := &fake{replies: []func(http.ResponseWriter){events(
			`{"type":"content_block_start","content_block":{"type":"tool_use","name":"read"}}`, `{"type":"content_block_stop"}`,
			`{"type":"message_delta","delta":{"stop_reason":"`+reason+`"}}`, `{"type":"message_stop"}`)}}
		out, err := chat(newRouter(t, config.ProtocolAnthropic, f), ollama.ChatRequest{Model: "p/m"})
		var apiErr *Error
		if reason == "refusal" {
			if !errors.As(err, &apiErr) || apiErr.Code != want {
				t.Errorf("%s: %v", reason, err)
			}
		} else if err != nil || out.last.DoneReason != want || len(out.calls) != 0 {
			t.Errorf("%s: %+v, %v (a call that was cut off must not run)", reason, out, err)
		}
	}
}

func TestOpenAI_RequestAndStream(t *testing.T) {
	f := &fake{replies: []func(http.ResponseWriter){
		status(400, `{"error":{"message":"reasoning is not supported","type":"invalid_request_error"}}`),
		events(
			`{"type":"response.created","response":{"id":"r"}}`,
			`{"type":"response.reasoning_summary_text.delta","delta":"hmm","summary_index":0}`,
			`{"type":"response.output_text.delta","delta":"Hi"}`,
			`{"type":"response.some_new_event","delta":{"an":"object"}}`,
			`{"type":"response.output_item.done","item":{"type":"function_call","name":"read","arguments":"{\"path\":\"b\"}"}}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":28,"output_tokens":7}}}`)}}
	out, err := chat(newRouter(t, config.ProtocolOpenAI, f), agentRequest())
	if err != nil || out.text != "Hi" || out.thinking != "hmm" || len(out.calls) != 1 || string(out.calls[0].Function.Arguments) != `{"path":"b"}` {
		t.Fatalf("got %+v, %v", out, err)
	}
	if out.last.PromptEvalCount != 28 || out.last.EvalCount != 7 || f.path != "/v1/responses" || f.header.Get("Authorization") != "Bearer "+testKey {
		t.Errorf("last %+v, path %s", out.last, f.path)
	}
	if len(f.bodies) != 2 || f.bodies[0]["reasoning"] == nil || f.bodies[1]["reasoning"] != nil {
		t.Fatalf("a refused reasoning option must be dropped once: %v", f.bodies)
	}
	body := f.bodies[1]
	wantJSON(t, "input", body["input"], `[
		{"role":"user","content":[{"type":"input_text","text":"look"},{"type":"input_image","image_url":"data:image/png;base64,`+pngB64+`"}]},
		{"type":"function_call","call_id":"call_1","name":"read","arguments":"{\"path\":\"a\"}"},
		{"type":"function_call_output","call_id":"call_1","output":"found"},
		{"type":"function_call","call_id":"call_2","name":"read","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_2","output":"again"}]`)
	if body["instructions"] != "rules" || body["store"] != false || body["temperature"] != nil {
		t.Errorf("body %v", body)
	}
}

func TestOpenAI_Endings(t *testing.T) {
	for event, want := range map[string]string{
		`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`: "",
		`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`:    "content_filter",
		`{"type":"response.failed","response":{"error":{"code":"server_error","message":"x"}}}`:           "server_error",
		`{"type":"error","code":"rate_limit_exceeded","message":"x"}`:                                     "rate_limit_exceeded",
	} {
		out, err := chat(newRouter(t, config.ProtocolOpenAI, &fake{replies: []func(http.ResponseWriter){events(event)}}), ollama.ChatRequest{Model: "p/m"})
		var apiErr *Error
		if want == "" {
			if err != nil || out.last.DoneReason != "length" {
				t.Errorf("%s: %+v, %v", event, out, err)
			}
		} else if !errors.As(err, &apiErr) || apiErr.Code != want {
			t.Errorf("%s: %v", event, err)
		}
	}
}

func TestCompat_RequestAndStream(t *testing.T) {
	f := &fake{replies: []func(http.ResponseWriter){events(
		`{"choices":[{"delta":{"role":"assistant","content":null,"reasoning_content":"hmm"}}]}`,
		`{"choices":[{"delta":{"content":"Hi"},"finish_reason":null}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{\"path\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"b\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":28,"completion_tokens":7}}`,
		`[DONE]`)}}
	out, err := chat(newRouter(t, config.ProtocolCompat, f), agentRequest())
	if err != nil || out.text != "Hi" || out.thinking != "hmm" || len(out.calls) != 1 || string(out.calls[0].Function.Arguments) != `{"path":"b"}` {
		t.Fatalf("got %+v, %v", out, err)
	}
	if out.last.PromptEvalCount != 28 || out.last.EvalCount != 7 || f.path != "/v1/chat/completions" {
		t.Errorf("last %+v, path %s", out.last, f.path)
	}
	wantJSON(t, "messages", f.bodies[0]["messages"], `[
		{"role":"system","content":"rules"},
		{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,`+pngB64+`"}}]},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"found"},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_2","type":"function","function":{"name":"read","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_2","content":"again"}]`)
}

func TestStream_IncompleteReplyIsAnError(t *testing.T) {
	for protocol, event := range map[string]string{
		config.ProtocolAnthropic: `{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi"}}`,
		config.ProtocolOpenAI:    `{"type":"response.output_text.delta","delta":"Hi"}`,
		config.ProtocolCompat:    `{"choices":[{"delta":{"content":"Hi"}}]}`,
	} {
		out, err := chat(newRouter(t, protocol, &fake{replies: []func(http.ResponseWriter){events(event)}}), ollama.ChatRequest{Model: "p/m"})
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Code != "incomplete_stream" || out.text != "Hi" {
			t.Errorf("%s: %+v, %v", protocol, out, err)
		}
	}
}

func TestErrors_AreClearToPeopleAndSafeInLogs(t *testing.T) {
	const leak = "the private prompt"
	for _, c := range []struct {
		status    int
		body      string
		attempts  int
		userSees  string
		showsText bool
	}{
		{401, `{"error":{"message":"` + leak + `","type":"authentication_error"}}`, 1, "P_API_KEY", false},
		{404, `{"error":{"message":"` + leak + `"}}`, 1, "does not offer this model", false},
		{429, `{"error":{"message":"` + leak + `","code":"insufficient_quota"}}`, 1, "out of credit", false},
		{429, `{"error":{"message":"` + leak + `","code":"` + leak + `"}}`, 3, "limiting requests", false},
		{503, `<html>`, 3, "having problems", false},
		{400, `[{"error":{"message":"` + leak + ` ` + testKey + `","code":400}}]`, 1, "It said: " + leak, true},
	} {
		f := &fake{replies: []func(http.ResponseWriter){status(c.status, c.body)}}
		_, err := chat(newRouter(t, config.ProtocolCompat, f), ollama.ChatRequest{Model: "p/m"})
		var apiErr *Error
		if !errors.As(err, &apiErr) || len(f.bodies) != c.attempts || !strings.Contains(apiErr.UserMessage(), c.userSees) {
			t.Errorf("%d %s: %d attempts, %v, %+v", c.status, c.body, len(f.bodies), err, apiErr)
			continue
		}
		if strings.Contains(err.Error(), leak) || !c.showsText && strings.Contains(apiErr.UserMessage(), leak) {
			t.Errorf("%d: provider text got through: %v / %s", c.status, err, apiErr.UserMessage())
		}
		if strings.Contains(err.Error()+apiErr.UserMessage(), testKey) {
			t.Errorf("%d: the key got through", c.status)
		}
	}
}

func TestStream_RetriesBeforeTheFirstEvent(t *testing.T) {
	f := &fake{replies: []func(http.ResponseWriter){status(529, `{}`), events(`{"choices":[{"delta":{"content":"Hi"},"finish_reason":"stop"}]}`, `[DONE]`)}}
	if out, err := chat(newRouter(t, config.ProtocolCompat, f), ollama.ChatRequest{Model: "p/m"}); err != nil || out.text != "Hi" {
		t.Errorf("got %+v, %v", out, err)
	}
}

func TestRedirect_DoesNotCarryTheKeyElsewhere(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	f := &fake{replies: []func(http.ResponseWriter){func(w http.ResponseWriter) {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}}}
	if _, err := chat(newRouter(t, config.ProtocolAnthropic, f), ollama.ChatRequest{Model: "p/m"}); err == nil || reached {
		t.Errorf("followed a redirect: %v", err)
	}
}

func TestRouter_ListsAndLimitsModels(t *testing.T) {
	list := `{"data":[{"id":"old","created":1},{"id":"models/new","created":2,"context_length":50000,"architecture":{"input_modalities":["text"]}}]}`
	names := func(r *Router) (out []string) {
		models, err := r.ListModels(context.Background())
		if err != nil {
			t.Error(err)
		}
		for _, m := range models {
			if m.Provider != "Provider" {
				t.Errorf("%s has no provider, so the page would call it local", m.Name)
			}
			out = append(out, m.Name)
		}
		return out
	}

	f := &fake{list: list, replies: []func(http.ResponseWriter){events(`[DONE]`)}}
	r := newRouter(t, config.ProtocolCompat, f)
	if got := names(r); !reflect.DeepEqual(got, []string{"p/m", "p/new", "p/old"}) {
		t.Errorf("got %v", got)
	}
	for model, want := range map[string]int{"p/new": 50_000, "p/old": 100_000} {
		if n, _ := r.ContextLength(context.Background(), model); n != want {
			t.Errorf("%s: context %d, want %d", model, n, want)
		}
	}
	if f.lists != 1 {
		t.Errorf("the list was fetched %d times", f.lists)
	}

	limited := newRouter(t, config.ProtocolCompat, f, func(c *config.Config) { c.CloudModels = []string{"p/old"} })
	if got := names(limited); !reflect.DeepEqual(got, []string{"p/old", "p/m"}) {
		t.Errorf("got %v", got)
	}
	sent := len(f.bodies)
	for _, model := range []string{"p/new", "qwen3.5:4b", "openai/gpt"} {
		if _, err := chat(limited, ollama.ChatRequest{Model: model}); err == nil {
			t.Errorf("%s was allowed", model)
		}
	}
	if len(f.bodies) != sent {
		t.Error("a refused model reached the provider")
	}
}

func TestRouter_KeepsLocalModelsLocal(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"local"},"done":true}`+"\n")
	}))
	defer local.Close()
	f := &fake{replies: []func(http.ResponseWriter){events(`[DONE]`)}}
	r := newRouter(t, config.ProtocolCompat, f, func(c *config.Config) { c.OllamaBaseURL, c.DefaultModel = local.URL, "qwen3.5:4b" })
	for _, model := range []string{"qwen3.5:4b", "hf.co/someone/model"} {
		if out, err := chat(r, ollama.ChatRequest{Model: model}); err != nil || out.text != "local" || r.IsCloud(model) {
			t.Errorf("%s: %+v, %v", model, out, err)
		}
	}
	if len(f.bodies) != 0 || r.Backend() != "Ollama" {
		t.Error("a local chat left the machine")
	}
}

func TestNew_RefusesUnsafeOrUselessSettings(t *testing.T) {
	api := func(base string) []config.ModelAPI {
		return []config.ModelAPI{{ID: "p", Name: "P", Protocol: config.ProtocolCompat, BaseURL: base}}
	}
	for name, cfg := range map[string]config.Config{
		"plain http":       {DefaultModel: "p/m", ModelAPIs: api("http://api.example.com/v1")},
		"user in URL":      {DefaultModel: "p/m", ModelAPIs: api("https://a:b@example.com/v1")},
		"unknown default":  {DefaultModel: "other/m", ModelAPIs: api("https://example.com/v1")},
		"unknown allowed":  {DefaultModel: "p/m", ModelAPIs: api("https://example.com/v1"), CloudModels: []string{"m"}},
		"two of same name": {DefaultModel: "p/m", ModelAPIs: append(api("https://example.com/v1"), api("https://example.org/v1")...)},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, base := range []string{"https://api.example.com/v1", "http://localhost:8000/v1", "http://192.168.1.5/v1", "http://vllm.railway.internal:8000/v1"} {
		if _, err := New(config.Config{DefaultModel: "p/m", ModelAPIs: api(base)}); err != nil {
			t.Errorf("%s: %v", base, err)
		}
	}
}

func TestChatModelFilter(t *testing.T) {
	for id, want := range map[string]bool{
		"gpt-6.2-sol": true, "o4-mini": true, "gpt-image-2": false, "text-embedding-3-large": false, "whisper-1": false, "gpt-realtime": false, "sora-2": false,
	} {
		if got := (&provider{ModelAPI: config.ModelAPI{ID: "openai"}}).chats(id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}
