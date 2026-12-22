package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	maxProjectNameRunes = 80
	maxProjectDescRunes = 400
	maxProjectInsRunes  = 3000
	maxPluginNameRunes  = 80
	maxPluginCfgBytes   = 8 << 10
	maxNotifTitleRunes  = 140
	maxNotifBodyRunes   = 1000
)

// ---- Projects ----

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	items, err := s.db.ListProjects(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "list projects")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": items})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "project")
	if !ok {
		return
	}
	p, err := s.db.GetProject(r.Context(), u.ID, id)
	if err != nil {
		s.writeStoreError(w, err, "project not found", "load project")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": p})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		Instructions string `json:"instructions"`
		Color        string `json:"color"`
	}
	if !decodeBody(w, r, 16<<10, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxProjectNameRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project name must be 1 to 80 characters"})
		return
	}
	desc := strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(desc) > maxProjectDescRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project description is too long"})
		return
	}
	ins := strings.TrimSpace(req.Instructions)
	if utf8.RuneCountInString(ins) > maxProjectInsRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project instructions are too long"})
		return
	}
	color := strings.TrimSpace(req.Color)
	if len(color) > 32 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project color"})
		return
	}
	p, err := s.db.CreateProject(r.Context(), u.ID, name, desc, ins, color)
	if err != nil {
		s.writeStoreError(w, err, "", "create project")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"project": p})
}

func (s *Server) handlePatchProject(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "project")
	if !ok {
		return
	}
	var req struct {
		Name         *string `json:"name"`
		Description  *string `json:"description"`
		Instructions *string `json:"instructions"`
		Color        *string `json:"color"`
	}
	if !decodeBody(w, r, 16<<10, &req) {
		return
	}
	var patch store.ProjectPatch
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if n := utf8.RuneCountInString(name); n == 0 || n > maxProjectNameRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project name must be 1 to 80 characters"})
			return
		}
		patch.Name = &name
	}
	if req.Description != nil {
		desc := strings.TrimSpace(*req.Description)
		if utf8.RuneCountInString(desc) > maxProjectDescRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project description is too long"})
			return
		}
		patch.Description = &desc
	}
	if req.Instructions != nil {
		ins := strings.TrimSpace(*req.Instructions)
		if utf8.RuneCountInString(ins) > maxProjectInsRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project instructions are too long"})
			return
		}
		patch.Instructions = &ins
	}
	if req.Color != nil {
		color := strings.TrimSpace(*req.Color)
		if len(color) > 32 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project color"})
			return
		}
		patch.Color = &color
	}
	p, err := s.db.UpdateProject(r.Context(), u.ID, id, patch)
	if err != nil {
		s.writeStoreError(w, err, "project not found", "update project")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": p})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "project")
	if !ok {
		return
	}
	if err := s.db.DeleteProject(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "project not found", "delete project")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---- Space & Storage Files ----

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind != "" && kind != "space" && kind != "attachment" && kind != "generated" && kind != "cv" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid file kind"})
		return
	}
	var projectID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("project_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project_id"})
			return
		}
		projectID = &id
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.db.ListFiles(r.Context(), u.ID, kind, projectID, q)
	if err != nil {
		s.writeStoreError(w, err, "", "list files")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": items})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "file")
	if !ok {
		return
	}
	if err := s.db.DeleteFile(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "file not found", "delete file")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---- Plugins (DB-backed connectors) ----

func validTransport(t string) bool {
	return t == "builtin" || t == "stdio" || t == "streamable_http"
}

func validPolicyProfile(p string) bool {
	return p == "read_only" || p == "ask" || p == "blocked"
}

func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	items, err := s.db.ListPlugins(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "list plugins")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": items})
}

func (s *Server) handleCreatePlugin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          string          `json:"name"`
		Transport     string          `json:"transport"`
		Config        json.RawMessage `json:"config"`
		Enabled       bool            `json:"enabled"`
		PolicyProfile string          `json:"policy_profile"`
	}
	if !decodeBody(w, r, maxPluginCfgBytes+2048, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxPluginNameRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "plugin name must be 1 to 80 characters"})
		return
	}
	if req.Transport == "" {
		req.Transport = "streamable_http"
	}
	if !validTransport(req.Transport) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "transport must be builtin, stdio, or streamable_http"})
		return
	}
	if req.PolicyProfile == "" {
		req.PolicyProfile = "ask"
	}
	if !validPolicyProfile(req.PolicyProfile) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "policy_profile must be read_only, ask, or blocked"})
		return
	}
	cfg := bytes.TrimSpace(req.Config)
	if len(cfg) == 0 {
		cfg = []byte(`{}`)
	}
	if cfg[0] != '{' || len(cfg) > maxPluginCfgBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "config must be a JSON object of at most 8 KiB"})
		return
	}
	p, err := s.db.CreatePlugin(r.Context(), u.ID, name, req.Transport, cfg, req.Enabled, req.PolicyProfile)
	if errors.Is(err, store.ErrDuplicate) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a plugin with that name already exists"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "", "create plugin")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"plugin": p})
}

func (s *Server) handlePatchPlugin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "plugin")
	if !ok {
		return
	}
	var req struct {
		Name          *string          `json:"name"`
		Enabled       *bool            `json:"enabled"`
		PolicyProfile *string          `json:"policy_profile"`
		Config        *json.RawMessage `json:"config"`
	}
	if !decodeBody(w, r, maxPluginCfgBytes+2048, &req) {
		return
	}
	patch := store.PluginPatch{Enabled: req.Enabled}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if n := utf8.RuneCountInString(name); n == 0 || n > maxPluginNameRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "plugin name must be 1 to 80 characters"})
			return
		}
		patch.Name = &name
	}
	if req.PolicyProfile != nil {
		if !validPolicyProfile(*req.PolicyProfile) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "policy_profile must be read_only, ask, or blocked"})
			return
		}
		patch.PolicyProfile = req.PolicyProfile
	}
	if req.Config != nil {
		cfg := bytes.TrimSpace(*req.Config)
		if len(cfg) == 0 || cfg[0] != '{' || len(cfg) > maxPluginCfgBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "config must be a JSON object of at most 8 KiB"})
			return
		}
		raw := json.RawMessage(cfg)
		patch.Config = &raw
	}
	p, err := s.db.UpdatePlugin(r.Context(), u.ID, id, patch)
	if errors.Is(err, store.ErrDuplicate) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a plugin with that name already exists"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "plugin not found", "update plugin")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": p})
}

func (s *Server) handleDeletePlugin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "plugin")
	if !ok {
		return
	}
	if err := s.db.DeletePlugin(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "plugin not found", "delete plugin")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---- Notifications (Dot) ----

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	items, unread, err := s.db.ListNotifications(r.Context(), u.ID, 50)
	if err != nil {
		s.writeStoreError(w, err, "", "list notifications")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": items, "unread": unread})
}

func (s *Server) handleCreateNotification(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Title        string `json:"title"`
		Body         string `json:"body"`
		Kind         string `json:"kind"`
		ResourceType string `json:"resource_type"`
		ResourceID   string `json:"resource_id"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if n := utf8.RuneCountInString(title); n == 0 || n > maxNotifTitleRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be 1 to 140 characters"})
		return
	}
	body := strings.TrimSpace(req.Body)
	if utf8.RuneCountInString(body) > maxNotifBodyRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body is too long"})
		return
	}
	if req.Kind == "" {
		req.Kind = "info"
	}
	if req.Kind != "info" && req.Kind != "agent" && req.Kind != "system" && req.Kind != "plugin" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid notification kind"})
		return
	}
	n, err := s.db.CreateNotification(r.Context(), u.ID, title, body, req.Kind, strings.TrimSpace(req.ResourceType), strings.TrimSpace(req.ResourceID))
	if err != nil {
		s.writeStoreError(w, err, "", "create notification")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"notification": n})
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "notification")
	if !ok {
		return
	}
	var req struct {
		Read *bool `json:"read"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, 512, &req) {
		return
	}
	read := true
	if req.Read != nil {
		read = *req.Read
	}
	n, err := s.db.MarkNotificationRead(r.Context(), u.ID, id, read)
	if err != nil {
		s.writeStoreError(w, err, "notification not found", "update notification")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notification": n})
}

func (s *Server) handleMarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if err := s.db.MarkAllNotificationsRead(r.Context(), u.ID); err != nil {
		s.writeStoreError(w, err, "", "mark notifications read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeleteNotification(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "notification")
	if !ok {
		return
	}
	if err := s.db.DeleteNotification(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "notification not found", "delete notification")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---- Usage Summary ----

func (s *Server) handleUsageSummary(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	usage, err := s.db.GetUsageSummary(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "load usage summary")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"usage": usage})
}
