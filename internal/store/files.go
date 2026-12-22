package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// File is a document attached to a chat. Text is loaded only where it is needed.
type File struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Bytes int64     `json:"bytes"`
	Text  string    `json:"-"`
}

// CreateFile stores the text of a document. The original of a PDF or Word file is not kept; mediaType
// records what it was.
func (d *DB) CreateFile(ctx context.Context, userID uuid.UUID, name, mediaType, text string) (File, error) {
	f := File{ID: newUUIDv7(), Name: name, Bytes: int64(len(text))}
	sum := sha256.Sum256([]byte(text))
	if _, err := d.Pool.Exec(ctx, `
		INSERT INTO files (id, user_id, kind, sha256, storage_key, media_type, original_name, bytes, text_extract)
		VALUES ($1, $2, 'attachment', $3, $4, $5, $6, $7, $8)
	`, f.ID, userID, sum[:], "inline:"+f.ID.String(), mediaType, name, f.Bytes, text); err != nil {
		return File{}, wrapErr("create file", err)
	}
	return f, nil
}

// GetFile returns an owner-scoped document with its text.
func (d *DB) GetFile(ctx context.Context, userID, id uuid.UUID) (File, error) {
	var f File
	err := d.Pool.QueryRow(ctx, `
		SELECT id, original_name, bytes, COALESCE(text_extract, '') FROM files
		 WHERE id = $1 AND user_id = $2 AND kind IN ('attachment','space')
	`, id, userID).Scan(&f.ID, &f.Name, &f.Bytes, &f.Text)
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("get file: %w", err)
	}
	return f, nil
}

// messageFiles maps each message of a conversation to its attached documents, in order.
func (d *DB) messageFiles(ctx context.Context, userID, convID uuid.UUID, withText bool) (map[uuid.UUID][]File, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT a.message_id, f.id, f.original_name, f.bytes, CASE WHEN $3 THEN COALESCE(f.text_extract, '') ELSE '' END
		  FROM message_attachments a
		  JOIN messages m ON m.id = a.message_id
		  JOIN files f ON f.id = a.file_id
		 WHERE m.conversation_id = $1 AND f.user_id = $2
		 ORDER BY a.message_id, a.position
	`, convID, userID, withText)
	if err != nil {
		return nil, fmt.Errorf("load attachments: %w", err)
	}
	defer rows.Close()
	out := map[uuid.UUID][]File{}
	for rows.Next() {
		var msgID uuid.UUID
		var f File
		if err := rows.Scan(&msgID, &f.ID, &f.Name, &f.Bytes, &f.Text); err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		out[msgID] = append(out[msgID], f)
	}
	return out, rows.Err()
}

// ConversationFiles returns the documents of a conversation with their text, keyed by message.
func (d *DB) ConversationFiles(ctx context.Context, userID, convID uuid.UUID) (map[uuid.UUID][]File, error) {
	return d.messageFiles(ctx, userID, convID, true)
}

// PurgeUnsentFiles removes documents that were uploaded over a day ago and never sent.
func (d *DB) PurgeUnsentFiles(ctx context.Context) error {
	if _, err := d.Pool.Exec(ctx, `
		DELETE FROM files f
		 WHERE f.kind = 'attachment' AND f.created_at < now() - interval '1 day'
		   AND NOT EXISTS (SELECT 1 FROM message_attachments a WHERE a.file_id = f.id)
	`); err != nil {
		return fmt.Errorf("purge unsent files: %w", err)
	}
	return nil
}
