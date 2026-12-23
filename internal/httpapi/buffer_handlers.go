package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/buffer"
	"github.com/eminentai/eminentai-local/internal/connectors"
	"github.com/eminentai/eminentai-local/internal/mcp"
	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	bufferSignInTime = 10 * time.Minute
	bufferCallTime   = 30 * time.Second
	bufferPostTime   = 3 * time.Minute
	maxToolErrorText = 400 // characters of Buffer's own explanation that are shown
)

var errBufferOff = errors.New("Buffer is switched off, or its policy is not “Ask”. Change that under Plugins.")

var bufferConnector = func() connectors.SuggestedConnector {
	all := connectors.SuggestedCatalog()
	return all[slices.IndexFunc(all, func(c connectors.SuggestedConnector) bool { return c.ID == connectors.BufferID })]
}()

// bufferLink holds the sign-ins that are under way. They live in memory only: after a restart the user
// presses Connect again.
type bufferLink struct {
	svc *buffer.Service

	mu      sync.Mutex
	pending map[uuid.UUID]bufferSignIn // the latest per user

	refresh sync.Mutex // Buffer replaces the refresh token, so two refreshes must not overlap
}

type bufferSignIn struct {
	state, verifier, clientID, redirect string
	expires                             time.Time
}

// WithBuffer enables posting to social channels. It needs persistence and the vault.
func (s *Server) WithBuffer(svc *buffer.Service) *Server {
	s.buffer = &bufferLink{svc: svc, pending: map[uuid.UUID]bufferSignIn{}}
	return s
}

func (s *Server) requireBuffer(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return store.User{}, false
	}
	if s.buffer == nil || s.vault == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Buffer needs secrets/data_key, which encrypts the connection: run host/install.sh"})
		return store.User{}, false
	}
	return u, s.allowRate(w, r, "buffer:"+u.ID.String(), 30)
}

func bufferAAD(userID uuid.UUID) []byte { return []byte("buffer:" + userID.String()) }

// handleBufferConnect starts the sign-in and returns the address of Buffer's consent page.
func (s *Server) handleBufferConnect(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireBuffer(w, r)
	if !ok {
		return
	}
	// The browser must come back to the address it is using now, or it has no session there. ServeHTTP
	// has already checked the origin.
	origin := strings.TrimRight(r.Header.Get("Origin"), "/")
	if origin == "" {
		origin = s.cfg.PublicURL
	}
	redirect := origin + "/connect/buffer"
	ctx, cancel := context.WithTimeout(r.Context(), bufferCallTime)
	defer cancel()
	clientID, err := s.buffer.svc.OAuth.Register(ctx, buffer.ClientName, redirect)
	if err != nil {
		s.writeBufferError(w, r, "register", err)
		return
	}
	verifier, challenge := mcp.NewVerifier()
	in := bufferSignIn{state: rand.Text(), verifier: verifier, clientID: clientID, redirect: redirect, expires: time.Now().Add(bufferSignInTime)}
	s.buffer.mu.Lock()
	for id, p := range s.buffer.pending {
		if time.Now().After(p.expires) {
			delete(s.buffer.pending, id)
		}
	}
	s.buffer.pending[u.ID] = in
	s.buffer.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"url": s.buffer.svc.OAuth.AuthorizeURL(clientID, redirect, in.state, challenge)})
}

// handleBufferComplete ends the sign-in. The page sends the code itself, because the session cookie is
// not sent when another site redirects here. The state must be the one of this user, so that nobody can
// be made to connect someone else's account.
func (s *Server) handleBufferComplete(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireBuffer(w, r)
	if !ok {
		return
	}
	var payload struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if !decodeBody(w, r, 8<<10, &payload) {
		return
	}
	s.buffer.mu.Lock()
	in, found := s.buffer.pending[u.ID]
	found = found && payload.Code != "" && payload.State == in.state && time.Now().Before(in.expires)
	if found {
		delete(s.buffer.pending, u.ID) // a code works once
	}
	s.buffer.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this sign-in has expired or was started somewhere else: press Connect again"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), bufferCallTime)
	defer cancel()
	grant, err := s.buffer.svc.OAuth.Exchange(ctx, in.clientID, payload.Code, in.verifier, in.redirect)
	if err != nil {
		s.writeBufferError(w, r, "exchange", err)
		return
	}
	nonce, sealed, err := s.sealGrant(u.ID, grant)
	if err == nil {
		err = s.db.SaveConnection(r.Context(), u.ID, bufferConnector, nonce, sealed)
	}
	if err != nil {
		s.writeStoreError(w, err, "", "save the connection")
		return
	}
	s.audit(r.Context(), store.AuditEvent{UserID: &u.ID, ActorType: "user", Action: "connector.connect", ResourceType: "connector", ResourceID: connectors.BufferID})
	writeJSON(w, http.StatusOK, map[string]bool{"connected": true})
}

func (s *Server) handleBufferDisconnect(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireBuffer(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteConnection(r.Context(), u.ID, bufferConnector.Name); err != nil {
		s.writeStoreError(w, err, "", "disconnect")
		return
	}
	s.audit(r.Context(), store.AuditEvent{UserID: &u.ID, ActorType: "user", Action: "connector.disconnect", ResourceType: "connector", ResourceID: connectors.BufferID})
	writeJSON(w, http.StatusOK, map[string]bool{"connected": false})
}

func (s *Server) handleBufferChannels(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireBuffer(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), bufferCallTime)
	defer cancel()
	token, err := s.bufferToken(ctx, u.ID, false)
	if err != nil {
		s.writeBufferError(w, r, "token", err)
		return
	}
	channels, err := s.buffer.svc.Channels(ctx, token)
	if err != nil {
		s.forgetIfRevoked(ctx, u.ID, err)
		s.writeBufferError(w, r, "channels", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

// handleBufferPost sends exactly what the user confirmed in the page. It is the only way to post: no
// model and no agent can reach it.
func (s *Server) handleBufferPost(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireBuffer(w, r)
	if !ok {
		return
	}
	var payload struct {
		ChannelID string `json:"channel_id"`
		Text      string `json:"text"`
		Mode      string `json:"mode"` // draft or queue
		AIMade    bool   `json:"ai_made"`
		Pictures  []struct {
			ID  string `json:"id"` // an upload of this user
			Alt string `json:"alt"`
		} `json:"pictures"`
	}
	if !decodeBody(w, r, 64<<10, &payload) {
		return
	}
	refuse := func(message string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": message}) }
	payload.Text = strings.TrimSpace(payload.Text)
	switch {
	case payload.Mode != "draft" && payload.Mode != "queue":
		refuse("mode must be draft or queue")
		return
	case payload.ChannelID == "":
		refuse("choose a channel")
		return
	case payload.Text == "" && len(payload.Pictures) == 0:
		refuse("a post needs text or a picture")
		return
	case utf8.RuneCountInString(payload.Text) > buffer.MaxText || len(payload.Pictures) > buffer.MaxPictures:
		refuse("a post can have up to 5,000 characters and 10 pictures")
		return
	}
	post := buffer.Post{ChannelID: payload.ChannelID, Text: payload.Text, Draft: payload.Mode == "draft", AIMade: payload.AIMade}

	ctx, cancel := context.WithTimeout(r.Context(), bufferPostTime)
	defer cancel()
	token, err := s.bufferToken(ctx, u.ID, true)
	if err != nil {
		s.writeBufferError(w, r, "token", err)
		return
	}
	for _, p := range payload.Pictures {
		id, err := uuid.Parse(p.ID)
		if err != nil {
			refuse("invalid picture id")
			return
		}
		up, err := s.db.GetUpload(r.Context(), u.ID, id)
		if err != nil {
			s.writeStoreError(w, err, "image not found", "load image")
			return
		}
		if !allowedImageTypes[up.MediaType] {
			refuse("only pictures and GIFs can be posted from here")
			return
		}
		alt := []rune(strings.TrimSpace(p.Alt))
		post.Pictures = append(post.Pictures, buffer.Picture{MediaType: up.MediaType, Bytes: up.Bytes, Alt: string(alt[:min(len(alt), 300)])})
	}
	err = s.buffer.svc.Publish(ctx, token, post)
	outcome := "sent"
	if err != nil {
		outcome = "failed"
	}
	s.audit(r.Context(), store.AuditEvent{
		UserID: &u.ID, ActorType: "user", Action: "buffer.post." + payload.Mode, ResourceType: "channel", ResourceID: payload.ChannelID, PolicyDecision: "confirmed", OutcomeSummary: outcome,
	})
	if err != nil {
		s.forgetIfRevoked(ctx, u.ID, err)
		s.writeBufferError(w, r, "post", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": payload.Mode})
}

func (s *Server) sealGrant(userID uuid.UUID, g mcp.Grant) (nonce, sealed []byte, err error) {
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, nil, err
	}
	return s.vault.Encrypt(raw, bufferAAD(userID))
}

// bufferToken returns a valid access token of the user. write asks for permission to post, which the
// plugin's switch and policy can take away.
func (s *Server) bufferToken(ctx context.Context, userID uuid.UUID, write bool) (string, error) {
	s.buffer.refresh.Lock()
	defer s.buffer.refresh.Unlock()
	conn, err := s.db.GetConnection(ctx, userID, bufferConnector.Name)
	if err != nil {
		return "", err
	}
	if !conn.Enabled || conn.PolicyProfile == string(connectors.ProfileBlocked) || write && conn.PolicyProfile != string(connectors.ProfileAsk) {
		return "", errBufferOff
	}
	raw, err := s.vault.Decrypt(conn.Nonce, conn.Ciphertext, bufferAAD(userID))
	if err != nil {
		return "", err
	}
	var grant mcp.Grant
	if err := json.Unmarshal(raw, &grant); err != nil {
		return "", errors.New("the stored connection could not be read")
	}
	if !grant.Stale(time.Now()) {
		return grant.AccessToken, nil
	}
	// The old refresh token is used up once this succeeds, so the new one is stored even if the browser
	// leaves in the meantime.
	ctx = context.WithoutCancel(ctx)
	refreshCtx, cancel := context.WithTimeout(ctx, bufferCallTime)
	defer cancel()
	if grant, err = s.buffer.svc.OAuth.Refresh(refreshCtx, grant); err != nil {
		s.forgetIfRevoked(ctx, userID, err)
		return "", err
	}
	nonce, sealed, err := s.sealGrant(userID, grant)
	if err != nil {
		return "", err
	}
	storeCtx, cancelStore := context.WithTimeout(ctx, 5*time.Second)
	defer cancelStore()
	if err := s.db.UpdateGrant(storeCtx, userID, conn.ID, nonce, sealed); err != nil {
		return "", err
	}
	return grant.AccessToken, nil
}

// forgetIfRevoked drops a grant that Buffer no longer accepts, so that the page offers Connect again.
func (s *Server) forgetIfRevoked(ctx context.Context, userID uuid.UUID, err error) {
	if !errors.Is(err, mcp.ErrGrantRejected) && !errors.Is(err, mcp.ErrUnauthorized) {
		return
	}
	if err := s.db.DeleteConnection(ctx, userID, bufferConnector.Name); err != nil {
		s.logger.Error("buffer_request_failed", "step", "forget", "error", err)
	}
}

// writeBufferError explains a failure to the user. Buffer's own words are shown but never logged.
func (s *Server) writeBufferError(w http.ResponseWriter, r *http.Request, step string, err error) {
	if r.Context().Err() != nil {
		return
	}
	status, message := http.StatusBadGateway, "Buffer could not be reached, try again"
	var refused mcp.ToolError
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, mcp.ErrGrantRejected), errors.Is(err, mcp.ErrUnauthorized):
		status, message = http.StatusConflict, "Buffer is not connected: open Plugins and press Connect"
	case errors.Is(err, errBufferOff):
		status, message = http.StatusForbidden, err.Error()
	case errors.Is(err, mcp.ErrRateLimited):
		status, message = http.StatusTooManyRequests, "Buffer's request limit is reached, try again later"
	case errors.Is(err, buffer.ErrUnknownChannel), errors.Is(err, buffer.ErrUnsupported), errors.Is(err, buffer.ErrNeedsPicture), errors.Is(err, buffer.ErrNotReady):
		status, message = http.StatusUnprocessableEntity, err.Error()
	case errors.As(err, &refused):
		text := []rune(strings.Join(strings.Fields(refused.Text), " "))
		status, message = http.StatusUnprocessableEntity, "Buffer refused: "+string(text[:min(len(text), maxToolErrorText)])
	}
	if status == http.StatusBadGateway {
		s.logger.Error("buffer_request_failed", "step", step, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}
