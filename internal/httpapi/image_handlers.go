package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/remix"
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
	styleSource
	RenderText bool `json:"render_text,omitempty"` // the streaming client can render structured text as PNGs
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

// handleImageGeneration returns one image to binary clients, or streams a set to NDJSON clients.
func (s *Server) handleImageGeneration(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "image:"+owner, 10) {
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

	if !s.checkStyle(w, r, &payload.styleSource) {
		return
	}

	stream := wantsLines(r)
	if len(payload.StyleImages) > 0 && (!stream || source != nil) {
		message := "a picture can be changed or used as an example of a style, not both at once"
		if !stream {
			message = "style_images needs the header Accept: " + linesType
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": message})
		return
	}
	count, visualPrompt := 1, payload.Prompt
	if stream {
		count, visualPrompt = generatedPictureCount(payload.Prompt)
		if count < 1 || count > maxGeneratedPictures {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ask for 1 to 6 images at a time"})
			return
		}
		if payload.RenderText && len(source) == 0 && len(payload.StyleImages) == 0 && imageTextPattern.MatchString(payload.Prompt) {
			s.handleTextPages(w, r, payload, count)
			return
		}
	}
	if s.images == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": image.ErrNotSetUp.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), imageTimeout*time.Duration(count))
	defer cancel()
	req := image.Request{
		Model:  payload.Model,
		Prompt: buildImagePrompt(visualPrompt, payload.Context),
		Width:  payload.Width, // the engine adapter bounds both
		Height: payload.Height,
		Source: source,
	}
	if stream {
		out := startLines(w)
		defer out.close()
		prompt, done, ok := s.applyStyle(ctx, r, out, payload.styleSource, req.Prompt)
		if !ok {
			return
		}
		req.Prompt = prompt
		reqs := make([]image.Request, count)
		for i := range reqs {
			reqs[i] = req
			if count > 1 {
				reqs[i].Prompt += fmt.Sprintf("\nCreate one standalone image, variation %d of %d. Use a distinct composition and a single panel.", i+1, count)
			}
		}
		if err := s.images.Generate(ctx, reqs, out.progressFrom(done), out.picture); err != nil {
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

func (s *Server) handleTextPages(w http.ResponseWriter, r *http.Request, payload imageGenerationPayload, count int) {
	pages := owaspTextPages(payload.Prompt, count)
	planner, ok := s.ollama.(remix.Model)
	if pages == nil && !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "a chat model is required to prepare readable image text"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), remixPlanTimeout)
	defer cancel()
	out := startLines(w)
	defer out.close()
	if pages == nil {
		out.send(map[string]any{"progress": remixProgress{Stage: "writing", Percent: 1}})
		var err error
		pages, err = remix.MakeTextPages(ctx, planner, s.ctrl, payload.ChatModel, buildImagePrompt(payload.Prompt, payload.Context), count)
		if err != nil {
			s.failLines(r, out, "image_text_failed", err)
			return
		}
	}
	notebook := notebookPattern.MatchString(payload.Prompt)
	for i, page := range pages {
		out.send(map[string]any{"text_page": page, "index": i, "notebook": notebook})
	}
	out.send(map[string]any{"done": true})
}
