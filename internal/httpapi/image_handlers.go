package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
)

const (
	maxImagePromptBytes  = 4 << 10 // the request asks for an image; long text is trimmed, not sent
	maxImageContextBytes = 8 << 10 // recent chat turns sent along for context
	maxImageBodyBytes    = 1 << 20 // well above both limits, so long context is trimmed and not refused
	imageTimeout         = 6 * time.Minute
)

// imageGenerationPayload is what the /generate-image command sends.
// Context is optional: the recent conversation, so the image can follow what was discussed.
type imageGenerationPayload struct {
	Model   string `json:"model,omitempty"`
	Prompt  string `json:"prompt"`
	Context string `json:"context,omitempty"`
}

// buildImagePrompt joins the user's request with the optional conversation context.
func buildImagePrompt(prompt, context string) string {
	prompt = strings.TrimSpace(prompt)
	context = strings.TrimSpace(context)
	if context == "" {
		return prompt
	}
	return "Context from the conversation:\n" + context + "\n\nImage to create:\n" + prompt
}

// handleImageGeneration runs one image job through the exclusive image lane and returns the PNG.
func (s *Server) handleImageGeneration(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "image:"+owner, 10) {
		return
	}
	if s.images == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": image.ErrNotSetUp.Error(),
		})
		return
	}
	var payload imageGenerationPayload
	if !decodeBody(w, r, maxImageBodyBytes, &payload) {
		return
	}
	if strings.TrimSpace(payload.Prompt) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "prompt must not be empty"})
		return
	}
	if len(payload.Prompt) > maxImagePromptBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "image prompt is too long"})
		return
	}
	if len(payload.Context) > maxImageContextBytes {
		cut := len(payload.Context) - maxImageContextBytes
		for cut < len(payload.Context) && !utf8.RuneStart(payload.Context[cut]) {
			cut++ // keep the tail, starting on a whole character
		}
		payload.Context = payload.Context[cut:]
	}
	for _, text := range []string{payload.Prompt, payload.Context} {
		if _, err := guardrails.CheckInput(text); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input rejected"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), imageTimeout)
	defer cancel()
	png, err := s.images.Generate(ctx, image.Request{
		Model:  payload.Model,
		Prompt: buildImagePrompt(payload.Prompt, payload.Context),
		Width:  768,
		Height: 768,
	})
	if errors.Is(err, image.ErrNotSetUp) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, image.ErrUnknownModel) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if r.Context().Err() != nil { // the user pressed stop
		return
	}
	if err != nil {
		s.logger.Error("image_generation_failed", "error", err)
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			status = http.StatusGatewayTimeout
		case errors.Is(err, admission.ErrQueueFull):
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]string{"error": "image generation failed: " + err.Error()})
		return
	}
	mediaType, ok := detectImageType(png)
	if !ok {
		s.logger.Error("image_generation_failed", "error", "backend returned "+mediaType)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "image generation failed: the backend did not return an image"})
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}
