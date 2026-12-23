package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/redact"
)

const (
	anthropicVersion = "2026-10-21"

	maxEventBytes  = 16 << 20 // the last OpenAI event repeats the whole reply
	maxListBytes   = 16 << 20
	listTimeout    = 8 * time.Second
	listFreshFor   = 10 * time.Minute
	listRetryAfter = 30 * time.Second

	maxAttempts   = 3
	maxRetryDelay = 20 * time.Second
)

// retryDelay is the pause before the first retry when the provider names none. Changed in tests.
var retryDelay = time.Second

// Error is a failure reported by, or on the way to, a model API. Error() is safe to log: it holds no text
// from the provider, which can quote the prompt.
type Error struct {
	Provider string
	Status   int
	Code     string // short identifier from the provider
	message  string // for the person who sent the request
}

func (e *Error) Error() string {
	out := e.Provider + " model request failed"
	if e.Status != 0 {
		out += fmt.Sprintf(": status %d", e.Status)
	}
	if e.Code != "" {
		out += " (" + e.Code + ")"
	}
	return out
}

// UserMessage explains the failure to the person who sent the request. Do not log or store it.
func (e *Error) UserMessage() string { return e.message }

// modelInfo is what a provider says about one model. Zero values mean that it does not say.
type modelInfo struct {
	id           string
	context      int
	maxOutput    int
	capabilities []string
	created      int64
}

func find(models []modelInfo, id string) modelInfo {
	if i := slices.IndexFunc(models, func(m modelInfo) bool { return m.id == id }); i >= 0 {
		return models[i]
	}
	return modelInfo{id: id}
}

type provider struct {
	config.ModelAPI
	http *http.Client

	mu      sync.Mutex // held during a fetch, so that callers share one
	listed  []modelInfo
	listErr error
	checked time.Time
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 60 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   10 * time.Second,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 5 * time.Minute, // a long prompt can take a while before the stream opens
			DisableCompression:    true,            // no buffering of the token stream
		},
		// Go forwards x-api-key to the target of a redirect, whoever that is.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (p *provider) chat(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	switch p.Protocol {
	case config.ProtocolAnthropic:
		return p.anthropicChat(ctx, req, emit)
	case config.ProtocolOpenAI:
		return p.responsesChat(ctx, req, emit)
	}
	return p.compatChat(ctx, req, emit)
}

// ---- Model list ----

func (p *provider) info(ctx context.Context, name string) modelInfo {
	models, _ := p.models(ctx) // without a list the caller falls back to defaults
	return find(models, name)
}

// models returns the provider's chat models. The last good list survives a failed refresh.
func (p *provider) models(ctx context.Context) ([]modelInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fresh := listFreshFor
	if p.listErr != nil {
		fresh = listRetryAfter
	}
	if !p.checked.IsZero() && time.Since(p.checked) < fresh {
		return p.listed, p.listErr
	}
	// One caller that gives up must not leave a failure behind for the others.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listTimeout)
	defer cancel()
	found, err := p.fetchModels(ctx)
	if err == nil {
		p.listed = found
	}
	p.listErr, p.checked = err, time.Now()
	return p.listed, err
}

func (p *provider) fetchModels(ctx context.Context) ([]modelInfo, error) {
	path := "/models"
	if p.Protocol == config.ProtocolAnthropic {
		path += "?limit=1000"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.BaseURL+path, nil)
	if err != nil {
		return nil, p.unreachable()
	}
	p.authorize(req)
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, p.unreachable()
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && p.Protocol == config.ProtocolCompat {
		return nil, nil // not every service has a list; the models named in the settings still work
	}
	if resp.StatusCode != http.StatusOK {
		return nil, p.statusError(resp)
	}
	var out struct {
		Data []struct {
			ID           string `json:"id"`
			Created      int64  `json:"created"`
			MaxInput     int    `json:"max_input_tokens"`
			MaxOutput    int    `json:"max_tokens"`
			Capabilities *struct {
				Image    supported `json:"image_input"`
				Thinking struct {
					Types struct {
						Adaptive supported `json:"adaptive"`
					} `json:"types"`
				} `json:"thinking"`
			} `json:"capabilities"`

			ContextLength int `json:"context_length"` // OpenRouter and some others
			Architecture  struct {
				Input []string `json:"input_modalities"`
			} `json:"architecture"`
			Parameters []string `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxListBytes)).Decode(&out); err != nil {
		return nil, &Error{Provider: p.Name, Code: "invalid_model_list", message: p.Name + " sent a model list that could not be read."}
	}
	models := make([]modelInfo, 0, len(out.Data))
	for _, d := range out.Data {
		m := modelInfo{id: strings.TrimPrefix(d.ID, "models/"), created: d.Created, context: max(d.MaxInput, d.ContextLength), maxOutput: d.MaxOutput}
		if !p.chats(m.id) {
			continue
		}
		switch {
		case d.Capabilities != nil:
			m.capabilities = capabilities(d.Capabilities.Image.Supported, d.Capabilities.Thinking.Types.Adaptive.Supported)
		case len(d.Architecture.Input) > 0:
			m.capabilities = capabilities(slices.Contains(d.Architecture.Input, "image"), slices.Contains(d.Parameters, "reasoning"))
		}
		models = append(models, m)
	}
	slices.SortStableFunc(models, func(a, b modelInfo) int { return int(max(-1, min(1, b.created-a.created))) }) // newest first
	return models, nil
}

type supported struct {
	Supported bool `json:"supported"`
}

func capabilities(vision, thinking bool) []string {
	out := []string{"completion"}
	if vision {
		out = append(out, "vision")
	}
	if thinking {
		out = append(out, "thinking")
	}
	return out
}

var (
	openAIChat = regexp.MustCompile(`^(gpt-|o\d|chat)`)
	otherKind  = regexp.MustCompile(`embed|image|imagen|audio|realtime|live|transcribe|tts|whisper|dall-e|sora|veo|moderation|instruct|aqa`)
)

// chats leaves out models that make pictures, speech or embeddings. OpenAI and Google list them all
// together and do not say which is which.
func (p *provider) chats(id string) bool {
	switch p.ID {
	case "openai":
		return openAIChat.MatchString(id) && !otherKind.MatchString(id)
	case "gemini":
		return !otherKind.MatchString(id)
	}
	return id != ""
}

// ---- Requests ----

func (p *provider) authorize(req *http.Request) {
	switch {
	case p.Protocol == config.ProtocolAnthropic:
		req.Header.Set("x-api-key", p.Key)
		req.Header.Set("anthropic-version", anthropicVersion)
	case p.Key != "":
		req.Header.Set("Authorization", "Bearer "+p.Key)
	}
}

// stream posts body and calls onEvent with the data of every server-sent event. It tries again when the
// provider was busy, which is only possible before the first event. onEvent returns done to stop.
func (p *provider) stream(ctx context.Context, path string, body any, onEvent func(data []byte) (done bool, err error)) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal model request: %w", err)
	}
	resp, err := p.open(ctx, path, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), maxEventBytes)
	var data []byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) > 0 {
			if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if data != nil {
					data = append(data, '\n')
				}
				data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
			}
			continue
		}
		if len(data) == 0 {
			continue
		}
		done, err := onEvent(data)
		if done || err != nil {
			return err
		}
		data = nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return p.failure("event_too_large", "sent a reply that is too large.")
	}
	if len(data) > 0 && scanner.Err() == nil { // the last event may come without its blank line
		if done, err := onEvent(data); done || err != nil {
			return err
		}
	}
	return p.failure("incomplete_stream", "ended the connection before the reply was complete. Try again.")
}

func (p *provider) open(ctx context.Context, path string, payload []byte) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+path, bytes.NewReader(payload))
		if err != nil {
			return nil, p.unreachable()
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		p.authorize(req)
		resp, err := p.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, p.unreachable()
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		wait, retry := retryAfter(resp, attempt)
		failed := p.statusError(resp)
		resp.Body.Close()
		if !retry || attempt == maxAttempts || failed.Code == "insufficient_quota" {
			return nil, failed
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func retryAfter(resp *http.Response, attempt int) (time.Duration, bool) {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529:
	default:
		return 0, false
	}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds >= 0 {
		wait := time.Duration(seconds) * time.Second
		return wait, wait <= maxRetryDelay
	}
	return retryDelay << (attempt - 1), true
}

// ---- Failures ----

func (p *provider) unreachable() *Error {
	return p.failure("unreachable", "could not be reached. Try again shortly.")
}

func (p *provider) failure(code, message string) *Error {
	return &Error{Provider: p.Name, Code: code, message: p.Name + " " + message}
}

// apiError is the error object that all three protocols share.
type apiError struct {
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"` // text, or a number at some providers
	Message string          `json:"message"`
}

func (e apiError) id() string {
	code := strings.Trim(string(e.Code), `"`)
	if code == "" || code == "null" {
		code = e.Type
	}
	if !codePattern.MatchString(code) {
		return ""
	}
	return code
}

// codePattern keeps free text out of the part of an error that is logged.
var codePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func (p *provider) statusError(resp *http.Response) *Error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var body struct {
		Error apiError `json:"error"`
	}
	if json.Unmarshal(raw, &body) != nil { // Google wraps its error object in a list
		var list []struct {
			Error apiError `json:"error"`
		}
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			body.Error = list[0].Error
		}
	}
	return p.reported(resp.StatusCode, body.Error)
}

// reported explains an error object from the provider.
func (p *provider) reported(status int, e apiError) *Error {
	out := &Error{Provider: p.Name, Status: status, Code: e.id()}
	switch {
	case status == http.StatusUnauthorized:
		out.message = p.Name + " refused the API key. The admin has to check " + p.KeyVar + "."
	case status == http.StatusForbidden:
		out.message = p.Name + " does not allow this API key to do that. Choose another model, or ask the admin to check the key."
	case status == http.StatusPaymentRequired, out.Code == "insufficient_quota", out.Code == "billing_error":
		out.message = "The " + p.Name + " account is out of credit or over its limit."
	case status == http.StatusNotFound:
		out.message = p.Name + " does not offer this model to your account. Choose another one."
	case status == http.StatusRequestEntityTooLarge:
		out.message = "The message and its files are too large for " + p.Name + "."
	case status == http.StatusTooManyRequests, out.Code == "rate_limit_error", out.Code == "rate_limit_exceeded":
		out.message = p.Name + " is limiting requests. Wait a moment, then try again."
	case status >= 500, out.Code == "overloaded_error", out.Code == "api_error", out.Code == "server_error":
		out.message = p.Name + " is having problems. Try again shortly."
	default:
		out.message = p.Name + " did not accept the request."
		if e.Message != "" {
			detail := strings.Join(strings.Fields(e.Message), " ")
			if p.Key != "" {
				detail = strings.ReplaceAll(detail, p.Key, "[key]")
			}
			detail, _ = redact.Text(clip(detail, 300))
			out.message += " It said: " + detail
		}
	}
	return out
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---- Shared by the protocols ----

// unsupportedOption reports whether a request with thinking on should be repeated without it. Lists do
// not say which OpenAI models can reason, and older ones refuse the option.
func unsupportedOption(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusBadRequest
}

// splitSystem joins the system messages, which both newer protocols take apart from the conversation.
func splitSystem(msgs []ollama.Message) (system string, rest []ollama.Message) {
	var parts []string
	for _, m := range msgs {
		if m.Role != "system" {
			rest = append(rest, m)
		} else if m.Content != "" {
			parts = append(parts, m.Content)
		}
	}
	return strings.Join(parts, "\n\n"), rest
}

// callIDs numbers tool calls in order. Ollama has no call ids, and these APIs match results by them.
type callIDs struct{ made, answered int }

func (c *callIDs) next() string   { c.made++; return "call_" + strconv.Itoa(c.made) }
func (c *callIDs) result() string { c.answered++; return "call_" + strconv.Itoa(c.answered) }

// arguments returns a JSON object, also for a call without any.
func arguments(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

func toolCall(name, args string) ollama.ToolCall {
	return ollama.ToolCall{Function: ollama.ToolCallFunction{Name: name, Arguments: arguments(json.RawMessage(args))}}
}

// mediaType reads the type of a base64 picture from its first bytes.
func mediaType(b64 string) string {
	head := make([]byte, 512)
	n, _ := base64.StdEncoding.Decode(head, []byte(b64[:min(len(b64), 512)/4*4]))
	return http.DetectContentType(head[:n])
}

func dataURL(b64 string) string { return "data:" + mediaType(b64) + ";base64," + b64 }
