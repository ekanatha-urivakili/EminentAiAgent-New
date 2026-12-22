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

// SpaceFile represents a stored document in Space or Storage.
type SpaceFile struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	Name      string     `json:"name"`
	MediaType string     `json:"media_type"`
	Bytes     int64      `json:"bytes"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// CreateSpaceFile stores a persistent Space file for the user, optionally scoped to a project.
func (d *DB) CreateSpaceFile(ctx context.Context, userID uuid.UUID, name, mediaType, text string, projectID *uuid.UUID) (SpaceFile, error) {
	id := newUUIDv7()
	sum := sha256.Sum256([]byte(text))
	size := int64(len(text))
	var sf SpaceFile
	err := d.Pool.QueryRow(ctx, `
		INSERT INTO files (id, user_id, kind, sha256, storage_key, media_type, original_name, bytes, text_extract, project_id)
		SELECT $1, $2, 'space', $3, $4, $5, $6, $7, $8, $9::uuid
		 WHERE $9::uuid IS NULL OR EXISTS (SELECT 1 FROM projects p WHERE p.id = $9::uuid AND p.user_id = $2)
		RETURNING id, kind, original_name, media_type, bytes, project_id, created_at
	`, id, userID, sum[:], "space:"+id.String(), mediaType, name, size, text, projectID).Scan(
		&sf.ID, &sf.Kind, &sf.Name, &sf.MediaType, &sf.Bytes, &sf.ProjectID, &sf.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SpaceFile{}, ErrNotFound
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return SpaceFile{}, ErrNotFound
	}
	if err != nil {
		return SpaceFile{}, wrapErr("create space file", err)
	}
	return sf, nil
}

// ListFiles returns owner-scoped files filtered by optional kind, project_id, and name substring.
func (d *DB) ListFiles(ctx context.Context, userID uuid.UUID, kind string, projectID *uuid.UUID, query string) ([]SpaceFile, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT id, kind, original_name, media_type, bytes, project_id, created_at
		  FROM files
		 WHERE user_id = $1
		   AND ($2 = '' OR kind = $2)
		   AND ($3::uuid IS NULL OR project_id = $3::uuid)
		   AND ($4 = '' OR strpos(lower(original_name), lower($4)) > 0)
		 ORDER BY created_at DESC, id DESC
		 LIMIT 200
	`, userID, kind, projectID, query)
	if err != nil {
		return nil, wrapErr("list files", err)
	}
	defer rows.Close()

	out := make([]SpaceFile, 0)
	for rows.Next() {
		var sf SpaceFile
		if err := rows.Scan(&sf.ID, &sf.Kind, &sf.Name, &sf.MediaType, &sf.Bytes, &sf.ProjectID, &sf.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan file: %w", err)
		}
		out = append(out, sf)
	}
	return out, rows.Err()
}

// DeleteFile removes an owner-scoped file and any message_attachments referencing it.
func (d *DB) DeleteFile(ctx context.Context, userID, fileID uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete file: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		DELETE FROM message_attachments a
		 USING files f
		 WHERE a.file_id = f.id AND f.id = $1 AND f.user_id = $2
	`, fileID, userID); err != nil {
		return fmt.Errorf("detach file: %w", err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM files WHERE id = $1 AND user_id = $2`, fileID, userID)
	if err != nil {
		return fmt.Errorf("delete file: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// UsageSummary reports real DB-backed usage and storage counts for one user.
type UsageSummary struct {
	Conversations       int64 `json:"conversations"`
	ArchivedChats       int64 `json:"archived_chats"`
	Messages            int64 `json:"messages"`
	OutputTokens        int64 `json:"output_tokens"`
	Projects            int64 `json:"projects"`
	SpaceFiles          int64 `json:"space_files"`
	AttachmentFiles     int64 `json:"attachment_files"`
	Uploads             int64 `json:"uploads"`
	StorageBytes        int64 `json:"storage_bytes"`
	EnabledPlugins      int64 `json:"enabled_plugins"`
	UnreadNotifications int64 `json:"unread_notifications"`
}

// GetUsageSummary aggregates live usage metrics for userID directly from PostgreSQL.
func (d *DB) GetUsageSummary(ctx context.Context, userID uuid.UUID) (UsageSummary, error) {
	var u UsageSummary
	err := d.Pool.QueryRow(ctx, `
		SELECT
		  (SELECT COUNT(*) FROM conversations WHERE user_id = $1 AND NOT archived),
		  (SELECT COUNT(*) FROM conversations WHERE user_id = $1 AND archived),
		  (SELECT COUNT(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.user_id = $1),
		  (SELECT COALESCE(SUM(m.output_tokens), 0) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.user_id = $1),
		  (SELECT COUNT(*) FROM projects WHERE user_id = $1),
		  (SELECT COUNT(*) FROM files WHERE user_id = $1 AND kind = 'space'),
		  (SELECT COUNT(*) FROM files WHERE user_id = $1 AND kind = 'attachment'),
		  (SELECT COUNT(*) FROM uploads WHERE user_id = $1),
		  (SELECT COALESCE(SUM(bytes), 0) FROM files WHERE user_id = $1)
		    + (SELECT COALESCE(SUM(octet_length(bytes)), 0) FROM uploads WHERE user_id = $1),
		  (SELECT COUNT(*) FROM connectors WHERE user_id = $1 AND enabled = true),
		  (SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL)
	`, userID).Scan(
		&u.Conversations, &u.ArchivedChats, &u.Messages, &u.OutputTokens,
		&u.Projects, &u.SpaceFiles, &u.AttachmentFiles, &u.Uploads,
		&u.StorageBytes, &u.EnabledPlugins, &u.UnreadNotifications,
	)
	if err != nil {
		return UsageSummary{}, fmt.Errorf("get usage summary: %w", err)
	}
	return u, nil
}
