package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GetSettings returns every stored preference document for the user, keyed by name.
func (d *DB) GetSettings(ctx context.Context, userID uuid.UUID) (map[string]json.RawMessage, error) {
	rows, err := d.Pool.Query(ctx, `SELECT key, value_json FROM settings WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("get settings: %w", err)
	}
	defer rows.Close()
	out := make(map[string]json.RawMessage)
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, fmt.Errorf("scan setting: %w", err)
		}
		out[key] = append(json.RawMessage(nil), raw...)
	}
	return out, rows.Err()
}

// PutSettings upserts each document in one transaction. Values must already be valid JSON.
func (d *DB) PutSettings(ctx context.Context, userID uuid.UUID, values map[string]json.RawMessage) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin put settings: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// A fixed order keeps two concurrent saves from locking the same rows in opposite order.
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if _, err := tx.Exec(ctx, `
			INSERT INTO settings (user_id, key, value_json)
			VALUES ($1, $2, $3::jsonb)
			ON CONFLICT (user_id, key)
			DO UPDATE SET value_json = EXCLUDED.value_json, revision = settings.revision + 1
		`, userID, key, string(values[key])); err != nil {
			return wrapErr("upsert setting "+key, err)
		}
	}
	return tx.Commit(ctx)
}

// GetConversation returns one owner-scoped conversation.
func (d *DB) GetConversation(ctx context.Context, userID, convID uuid.UUID) (Conversation, error) {
	c, err := scanConversation(d.Pool.QueryRow(ctx, `
		SELECT `+conversationColumns+` FROM conversations c WHERE c.id = $1 AND c.user_id = $2
	`, convID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("get conversation: %w", err)
	}
	return c, nil
}

// ConversationPatch holds the fields a client may change. Nil fields are left alone.
type ConversationPatch struct {
	Title          *string
	Archived       *bool
	Pinned         *bool
	ActiveBranchID *uuid.UUID // must be a branch of the same conversation
	ProjectID      *uuid.UUID // move conversation into a user-owned project
	ClearProject   bool       // remove conversation from any project
}

// UpdateConversation renames, archives, pins, moves to a project, or switches the active branch.
// Renames do not change updated_at, so the sidebar keeps its activity order.
func (d *DB) UpdateConversation(ctx context.Context, userID, convID uuid.UUID, p ConversationPatch) (Conversation, error) {
	c, err := scanConversation(d.Pool.QueryRow(ctx, `
		UPDATE conversations c SET
		       title            = COALESCE($3, c.title),
		       archived         = COALESCE($4, c.archived),
		       active_branch_id = COALESCE($5::uuid, c.active_branch_id),
		       pinned_at        = CASE WHEN $6::boolean IS NULL THEN c.pinned_at
		                               WHEN $6 THEN COALESCE(c.pinned_at, now()) END,
		       project_id       = CASE WHEN $8::boolean THEN NULL
		                               WHEN $7::uuid IS NOT NULL THEN $7::uuid
		                               ELSE c.project_id END
		 WHERE c.id = $1 AND c.user_id = $2
		   AND ($5::uuid IS NULL OR EXISTS (
		         SELECT 1 FROM branches b WHERE b.id = $5::uuid AND b.conversation_id = c.id))
		   AND ($7::uuid IS NULL OR EXISTS (
		         SELECT 1 FROM projects pr WHERE pr.id = $7::uuid AND pr.user_id = $2))
		RETURNING `+conversationColumns, convID, userID, p.Title, p.Archived, p.ActiveBranchID, p.Pinned, p.ProjectID, p.ClearProject))
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, wrapErr("update conversation", err)
	}
	return c, nil
}

// SetMessageFeedback records a like (1), a dislike (-1) or clears it (nil) on an assistant message.
func (d *DB) SetMessageFeedback(ctx context.Context, userID, messageID uuid.UUID, value *int16) error {
	tag, err := d.Pool.Exec(ctx, `
		UPDATE messages m SET feedback = $3
		  FROM conversations c
		 WHERE m.id = $1 AND m.role = 'assistant' AND m.conversation_id = c.id AND c.user_id = $2
	`, messageID, userID, value)
	if err != nil {
		return fmt.Errorf("set feedback: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Upload is an image stored for a chat turn.
type Upload struct {
	ID        uuid.UUID
	MediaType string
	Bytes     []byte
}

// CreateUpload stores image bytes for the owner and returns the new upload id.
func (d *DB) CreateUpload(ctx context.Context, userID uuid.UUID, mediaType string, data []byte) (uuid.UUID, error) {
	id := newUUIDv7()
	if _, err := d.Pool.Exec(ctx, `
		INSERT INTO uploads (id, user_id, media_type, bytes) VALUES ($1, $2, $3, $4)
	`, id, userID, mediaType, data); err != nil {
		return uuid.Nil, fmt.Errorf("create upload: %w", err)
	}
	return id, nil
}

// GetUpload returns an owner-scoped upload.
func (d *DB) GetUpload(ctx context.Context, userID, id uuid.UUID) (Upload, error) {
	var u Upload
	err := d.Pool.QueryRow(ctx, `
		SELECT id, media_type, bytes FROM uploads WHERE id = $1 AND user_id = $2
	`, id, userID).Scan(&u.ID, &u.MediaType, &u.Bytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrNotFound
	}
	if err != nil {
		return Upload{}, fmt.Errorf("get upload: %w", err)
	}
	return u, nil
}

// ReplaceShare creates or rotates the public share of a conversation. candidateUploadIDs are the
// upload ids the snapshot references; only those the owner really owns are kept, so a share can
// never expose another account's image. Returns when the share was created.
func (d *DB) ReplaceShare(ctx context.Context, userID, convID uuid.UUID, tokenHash []byte, snapshot json.RawMessage, candidateUploadIDs []string) (time.Time, error) {
	if candidateUploadIDs == nil {
		candidateUploadIDs = []string{}
	}
	var createdAt time.Time
	err := d.Pool.QueryRow(ctx, `
		INSERT INTO shares (token_hash, user_id, conversation_id, snapshot_json, upload_ids)
		VALUES ($1, $2, $3, $4::jsonb,
		        COALESCE((SELECT array_agg(u.id) FROM uploads u
		                   WHERE u.user_id = $2 AND u.id::text = ANY($5::text[])), '{}'))
		ON CONFLICT (conversation_id) DO UPDATE SET
		       token_hash    = EXCLUDED.token_hash,
		       snapshot_json = EXCLUDED.snapshot_json,
		       upload_ids    = EXCLUDED.upload_ids,
		       created_at    = now()
		RETURNING created_at
	`, tokenHash, userID, convID, string(snapshot), candidateUploadIDs).Scan(&createdAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("replace share: %w", err)
	}
	return createdAt, nil
}

// GetShareCreatedAt reports whether a conversation is currently shared, and when the link was made.
func (d *DB) GetShareCreatedAt(ctx context.Context, userID, convID uuid.UUID) (time.Time, bool, error) {
	var createdAt time.Time
	err := d.Pool.QueryRow(ctx, `
		SELECT created_at FROM shares WHERE conversation_id = $1 AND user_id = $2
	`, convID, userID).Scan(&createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("get share: %w", err)
	}
	return createdAt, true, nil
}

// DeleteShare revokes a conversation's share. Revoking a conversation that is not shared is not an error.
func (d *DB) DeleteShare(ctx context.Context, userID, convID uuid.UUID) error {
	if _, err := d.Pool.Exec(ctx, `DELETE FROM shares WHERE conversation_id = $1 AND user_id = $2`, convID, userID); err != nil {
		return fmt.Errorf("delete share: %w", err)
	}
	return nil
}

// GetSharedSnapshot returns the frozen transcript behind a public token, or ErrNotFound.
func (d *DB) GetSharedSnapshot(ctx context.Context, tokenHash []byte) (json.RawMessage, error) {
	var raw []byte
	err := d.Pool.QueryRow(ctx, `SELECT snapshot_json FROM shares WHERE token_hash = $1`, tokenHash).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get shared snapshot: %w", err)
	}
	return raw, nil
}

// GetSharedUpload serves an image only when the public token's snapshot references it.
func (d *DB) GetSharedUpload(ctx context.Context, tokenHash []byte, id uuid.UUID) (Upload, error) {
	var u Upload
	err := d.Pool.QueryRow(ctx, `
		SELECT u.id, u.media_type, u.bytes
		  FROM shares s
		  JOIN uploads u ON u.id = ANY(s.upload_ids)
		 WHERE s.token_hash = $1 AND u.id = $2
	`, tokenHash, id).Scan(&u.ID, &u.MediaType, &u.Bytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrNotFound
	}
	if err != nil {
		return Upload{}, fmt.Errorf("get shared upload: %w", err)
	}
	return u, nil
}
