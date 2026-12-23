package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/store"
)

// agentOwner authenticates the caller and checks that agents are enabled.
func (s *Server) agentOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, ok := s.requireOwner(w, r)
	if !ok {
		return "", false
	}
	if s.agents == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agents are not enabled"})
		return "", false
	}
	return owner, true
}

// noteApproval puts a note into Dot when an agent waits for its owner, unless the person switched that off. The note
// names the tool and not its input, which can be the text of a file.
func (s *Server) noteApproval(ownerID, agentID, runID string, pending agent.PendingApproval) {
	user, err := uuid.Parse(ownerID)
	if err != nil || s.db == nil {
		return // without accounts there is no Dot
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	settings, err := s.db.GetSettings(ctx, user)
	if err == nil {
		wanted := struct {
			Approvals *bool `json:"agent_approvals"`
		}{}
		if _ = json.Unmarshal(settings["notifications"], &wanted); wanted.Approvals != nil && !*wanted.Approvals {
			return
		}
		name := agentID
		if def, ok := agents.Lookup(agentID); ok {
			name = def.Name
		}
		minutes := max(1, int(time.Until(pending.ExpiresAt).Round(time.Minute).Minutes()))
		_, err = s.db.CreateNotification(ctx, user, name+" waits for your approval",
			fmt.Sprintf("It wants to use %s. Open the run under Agents within %d minutes.", pending.Tool, minutes), "agent", "agent_run", runID)
	}
	if err != nil {
		s.logger.Error("approval_note_failed", "error", err)
	}
}

func (s *Server) handleListAgents(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents.Catalog()})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	if owner, ok := s.agentOwner(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"runs": s.agents.List(owner)})
	}
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.agentOwner(w, r)
	if !ok || !s.allowRate(w, r, "agent:"+owner, 20) {
		return
	}
	var req struct {
		Agent  string `json:"agent"`
		Goal   string `json:"goal"`
		Model  string `json:"model,omitempty"`
		Folder string `json:"folder,omitempty"` // id of an allowed project folder; without accounts there are none
	}
	if !decodeBody(w, r, 16<<10, &req) {
		return
	}
	name, files, ok := s.runFolder(w, r, owner, req.Agent, req.Folder)
	if !ok {
		return
	}
	view, err := s.agents.StartIn(owner, req.Agent, req.Goal, req.Model, name, files)
	switch {
	case errors.Is(err, agents.ErrTooManyRuns):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.Is(err, agents.ErrShuttingDown):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusAccepted, view)
	}
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if owner, ok := s.agentOwner(w, r); ok {
		s.writeRun(w, owner, r.PathValue("id"))
	}
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.agentOwner(w, r)
	if !ok {
		return
	}
	if err := s.agents.Cancel(owner, r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	s.writeRun(w, owner, r.PathValue("id"))
}

func (s *Server) handleDecideRun(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.agentOwner(w, r)
	if !ok {
		return
	}
	var req struct {
		ActionDigest string `json:"action_digest"`
		Approved     *bool  `json:"approved"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	if req.Approved == nil || req.ActionDigest == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "approved and action_digest are required"})
		return
	}
	id, stepID := r.PathValue("id"), r.PathValue("stepId")
	err := s.agents.Decide(owner, id, stepID, req.ActionDigest, *req.Approved)
	if errors.Is(err, agents.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	ev := store.AuditEvent{ActorType: "user", Action: "agent.reject", ResourceType: "agent_step", ResourceID: stepID, PolicyDecision: "rejected"}
	if *req.Approved {
		ev.Action, ev.PolicyDecision = "agent.approve", "approved"
	}
	if uid, err := uuid.Parse(owner); err == nil {
		ev.UserID = &uid
	}
	s.audit(r.Context(), ev)
	s.writeRun(w, owner, id)
}

func (s *Server) writeRun(w http.ResponseWriter, owner, id string) {
	view, err := s.agents.Get(owner, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// decodeBody reads a bounded, strictly decoded JSON body and writes the error response on failure.
func decodeBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large or unreadable"})
		return false
	}
	// The deadline was for the body. Left in place it would also cancel the request, and with it an
	// image that takes longer.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	if err := guardrails.DecodeStrictJSON(body, dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return false
	}
	return true
}
