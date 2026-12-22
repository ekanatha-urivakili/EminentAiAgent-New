package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/store"
)

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	archived := r.URL.Query().Get("archived") == "true"
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.db.ListConversations(r.Context(), u.ID, archived, q, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list conversations"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": items})
}

func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
			return
		}
	}
	conv, branch, err := s.db.CreateConversation(r.Context(), u.ID, strings.TrimSpace(req.Title))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create conversation"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": conv, "branch": branch})
}

func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	convID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid conversation id"})
		return
	}
	if err := s.db.DeleteConversation(r.Context(), u.ID, convID); errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation not found"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete conversation"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleGetBranchMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	branchID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid branch id"})
		return
	}
	msgs, err := s.db.GetBranchPath(r.Context(), u.ID, branchID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "branch not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load branch messages"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Server) handleAppendBranchMessage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	branchID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid branch id"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, guardrails.MaxInputBytes+4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		Role             string `json:"role"`
		Content          string `json:"content"`
		ExpectedRevision int64  `json:"expected_revision,omitempty"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	if req.Role == "" {
		req.Role = "user"
	}
	// "tool" and "summary" turns are trusted context, so only the server may create them.
	if req.Role != "user" && req.Role != "assistant" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role must be user or assistant"})
		return
	}
	if _, err := guardrails.CheckInput(req.Content); err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
		return
	}
	msg, rev, err := s.db.AppendMessage(r.Context(), u.ID, branchID, req.ExpectedRevision, req.Role, req.Content, nil)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "branch not found"})
		return
	}
	if errors.Is(err, store.ErrRevisionConflict) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "stale branch revision", "current_revision": rev})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to append message"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": msg, "revision": rev})
}

func (s *Server) handleForkBranch(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	branchID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid branch id"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}
	var req struct {
		MessageID string `json:"message_id"`
		Name      string `json:"name,omitempty"`
	}
	if err := guardrails.DecodeStrictJSON(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return
	}
	msgID, err := uuid.Parse(req.MessageID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid message_id"})
		return
	}
	br, err := s.db.ForkBranch(r.Context(), u.ID, branchID, msgID, req.Name)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "source message not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fork branch"})
		return
	}
	writeJSON(w, http.StatusCreated, br)
}

func (s *Server) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "query parameter q is required"})
		return
	}
	results, err := s.db.SearchMessages(r.Context(), u.ID, q, 25)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "search failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
