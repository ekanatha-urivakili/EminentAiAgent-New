package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/store"
)

// maxMessageBodyBytes allows a full-size message after worst-case JSON escaping (6 bytes per byte).
const maxMessageBodyBytes = 6*guardrails.MaxInputBytes + 4096

// writeStoreError maps a storage failure to a response. action completes "failed to ...", and
// unexpected errors are logged because the client only sees that generic text.
func (s *Server) writeStoreError(w http.ResponseWriter, err error, notFound, action string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": notFound})
	case errors.Is(err, store.ErrInvalidText):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": store.ErrInvalidText.Error()})
	case errors.Is(err, context.Canceled): // the browser left; nobody reads the answer
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "request cancelled"})
	default:
		s.logger.Error("store_request_failed", "action", action, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to " + action})
	}
}

// queryInt reads an optional non-negative integer query parameter.
func queryInt(r *http.Request, name string, fallback int) (int, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= 0
}

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	limit, okLimit := queryInt(r, "limit", 50)
	offset, okOffset := queryInt(r, "offset", 0)
	if !okLimit || !okOffset || limit < 1 || limit > store.MaxConversationPage {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be 1 to 200 and offset must not be negative"})
		return
	}
	archived := r.URL.Query().Get("archived") == "true"
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var projectID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("project_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project_id"})
			return
		}
		projectID = &id
	}
	items, err := s.db.ListConversationsFiltered(r.Context(), u.ID, archived, q, projectID, limit, offset)
	if err != nil {
		s.writeStoreError(w, err, "", "list conversations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": items})
}

func (s *Server) handleGetConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	conv, err := s.db.GetConversation(r.Context(), u.ID, convID)
	if err != nil {
		s.writeStoreError(w, err, "conversation not found", "load conversation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": conv})
}

func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Title     string `json:"title"`
		ProjectID string `json:"project_id"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, 4096, &req) { // the body is optional
		return
	}
	title := strings.TrimSpace(req.Title)
	if utf8.RuneCountInString(title) > maxTitleRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be at most 120 characters"})
		return
	}
	var projectID *uuid.UUID
	if raw := strings.TrimSpace(req.ProjectID); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project_id"})
			return
		}
		projectID = &id
	}
	conv, branch, err := s.db.CreateConversationInProject(r.Context(), u.ID, title, projectID)
	if err != nil {
		s.writeStoreError(w, err, "project not found", "create conversation")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": conv, "branch": branch})
}

func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	if !s.stopGenerations(w, r, u.ID, &convID) {
		return
	}
	if err := s.db.DeleteConversation(r.Context(), u.ID, convID); err != nil {
		s.writeStoreError(w, err, "conversation not found", "delete conversation")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// stopGenerations cancels replies that are being written for chats about to be deleted, so the model
// does not keep working on them.
func (s *Server) stopGenerations(w http.ResponseWriter, r *http.Request, userID uuid.UUID, convID *uuid.UUID) bool {
	ids, err := s.db.ActiveGenerations(r.Context(), userID, convID)
	if err != nil {
		s.writeStoreError(w, err, "", "delete")
		return false
	}
	for _, id := range ids {
		s.manager.Cancel(userID.String(), id.String())
	}
	return true
}

// handleDeleteAllConversations erases every chat of the caller.
func (s *Server) handleDeleteAllConversations(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.stopGenerations(w, r, u.ID, nil) {
		return
	}
	if err := s.db.DeleteAllConversations(r.Context(), u.ID); err != nil {
		s.writeStoreError(w, err, "", "delete chats")
		return
	}
	s.audit(r.Context(), store.AuditEvent{
		UserID: &u.ID, ActorType: "user", Action: "conversations.delete_all", ResourceType: "user", ResourceID: u.ID.String(),
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "message")
	if !ok {
		return
	}
	err := s.db.DeleteMessage(r.Context(), u.ID, id)
	if errors.Is(err, store.ErrBranchBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "busy"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "message not found", "delete message")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleGetBranchMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	branchID, ok := parseUUIDPath(w, r, "id", "branch")
	if !ok {
		return
	}
	s.writeThread(w, r, u.ID, branchID)
}

func (s *Server) handleAppendBranchMessage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	branchID, ok := parseUUIDPath(w, r, "id", "branch")
	if !ok {
		return
	}
	var req struct {
		Role             string `json:"role"`
		Content          string `json:"content"`
		ExpectedRevision int64  `json:"expected_revision,omitempty"`
	}
	if !decodeBody(w, r, maxMessageBodyBytes, &req) {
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
	if errors.Is(err, store.ErrRevisionConflict) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "stale branch revision", "current_revision": rev})
		return
	}
	if errors.Is(err, store.ErrBranchBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "busy"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "branch not found", "append message")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": msg, "revision": rev})
}

func (s *Server) handleForkBranch(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	branchID, ok := parseUUIDPath(w, r, "id", "branch")
	if !ok {
		return
	}
	var req struct {
		MessageID string `json:"message_id"`
		Name      string `json:"name,omitempty"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	msgID, err := uuid.Parse(req.MessageID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid message_id"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(name) > maxTitleRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must be at most 120 characters"})
		return
	}
	br, err := s.db.ForkBranch(r.Context(), u.ID, branchID, msgID, name)
	if err != nil {
		s.writeStoreError(w, err, "source message not found", "fork branch")
		return
	}
	writeJSON(w, http.StatusCreated, br)
}

func (s *Server) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "query parameter q is required"})
		return
	}
	results, err := s.db.SearchMessages(r.Context(), u.ID, q, 25)
	if err != nil {
		s.writeStoreError(w, err, "", "search messages")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
