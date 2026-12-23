package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Project groups related conversations, instructions, and space files for one user.
type Project struct {
	ID                uuid.UUID `json:"id"`
	UserID            uuid.UUID `json:"user_id"`
	Name              string    `json:"name"`
	Description       string    `json:"description"`
	Instructions      string    `json:"instructions"`
	Color             string    `json:"color"`
	ConversationCount int       `json:"conversation_count"`
	FileCount         int       `json:"file_count"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

const projectColumns = `p.id, p.user_id, p.name, p.description, p.instructions, p.color,
	(SELECT COUNT(*) FROM conversations c WHERE c.project_id = p.id AND c.user_id = p.user_id AND NOT c.archived),
	(SELECT COUNT(*) FROM files f WHERE f.project_id = p.id AND f.user_id = p.user_id AND f.kind = 'space'),
	p.created_at, p.updated_at`

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.UserID, &p.Name, &p.Description, &p.Instructions, &p.Color,
		&p.ConversationCount, &p.FileCount, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// ListProjects returns all projects belonging to userID, most recently updated first.
func (d *DB) ListProjects(ctx context.Context, userID uuid.UUID) ([]Project, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT `+projectColumns+`
		  FROM projects p
		 WHERE p.user_id = $1
		 ORDER BY p.updated_at DESC, p.id DESC
	`, userID)
	if err != nil {
		return nil, wrapErr("list projects", err)
	}
	defer rows.Close()

	out := make([]Project, 0)
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetProject returns a single owner-scoped project.
func (d *DB) GetProject(ctx context.Context, userID, projectID uuid.UUID) (Project, error) {
	p, err := scanProject(d.Pool.QueryRow(ctx, `
		SELECT `+projectColumns+` FROM projects p WHERE p.id = $1 AND p.user_id = $2
	`, projectID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("get project: %w", err)
	}
	return p, nil
}

// ProjectInstructions returns what the project of a chat asks for. It is empty for a chat without a project.
func (d *DB) ProjectInstructions(ctx context.Context, userID, convID uuid.UUID) (string, error) {
	var text string
	err := d.Pool.QueryRow(ctx, `
		SELECT p.instructions
		  FROM conversations c JOIN projects p ON p.id = c.project_id AND p.user_id = c.user_id
		 WHERE c.id = $1 AND c.user_id = $2
	`, convID, userID).Scan(&text)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("get project instructions: %w", err)
	}
	return text, nil
}

// CreateProject inserts a new owner-scoped project.
func (d *DB) CreateProject(ctx context.Context, userID uuid.UUID, name, description, instructions, color string) (Project, error) {
	id := newUUIDv7()
	p, err := scanProject(d.Pool.QueryRow(ctx, `
		INSERT INTO projects (id, user_id, name, description, instructions, color)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, user_id, name, description, instructions, color, 0, 0, created_at, updated_at
	`, id, userID, name, description, instructions, color))
	if err != nil {
		return Project{}, wrapErr("create project", err)
	}
	return p, nil
}

// ProjectPatch holds optional fields to update on a project.
type ProjectPatch struct {
	Name         *string
	Description  *string
	Instructions *string
	Color        *string
}

// UpdateProject updates an owner-scoped project.
func (d *DB) UpdateProject(ctx context.Context, userID, projectID uuid.UUID, patch ProjectPatch) (Project, error) {
	p, err := scanProject(d.Pool.QueryRow(ctx, `
		UPDATE projects p SET
		       name         = COALESCE($3, p.name),
		       description  = COALESCE($4, p.description),
		       instructions = COALESCE($5, p.instructions),
		       color        = COALESCE($6, p.color),
		       updated_at   = now()
		 WHERE p.id = $1 AND p.user_id = $2
		RETURNING `+projectColumns, projectID, userID, patch.Name, patch.Description, patch.Instructions, patch.Color))
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, wrapErr("update project", err)
	}
	return p, nil
}

// DeleteProject removes an owner-scoped project. Conversations and space files keep existing with project_id = NULL.
func (d *DB) DeleteProject(ctx context.Context, userID, projectID uuid.UUID) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM projects WHERE id = $1 AND user_id = $2`, projectID, userID)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
