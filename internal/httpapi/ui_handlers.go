package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/auth"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	maxSettingDocBytes = 8 << 10 // one preferences or profile document
	maxUploadBytes     = 6 << 20 // decoded image size; the composer downscales well below this
	maxTitleRunes      = 120     // conversation titles shown in the sidebar
	maxDisplayRunes    = 80      // profile display name
	uploadURLPrefix    = "/api/uploads/"
	sharedURLPrefix    = "/api/shared/"
)

// uploadRefPattern finds image references the composer wrote into message content.
var uploadRefPattern = regexp.MustCompile(`/api/uploads/([0-9A-Fa-f-]{36})`)

// allowedImageTypes are the only types accepted, and they are checked by sniffing the bytes.
var allowedImageTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true,
}

// requireUser resolves the signed-in account for the account-scoped routes below.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
	}
	return u, ok
}

// parseUUIDPath reads a UUID path value and writes 400 when it is malformed.
func parseUUIDPath(w http.ResponseWriter, r *http.Request, name, label string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid " + label + " id"})
		return uuid.Nil, false
	}
	return id, true
}

// readJSONBody reads a bounded body and decodes it strictly. It writes the error response itself.
func readJSONBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large or unreadable"})
		return false
	}
	if err := guardrails.DecodeStrictJSON(body, dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request json"})
		return false
	}
	return true
}

// ---- Preferences and profile ----

// handleGetSettings returns the signed-in user's stored documents ("preferences", "profile").
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	vals, err := s.db.GetSettings(r.Context(), u.ID)
	if err != nil {
		s.logger.Error("get_settings_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load settings"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": vals})
}

// handlePutSettings stores a partial update. Only known documents are accepted, and each must be a
// JSON object of bounded size, so the settings table cannot be used as free-form storage.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req map[string]json.RawMessage
	if !readJSONBody(w, r, 2*maxSettingDocBytes, &req) {
		return
	}
	for key, raw := range req {
		if key != "preferences" && key != "profile" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown settings document"})
			return
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || raw[0] != '{' || len(raw) > maxSettingDocBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": key + " must be a JSON object of at most 8 KiB"})
			return
		}
		if key == "profile" {
			var p struct {
				DisplayName *string `json:"display_name"`
			}
			if err := json.Unmarshal(raw, &p); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "profile must be a JSON object"})
				return
			}
			if p.DisplayName != nil && utf8.RuneCountInString(*p.DisplayName) > maxDisplayRunes {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "display name is too long"})
				return
			}
		}
		req[key] = json.RawMessage(raw)
	}
	if len(req) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no settings to save"})
		return
	}
	if err := s.db.PutSettings(r.Context(), u.ID, req); err != nil {
		s.logger.Error("put_settings_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save settings"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

// ---- Message feedback ----

// handleMessageFeedback sets a like (1), a dislike (-1), or clears it (0) on an assistant reply.
func (s *Server) handleMessageFeedback(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	msgID, ok := parseUUIDPath(w, r, "id", "message")
	if !ok {
		return
	}
	var req struct {
		Value int `json:"value"`
	}
	if !readJSONBody(w, r, 1024, &req) {
		return
	}
	if req.Value < -1 || req.Value > 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "value must be -1, 0 or 1"})
		return
	}
	var stored *int16
	if req.Value != 0 {
		v := int16(req.Value)
		stored = &v
	}
	if err := s.db.SetMessageFeedback(r.Context(), u.ID, msgID, stored); errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "message not found"})
		return
	} else if err != nil {
		s.logger.Error("set_feedback_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save feedback"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"feedback": req.Value})
}

// ---- Conversation management ----

// handlePatchConversation renames, archives, or switches the active branch of a conversation.
func (s *Server) handlePatchConversation(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	var req struct {
		Title          *string `json:"title"`
		Archived       *bool   `json:"archived"`
		ActiveBranchID *string `json:"active_branch_id"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	patch := store.ConversationPatch{Archived: req.Archived}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if n := utf8.RuneCountInString(title); n == 0 || n > maxTitleRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be 1 to 120 characters"})
			return
		}
		patch.Title = &title
	}
	if req.ActiveBranchID != nil {
		branchID, err := uuid.Parse(*req.ActiveBranchID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid active_branch_id"})
			return
		}
		patch.ActiveBranchID = &branchID
	}
	conv, err := s.db.UpdateConversation(r.Context(), u.ID, convID, patch)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation or branch not found"})
		return
	}
	if err != nil {
		s.logger.Error("update_conversation_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update conversation"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": conv})
}

// ---- Image uploads ----

// handleCreateUpload stores one image. The media type comes from sniffing the bytes, never from the
// client, so a renamed file or a spoofed header cannot store something other than an image.
func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "upload:"+u.ID.String(), 30) {
		return
	}
	var req struct {
		Data string `json:"data"`
	}
	// base64 grows input by 4/3; allow slack for the JSON wrapper and an optional data: prefix.
	if !readJSONBody(w, r, maxUploadBytes*4/3+4096, &req) {
		return
	}
	payload := req.Data
	if strings.HasPrefix(payload, "data:") {
		_, after, found := strings.Cut(payload, ",")
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed data URL"})
			return
		}
		payload = after
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(raw) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "data must be base64-encoded image bytes"})
		return
	}
	if len(raw) > maxUploadBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "image is too large"})
		return
	}
	mediaType, ok := detectImageType(raw)
	if !ok {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "only PNG, JPEG, WebP and GIF images are accepted"})
		return
	}
	id, err := s.db.CreateUpload(r.Context(), u.ID, mediaType, raw)
	if err != nil {
		s.logger.Error("create_upload_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to store image"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         id.String(),
		"url":        uploadURLPrefix + id.String(),
		"media_type": mediaType,
		"bytes":      len(raw),
	})
}

// handleGetUpload serves an image to its owner.
func (s *Server) handleGetUpload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "upload")
	if !ok {
		return
	}
	up, err := s.db.GetUpload(r.Context(), u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "image not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load image"})
		return
	}
	writeImage(w, up)
}

// writeImage sends stored bytes with their sniffed type. The global CSP and nosniff header still apply.
func writeImage(w http.ResponseWriter, up store.Upload) {
	w.Header().Set("Content-Type", up.MediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(up.Bytes)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(up.Bytes)
}

// ---- Sharing ----

// sharedMessage is one turn in a frozen share snapshot. It holds no ids or account details.
type sharedMessage struct {
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type sharedSnapshot struct {
	Title     string          `json:"title"`
	CreatedAt time.Time       `json:"created_at"`
	Messages  []sharedMessage `json:"messages"`
}

// detectImageType sniffs the bytes and reports whether they are an accepted image type.
func detectImageType(raw []byte) (string, bool) {
	mediaType := http.DetectContentType(raw[:min(len(raw), 512)])
	return mediaType, allowedImageTypes[mediaType]
}

// uploadIDsIn lists the distinct upload ids referenced anywhere in the messages, lowercased.
func uploadIDsIn(msgs []store.Message) []string {
	seen := map[string]bool{}
	var ids []string
	for _, m := range msgs {
		for _, match := range uploadRefPattern.FindAllStringSubmatch(m.Content, -1) {
			if id := strings.ToLower(match[1]); !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// shareContent points image references at the public share route, so viewers never see the
// owner's own upload URLs.
func shareContent(content, token string) string {
	return strings.ReplaceAll(content, uploadURLPrefix, sharedURLPrefix+token+"/uploads/")
}

// handleGetShareStatus reports whether a conversation has an active public link.
func (s *Server) handleGetShareStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	createdAt, shared, err := s.db.GetShareCreatedAt(r.Context(), u.ID, convID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read share status"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shared": shared, "created_at": createdAt})
}

// handleCreateShare freezes the active branch into a snapshot and returns a new bearer token.
// Sharing again rotates the token, which invalidates the previous link.
func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	conv, err := s.db.GetConversation(r.Context(), u.ID, convID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load conversation"})
		return
	}
	if conv.ActiveBranchID == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nothing to share yet"})
		return
	}
	msgs, err := s.db.GetBranchPath(r.Context(), u.ID, *conv.ActiveBranchID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load messages"})
		return
	}
	if len(msgs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nothing to share yet"})
		return
	}
	token, hash, err := auth.GenerateToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create share"})
		return
	}

	// The store keeps only the candidate ids this owner actually owns.
	candidates := uploadIDsIn(msgs)
	snap := sharedSnapshot{Title: conv.Title, CreatedAt: time.Now().UTC(), Messages: make([]sharedMessage, 0, len(msgs))}
	for _, m := range msgs {
		snap.Messages = append(snap.Messages, sharedMessage{
			Role:      m.Role,
			Content:   shareContent(m.Content, token),
			CreatedAt: m.CreatedAt,
		})
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create share"})
		return
	}
	createdAt, err := s.db.ReplaceShare(r.Context(), u.ID, convID, hash, raw, candidates)
	if err != nil {
		s.logger.Error("create_share_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create share"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":      token,
		"path":       "/#share=" + token,
		"created_at": createdAt,
	})
}

// handleDeleteShare revokes the public link of a conversation.
func (s *Server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	convID, ok := parseUUIDPath(w, r, "id", "conversation")
	if !ok {
		return
	}
	if err := s.db.DeleteShare(r.Context(), u.ID, convID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to revoke share"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

// handleGetShared is public and read-only. The token is the only credential, and only its hash is stored.
func (s *Server) handleGetShared(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if token == "" || len(token) > 128 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "shared conversation not found"})
		return
	}
	raw, err := s.db.GetSharedSnapshot(r.Context(), auth.HashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "shared conversation not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load shared conversation"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

// handleGetSharedUpload serves an image referenced by a live share, and nothing else.
func (s *Server) handleGetSharedUpload(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if token == "" || len(token) > 128 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "image not found"})
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "upload")
	if !ok {
		return
	}
	up, err := s.db.GetSharedUpload(r.Context(), auth.HashToken(token), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "image not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load image"})
		return
	}
	writeImage(w, up)
}
