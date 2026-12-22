package httpapi

import (
	"context"
	"encoding/base64"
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
	// Room for a photo to edit, and well above both text limits, so long context is trimmed and not refused.
	maxImageBodyBytes = maxUploadBytes*4/3 + 1<<20
	imageTimeout      = 6 * time.Minute
)

// imageGenerationPayload is what the /generate-image command sends.
// Context is optional: the recent conversation, so the image can follow what was discussed.
type imageGenerationPayload struct {
	Model   string `json:"model,omitempty"`
	Prompt  string `json:"prompt"`
	Context string `json:"context,omitempty"`
	// Image is a base64 PNG or JPEG to change as the prompt says. Width and Height give the size of the
	// result, so that it keeps the shape of the photo without the gateway parsing the file.
	Image  string `json:"image,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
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

// handleImageGeneration runs one image job through the exclusive image lane and returns the PNG. A client
// that accepts lines of JSON gets "progress" lines first, then "picture" and "done", or "error".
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

	var source []byte
	if payload.Image != "" {
		raw, err := base64.StdEncoding.DecodeString(payload.Image)
		if err != nil || len(raw) > maxUploadBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the photo could not be read or is too large"})
			return
		}
		if mediaType, _ := detectImageType(raw); mediaType != "image/png" && mediaType != "image/jpeg" {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "only PNG and JPEG photos can be edited"})
			return
		}
		source = raw
	}

	ctx, cancel := context.WithTimeout(r.Context(), imageTimeout)
	defer cancel()
	req := image.Request{
		Model:  payload.Model,
		Prompt: buildImagePrompt(payload.Prompt, payload.Context),
		Width:  payload.Width, // the engine adapter bounds both
		Height: payload.Height,
		Source: source,
	}
	if wantsLines(r) {
		out := startLines(w)
		defer out.close()
		if err := s.images.Generate(ctx, []image.Request{req}, func(p image.Progress) {
			out.send(map[string]any{"progress": p})
		}, out.picture); err != nil {
			s.failLines(r, out, "image_generation_failed", err)
			return
		}
		out.send(map[string]any{"done": true})
		return
	}

	var png []byte
	err := s.images.Generate(ctx, []image.Request{req}, nil, func(_ int, img []byte) error { png = img; return nil })
	if errors.Is(err, image.ErrNotSetUp) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, image.ErrUnknownModel) || errors.Is(err, image.ErrCannotEdit) {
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
