// Package jobrunner runs job searches: when a person asks for one, and once a day when it is time.
package jobrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/jobs"
	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	runLimit   = 2 * time.Minute // shorter than the time after which the store gives a run up
	workLease  = 5 * time.Minute
	workKind   = "job_search"
	mostTries  = 3
	maxResults = 200
	noteBody   = 1000 // characters that a note in Dot can have
)

// What a person has to do before a search makes sense.
var (
	ErrNoSource = errors.New("add your Reed key or import jobs first")
	ErrNoWords  = errors.New("add a job title or a skill to search for, and save it")
)

// Board finds postings with the key of a person.
type Board interface {
	Find(ctx context.Context, key string, s jobs.Search) ([]jobs.Posting, error)
}

// Mailer sends a digest.
type Mailer interface {
	SendText(ctx context.Context, to, subject, text string) error
}

// Runner searches for all accounts.
type Runner struct {
	db     *store.DB
	reed   Board
	vault  *crypto.Vault // nil without a data key, which means without a job board
	mailer Mailer        // nil when no mail server is set
	page   string        // address of the page with the results
	log    *slog.Logger
	now    func() time.Time
}

// New returns a runner. vault and mailer may be nil.
func New(db *store.DB, reed Board, vault *crypto.Vault, mailer Mailer, page string, log *slog.Logger) *Runner {
	return &Runner{db: db, reed: reed, vault: vault, mailer: mailer, page: page, log: log, now: time.Now}
}

// CanMail reports whether digests can be sent.
func (r *Runner) CanMail() bool { return r.mailer != nil }

// CanKeepKey reports whether a key can be stored.
func (r *Runner) CanKeepKey() bool { return r.vault != nil }

func keyAAD(userID uuid.UUID) []byte { return []byte("jobs-reed:" + userID.String()) }

// SaveKey encrypts and stores the Reed key of a person. An empty one removes it.
func (r *Runner) SaveKey(ctx context.Context, userID uuid.UUID, key string) error {
	if key == "" {
		return r.db.SaveJobKey(ctx, userID, nil, nil)
	}
	nonce, sealed, err := r.vault.Encrypt([]byte(key), keyAAD(userID))
	if err != nil {
		return err
	}
	return r.db.SaveJobKey(ctx, userID, nonce, sealed)
}

// temporary is an error of a board that a later try may not have.
type temporary struct{ error }

// search asks the boards of a person. The status says what became of them.
func (r *Runner) search(ctx context.Context, p store.JobProfile) ([]jobs.Posting, jobs.SourceStatus, error) {
	st := jobs.SourceStatus{Source: "reed", Status: "off", Note: "No key"}
	if len(p.KeyCipher) == 0 {
		return nil, st, nil
	}
	st.Status = "failed"
	if r.vault == nil {
		st.Note = "The key cannot be read without secrets/data_key"
		return nil, st, nil
	}
	key, err := r.vault.Decrypt(p.KeyNonce, p.KeyCipher, keyAAD(p.UserID))
	if err != nil {
		st.Note = "The key cannot be read any more: enter it again"
		return nil, st, nil
	}
	if len(p.Search.Titles)+len(p.Search.Skills) == 0 {
		st.Status, st.Note = "off", "Add a job title or a skill to search for"
		return nil, st, nil
	}
	found, err := r.reed.Find(ctx, string(key), p.Search)
	if err != nil {
		st.Note = err.Error()
		if !errors.Is(err, jobs.ErrKey) {
			return nil, st, temporary{err}
		}
		return nil, st, nil
	}
	st.Status, st.Note, st.Found = "ok", "", len(found)
	return found, st, nil
}

func (r *Runner) canSearch(ctx context.Context, p store.JobProfile) error {
	hasKey, hasWords := len(p.KeyCipher) > 0, len(p.Search.Titles)+len(p.Search.Skills) > 0
	if hasKey && hasWords {
		return nil
	}
	if imported, err := r.db.HasImportedJobs(ctx, p.UserID); err != nil || imported {
		return err
	}
	if hasKey {
		return ErrNoWords
	}
	return ErrNoSource
}

// Run searches now for a person who asked for it.
func (r *Runner) Run(ctx context.Context, userID uuid.UUID) (store.JobRun, error) {
	run, _, _, err := r.run(ctx, userID, "", true)
	return run, err
}

// run does one search. An occurrence that is not the last try gives up on a temporary error, and is tried again.
func (r *Runner) run(ctx context.Context, userID uuid.UUID, day string, last bool) (run store.JobRun, results []jobs.Result, p store.JobProfile, err error) {
	ctx, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	if p, err = r.db.GetJobProfile(ctx, userID); err != nil {
		return run, nil, p, err
	}
	if day == "" { // said before a run exists, which would only stand in the list as an empty one
		if err = r.canSearch(ctx, p); err != nil {
			return run, nil, p, err
		}
	}
	if run, err = r.db.StartJobRun(ctx, userID, day); err != nil {
		return run, nil, p, err
	}
	// Whatever goes wrong from here on, the run must not look as if it were still going on.
	defer func() {
		if err != nil {
			endCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			run.Status, run.Matched, run.Recommended, run.Fresh, run.Mail = "failed", 0, 0, 0, "none"
			_ = r.db.FinishJobRun(endCtx, userID, run, nil, nil)
		}
	}()

	found, status, searchErr := r.search(ctx, p)
	run.Sources = []jobs.SourceStatus{status}
	if searchErr != nil && !last {
		return run, nil, p, searchErr
	}
	list, err := r.db.JobCandidates(ctx, userID, found)
	if err != nil {
		return run, nil, p, err
	}
	imported := 0
	for _, item := range list {
		if item.Posting.Source == "import" {
			imported++
		}
	}
	if imported > 0 {
		run.Sources = append(run.Sources, jobs.SourceStatus{Source: "import", Status: "ok", Found: imported})
	}
	run.Rejected = map[string]int{}
	results = r.pick(p, list, run.Rejected)
	run.Matched = len(results)
	for _, item := range results {
		if item.Recommended {
			run.Recommended++
			if item.New {
				run.Fresh++
			}
		}
	}
	results = results[:min(len(results), maxResults)]
	run.Status, run.Mail = "done", "none"
	if status.Status == "failed" && imported == 0 {
		run.Status = "failed"
	}
	var note *store.JobNote
	if day != "" { // nobody is looking at the page
		note = noteFor(run, status, results)
		if p.MailDigest && run.Fresh > 0 && r.mailer != nil {
			run.Mail = "pending"
		}
	}
	if err = r.db.FinishJobRun(ctx, userID, run, results, note); err != nil {
		return run, nil, p, err
	}
	now := r.now()
	run.FinishedAt = &now
	return run, results, p, nil
}

// pick leaves out what does not fit and puts the best first.
func (r *Runner) pick(p store.JobProfile, list []jobs.Result, rejected map[string]int) []jobs.Result {
	cv, now := jobs.Keywords(p.CVText), r.now()
	out := []jobs.Result{}
	seen := map[string]int{} // the same job from two sources
	for _, item := range list {
		reason := p.Search.Reject(item.Posting, now)
		if item.State == "hidden" {
			reason = "hidden by you"
		}
		if reason != "" {
			rejected[reason]++
			continue
		}
		item.Match = p.Search.Score(item.Posting, cv)
		if key := strings.ToLower(item.Posting.Title + "\n" + item.Posting.Company + "\n" + item.Posting.Location); item.Posting.Company != "" {
			if _, twice := seen[key]; twice {
				rejected["listed twice"]++
				continue
			}
			seen[key] = 1
		}
		out = append(out, item)
	}
	jobs.Sort(out)
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func newJobs(n int) string { return plural(n, "new job fits you", "new jobs fit you") }

// noteFor writes the note in Dot. A day without anything new stays quiet, and one that failed does not.
func noteFor(run store.JobRun, status jobs.SourceStatus, results []jobs.Result) *store.JobNote {
	switch {
	case run.Fresh > 0:
		body := []rune(jobs.Digest(results, 5))
		if len(body) > noteBody {
			body = append(body[:noteBody-1], '…')
		}
		return &store.JobNote{Title: newJobs(run.Fresh), Body: string(body)}
	case status.Status == "failed":
		return &store.JobNote{Title: "The job search did not work", Body: status.Note + "."}
	}
	return nil
}

// Loop runs the planned searches until ctx ends.
func (r *Runner) Loop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type work struct {
	User uuid.UUID `json:"user"`
	Day  string    `json:"day"`
}

// Tick plans what is due and does all work that is ready.
func (r *Runner) Tick(ctx context.Context) {
	if err := r.plan(ctx); err != nil && ctx.Err() == nil {
		r.log.Error("job_schedule_failed", "error", err)
	}
	for ctx.Err() == nil {
		item, err := r.db.ClaimWork(ctx, workLease)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				r.log.Error("job_schedule_failed", "error", err)
			}
			return
		}
		r.do(ctx, item)
	}
}

// plan makes one work item for the newest run that is due. Its key names the day, so a second gateway or a restart
// adds nothing. Days that nobody can catch up on any more are recorded as skipped.
func (r *Runner) plan(ctx context.Context) error {
	profiles, err := r.db.ScheduledJobProfiles(ctx)
	if err != nil {
		return err
	}
	now := r.now()
	for _, p := range profiles {
		due := p.Schedule.Past(now, p.Since)
		if len(due) > 0 && now.Sub(due[0].At) <= jobs.CatchUp {
			if err := r.db.EnqueueWork(ctx, "jobs:"+p.UserID.String()+":"+due[0].Day, workKind, work{User: p.UserID, Day: due[0].Day}); err != nil {
				return err
			}
			due = due[1:]
		}
		if len(due) > 0 {
			if err := r.db.SkipJobRuns(ctx, p.UserID, due); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) do(ctx context.Context, item store.WorkItem) {
	var w work
	if item.Kind != workKind || json.Unmarshal(item.PayloadJSON, &w) != nil {
		r.log.Error("work_unknown", "kind", item.Kind)
		_ = r.db.CompleteWork(ctx, item.ID, item.FencingVersion)
		return
	}
	run, results, p, err := r.run(ctx, w.User, w.Day, item.Attempts >= mostTries)
	switch {
	case errors.Is(err, store.ErrNotFound): // the account is gone
	case errors.Is(err, store.ErrDuplicate): // an earlier try ended after the search and before the mail
		if run.Mail == "pending" {
			if p, err = r.db.GetJobProfile(ctx, w.User); err == nil {
				_, results, err = r.db.GetJobRun(ctx, w.User, run.ID)
			}
			if err != nil {
				r.retry(ctx, item, err)
				return
			}
		}
	case err != nil:
		r.retry(ctx, item, err)
		return
	}
	if run.Mail == "pending" {
		r.mail(ctx, run, results, p)
	}
	if err := r.db.CompleteWork(ctx, item.ID, item.FencingVersion); err != nil && ctx.Err() == nil {
		r.log.Error("job_schedule_failed", "error", err)
	}
}

func (r *Runner) retry(ctx context.Context, item store.WorkItem, err error) {
	if ctx.Err() != nil {
		return // the gateway stops: the lease ends, and the next start does it
	}
	r.log.Warn("job_search_failed", "attempt", item.Attempts, "error", err)
	if err := r.db.RetryWork(ctx, item.ID, item.FencingVersion, time.Duration(item.Attempts)*5*time.Minute, "search failed"); err != nil {
		r.log.Error("job_schedule_failed", "error", err)
	}
}

// mail sends the digest at most once: the run is marked before, so a crash in between leaves an unknown result and
// not a second mail. It goes only to the address of the account.
func (r *Runner) mail(ctx context.Context, run store.JobRun, results []jobs.Result, p store.JobProfile) {
	if r.mailer == nil {
		return
	}
	mine, err := r.db.SetJobMail(ctx, run.ID, "pending", "sending")
	if err != nil || !mine {
		return
	}
	text := newJobs(run.Fresh) + ":\n\n" + jobs.Digest(results, 20) + "\n\nAll results: " + r.page + "\n\nYou get this mail because you switched it on in EminentAI Local, under Jobs.\n"
	state := "sent"
	if err := r.mailer.SendText(ctx, p.Email, newJobs(run.Fresh), text); err != nil {
		state = "failed"
		r.log.Error("job_digest_mail_failed", "error", redactAddress(err, p.Email))
	}
	endCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = r.db.SetJobMail(endCtx, run.ID, "sending", state)
}

// redactAddress takes the address out of an error, because a mail server often repeats it.
func redactAddress(err error, address string) string {
	return strings.ReplaceAll(err.Error(), address, "[address]")
}
