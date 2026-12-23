package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// What agents may do in a folder.
const (
	FolderRead  = "read"
	FolderWrite = "write" // propose changes; the person still approves each one
)

// Folder is a project folder that one user lets agents use.
type Folder struct {
	ID        uuid.UUID `json:"id"`
	Path      string    `json:"path"` // relative to the workspace root; "." is all of it
	Access    string    `json:"access"`
	CreatedAt time.Time `json:"created_at"`
}

const folderColumns = `id, path, access, created_at`

func scanFolder(row pgx.Row, action string) (Folder, error) {
	var f Folder
	err := row.Scan(&f.ID, &f.Path, &f.Access, &f.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	if err != nil {
		return Folder{}, wrapErr(action, err)
	}
	return f, nil
}

// ListFolders returns the folders userID allowed below root.
func (d *DB) ListFolders(ctx context.Context, userID uuid.UUID, root string) ([]Folder, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT `+folderColumns+` FROM workspace_folders
		 WHERE user_id = $1 AND root = $2
		 ORDER BY lower(path), id
	`, userID, root)
	if err != nil {
		return nil, wrapErr("list folders", err)
	}
	defer rows.Close()
	out := make([]Folder, 0)
	for rows.Next() {
		f, err := scanFolder(rows, "scan folder")
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFolder returns one folder that userID allowed below root.
func (d *DB) GetFolder(ctx context.Context, userID uuid.UUID, root string, id uuid.UUID) (Folder, error) {
	return scanFolder(d.Pool.QueryRow(ctx, `
		SELECT `+folderColumns+` FROM workspace_folders WHERE id = $1 AND user_id = $2 AND root = $3
	`, id, userID, root), "get folder")
}

// GrantFolder allows a folder. Allowing it again replaces the access.
func (d *DB) GrantFolder(ctx context.Context, userID uuid.UUID, root, path, access string) (Folder, error) {
	return scanFolder(d.Pool.QueryRow(ctx, `
		INSERT INTO workspace_folders (id, user_id, root, path, access) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, root, path) DO UPDATE SET access = EXCLUDED.access, updated_at = now()
		RETURNING `+folderColumns, newUUIDv7(), userID, root, path, access), "allow folder")
}

// SetFolderAccess changes what agents may do in a folder.
func (d *DB) SetFolderAccess(ctx context.Context, userID uuid.UUID, root string, id uuid.UUID, access string) (Folder, error) {
	return scanFolder(d.Pool.QueryRow(ctx, `
		UPDATE workspace_folders SET access = $4, updated_at = now()
		 WHERE id = $1 AND user_id = $2 AND root = $3
		RETURNING `+folderColumns, id, userID, root, access), "change folder")
}

// DeleteFolder takes the permission back. The files stay as they are.
func (d *DB) DeleteFolder(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM workspace_folders WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete folder: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
