package httpapi

import (
	"context"
	"net/http"
	"slices"

	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/routing"
)

// modelLister is implemented by the model router. Health checks alone do not need it.
type modelLister interface {
	ListModels(ctx context.Context) ([]ollama.ModelInfo, error)
}

// handleListModels returns the chat models in Ollama and at the cloud providers, with the configured default
// first so the UI can pre-select it.
func (s *Server) handleListModels(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	installed := s.installedModels(r.Context())
	names := []string{s.cfg.DefaultModel}
	for _, m := range installed {
		if !slices.Contains(names, m.Name) {
			names = append(names, m.Name)
		}
	}
	if installed == nil {
		installed = []ollama.ModelInfo{}
	}
	imageModels := []image.Model{}
	if s.images != nil {
		imageModels = append(imageModels, s.images.Models(r.Context())...)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default":   s.cfg.DefaultModel,
		"models":    names,
		"installed": installed, // with capabilities, so the UI can disable what a model cannot do
		"images":    len(imageModels) > 0,

		"image_models": imageModels,
		"photo_edit":   routing.PhotoEdit, // which plain messages the page sends to the photo editor
		"style_match":  routing.StyleReference,
		"video":        s.canVideo(r.Context()),
		"voice":        s.voice != nil && s.voiceReady(r.Context()),
	})
}

func (s *Server) canVideo(ctx context.Context) bool {
	engine, ok := s.images.(image.VideoEngine)
	return ok && engine.CanVideo(ctx)
}
