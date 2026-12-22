package httpapi

import (
	"net/http"
	"runtime"

	"github.com/eminentai/eminentai-local/internal/connectors"
	"github.com/eminentai/eminentai-local/internal/jobs"
)

func (s *Server) handleConnectorsCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"connectors": connectors.SuggestedCatalog(),
	})
}

func (s *Server) handleJobScore(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	var req struct {
		Criteria jobs.Criteria `json:"criteria"`
		Listing  jobs.Listing  `json:"listing"`
	}
	if !decodeBody(w, r, 64<<10, &req) {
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
