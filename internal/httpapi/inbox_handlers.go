package httpapi

import (
	"errors"
	"net/http"

	"github.com/eminentai/eminentai-local/internal/mail"
	"github.com/eminentai/eminentai-local/internal/store"
)

// WithInbox shows what the local mail server received. nil leaves the page out.
func (s *Server) WithInbox(in *mail.Inbox) *Server {
	s.inbox = in
	return s
}

func (s *Server) writeInboxError(w http.ResponseWriter, err error) {
	if errors.Is(err, mail.ErrNoMail) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	s.logger.Error("inbox_failed", "error", err)
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

// handleListInbox lists the mails for the caller's own address, without what they say.
func (s *Server) handleListInbox(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.inbox == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "address": u.Email, "mails": []mail.Header{}})
		return
	}
	mails, err := s.inbox.List(r.Context(), u.Email)
	if err != nil {
		s.writeInboxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "address": u.Email, "mails": mails})
}

// requireInbox wants the password again: a reset link in a mail is worth as much as one, and an open page that
// someone else finds must not be enough to get it.
func (s *Server) requireInbox(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.requireConfirmed(w, r)
	if ok && s.inbox == nil {
		s.writeInboxError(w, mail.ErrNoMail)
		return u, false
	}
	return u, ok
}

func (s *Server) handleReadInbox(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireInbox(w, r)
	if !ok {
		return
	}
	m, err := s.inbox.Read(r.Context(), u.Email, r.PathValue("id"))
	if err != nil {
		s.writeInboxError(w, err)
		return
	}
	s.audit(r.Context(), store.AuditEvent{UserID: &u.ID, ActorType: "user", Action: "inbox.read", ResourceType: "mail", ResourceID: m.ID})
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteInbox(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireInbox(w, r)
	if !ok {
		return
	}
	if err := s.inbox.Delete(r.Context(), u.Email, r.PathValue("id")); err != nil {
		s.writeInboxError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
