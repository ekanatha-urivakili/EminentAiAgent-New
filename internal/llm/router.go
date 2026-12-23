// Package llm sends model requests to Ollama or to a cloud model API. Both sides use the types of package
// ollama, so callers do not know which one answers. A cloud model is named provider/model, for example
// anthropic/claude-opus-5-6; every other name belongs to Ollama.
package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/ollama"
)

// Router picks the backend for each model name.
type Router struct {
	local         *ollama.Client // nil when Ollama is off
	providers     []*provider
	allowed       []string // empty allows every model
	contextTokens int
	defaultModel  string
}

// New checks the settings and builds a Router. It makes no requests.
func New(cfg config.Config) (*Router, error) {
	r := &Router{contextTokens: cfg.CloudContextTokens, defaultModel: cfg.DefaultModel}
	if cfg.OllamaBaseURL != "" {
		r.local = ollama.NewClient(cfg.OllamaBaseURL)
	}
	client := newHTTPClient()
	for _, api := range cfg.ModelAPIs {
		if err := checkAPI(api); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(r.providers, func(p *provider) bool { return p.ID == api.ID }) {
			return nil, fmt.Errorf("two model APIs are named %q: change MODEL_API_NAME", api.ID)
		}
		r.providers = append(r.providers, &provider{ModelAPI: api, http: client})
	}
	for _, name := range cfg.CloudModels {
		if p, _ := r.split(name); p == nil {
			return nil, fmt.Errorf("CLOUD_MODELS has %q, but no provider with a key matches it: use provider/model", name)
		}
	}
	if r.allowed = slices.Clone(cfg.CloudModels); len(r.allowed) > 0 && !slices.Contains(r.allowed, cfg.DefaultModel) {
		r.allowed = append(r.allowed, cfg.DefaultModel)
	}
	if p, _ := r.split(cfg.DefaultModel); p == nil && r.local == nil {
		return nil, fmt.Errorf("DEFAULT_MODEL is %q, but Ollama is off and no provider with a key matches it: use provider/model", cfg.DefaultModel)
	}
	return r, nil
}

func checkAPI(api config.ModelAPI) error {
	if api.ID == "" || strings.ContainsAny(api.ID, "/ ") {
		return errors.New("MODEL_API_NAME must be one word without a slash")
	}
	u, err := url.Parse(api.BaseURL)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("the base URL of %s is not valid", api.Name)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !privateHost(u.Hostname())) {
		return fmt.Errorf("the base URL of %s must use https, so that the key and the chats are encrypted", api.Name)
	}
	return nil
}

// privateHost reports whether host is on this machine or a private network, where http is acceptable.
func privateHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return host == "localhost" || strings.HasSuffix(host, ".internal") || !strings.Contains(host, ".")
}

// split returns the provider of a cloud model and the name the provider knows it by.
func (r *Router) split(model string) (*provider, string) {
	id, name, found := strings.Cut(model, "/")
	if found && name != "" {
		for _, p := range r.providers {
			if p.ID == id {
				return p, name
			}
		}
	}
	return nil, ""
}

func (r *Router) permits(model string) bool {
	return len(r.allowed) == 0 || slices.Contains(r.allowed, model)
}

// IsCloud reports whether requests for the model leave this machine.
func (r *Router) IsCloud(model string) bool {
	p, _ := r.split(model)
	return p != nil
}

// Backend names what answers the default model, for the status display.
func (r *Router) Backend() string {
	if p, _ := r.split(r.defaultModel); p != nil {
		return p.Name
	}
	return "Ollama"
}

// ChatStream streams one reply from the backend of req.Model.
func (r *Router) ChatStream(ctx context.Context, req ollama.ChatRequest, emit func(ollama.ChatChunk) error) error {
	p, name := r.split(req.Model)
	switch {
	case p != nil && r.permits(req.Model):
		req.Model = name
		return p.chat(ctx, req, emit)
	case p == nil && r.local != nil:
		return r.local.ChatStream(ctx, req, emit)
	}
	return &Error{Provider: "The app", Code: "model_not_available", message: "This model is not available here. Choose another one."}
}

// ContextLength reports how much context to fill. For a cloud model that is at most CLOUD_CONTEXT_TOKENS,
// because every turn pays for all of it.
func (r *Router) ContextLength(ctx context.Context, model string) (int, error) {
	p, name := r.split(model)
	if p == nil {
		if r.local == nil {
			return 0, nil
		}
		return r.local.ContextLength(ctx, model)
	}
	if info := p.info(ctx, name); info.context > 0 {
		return min(info.context, r.contextTokens), nil
	}
	return r.contextTokens, nil
}

// ListModels returns the models people can choose. A backend that fails does not hide the others: their
// models come back together with the error.
func (r *Router) ListModels(ctx context.Context) ([]ollama.ModelInfo, error) {
	var out []ollama.ModelInfo
	var errs []error
	if r.local != nil {
		local, err := r.local.ListModels(ctx)
		out, errs = append(out, local...), append(errs, err)
	}
	for _, p := range r.providers {
		found, err := p.models(ctx)
		errs = append(errs, err)
		if len(r.allowed) > 0 {
			for _, model := range r.allowed { // listed even when the provider's own list is missing it
				if owner, name := r.split(model); owner == p {
					info := find(found, name)
					out = append(out, ollama.ModelInfo{Name: model, Capabilities: info.capabilities, Provider: p.Name})
				}
			}
			continue
		}
		owner, name := r.split(r.defaultModel)
		if owner == p && !slices.ContainsFunc(found, func(m modelInfo) bool { return m.id == name }) {
			found = append([]modelInfo{{id: name}}, found...) // so that the page knows who gets the messages
		}
		for _, m := range found {
			out = append(out, ollama.ModelInfo{Name: p.ID + "/" + m.id, Capabilities: m.capabilities, Provider: p.Name})
		}
	}
	return out, errors.Join(errs...)
}

// Health checks the backend of the default model. A cloud result is cached, so polling is free.
func (r *Router) Health(ctx context.Context) error {
	if p, _ := r.split(r.defaultModel); p != nil {
		_, err := p.models(ctx)
		return err
	}
	return r.local.Health(ctx) // New refuses a local default without Ollama
}

// ReleaseModels frees the memory of local models. Cloud models use none.
func (r *Router) ReleaseModels(ctx context.Context) error {
	if r.local == nil {
		return nil
	}
	return r.local.ReleaseModels(ctx)
}
