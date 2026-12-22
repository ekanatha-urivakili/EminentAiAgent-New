package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/skills"
	"github.com/eminentai/eminentai-local/internal/voice"
)

const transcribeTimeout = 2 * time.Minute // includes the start of the engine and a queued chat reply

// Transcriber turns a WAV recording into text.
type Transcriber interface {
	Transcribe(ctx context.Context, filename string, audio []byte) (string, error)
}

// WithVoice enables dictation. ready reports whether the engine is installed and can be reached, so that
// the page does not record a message that nothing can transcribe.
func (s *Server) WithVoice(t Transcriber, ready func(context.Context) bool) *Server {
	s.voice, s.voiceReady = t, ready
	return s
}

// handleTranscribe returns the text of a recording. The audio is neither stored nor logged.
func (s *Server) handleTranscribe(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "voice:"+owner, 30) {
		return
	}
	if s.voice == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "voice input is not set up: run host/engines.sh"})
		return
	}
	audio, err := io.ReadAll(http.MaxBytesReader(w, r.Body, voice.MaxWAVBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": voice.ErrBadAudio.Error()})
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	if _, err := voice.CheckWAV(audio); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), transcribeTimeout)
	defer cancel()
	lease, err := s.ctrl.Acquire(ctx, admission.PriorityInteractive)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the model is busy, try again shortly"})
		return
	}
	defer lease.Release()
	text, err := s.voice.Transcribe(ctx, "dictation.wav", audio)
	if err != nil {
		if !errors.Is(r.Context().Err(), context.Canceled) {
			s.logger.Error("transcription_failed", "error", err)
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "voice input is not available right now. Start the app with ./.start.sh and try again."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": skills.All()})
}
