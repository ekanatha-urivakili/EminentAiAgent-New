package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ImportedConversation is a chat of the earlier app.
type ImportedConversation struct {
	LegacyID             string
	Title                string
	CreatedAt, UpdatedAt time.Time
	Messages             []ImportedMessage // parents come first
	Head                 uuid.UUID
}

// ImportedMessage is one message of it.
type ImportedMessage struct {
	ID           uuid.UUID
	ParentID     *uuid.UUID
	Role         string
	Content      string
	Model        string
	OutputTokens *int
	TotalMS      *int
	CreatedAt    time.Time
	Files        []ImportedFileRef
}

// ImportedFileRef names a document that ImportFile stored.
type ImportedFileRef struct{ FileID uuid.UUID }

// FindUserByEmail returns the id of an account.
func (d *DB) FindUserByEmail(ctx context.Context, email string) (uuid.UUID, error) {
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = lower($1)`, email).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, ErrNotFound
	}
	return id, orErr("find user", err)
}

// ImportedConversations returns the old ids that this account has already.
func (d *DB) ImportedConversations(ctx context.Context, userID uuid.UUID) (map[string]bool, error) {
	rows, err := d.Pool.Query(ctx, `SELECT legacy_id FROM import_ledger WHERE user_id = $1 AND kind = 'conversation'`, userID)
	if err != nil {
		return nil, fmt.Errorf("list imported conversations: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, orErr("list imported conversations", err)
}

// importOnce stores one attachment, or returns the id that an earlier import gave it if it is still there.
func (d *DB) importOnce(ctx context.Context, userID uuid.UUID, kind, table, legacyID string, insert func(tx pgx.Tx, id uuid.UUID) error) (uuid.UUID, error) {
	id := newUUIDv7()
	err := d.tx(ctx, func(tx pgx.Tx) error {
		var old uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT l.new_id FROM import_ledger l JOIN `+table+` t ON t.id = l.new_id WHERE l.user_id = $1 AND l.kind = $2 AND l.legacy_id = $3
		`, userID, kind, legacyID).Scan(&old)
		if err == nil {
			id = old
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := insert(tx, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO import_ledger (user_id, kind, legacy_id, new_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, kind, legacy_id) DO UPDATE SET new_id = EXCLUDED.new_id, imported_at = now()
		`, userID, kind, legacyID, id)
		return err
	})
	return id, orErr("import "+kind, err)
}

// ImportUpload stores a picture of the earlier app.
func (d *DB) ImportUpload(ctx context.Context, userID uuid.UUID, legacyID, mediaType string, raw []byte) (uuid.UUID, error) {
	return d.importOnce(ctx, userID, "image", "uploads", legacyID, func(tx pgx.Tx, id uuid.UUID) error {
		_, err := tx.Exec(ctx, `INSERT INTO uploads (id, user_id, media_type, bytes) VALUES ($1, $2, $3, $4)`, id, userID, mediaType, raw)
		return err
	})
}

// ImportFile stores the text of a document of the earlier app.
func (d *DB) ImportFile(ctx context.Context, userID uuid.UUID, legacyID, name, mediaType, text string) (uuid.UUID, error) {
	sum := sha256.Sum256([]byte(text))
	return d.importOnce(ctx, userID, "document", "files", legacyID, func(tx pgx.Tx, id uuid.UUID) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO files (id, user_id, kind, sha256, storage_key, media_type, original_name, bytes, text_extract)
			VALUES ($1, $2, 'attachment', $3, $4, $5, $6, $7, $8)
		`, id, userID, sum[:], "inline:"+id.String(), mediaType, name, len(text), text)
		return err
	})
}

// ImportConversation stores a whole chat, or nothing of it.
func (d *DB) ImportConversation(ctx context.Context, userID uuid.UUID, c ImportedConversation) error {
	convID, branchID := newUUIDv7(), newUUIDv7()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now()
	}
	if c.UpdatedAt.Before(c.CreatedAt) {
		c.UpdatedAt = c.CreatedAt
	}
	err := d.tx(ctx, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		batch.Queue(`INSERT INTO import_ledger (user_id, kind, legacy_id, new_id) VALUES ($1, 'conversation', $2, $3)`, userID, c.LegacyID, convID)
		batch.Queue(`INSERT INTO conversations (id, user_id, title, active_branch_id, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			convID, userID, c.Title, branchID, c.CreatedAt, c.UpdatedAt)
		for _, m := range c.Messages {
			created := m.CreatedAt
			if created.IsZero() {
				created = c.CreatedAt
			}
			batch.Queue(`
				INSERT INTO messages (id, conversation_id, parent_id, role, content, model, output_tokens, total_ms, created_at)
				VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8, $9)
			`, m.ID, convID, m.ParentID, m.Role, m.Content, m.Model, m.OutputTokens, m.TotalMS, created)
			for i, f := range m.Files {
				batch.Queue(`INSERT INTO message_attachments (message_id, file_id, position) SELECT $1, id, $3 FROM files WHERE id = $2 AND user_id = $4`, m.ID, f.FileID, i, userID)
			}
		}
		batch.Queue(`INSERT INTO branches (id, conversation_id, name, head_message_id, created_at) VALUES ($1, $2, 'main', $3, $4)`, branchID, convID, c.Head, c.CreatedAt)
		return tx.SendBatch(ctx, batch).Close()
	})
	return orErr("import conversation", err)
}
