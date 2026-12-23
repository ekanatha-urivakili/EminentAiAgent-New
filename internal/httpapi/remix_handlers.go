package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/image"
	"github.com/eminentai/eminentai-local/internal/llm"
	"github.com/eminentai/eminentai-local/internal/ollama"
	"github.com/eminentai/eminentai-local/internal/remix"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/webtools"
)

const (
	defaultRemixPictures = 4
	remixPlanTimeout     = 4 * time.Minute
	remixTimeout         = 40 * time.Minute
	remixPlanPercent     = 15 // the part of the bar for reading the references
)

// handleImportImage downloads the picture behind a link that the user gave, for use as an attachment.
func (s *Server) handleImportImage(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "import:"+owner, 20) {
		return
	}
	var payload struct {
		URL string `json:"url"`
	}
	if !decodeBody(w, r, 8<<10, &payload) {
		return
	}
	link := strings.TrimSpace(payload.URL)
	raw, err := webtools.FetchImage(r.Context(), link, maxUploadBytes)
	mediaType, isImage := detectImageType(raw)
	if err == nil && !isImage {
		err = webtools.ErrNoPicture
	}
	if u, parseErr := url.Parse(link); parseErr == nil {
		ev := store.AuditEvent{ActorType: "user", Action: "image.import", ResourceType: "host", ResourceID: u.Hostname()}
		if id, idErr := uuid.Parse(owner); idErr == nil {
			ev.UserID = &id
		}
		s.audit(r.Context(), ev)
	}
	if err != nil {
		message := "the link could not be opened"
		var disallowed webtools.DisallowedError
		switch {
		case errors.As(err, &disallowed), errors.Is(err, webtools.ErrNoPicture), errors.Is(err, webtools.ErrTooLarge), errors.Is(err, webtools.ErrInvalidScheme):
			message = err.Error()
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": message})
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

// remixProgress is a line for the bar while the chat model reads the references, before any picture.
type remixProgress struct {
	Stage   string `json:"stage"`
	Percent int    `json:"percent"`
}

// handleRemix makes a set of new pictures with the content of the references in another theme. It answers
// in lines: "progress", one "plan", a "picture" as soon as each is ready, and then "done" or "error".
func (s *Server) handleRemix(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "remix:"+owner, 5) {
		return
	}
	planner, ok := s.ollama.(remix.Model)
	if s.images == nil || !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": image.ErrNotSetUp.Error()})
		return
	}
	var payload struct {
		Prompt    string   `json:"prompt"`
		Images    []string `json:"images"` // base64 PNG or JPEG
		Count     int      `json:"count,omitempty"`
		Model     string   `json:"model,omitempty"`      // draws the pictures
		ChatModel string   `json:"chat_model,omitempty"` // reads the references
		Width     int      `json:"width,omitempty"`      // the engine adapter bounds both
		Height    int      `json:"height,omitempty"`
	}
	if !decodeBody(w, r, maxImagesPerTurn*maxUploadBytes*4/3+1<<20, &payload) {
		return
	}
	refuse := func(status int, message string) { writeJSON(w, status, map[string]string{"error": message}) }
	if payload.Count == 0 {
		payload.Count = defaultRemixPictures
	}
	if payload.Count < 1 || payload.Count > remix.MaxPictures {
		refuse(http.StatusBadRequest, "ask for 1 to 6 pictures at a time")
		return
	}
	if len(payload.Images) == 0 || len(payload.Images) > maxImagesPerTurn {
		refuse(http.StatusBadRequest, "attach 1 to 4 pictures to start from")
		return
	}
	if !readablePictures(payload.Images) {
		refuse(http.StatusBadRequest, "a picture could not be read: use PNG or JPEG files")
		return
	}
	if _, err := guardrails.CheckInput(payload.Prompt); err != nil || len(payload.Prompt) > maxImagePromptBytes {
		refuse(http.StatusRequestEntityTooLarge, "the description is too long")
		return
	}
	if payload.ChatModel == "" {
		payload.ChatModel = s.cfg.DefaultModel
	}
	if !s.modelCapabilities(r.Context(), payload.ChatModel).vision {
		refuse(http.StatusBadRequest, payload.ChatModel+" cannot read images. Choose a model with vision.")
		return
	}
	if len(s.images.Models(r.Context())) == 0 { // known now, so the user does not wait for the plan first
		refuse(http.StatusServiceUnavailable, image.ErrNotSetUp.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), remixTimeout)
	defer cancel()
	out := startLines(w)
	defer out.close()
	out.send(map[string]any{"progress": remixProgress{Stage: "planning", Percent: 1}})

	planCtx, cancelPlan := context.WithTimeout(ctx, remixPlanTimeout)
	plan, err := remix.MakePlan(planCtx, planner, s.ctrl, remix.Input{
		Model: payload.ChatModel, Wish: payload.Prompt, References: payload.Images, Count: payload.Count,
	})
	cancelPlan()
	if err != nil {
		s.failLines(r, out, "remix_plan_failed", err)
		return
	}
	type picture struct {
		Title   string `json:"title"`
		Caption string `json:"caption"`
	}
	pictures := make([]picture, len(plan.Pictures))
	reqs := make([]image.Request, len(plan.Pictures))
	for i, p := range plan.Pictures {
		pictures[i] = picture{Title: p.Title, Caption: p.Caption}
		reqs[i] = image.Request{Model: payload.Model, Prompt: plan.Prompt(i), Width: payload.Width, Height: payload.Height}
	}
	out.send(map[string]any{"plan": map[string]any{
		"content": plan.Content, "description": plan.Description, "pictures": pictures,
	}})
	err = s.images.Generate(ctx, reqs, out.progressFrom(remixPlanPercent), out.picture)
	if err != nil {
		s.failLines(r, out, "image_generation_failed", err)
		return
	}
	out.send(map[string]any{"done": true})
}

func readablePictures(encoded []string) bool {
	for _, b64 := range encoded {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if mediaType, _ := detectImageType(raw); err != nil || len(raw) > maxUploadBytes || mediaType != "image/png" && mediaType != "image/jpeg" {
			return false
		}
	}
	return true
}

// styleSource is the optional part of a request for pictures or GIFs that names examples of a look.
type styleSource struct {
	StyleImages []string `json:"style_images,omitempty"` // base64 PNG or JPEG
	ChatModel   string   `json:"chat_model,omitempty"`   // reads them
}

// checkStyle refuses examples that cannot be read, before anything runs. It reports whether to go on.
func (s *Server) checkStyle(w http.ResponseWriter, r *http.Request, src *styleSource) bool {
	if src.ChatModel == "" {
		src.ChatModel = s.cfg.DefaultModel
	}
	if len(src.StyleImages) == 0 {
		return true
	}
	message := ""
	switch {
	case len(src.StyleImages) > maxImagesPerTurn:
		message = "attach 1 to 4 pictures as examples of the style"
	case !readablePictures(src.StyleImages):
		message = "a picture could not be read: use PNG or JPEG files"
	case !s.modelCapabilities(r.Context(), src.ChatModel).vision:
		message = src.ChatModel + " cannot read images. Choose a model with vision."
	default:
		return true
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": message})
	return false
}

// applyStyle reads the examples, if there are any, and rewrites the prompt to draw its subject in their
// style. It returns the part of the bar that this took, and ok is false when it ended the stream.
func (s *Server) applyStyle(ctx context.Context, r *http.Request, out *lineStream, src styleSource, prompt string) (styled string, percent int, ok bool) {
	if len(src.StyleImages) == 0 {
		return prompt, 0, true
	}
	out.send(map[string]any{"progress": remixProgress{Stage: "styling", Percent: 1}})
	planner, isModel := s.ollama.(remix.Model)
	if !isModel {
		s.failLines(r, out, "style_read_failed", errors.New("no chat model"))
		return "", 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, remixPlanTimeout)
	defer cancel()
	style, err := remix.ReadStyle(ctx, planner, s.ctrl, src.ChatModel, src.StyleImages)
	if err != nil {
		s.failLines(r, out, "style_read_failed", err)
		return "", 0, false
	}
	out.send(map[string]any{"style": style.Text()})
	return style.Prompt(prompt), remixPlanPercent, true
}

// progressFrom sends the progress of an engine job that starts when the bar is already at done percent.
func (s *lineStream) progressFrom(done int) func(image.Progress) {
	return func(p image.Progress) {
		p.Percent = done + p.Percent*(100-done)/100
		s.send(map[string]any{"progress": p})
	}
}

// picture sends a finished picture. Its signature is checked first, as the page shows and stores it.
func (s *lineStream) picture(index int, raw []byte) error {
	mediaType, ok := detectImageType(raw)
	if !ok {
		return errNotAnImage
	}
	s.send(map[string]any{"picture": map[string]any{
		"index": index, "image": "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(raw),
	}})
	return nil
}

var errNotAnImage = errors.New("the backend did not return an image")

// failLines ends a stream with a message for the user and logs the cause.
func (s *Server) failLines(r *http.Request, out *lineStream, event string, err error) {
	if r.Context().Err() != nil { // the user pressed stop
		return
	}
	s.logger.Error(event, "error", err)
	message := "image generation failed: " + err.Error()
	var apiErr *llm.Error
	switch {
	case errors.As(err, &apiErr):
		message = apiErr.UserMessage()
	case errors.Is(err, ollama.ErrUnreachable):
		message = ollama.ErrUnreachable.Error()
	case errors.Is(err, context.DeadlineExceeded):
		message = "it took too long and was stopped"
	case errors.Is(err, admission.ErrQueueFull):
		message = "too much is queued for the model, try again shortly"
	case errors.Is(err, remix.ErrNoPlan):
		message = remix.ErrNoPlan.Error()
	case errors.Is(err, remix.ErrNoStyle):
		message = remix.ErrNoStyle.Error()
	case errors.Is(err, image.ErrNotSetUp), errors.Is(err, image.ErrUnknownModel), errors.Is(err, image.ErrCannotEdit), errors.Is(err, image.ErrNoVideo):
		message = err.Error()
	case event == "remix_plan_failed", event == "style_read_failed":
		message = "the chat model could not read the pictures, try again"
	}
	out.send(map[string]string{"error": message})
}
