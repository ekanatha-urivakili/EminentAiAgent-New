package httpapi

import (
	"io"
	"net/http"
	"runtime"

	"github.com/eminentai/eminentai-local/internal/connectors"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/jobs"
)

func (s *Server) handleConnectorsCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"connectors": connectors.SuggestedCatalog(),
	})
}

func (s *Server) handleJobScore(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Criteria jobs.Criteria `json:"criteria"`
		Listing  jobs.Listing  `json:"listing"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	writeJSON(w, http.StatusOK, jobs.ScoreListing(req.Criteria, req.Listing))
}

func (s *Server) handleObservability(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway_alloc_mib": float64(ms.Alloc) / (1024 * 1024),
		"goroutines":        runtime.NumGoroutine(),
		"queue_depth":       s.ctrl.QueueDepth(),
		"gpu_utilization":   nil, // Never hardcoded to 0; populated when host-bridge telemetry is active
	})
}
