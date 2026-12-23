package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
)

const (
	videoTimeout = 30 * time.Minute
	gifTimeout   = 10 * time.Minute // for each one
)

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

// handleGIFGeneration makes 1 to 3 short looping GIFs from a description, optionally in the style of
// example pictures. It answers in lines like the image routes: "progress", "style", a "picture" as soon as
// each is ready, and then "done" or "error".
func (s *Server) handleGIFGeneration(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "gif:"+owner, 5) {
		return
	}
	engine, ok := s.images.(image.VideoEngine)
	if !ok || !engine.CanVideo(r.Context()) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": image.ErrNoVideo.Error()})
		return
	}
	var payload struct {
		Prompt string `json:"prompt"`
		styleSource
	}
	if !decodeBody(w, r, maxImageBodyBytes, &payload) {
		return
	}
	prompt := strings.TrimSpace(payload.Prompt)
	if prompt == "" || len(prompt) > maxImagePromptBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "describe the GIF in up to 4,000 characters"})
		return
	}
	if _, err := guardrails.CheckInput(prompt); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "input rejected"})
		return
	}
	count, prompt := generatedGIFCount(prompt)
	if count < 1 || count > maxGeneratedGIFs {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ask for 1 to 3 GIFs at a time"})
		return
	}
	if !s.checkStyle(w, r, &payload.styleSource) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), gifTimeout*time.Duration(count))
	defer cancel()
	out := startLines(w)
	defer out.close()
	prompt, done, ok := s.applyStyle(ctx, r, out, payload.styleSource, prompt)
	if !ok {
		return
	}
	// The engine picks a new random seed for every job, so the same prompt gives different clips.
	if err := engine.GIFs(ctx, slices.Repeat([]string{prompt}, count), out.progressFrom(done), out.picture); err != nil {
		s.failLines(r, out, "gif_generation_failed", err)
		return
	}
	out.send(map[string]any{"done": true})
}
