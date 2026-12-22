package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
)

const videoTimeout = 30 * time.Minute

var videoKeepAlive = 15 * time.Second // changed in tests

// handleVideoGeneration makes a short clip, stores it for the user and answers with its address.
// A clip takes minutes, longer than browsers wait for a response to start, so newlines are sent
// while it is made. They are valid space before the JSON result, which holds "url" or "error".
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
	type result struct {
		clip []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		clip, err := engine.Video(ctx, prompt)
		done <- result{clip, err}
	}()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	ticker := time.NewTicker(videoKeepAlive)
	defer ticker.Stop()
	rc := http.NewResponseController(w)
	var res result
	for waiting := true; waiting; {
		select {
		case res = <-done:
			waiting = false
		case <-ticker.C:
			// A failed write means the page went away, which also cancels ctx.
			_, _ = w.Write([]byte("\n"))
			_ = rc.Flush()
		}
	}
	if r.Context().Err() != nil { // the user pressed stop
		return
	}

	reply := func(v map[string]string) { _ = json.NewEncoder(w).Encode(v) }
	if res.err == nil && http.DetectContentType(res.clip) != "video/webm" {
		res.err = errors.New("the backend did not return a video")
	}
	if res.err != nil {
		s.logger.Error("video_generation_failed", "error", res.err)
		message := "video generation failed"
		switch {
		case errors.Is(res.err, context.DeadlineExceeded):
			message = "the video took too long and was stopped"
		case errors.Is(res.err, admission.ErrQueueFull):
			message = "too much is queued for the model, try again shortly"
		}
		reply(map[string]string{"error": message})
		return
	}
	id, err := s.db.CreateUpload(r.Context(), u.ID, "video/webm", res.clip)
	if err != nil {
		s.logger.Error("video_generation_failed", "error", err)
		reply(map[string]string{"error": "the video could not be saved"})
		return
	}
	reply(map[string]string{"url": uploadURLPrefix + id.String()})
}
