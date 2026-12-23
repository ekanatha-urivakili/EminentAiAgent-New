package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/prompt"
	"github.com/eminentai/eminentai-local/internal/routing"
	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	maxFileBytes      = 1 << 20                   // one text file; PDF and Word files may be larger
	maxStoredText     = docs.MaxTextBytes + 1<<10 // with the note that a document continues
	maxFilesPerTurn   = 5
	maxImagesPerTurn  = 4
	maxFileNameRunes  = 160
	maxIdempotencyKey = 128
	maxModelName      = 200
	autoTitleRunes    = 60
)

// imageMarkdown matches an uploaded image inside message text.
var imageMarkdown = regexp.MustCompile(`!\[([^\]\n]*)\]\(/api/uploads/([0-9A-Fa-f-]{36})\)`)

// turnRequest is the body of both turn routes; regenerate ignores the message fields.
type turnRequest struct {
	Content          string         `json:"content,omitempty"`
	FileIDs          []uuid.UUID    `json:"file_ids,omitempty"`
	ReplaceMessageID *uuid.UUID     `json:"replace_message_id,omitempty"`
	BranchID         *uuid.UUID     `json:"branch_id,omitempty"`
	ExpectedRevision int64          `json:"expected_revision,omitempty"`
	Model            string         `json:"model,omitempty"`
	ManualIntent     routing.Intent `json:"manual_intent,omitempty"`
	Think            bool           `json:"think,omitempty"`
}

// handleStartTurn saves a new or edited question on a branch and starts its reply.
func (s *Server) handleStartTurn(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	branchID, ok := parseUUIDPath(w, r, "id", "branch")
	if !ok {
		return
	}
	var req turnRequest
	if !decodeBody(w, r, maxMessageBodyBytes, &req) {
		return
	}
	req.Content = strings.TrimSpace(req.Content)
	switch check, err := guardrails.CheckInput(req.Content); {
	case err != nil:
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
		return
	case check.InjectionSuspected:
		s.logger.Warn("prompt_injection_signal_detected", "route", "chat_turn")
	}
	if req.Content == "" && len(req.FileIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "write a message or attach a file"})
		return
	}
	if len(req.FileIDs) > maxFilesPerTurn {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many files in one message"})
		return
	}
	req.BranchID = nil // the path decides
	s.startTurn(w, r, u, req, store.TurnInput{
		BranchID: branchID,
		Content:  req.Content,
		FileIDs:  req.FileIDs,
		Replace:  req.ReplaceMessageID,
		Title:    autoTitle(req.Content),
	})
}

// handleRegenerate answers an existing question again. The path may name the question or its reply.
func (s *Server) handleRegenerate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	msgID, ok := parseUUIDPath(w, r, "id", "message")
	if !ok {
		return
	}
	var req turnRequest
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	if req.BranchID == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "branch_id is required"})
		return
	}
	s.startTurn(w, r, u, req, store.TurnInput{BranchID: *req.BranchID, Retry: &msgID})
}

func (s *Server) startTurn(w http.ResponseWriter, r *http.Request, u store.User, req turnRequest, in store.TurnInput) {
	if !s.allowRate(w, r, "generate:"+u.ID.String(), 60) {
		return
	}
	switch req.ManualIntent {
	case "", routing.IntentGeneral, routing.IntentCode, routing.IntentArchitecture, routing.IntentVision:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown manual_intent"})
		return
	}
	in.Model = strings.TrimSpace(req.Model)
	if in.Model == "" {
		in.Model = s.cfg.DefaultModel
	}
	in.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = uuid.NewString()
	}
	if len(in.Model) > maxModelName || len(in.IdempotencyKey) > maxIdempotencyKey {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "model or Idempotency-Key is too long"})
		return
	}
	caps := s.modelCapabilities(r.Context(), in.Model)
	hasImage := imageMarkdown.MatchString(in.Content)
	if hasImage && !caps.vision {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": in.Model + " cannot read images. Choose a model with vision."})
		return
	}
	decision := routing.Route(in.Content, req.ManualIntent, hasImage)
	in.PromptSuffix, in.Intent, in.RouteSource = decision.StyleHint, string(decision.Intent), decision.RouteSource
	in.ExpectedRevision = req.ExpectedRevision
	raw, err := json.Marshal([]any{r.URL.Path, req})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to start the reply"})
		return
	}
	sum := sha256.Sum256(raw)
	in.RequestHash = sum[:]

	turn, err := s.db.BeginTurn(r.Context(), u.ID, in)
	switch {
	case errors.Is(err, store.ErrRevisionConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "this chat changed in another tab", "code": "stale_revision", "current_revision": turn.Revision})
		return
	case errors.Is(err, store.ErrBranchBusy):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "busy"})
		return
	case errors.Is(err, store.ErrIdempotencyConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "idempotency_mismatch"})
		return
	case errors.Is(err, store.ErrInvalidTarget), errors.Is(err, store.ErrUnknownFile):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	case err != nil:
		s.writeStoreError(w, err, "chat not found", "start the reply")
		return
	}

	// The question is saved from here on, so finish the job even if the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	if !turn.Existing {
		if err := s.runTurn(ctx, u.ID, in, turn, decision, caps, req.Think); err != nil {
			s.logger.Error("turn_start_failed", "generation", turn.GenerationID, "error", err)
			if _, _, err := s.db.FinishTurn(ctx, turn.GenerationID, store.TurnResult{Status: "failed", ErrorClass: "start"}); err != nil {
				s.logger.Error("turn_abort_failed", "generation", turn.GenerationID, "error", err)
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "your message was saved, but the reply could not start"})
			return
		}
	}
	id := turn.GenerationID.String()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"id":              id,
		"events_url":      "/api/generations/" + id + "/events",
		"route":           decision,
		"user_message_id": turn.UserMessageID,
		"revision":        turn.Revision,
		"title":           turn.Title,
	})
}

// runTurn builds the prompt from the saved branch and hands it to the chat manager.
func (s *Server) runTurn(ctx context.Context, userID uuid.UUID, in store.TurnInput, turn store.Turn, decision routing.Decision, caps capabilities, think bool) error {
	path, err := s.db.GetBranchPath(ctx, userID, in.BranchID)
	if err != nil {
		return err
	}
	files, err := s.db.ConversationFiles(ctx, userID, turn.ConversationID)
	if err != nil {
		return err
	}
	settings, err := s.db.GetSettings(ctx, userID)
	if err != nil {
		return err
	}
	instructions := customInstructions(settings["instructions"])
	project, err := s.db.ProjectInstructions(ctx, userID, turn.ConversationID)
	if err != nil {
		return err
	}
	if project != "" { // last, because it is more specific
		instructions += "\nFor the project of this chat: " + project
	}

	turns := make([]prompt.ChatTurn, 0, len(path))
	imagesAt := -1 // only the latest message with images sends them again; each costs a lot of context
	for _, m := range path {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		t := prompt.ChatTurn{Role: m.Role, Content: imageMarkdown.ReplaceAllString(m.Content, "[image: $1]")}
		if m.PromptSuffix != nil {
			t.PromptSuffix = *m.PromptSuffix
		}
		for _, f := range files[m.ID] {
			t.Documents = append(t.Documents, prompt.Document{Name: f.Name, Text: f.Text})
		}
		if m.Role == "user" && caps.vision && imageMarkdown.MatchString(m.Content) {
			if t.Images, err = s.loadImages(ctx, userID, m.Content); err != nil {
				return err
			}
			if imagesAt >= 0 {
				turns[imagesAt].Images = nil
			}
			imagesAt = len(turns)
		}
		turns = append(turns, t)
	}

	msgs, version, fit := prompt.BuildChat(instructions, turns, s.contextTokens(ctx, in.Model))
	start := chat.StartRequest{
		ID:       turn.GenerationID.String(),
		OwnerID:  userID.String(),
		Model:    in.Model,
		Messages: msgs,
		Think:    think && caps.thinking,
		Decision: &decision,
		Recorder: turnRecorder{db: s.db, id: turn.GenerationID, promptVersion: version},
	}
	if !fit.Complete() {
		start.Notice = fit
	}
	_, _, err = s.manager.Start(start)
	return err
}

// loadImages returns the uploaded images of a message as base64. Deleted ones are skipped.
func (s *Server) loadImages(ctx context.Context, userID uuid.UUID, content string) ([]string, error) {
	var out []string
	for _, m := range imageMarkdown.FindAllStringSubmatch(content, maxImagesPerTurn) {
		id, err := uuid.Parse(m[2])
		if err != nil {
			continue
		}
		up, err := s.db.GetUpload(ctx, userID, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, base64.StdEncoding.EncodeToString(up.Bytes))
	}
	return out, nil
}

// turnRecorder saves one generation to PostgreSQL.
type turnRecorder struct {
	db            *store.DB
	id            uuid.UUID
	promptVersion string
}

func (t turnRecorder) Checkpoint(ctx context.Context, s chat.Snapshot) error {
	return t.db.Checkpoint(ctx, t.id, s.CheckpointSeq, s.Content, s.Thinking)
}

func (t turnRecorder) Finish(ctx context.Context, r chat.Result) (any, error) {
	class := ""
	if r.Status != chat.StatusCompleted {
		class = string(r.Status) // the message itself can hold backend details, so it is not stored
	}
	id, revision, err := t.db.FinishTurn(ctx, t.id, store.TurnResult{
		Status: string(r.Status), Content: r.Content, Thinking: r.Thinking, ErrorClass: class,
		PromptVersion: t.promptVersion, Seq: r.CheckpointSeq,
		PromptTokens: r.PromptTokens, OutputTokens: r.OutputTokens, TTFT: r.TTFT, Total: r.Total,
	})
	if errors.Is(err, store.ErrNotFound) { // the chat was deleted meanwhile; nothing is left to save
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	saved := map[string]any{"revision": revision, "total_ms": r.Total.Milliseconds()}
	if id != uuid.Nil {
		saved["message_id"] = id
	}
	return saved, nil
}

// handleSelectAlternative shows another edit or reply at the same point of the conversation.
func (s *Server) handleSelectAlternative(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	branchID, ok := parseUUIDPath(w, r, "id", "branch")
	if !ok {
		return
	}
	var req struct {
		MessageID uuid.UUID `json:"message_id"`
	}
	if !decodeBody(w, r, 1024, &req) {
		return
	}
	err := s.db.SelectAlternative(r.Context(), u.ID, branchID, req.MessageID)
	if errors.Is(err, store.ErrBranchBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "busy"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err, "message not found", "switch version")
		return
	}
	s.writeThread(w, r, u.ID, branchID)
}

func (s *Server) writeThread(w http.ResponseWriter, r *http.Request, userID, branchID uuid.UUID) {
	thread, err := s.db.LoadThread(r.Context(), userID, branchID)
	if err != nil {
		s.writeStoreError(w, err, "branch not found", "load branch messages")
		return
	}
	writeJSON(w, http.StatusOK, thread)
}

// ---- Model capabilities ----

type capabilities struct{ vision, thinking bool }

// modelCapabilities reads what a model supports. When Ollama does not say, everything is assumed to
// work, so an older server is not blocked and reports its own error.
func (s *Server) modelCapabilities(ctx context.Context, model string) capabilities {
	for _, m := range s.installedModels(ctx) {
		if m.Name == model && len(m.Capabilities) > 0 {
			return capabilities{vision: slices.Contains(m.Capabilities, "vision"), thinking: slices.Contains(m.Capabilities, "thinking")}
		}
	}
	return capabilities{vision: true, thinking: true}
}

func (s *Server) installedModels(ctx context.Context) []ollama.ModelInfo {
	lister, ok := s.ollama.(modelLister)
	if !ok {
		return nil
	}
	models, err := lister.ListModels(ctx)
	if err != nil {
		s.logger.Warn("list_models_failed", "error", err)
	}
	return models
}

func (s *Server) contextTokens(ctx context.Context, model string) int {
	sizer, ok := s.ollama.(interface {
		ContextLength(ctx context.Context, model string) (int, error)
	})
	if !ok {
		return 0
	}
	n, err := sizer.ContextLength(ctx, model)
	if err != nil {
		s.logger.Warn("context_length_failed", "error", err)
	}
	return n
}

// ---- Custom instructions ----

const maxInstructionRunes = 1500

type instructionsDoc struct {
	Enabled bool   `json:"enabled"`
	About   string `json:"about"`
	Style   string `json:"style"`
}

func parseInstructions(raw []byte) (instructionsDoc, error) {
	var doc instructionsDoc
	if err := guardrails.DecodeStrictJSON(raw, &doc); err != nil {
		return doc, errors.New("instructions must have enabled, about and style")
	}
	if utf8.RuneCountInString(doc.About) > maxInstructionRunes || utf8.RuneCountInString(doc.Style) > maxInstructionRunes {
		return doc, errors.New("each instruction field is limited to 1500 characters")
	}
	return doc, nil
}

func customInstructions(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	doc, err := parseInstructions(raw)
	if err != nil || !doc.Enabled {
		return ""
	}
	var parts []string
	if about := strings.TrimSpace(doc.About); about != "" {
		parts = append(parts, "About the user: "+about)
	}
	if style := strings.TrimSpace(doc.Style); style != "" {
		parts = append(parts, "How to respond: "+style)
	}
	return strings.Join(parts, "\n")
}

// personalInstructions returns what the owner of a chat that is not saved set for every chat. Without a
// database there are no accounts and so no settings.
func (s *Server) personalInstructions(ctx context.Context, owner string) (string, error) {
	id, err := uuid.Parse(owner)
	if err != nil || s.db == nil {
		return "", nil
	}
	settings, err := s.db.GetSettings(ctx, id)
	return customInstructions(settings["instructions"]), err
}

// ---- Text documents ----

// handleCreateFile stores one document for a later turn. PDF and Word files are reduced to their text.
// A temporary chat gets the text back instead, and nothing is stored.
func (s *Server) handleCreateFile(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok || !s.allowRate(w, r, "upload:"+u.ID.String(), 30) {
		return
	}
	select { // before reading the body, which can be large
	case s.docLane <- struct{}{}:
		defer func() { <-s.docLane }()
	case <-r.Context().Done():
		return
	}
	var req struct {
		Name      string `json:"name"`
		Data      string `json:"data"` // base64
		Temporary bool   `json:"temporary"`
		Kind      string `json:"kind"`       // "" / "attachment" or "space"
		ProjectID string `json:"project_id"` // optional project scope for space files
	}
	conn := http.NewResponseController(w)
	_ = conn.SetReadDeadline(time.Now().Add(time.Minute)) // a stalled upload must not keep the lane
	if !decodeBody(w, r, docs.MaxFileBytes*4/3+4096, &req) {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	raw, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "data must be base64"})
		return
	}
	req.Data = ""
	name := cleanFileName(req.Name)
	mediaType, text, truncated, status, err := s.readDocument(r.Context(), raw)
	if err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if truncated { // stored with the text, so that the model and the reader both know
		text += "\n\n[The document continues. Only the beginning was read.]"
	}
	if req.Kind == "space" {
		var projectID *uuid.UUID
		if rawPID := strings.TrimSpace(req.ProjectID); rawPID != "" {
			id, err := uuid.Parse(rawPID)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid project_id"})
				return
			}
			projectID = &id
		}
		sf, err := s.db.CreateSpaceFile(r.Context(), u.ID, name, mediaType, text, projectID)
		if err != nil {
			s.writeStoreError(w, err, "project not found", "store space file")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": sf.ID, "kind": sf.Kind, "name": sf.Name, "media_type": sf.MediaType,
			"bytes": sf.Bytes, "project_id": sf.ProjectID, "created_at": sf.CreatedAt, "truncated": truncated,
		})
		return
	}
	f := store.File{Name: name, Bytes: int64(len(text)), Text: text}
	if !req.Temporary {
		if f, err = s.db.CreateFile(r.Context(), u.ID, name, mediaType, text); err != nil {
			s.writeStoreError(w, err, "", "store file")
			return
		}
	}
	out := map[string]any{"name": f.Name, "bytes": f.Bytes, "truncated": truncated}
	if req.Temporary {
		out["text"] = text
	} else {
		out["id"] = f.ID
	}
	writeJSON(w, http.StatusCreated, out)
}

// readDocument returns the text of an upload. A failure comes with its HTTP status, and its error text
// is safe to show.
func (s *Server) readDocument(ctx context.Context, raw []byte) (mediaType, text string, truncated bool, status int, err error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", "", false, http.StatusBadRequest, errors.New("the file is empty")
	}
	mediaType, err = docs.Kind(raw)
	if err != nil {
		return "", "", false, http.StatusUnsupportedMediaType, err
	}
	if mediaType == "" {
		switch {
		case !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0:
			return "", "", false, http.StatusUnsupportedMediaType, docs.ErrUnsupported
		case len(raw) > maxFileBytes:
			return "", "", false, http.StatusRequestEntityTooLarge, errors.New("text files can be up to 1 MB")
		}
		return "text/plain", strings.TrimPrefix(string(raw), "\ufeff"), false, 0, nil
	}
	if len(raw) > docs.MaxFileBytes {
		return "", "", false, http.StatusRequestEntityTooLarge, errors.New("PDF and Word files can be up to 10 MB")
	}
	if s.docs == nil {
		return "", "", false, http.StatusServiceUnavailable, docs.ErrUnavailable
	}
	res, err := s.docs.Extract(ctx, raw)
	switch {
	case err == nil:
		return mediaType, res.Text, res.Truncated, 0, nil
	case errors.Is(err, docs.ErrUnsupported), errors.Is(err, docs.ErrOldWord):
		return "", "", false, http.StatusUnsupportedMediaType, err
	case errors.Is(err, docs.ErrEncrypted), errors.Is(err, docs.ErrNoText), errors.Is(err, docs.ErrDamaged), errors.Is(err, docs.ErrTooComplex):
		return "", "", false, http.StatusUnprocessableEntity, err
	}
	if ctx.Err() == nil {
		s.logger.Error("document_read_failed", "error", err)
	}
	return "", "", false, http.StatusServiceUnavailable, docs.ErrUnavailable
}

// handleGetFile shows a document to its owner, always as plain text.
func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "file")
	if !ok {
		return
	}
	f, err := s.db.GetFile(r.Context(), u.ID, id)
	if err != nil {
		s.writeStoreError(w, err, "file not found", "load file")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write([]byte(f.Text))
}

// cleanFileName keeps the last path element without control characters.
func cleanFileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(name, `\`, "/")))
	if runes := []rune(name); len(runes) > maxFileNameRunes {
		name = string(runes[len(runes)-maxFileNameRunes:]) // the end carries the extension
	}
	if name == "" || name == "." || name == "/" {
		return "file.txt"
	}
	return name
}

// autoTitle names an untitled chat after its first message.
func autoTitle(content string) string {
	title := strings.Join(strings.Fields(imageMarkdown.ReplaceAllString(content, "")), " ")
	if title == "" {
		return "Attached files"
	}
	if runes := []rune(title); len(runes) > autoTitleRunes {
		return strings.TrimSpace(string(runes[:autoTitleRunes-1])) + "…"
	}
	return title
}
