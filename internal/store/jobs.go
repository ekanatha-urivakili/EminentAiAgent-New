package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eminentai/eminentai-local/internal/jobs"
)

const (
	keptJobRuns     = 30
	keptListingDays = 60
	maxImportedJobs = 3000 // stored for one account
	// jobRunLimit is when a run that never ended counts as lost, for example because the gateway stopped.
	jobRunLimit = "3 minutes"
)

// ErrRunning means that a search of this account is under way.
var ErrRunning = errors.New("a search is running already")

// orErr is wrapErr for an error that may be nil.
func orErr(op string, err error) error {
	if err == nil {
		return nil
	}
	return wrapErr(op, err)
}

// JobProfile is what an account looks for. The key stays encrypted here.
type JobProfile struct {
	UserID              uuid.UUID
	Email               string
	Search              jobs.Search
	Schedule            jobs.Schedule
	Since               time.Time // of the schedule
	MailDigest          bool
	CVID                *uuid.UUID
	CVName, CVText      string
	KeyNonce, KeyCipher []byte
}

const jobProfileSelect = `
	SELECT u.id, u.email, p.search_json, COALESCE(p.scheduled, false), COALESCE(p.run_at, '10:00'), COALESCE(p.time_zone, 'Europe/London'),
	       COALESCE(p.scheduled_since, now()), COALESCE(p.mail_digest, false), f.id, COALESCE(f.original_name, ''),
	       COALESCE(f.text_extract, ''), p.key_nonce, p.key_cipher
	  FROM users u LEFT JOIN job_profiles p ON p.user_id = u.id
	  LEFT JOIN files f ON f.id = p.cv_file_id AND f.user_id = u.id `

func scanJobProfile(row pgx.Row) (JobProfile, error) {
	p := JobProfile{Search: jobs.DefaultSearch()}
	var raw []byte
	err := row.Scan(&p.UserID, &p.Email, &raw, &p.Schedule.Enabled, &p.Schedule.Time, &p.Schedule.Zone, &p.Since, &p.MailDigest,
		&p.CVID, &p.CVName, &p.CVText, &p.KeyNonce, &p.KeyCipher)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &p.Search)
	}
	if err != nil {
		return p, fmt.Errorf("load job profile: %w", err)
	}
	return p, nil
}

// GetJobProfile returns the profile, or the defaults for an account that has none yet.
func (d *DB) GetJobProfile(ctx context.Context, userID uuid.UUID) (JobProfile, error) {
	return scanJobProfile(d.Pool.QueryRow(ctx, jobProfileSelect+`WHERE u.id = $1`, userID))
}

// ScheduledJobProfiles returns the accounts whose search runs every day.
func (d *DB) ScheduledJobProfiles(ctx context.Context) ([]JobProfile, error) {
	rows, err := d.Pool.Query(ctx, jobProfileSelect+`WHERE p.scheduled`)
	if err != nil {
		return nil, fmt.Errorf("list scheduled jobs: %w", err)
	}
	defer rows.Close()
	var out []JobProfile
	for rows.Next() {
		p, err := scanJobProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveJobProfile stores the search and its schedule. The CV and the key have calls of their own.
func (d *DB) SaveJobProfile(ctx context.Context, userID uuid.UUID, s jobs.Search, sched jobs.Schedule, mailDigest bool) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = d.Pool.Exec(ctx, `
		INSERT INTO job_profiles AS p (user_id, search_json, scheduled, run_at, time_zone, mail_digest) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET search_json = EXCLUDED.search_json, scheduled = EXCLUDED.scheduled, run_at = EXCLUDED.run_at,
		   time_zone = EXCLUDED.time_zone, mail_digest = EXCLUDED.mail_digest, updated_at = now(),
		   scheduled_since = CASE WHEN (p.scheduled, p.run_at, p.time_zone) IS DISTINCT FROM (EXCLUDED.scheduled, EXCLUDED.run_at, EXCLUDED.time_zone)
		                          THEN now() ELSE p.scheduled_since END
	`, userID, raw, sched.Enabled, sched.Time, sched.Zone, mailDigest)
	return orErr("save job profile", err)
}

// SaveJobKey stores the encrypted key of the job board. Without a key it is forgotten.
func (d *DB) SaveJobKey(ctx context.Context, userID uuid.UUID, nonce, ciphertext []byte) error {
	raw, _ := json.Marshal(jobs.DefaultSearch())
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO job_profiles (user_id, search_json, key_nonce, key_cipher) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET key_nonce = EXCLUDED.key_nonce, key_cipher = EXCLUDED.key_cipher, updated_at = now()
	`, userID, raw, nonce, ciphertext)
	return orErr("save job key", err)
}

// SaveCV replaces the CV of an account.
func (d *DB) SaveCV(ctx context.Context, userID uuid.UUID, name, mediaType, text string) (SpaceFile, error) {
	sf := SpaceFile{ID: newUUIDv7(), Kind: "cv", Name: name, MediaType: mediaType, Bytes: int64(len(text))}
	sum := sha256.Sum256([]byte(text))
	search, _ := json.Marshal(jobs.DefaultSearch())
	err := d.tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO files (id, user_id, kind, sha256, storage_key, media_type, original_name, bytes, text_extract)
			VALUES ($1, $2, 'cv', $3, $4, $5, $6, $7, $8) RETURNING created_at
		`, sf.ID, userID, sum[:], "cv:"+sf.ID.String(), mediaType, name, sf.Bytes, text).Scan(&sf.CreatedAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO job_profiles (user_id, search_json, cv_file_id) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET cv_file_id = EXCLUDED.cv_file_id, updated_at = now()
		`, userID, search, sf.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM files WHERE user_id = $1 AND kind = 'cv' AND id <> $2`, userID, sf.ID)
		return err
	})
	return sf, orErr("save cv", err)
}

func saveListings(ctx context.Context, tx pgx.Tx, userID uuid.UUID, list []jobs.Posting) error {
	batch := &pgx.Batch{}
	for _, p := range list {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		batch.Queue(`
			INSERT INTO job_listings (id, user_id, source, external_id, posting_json) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (user_id, source, external_id) DO UPDATE SET posting_json = EXCLUDED.posting_json, last_seen = now()
		`, newUUIDv7(), userID, p.Source, p.ExternalID, raw)
	}
	return tx.SendBatch(ctx, batch).Close()
}

// ImportJobs adds postings that a person brought. With replace, earlier imports go, except saved and applied ones.
func (d *DB) ImportJobs(ctx context.Context, userID uuid.UUID, list []jobs.Posting, replace bool) error {
	err := d.tx(ctx, func(tx pgx.Tx) error {
		if replace {
			if _, err := tx.Exec(ctx, `DELETE FROM job_listings WHERE user_id = $1 AND source = 'import' AND state NOT IN ('saved','applied')`, userID); err != nil {
				return err
			}
		}
		if err := saveListings(ctx, tx, userID, list); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			DELETE FROM job_listings WHERE id IN (
				SELECT id FROM job_listings WHERE user_id = $1 AND source = 'import' AND state NOT IN ('saved','applied')
				 ORDER BY last_seen DESC, id DESC OFFSET $2)
		`, userID, maxImportedJobs)
		return err
	})
	return orErr("import jobs", err)
}

// HasImportedJobs reports whether there is anything to search without a job board.
func (d *DB) HasImportedJobs(ctx context.Context, userID uuid.UUID) (found bool, err error) {
	err = d.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM job_listings WHERE user_id = $1 AND source = 'import')`, userID).Scan(&found)
	return found, orErr("look for imported jobs", err)
}

// JobRun is one search with its counts.
type JobRun struct {
	ID          uuid.UUID           `json:"id"`
	Day         *string             `json:"day"` // of a planned run
	Status      string              `json:"status"`
	Sources     []jobs.SourceStatus `json:"sources"`
	Rejected    map[string]int      `json:"rejected"`
	Matched     int                 `json:"matched"`
	Recommended int                 `json:"recommended"`
	Fresh       int                 `json:"fresh"`
	Mail        string              `json:"mail"`
	StartedAt   time.Time           `json:"started_at"`
	FinishedAt  *time.Time          `json:"finished_at"`
}

const jobRunColumns = `id, occurrence::text, status, sources_json, rejected_json, matched, recommended, fresh, mail_status, started_at, finished_at`

func scanJobRun(row pgx.Row) (JobRun, error) {
	var r JobRun
	err := row.Scan(&r.ID, &r.Day, &r.Status, &r.Sources, &r.Rejected, &r.Matched, &r.Recommended, &r.Fresh, &r.Mail, &r.StartedAt, &r.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, fmt.Errorf("load job run: %w", err)
	}
	return r, nil
}

// StartJobRun begins a search. day is empty for one that a person started. A planned day that is done already
// returns its run and ErrDuplicate, so that a retry can finish what comes after the search.
func (d *DB) StartJobRun(ctx context.Context, userID uuid.UUID, day string) (JobRun, error) {
	if _, err := d.Pool.Exec(ctx, `
		UPDATE job_runs SET status = 'failed', finished_at = now()
		 WHERE user_id = $1 AND status = 'running' AND (started_at < now() - interval '`+jobRunLimit+`' OR occurrence = NULLIF($2, '')::date)
	`, userID, day); err != nil {
		return JobRun{}, fmt.Errorf("close lost job runs: %w", err)
	}
	run, err := scanJobRun(d.Pool.QueryRow(ctx, `
		INSERT INTO job_runs AS r (id, user_id, occurrence, status) VALUES ($1, $2, NULLIF($3, '')::date, 'running')
		ON CONFLICT (user_id, occurrence) DO UPDATE SET status = 'running', started_at = now(), finished_at = NULL
		      WHERE r.status IN ('failed','skipped')
		RETURNING `+jobRunColumns, newUUIDv7(), userID, day))
	if errors.Is(err, ErrNotFound) {
		if run, err = scanJobRun(d.Pool.QueryRow(ctx, `SELECT `+jobRunColumns+` FROM job_runs WHERE user_id = $1 AND occurrence = $2::date`, userID, day)); err == nil {
			err = ErrDuplicate
		}
		return run, err
	}
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return JobRun{}, ErrRunning
	}
	return run, err
}

// SkipJobRuns records planned days that nobody ran, so that the page can show them.
func (d *DB) SkipJobRuns(ctx context.Context, userID uuid.UUID, days []jobs.Occurrence) error {
	batch := &pgx.Batch{}
	for _, o := range days {
		batch.Queue(`
			INSERT INTO job_runs (id, user_id, occurrence, status, started_at, finished_at) VALUES ($1, $2, $3::text::date, 'skipped', $4, $4)
			ON CONFLICT (user_id, occurrence) DO NOTHING`, newUUIDv7(), userID, o.Day, o.At)
	}
	return orErr("skip job runs", d.Pool.SendBatch(ctx, batch).Close())
}

// JobCandidates stores what the boards returned and gives back everything that a run looks at: those postings, and
// the ones that the person imported. New ones were in no earlier result.
func (d *DB) JobCandidates(ctx context.Context, userID uuid.UUID, found []jobs.Posting) (list []jobs.Result, err error) {
	err = d.tx(ctx, func(tx pgx.Tx) error {
		if err := saveListings(ctx, tx, userID, found); err != nil {
			return err
		}
		fresh := make([]string, 0, len(found))
		for _, p := range found {
			fresh = append(fresh, p.ExternalID)
		}
		rows, err := tx.Query(ctx, `
			SELECT l.id, l.state, l.posting_json, NOT EXISTS (SELECT 1 FROM job_results r WHERE r.listing_id = l.id)
			  FROM job_listings l
			 WHERE l.user_id = $1 AND (l.source = 'import' OR (l.source = 'reed' AND l.external_id = ANY($2)))
		`, userID, fresh)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r jobs.Result
			var id uuid.UUID
			if err := rows.Scan(&id, &r.State, &r.Posting, &r.New); err != nil {
				return err
			}
			r.ListingID = id.String()
			list = append(list, r)
		}
		return rows.Err()
	})
	return list, orErr("load jobs", err)
}

// JobNote is the note in Dot about a run. It is written together with the results, so there is never a second one.
type JobNote struct{ Title, Body string }

// FinishJobRun stores the results and removes what is too old to matter.
func (d *DB) FinishJobRun(ctx context.Context, userID uuid.UUID, run JobRun, results []jobs.Result, note *JobNote) error {
	if run.Sources == nil {
		run.Sources = []jobs.SourceStatus{}
	}
	if run.Rejected == nil {
		run.Rejected = map[string]int{}
	}
	err := d.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE job_runs SET status = $3, sources_json = $4, rejected_json = $5, matched = $6, recommended = $7, fresh = $8, mail_status = $9, finished_at = now()
			 WHERE id = $1 AND user_id = $2 AND status = 'running'
		`, run.ID, userID, run.Status, run.Sources, run.Rejected, run.Matched, run.Recommended, run.Fresh, run.Mail)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrRevisionConflict // it took too long, and another one replaced it
		}
		batch := &pgx.Batch{}
		batch.Queue(`DELETE FROM job_results WHERE run_id = $1`, run.ID) // of an earlier try of the same day
		for _, r := range results {
			batch.Queue(`INSERT INTO job_results (run_id, listing_id, is_new, match_json, score) SELECT $1, id, $3, $4, $5 FROM job_listings WHERE id = $2::text::uuid`,
				run.ID, r.ListingID, r.New, r.Match, r.Score)
		}
		if note != nil {
			batch.Queue(`INSERT INTO notifications (id, user_id, title, body, kind, resource_type, resource_id) VALUES ($1, $2, $3, $4, 'info', 'jobs', $5)`,
				newUUIDv7(), userID, note.Title, note.Body, run.ID.String())
		}
		batch.Queue(`DELETE FROM job_runs WHERE id IN (SELECT id FROM job_runs WHERE user_id = $1 AND status <> 'running' ORDER BY started_at DESC OFFSET $2)`, userID, keptJobRuns)
		batch.Queue(`DELETE FROM job_listings WHERE user_id = $1 AND state NOT IN ('saved','applied') AND last_seen < now() - make_interval(days => $2)`, userID, keptListingDays)
		return tx.SendBatch(ctx, batch).Close()
	})
	return orErr("finish job run", err)
}

// SetJobMail records the way of the digest by mail. It reports whether the run was in the state it had to be in.
func (d *DB) SetJobMail(ctx context.Context, runID uuid.UUID, from, to string) (bool, error) {
	tag, err := d.Pool.Exec(ctx, `UPDATE job_runs SET mail_status = $3 WHERE id = $1 AND mail_status = $2`, runID, from, to)
	return err == nil && tag.RowsAffected() == 1, orErr("record job mail", err)
}

// ListJobRuns returns the newest searches of an account.
func (d *DB) ListJobRuns(ctx context.Context, userID uuid.UUID) ([]JobRun, error) {
	rows, err := d.Pool.Query(ctx, `SELECT `+jobRunColumns+` FROM job_runs WHERE user_id = $1 ORDER BY started_at DESC LIMIT $2`, userID, keptJobRuns)
	if err != nil {
		return nil, fmt.Errorf("list job runs: %w", err)
	}
	defer rows.Close()
	out := []JobRun{}
	for rows.Next() {
		r, err := scanJobRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetJobRun returns a search with its results, the best first.
func (d *DB) GetJobRun(ctx context.Context, userID, runID uuid.UUID) (JobRun, []jobs.Result, error) {
	run, err := scanJobRun(d.Pool.QueryRow(ctx, `SELECT `+jobRunColumns+` FROM job_runs WHERE id = $1 AND user_id = $2`, runID, userID))
	if err != nil {
		return run, nil, err
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT l.id, l.state, r.is_new, l.posting_json, r.match_json
		  FROM job_results r JOIN job_listings l ON l.id = r.listing_id
		 WHERE r.run_id = $1 AND l.user_id = $2 ORDER BY r.score DESC, r.is_new DESC, l.last_seen DESC, l.id
	`, runID, userID)
	if err != nil {
		return run, nil, fmt.Errorf("list job results: %w", err)
	}
	defer rows.Close()
	out := []jobs.Result{}
	for rows.Next() {
		var r jobs.Result
		var id uuid.UUID
		if err := rows.Scan(&id, &r.State, &r.New, &r.Posting, &r.Match); err != nil {
			return run, nil, fmt.Errorf("scan job result: %w", err)
		}
		r.ListingID = id.String()
		out = append(out, r)
	}
	return run, out, rows.Err()
}

// SetJobState marks a posting as saved, applied, hidden or new.
func (d *DB) SetJobState(ctx context.Context, userID, listingID uuid.UUID, state string) error {
	tag, err := d.Pool.Exec(ctx, `UPDATE job_listings SET state = $3 WHERE id = $1 AND user_id = $2`, listingID, userID, state)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return orErr("mark job", err)
}
