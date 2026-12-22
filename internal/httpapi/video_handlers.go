package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
)

const videoTimeout = 30 * time.Minute

// handleVideoGeneration makes a short clip, stores it for the user and answers with its address. It
// answers in lines: "progress" while the clip is made, then "url" with "done", or "error".
func (s *Server) handleVideoGeneration(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "video:"+u.ID.String(), 5) {
		return
	}
	engine, ok := s.images.(image.VideoEngine)
	if !ok || !engine.CanVideo(r.Context()) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": image.ErrNoVideo.Error()})
		return
	}
	var payload struct {
		Prompt string `json:"prompt"`
	}
	if !decodeBody(w, r, maxImagePromptBytes*2, &payload) {
		return
	}
	prompt := strings.TrimSpace(payload.Prompt)
	if prompt == "" || len(prompt) > maxImagePromptBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "describe the video in up to 4,000 characters"})
		return
	}
	if _, err := guardrails.CheckInput(prompt); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input rejected"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), videoTimeout)
	defer cancel()
	out := startLines(w)
	defer out.close()
	clip, err := engine.Video(ctx, prompt, func(p image.Progress) { out.send(map[string]any{"progress": p}) })
	if r.Context().Err() != nil { // the user pressed stop
		return
	}

	if err == nil && http.DetectContentType(clip) != "video/webm" {
		err = errors.New("the backend did not return a video")
	}
	if err != nil {
		s.logger.Error("video_generation_failed", "error", err)
		message := "video generation failed"
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			message = "the video took too long and was stopped"
		case errors.Is(err, admission.ErrQueueFull):
			message = "too much is queued for the model, try again shortly"
		}
		out.send(map[string]string{"error": message})
		return
	}
	id, err := s.db.CreateUpload(r.Context(), u.ID, "video/webm", clip)
	if err != nil {
		s.logger.Error("video_generation_failed", "error", err)
		out.send(map[string]string{"error": "the video could not be saved"})
		return
	}
	out.send(map[string]any{"url": uploadURLPrefix + id.String(), "done": true})
}
