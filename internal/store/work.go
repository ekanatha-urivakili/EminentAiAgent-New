package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// WorkItem represents a durable PostgreSQL background task with fencing version.
type WorkItem struct {
	ID             uuid.UUID       `json:"id"`
	WorkKey        string          `json:"work_key"`
	Kind           string          `json:"kind"`
	PayloadJSON    json.RawMessage `json:"payload_json"`
	Status         string          `json:"status"`
	FencingVersion int64           `json:"fencing_version"`
	Attempts       int             `json:"attempts"`
}

// EnqueueWork idempotently inserts a durable work item keyed by workKey.
func (d *DB) EnqueueWork(ctx context.Context, workKey, kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal work payload: %w", err)
	}
	_, err = d.Pool.Exec(ctx, `
		INSERT INTO work_items (id, work_key, kind, payload_json, status)
		VALUES ($1, $2, $3, $4, 'pending')
		ON CONFLICT (work_key) DO NOTHING
	`, newUUIDv7(), workKey, kind, raw)
	if err != nil {
		return fmt.Errorf("enqueue work: %w", err)
	}
	return nil
}

// ClaimWork claims one ready or lease-expired work item using FOR UPDATE SKIP LOCKED
// and increments its fencing_version so stale workers can never overwrite completion.
func (d *DB) ClaimWork(ctx context.Context, leaseDuration time.Duration) (WorkItem, error) {
	if leaseDuration <= 0 {
		leaseDuration = 2 * time.Minute
	}
	// Items whose final attempt crashed or timed out are retired instead of being retried forever.
	if _, err := d.Pool.Exec(ctx, `
		UPDATE work_items
		   SET status = 'dead', lease_expires_at = NULL, updated_at = now(),
		       last_error = COALESCE(last_error, 'max attempts exhausted')
		 WHERE attempts >= max_attempts
		   AND (status = 'pending' OR (status = 'leased' AND lease_expires_at <= now()))
	`); err != nil {
		return WorkItem{}, fmt.Errorf("retire exhausted work: %w", err)
	}

	var item WorkItem
	err := d.Pool.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id
			  FROM work_items
			 WHERE attempts < max_attempts
			   AND ((status = 'pending' AND next_attempt_at <= now())
			     OR (status = 'leased' AND lease_expires_at <= now()))
			 ORDER BY next_attempt_at ASC
			 FOR UPDATE SKIP LOCKED
			 LIMIT 1
		)
		UPDATE work_items w
		   SET status = 'leased',
		       fencing_version = w.fencing_version + 1,
		       attempts = w.attempts + 1,
		       lease_expires_at = now() + ($1 * interval '1 millisecond'),
		       updated_at = now()
		  FROM candidate c
		 WHERE w.id = c.id
		 RETURNING w.id, w.work_key, w.kind, w.payload_json, w.status, w.fencing_version, w.attempts
	`, leaseDuration.Milliseconds()).Scan(
		&item.ID, &item.WorkKey, &item.Kind, &item.PayloadJSON, &item.Status, &item.FencingVersion, &item.Attempts,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkItem{}, ErrNotFound
	}
	if err != nil {
		return WorkItem{}, fmt.Errorf("claim work: %w", err)
	}
	return item, nil
}

// CompleteWork marks a claimed work item completed only if the fencing_version still matches.
func (d *DB) CompleteWork(ctx context.Context, id uuid.UUID, fencingVersion int64) error {
	tag, err := d.Pool.Exec(ctx, `
		UPDATE work_items
		   SET status = 'completed', lease_expires_at = NULL, updated_at = now()
		 WHERE id = $1 AND fencing_version = $2 AND status = 'leased'
	`, id, fencingVersion)
	if err != nil {
		return fmt.Errorf("complete work: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrRevisionConflict
	}
	return nil
}

// RetryWork gives a claimed item back, to be tried again later. After its last attempt ClaimWork retires it.
func (d *DB) RetryWork(ctx context.Context, id uuid.UUID, fencingVersion int64, after time.Duration, reason string) error {
	_, err := d.Pool.Exec(ctx, `
		UPDATE work_items
		   SET status = 'pending', lease_expires_at = NULL, updated_at = now(), last_error = $4,
		       next_attempt_at = now() + ($3 * interval '1 millisecond')
		 WHERE id = $1 AND fencing_version = $2 AND status = 'leased'
	`, id, fencingVersion, after.Milliseconds(), reason)
	if err != nil {
		return fmt.Errorf("retry work: %w", err)
	}
	return nil
}
