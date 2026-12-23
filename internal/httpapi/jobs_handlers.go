package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/jobrunner"
	"github.com/eminentai/eminentai-local/internal/jobs"
	"github.com/eminentai/eminentai-local/internal/store"
)

const maxJobImport = 5 << 20

// WithJobs enables the job search. It needs persistence.
func (s *Server) WithJobs(r *jobrunner.Runner) *Server {
	s.jobs = r
	return s
}

func (s *Server) requireJobs(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.requireUser(w, r)
	if ok && s.jobs == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the job search is not available here"})
		return u, false
	}
	return u, ok
}

func (s *Server) auditJobs(ctx context.Context, u store.User, action string) {
	s.audit(ctx, store.AuditEvent{UserID: &u.ID, ActorType: "user", Action: action, ResourceType: "jobs"})
}

// writeJobs answers with everything that the page needs. The key itself is never part of it.
func (s *Server) writeJobs(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := s.db.GetJobProfile(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "load jobs")
		return
	}
	runs, err := s.db.ListJobRuns(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err, "", "list job runs")
		return
	}
	out := map[string]any{
		"search": p.Search, "schedule": p.Schedule, "mail_digest": p.MailDigest, "can_mail": s.jobs.CanMail(),
		"has_key": len(p.KeyCipher) > 0, "can_keep_key": s.jobs.CanKeepKey(), "cv": nil, "next_run": nil, "runs": runs,
	}
	if p.CVID != nil {
		out["cv"] = map[string]any{"id": p.CVID, "name": p.CVName}
	}
	if next, ok := p.Schedule.Next(time.Now()); ok {
		out["next_run"] = next
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetJobs(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.requireJobs(w, r); ok {
		s.writeJobs(w, r, u)
	}
}

func (s *Server) handlePutJobSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
	if !ok {
		return
	}
	var req struct {
		Search     jobs.Search   `json:"search"`
		Schedule   jobs.Schedule `json:"schedule"`
		MailDigest bool          `json:"mail_digest"`
	}
	if !decodeBody(w, r, 64<<10, &req) {
		return
	}
	err := req.Search.Clean()
	if err == nil {
		err = req.Schedule.Check()
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.db.SaveJobProfile(r.Context(), u.ID, req.Search, req.Schedule, req.MailDigest && s.jobs.CanMail()); err != nil {
		s.writeStoreError(w, err, "", "save jobs")
		return
	}
	s.writeJobs(w, r, u)
}

func (s *Server) handlePutJobKey(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
	if !ok {
		return
	}
	if !s.jobs.CanKeepKey() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "a key needs secrets/data_key, which encrypts it: run host/install.sh"})
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if !decodeBody(w, r, 4096, &req) {
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	if req.Key == "" || len(req.Key) > 200 || strings.ContainsFunc(req.Key, func(c rune) bool { return c > unicode.MaxASCII || !unicode.IsGraphic(c) || c == ' ' }) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that does not look like a key"})
		return
	}
	s.saveJobKey(w, r, u, req.Key, "jobs.key_save")
}

func (s *Server) handleDeleteJobKey(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.requireJobs(w, r); ok {
		s.saveJobKey(w, r, u, "", "jobs.key_remove")
	}
}

func (s *Server) saveJobKey(w http.ResponseWriter, r *http.Request, u store.User, key, action string) {
	if err := s.jobs.SaveKey(r.Context(), u.ID, key); err != nil {
		s.writeStoreError(w, err, "", "save job key")
		return
	}
	s.auditJobs(r.Context(), u, action)
	writeJSON(w, http.StatusOK, map[string]bool{"has_key": key != ""})
}

// handlePutCV keeps the text of a CV. Its words are compared with the jobs, and no model sees them.
func (s *Server) handlePutCV(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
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
		Name string `json:"name"`
		Data string `json:"data"` // base64
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
	if !decodeBody(w, r, docs.MaxFileBytes*4/3+4096, &req) {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "data must be base64"})
		return
	}
	mediaType, text, _, status, err := s.readDocument(r.Context(), raw)
	if err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	cv, err := s.db.SaveCV(r.Context(), u.ID, cleanFileName(req.Name), mediaType, text)
	if err != nil {
		s.writeStoreError(w, err, "", "store cv")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": cv.ID, "name": cv.Name})
}

func (s *Server) handleStartJobRun(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
	if !ok || !s.allowRate(w, r, "jobs:"+u.ID.String(), 6) {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	// A phone that goes to sleep must not end the search half way.
	run, err := s.jobs.Run(context.WithoutCancel(r.Context()), u.ID)
	switch {
	case errors.Is(err, store.ErrRunning), errors.Is(err, jobrunner.ErrNoSource), errors.Is(err, jobrunner.ErrNoWords):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		s.writeStoreError(w, err, "", "search for jobs")
	default:
		writeJSON(w, http.StatusOK, run)
	}
}

func (s *Server) loadJobRun(w http.ResponseWriter, r *http.Request) (store.JobRun, []jobs.Result, bool) {
	u, ok := s.requireJobs(w, r)
	if !ok {
		return store.JobRun{}, nil, false
	}
	id, ok := parseUUIDPath(w, r, "id", "job")
	if !ok {
		return store.JobRun{}, nil, false
	}
	run, results, err := s.db.GetJobRun(r.Context(), u.ID, id)
	if err != nil {
		s.writeStoreError(w, err, "search not found", "load job run")
		return run, nil, false
	}
	return run, results, true
}

func (s *Server) handleGetJobRun(w http.ResponseWriter, r *http.Request) {
	if run, results, ok := s.loadJobRun(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"run": run, "results": results})
	}
}

// handleJobReport returns a search as a Markdown file.
func (s *Server) handleJobReport(w http.ResponseWriter, r *http.Request) {
	run, results, ok := s.loadJobRun(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="jobs-`+run.StartedAt.UTC().Format(time.DateOnly)+`.md"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, jobs.Report(run.StartedAt, run.Sources, results, run.Rejected))
}

// handleImportJobs takes a JSON file with jobs from anywhere. The body is the file.
func (s *Server) handleImportJobs(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
	if !ok || !s.allowRate(w, r, "upload:"+u.ID.String(), 30) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJobImport))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "a file with jobs can have up to 5 MB"})
		return
	}
	list, skipped, replace, err := jobs.ParseImport(raw, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.db.ImportJobs(r.Context(), u.ID, list, replace); err != nil {
		s.writeStoreError(w, err, "", "import jobs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": len(list), "skipped": skipped, "replaced": replace})
}

func (s *Server) handlePatchJob(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireJobs(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "job")
	if !ok {
		return
	}
	var req struct {
		State string `json:"state"`
	}
	if !decodeBody(w, r, 1024, &req) {
		return
	}
	switch req.State {
	case "new", "saved", "applied", "hidden":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "state must be new, saved, applied or hidden"})
		return
	}
	if err := s.db.SetJobState(r.Context(), u.ID, id, req.State); err != nil {
		s.writeStoreError(w, err, "job not found", "mark job")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "state": req.State})
}
