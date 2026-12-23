package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound         = errors.New("record not found")
	ErrRevisionConflict = errors.New("branch revision conflict")
	ErrInvalidText      = errors.New("text contains characters that cannot be stored")
)

// wrapErr adds the operation name, and reports text PostgreSQL cannot represent (such as a NUL
// character) as ErrInvalidText so callers can treat it as bad input rather than an outage.
func wrapErr(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "22021" || pgErr.Code == "22P05") {
		return fmt.Errorf("%s: %w", op, ErrInvalidText)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// uploadIDPattern matches the image references that the chat composer writes into messages.
const uploadIDPattern = `/api/uploads/([0-9A-Fa-f-]{36})`

type Conversation struct {
	ID             uuid.UUID  `json:"id"`
	UserID         uuid.UUID  `json:"user_id"`
	Title          string     `json:"title"`
	Archived       bool       `json:"archived"`
	ActiveBranchID *uuid.UUID `json:"active_branch_id,omitempty"`
	ProjectID      *uuid.UUID `json:"project_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	PinnedAt       *time.Time `json:"pinned_at"`
	Generating     bool       `json:"generating"` // a reply is being written right now
}

// conversationColumns reads a conversation aliased as c; scan it with scanConversation.
const conversationColumns = `c.id, c.user_id, c.title, c.archived, c.active_branch_id, c.project_id, c.created_at, c.updated_at, c.pinned_at,
	EXISTS (SELECT 1 FROM generations g JOIN branches gb ON gb.id = g.branch_id
	         WHERE gb.conversation_id = c.id AND g.status IN ('queued','running','cancel_requested'))`

func scanConversation(row pgx.Row) (Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.UserID, &c.Title, &c.Archived, &c.ActiveBranchID, &c.ProjectID, &c.CreatedAt, &c.UpdatedAt, &c.PinnedAt, &c.Generating)
	return c, err
}

type Branch struct {
	ID             uuid.UUID  `json:"id"`
	ConversationID uuid.UUID  `json:"conversation_id"`
	Name           string     `json:"name"`
	HeadMessageID  *uuid.UUID `json:"head_message_id,omitempty"`
	Revision       int64      `json:"revision"`
	CreatedAt      time.Time  `json:"created_at"`
}

type Message struct {
	ID             uuid.UUID  `json:"id"`
	ConversationID uuid.UUID  `json:"conversation_id"`
	ParentID       *uuid.UUID `json:"parent_id,omitempty"`
	Role           string     `json:"role"`
	Content        string     `json:"content"`
	PromptSuffix   *string    `json:"prompt_suffix,omitempty"`
	Thinking       *string    `json:"thinking,omitempty"`
	Model          *string    `json:"model,omitempty"`
	Intent         *string    `json:"intent,omitempty"`
	RouteSource    *string    `json:"route_source,omitempty"`
	Status         string     `json:"status"`
	Feedback       *int16     `json:"feedback,omitempty"`
	OutputTokens   *int       `json:"output_tokens,omitempty"`
	TotalMS        *int       `json:"total_ms,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`

	// Filled by LoadThread only.
	Siblings []uuid.UUID `json:"siblings,omitempty"` // every alternative at this point, oldest first
	Files    []File      `json:"files,omitempty"`
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

// CreateConversation creates a conversation and its initial "main" branch atomically.
func (d *DB) CreateConversation(ctx context.Context, userID uuid.UUID, title string) (Conversation, Branch, error) {
	return d.CreateConversationInProject(ctx, userID, title, nil)
}

// CreateConversationInProject creates a conversation (optionally inside a project) and its initial "main" branch atomically.
func (d *DB) CreateConversationInProject(ctx context.Context, userID uuid.UUID, title string, projectID *uuid.UUID) (Conversation, Branch, error) {
	if title == "" {
		title = "New Chat"
	}
	convID := newUUIDv7()
	branchID := newUUIDv7()

	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return Conversation{}, Branch{}, fmt.Errorf("begin create conversation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var conv Conversation
	err = tx.QueryRow(ctx, `
		INSERT INTO conversations (id, user_id, title, active_branch_id, project_id)
		SELECT $1, $2, $3, $4, $5::uuid
		 WHERE $5::uuid IS NULL OR EXISTS (SELECT 1 FROM projects p WHERE p.id = $5::uuid AND p.user_id = $2)
		RETURNING id, user_id, title, archived, active_branch_id, project_id, created_at, updated_at
	`, convID, userID, title, branchID, projectID).Scan(
		&conv.ID, &conv.UserID, &conv.Title, &conv.Archived, &conv.ActiveBranchID, &conv.ProjectID, &conv.CreatedAt, &conv.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, Branch{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, Branch{}, wrapErr("insert conversation", err)
	}

	var br Branch
	err = tx.QueryRow(ctx, `
		INSERT INTO branches (id, conversation_id, name, revision)
		VALUES ($1, $2, 'main', 1)
		RETURNING id, conversation_id, name, head_message_id, revision, created_at
	`, branchID, convID).Scan(
		&br.ID, &br.ConversationID, &br.Name, &br.HeadMessageID, &br.Revision, &br.CreatedAt,
	)
	if err != nil {
		return Conversation{}, Branch{}, fmt.Errorf("insert branch: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Conversation{}, Branch{}, fmt.Errorf("commit create conversation: %w", err)
	}
	return conv, br, nil
}

// MaxConversationPage is the largest page ListConversations returns.
const MaxConversationPage = 200

// ListConversations returns one page of owner-scoped conversations, most recently active first, with
// optional archive and title substring filters.
func (d *DB) ListConversations(ctx context.Context, userID uuid.UUID, archived bool, titleFilter string, limit, offset int) ([]Conversation, error) {
	return d.ListConversationsFiltered(ctx, userID, archived, titleFilter, nil, limit, offset)
}

// ListConversationsFiltered returns one page of owner-scoped conversations with an optional project filter.
func (d *DB) ListConversationsFiltered(ctx context.Context, userID uuid.UUID, archived bool, titleFilter string, projectID *uuid.UUID, limit, offset int) ([]Conversation, error) {
	if limit <= 0 || limit > MaxConversationPage {
		limit = 50
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT `+conversationColumns+`
		  FROM conversations c
		 WHERE c.user_id = $1
		   AND c.archived = $2
		   AND ($3 = '' OR strpos(lower(c.title), lower($3)) > 0)
		   AND ($4::uuid IS NULL OR c.project_id = $4::uuid)
		 ORDER BY c.updated_at DESC, c.id DESC
		 LIMIT $5 OFFSET $6
	`, userID, archived, titleFilter, projectID, limit, max(offset, 0))
	if err != nil {
		return nil, wrapErr("list conversations", err)
	}
	defer rows.Close()

	out := make([]Conversation, 0)
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan conversation: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("list conversations", err)
	}
	return out, nil
}

// DeleteConversation removes an owner-scoped conversation (cascading branches, messages and shares)
// together with its images, unless another of the owner's conversations or shares still uses them.
func (d *DB) DeleteConversation(ctx context.Context, userID, convID uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete conversation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockForDelete(ctx, tx, userID, &convID); err != nil {
		return err
	}

	var uploadIDs []string
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(array_agg(DISTINCT lower(ref[1])), '{}')
		  FROM messages m
		  JOIN conversations c ON c.id = m.conversation_id
		 CROSS JOIN LATERAL regexp_matches(m.content, $3, 'g') AS ref
		 WHERE c.id = $1 AND c.user_id = $2
	`, convID, userID, uploadIDPattern).Scan(&uploadIDs)
	if err != nil {
		return fmt.Errorf("find conversation images: %w", err)
	}
	var fileIDs []uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(array_agg(DISTINCT a.file_id), '{}')
		  FROM message_attachments a
		  JOIN messages m ON m.id = a.message_id
		  JOIN conversations c ON c.id = m.conversation_id
		 WHERE c.id = $1 AND c.user_id = $2
	`, convID, userID).Scan(&fileIDs)
	if err != nil {
		return fmt.Errorf("find conversation files: %w", err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM conversations WHERE id = $1 AND user_id = $2`, convID, userID)
	if err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := deleteUnused(ctx, tx, userID, uploadIDs, fileIDs); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete conversation: %w", err)
	}
	return nil
}

// deleteUnused removes those of the given images and documents that no message or share still uses.
func deleteUnused(ctx context.Context, tx pgx.Tx, userID uuid.UUID, uploadIDs []string, fileIDs []uuid.UUID) error {
	if len(uploadIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM uploads u
			 WHERE u.user_id = $1 AND u.id::text = ANY($2::text[])
			   AND NOT EXISTS (
			         SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id
			          WHERE c.user_id = $1 AND strpos(lower(m.content), u.id::text) > 0)
			   AND NOT EXISTS (SELECT 1 FROM shares s WHERE s.user_id = $1 AND u.id = ANY(s.upload_ids))
		`, userID, uploadIDs); err != nil {
			return fmt.Errorf("delete unused images: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM files f WHERE f.user_id = $1 AND f.kind = 'attachment' AND f.id = ANY($2)
		   AND NOT EXISTS (SELECT 1 FROM message_attachments a WHERE a.file_id = f.id)
	`, userID, fileIDs); err != nil {
		return fmt.Errorf("delete unused files: %w", err)
	}
	return nil
}

// DeleteAllConversations erases every chat of the user with its images, documents and share links.
func (d *DB) DeleteAllConversations(ctx context.Context, userID uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete all conversations: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockForDelete(ctx, tx, userID, nil); err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM conversations WHERE user_id = $1`,
		`DELETE FROM uploads WHERE user_id = $1`,
		`DELETE FROM files WHERE user_id = $1 AND kind = 'attachment'`,
	} {
		if _, err := tx.Exec(ctx, stmt, userID); err != nil {
			return fmt.Errorf("delete all conversations: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// lockForDelete locks the branches of a chat, or of all chats of the user, before the chats themselves.
// FinishTurn takes the two in this order, so a reply that ends now cannot deadlock with the delete.
func lockForDelete(ctx context.Context, tx pgx.Tx, userID uuid.UUID, convID *uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM branches b JOIN conversations c ON c.id = b.conversation_id
		 WHERE c.user_id = $1 AND ($2::uuid IS NULL OR c.id = $2)
		 ORDER BY b.id FOR UPDATE OF b
	`, userID, convID)
	if err != nil {
		return fmt.Errorf("lock branches: %w", err)
	}
	return nil
}

// GetBranchPath loads the ordered root-to-head message ancestry for a branch via recursive CTE.
func (d *DB) GetBranchPath(ctx context.Context, userID, branchID uuid.UUID) ([]Message, error) {
	rows, err := d.Pool.Query(ctx, `
		WITH RECURSIVE path AS (
			SELECT m.id, m.conversation_id, m.parent_id, m.role, m.content, m.prompt_suffix,
			       m.thinking, m.model, m.intent, m.route_source, m.status, m.feedback, m.output_tokens, m.total_ms, m.created_at, 0 AS depth
			  FROM messages m
			  JOIN branches b ON b.head_message_id = m.id
			  JOIN conversations c ON c.id = b.conversation_id
			 WHERE b.id = $1 AND c.user_id = $2
			UNION ALL
			SELECT m.id, m.conversation_id, m.parent_id, m.role, m.content, m.prompt_suffix,
			       m.thinking, m.model, m.intent, m.route_source, m.status, m.feedback, m.output_tokens, m.total_ms, m.created_at, p.depth + 1
			  FROM messages m
			  JOIN path p ON m.id = p.parent_id AND m.conversation_id = p.conversation_id
		)
		SELECT id, conversation_id, parent_id, role, content, prompt_suffix,
		       thinking, model, intent, route_source, status, feedback, output_tokens, total_ms, created_at
		  FROM path
		 ORDER BY depth DESC
	`, branchID, userID)
	if err != nil {
		return nil, fmt.Errorf("get branch path: %w", err)
	}
	defer rows.Close()

	msgs := make([]Message, 0)
	for rows.Next() {
		var m Message
		if err := rows.Scan(
			&m.ID, &m.ConversationID, &m.ParentID, &m.Role, &m.Content, &m.PromptSuffix,
			&m.Thinking, &m.Model, &m.Intent, &m.RouteSource, &m.Status, &m.Feedback, &m.OutputTokens, &m.TotalMS, &m.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read branch path: %w", err)
	}
	if len(msgs) > 0 {
		return msgs, nil
	}
	rows.Close()
	// Tell an empty branch apart from one that is missing or owned by someone else.
	var exists bool
	err = d.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM branches b JOIN conversations c ON c.id = b.conversation_id
		                WHERE b.id = $1 AND c.user_id = $2)
	`, branchID, userID).Scan(&exists)
	if err != nil {
		return nil, fmt.Errorf("check branch: %w", err)
	}
	if !exists {
		return nil, ErrNotFound
	}
	return msgs, nil
}

// AppendMessage inserts a message onto a branch and advances head_message_id + revision atomically.
// If expectedRevision > 0 and does not match, returns ErrRevisionConflict.
func (d *DB) AppendMessage(ctx context.Context, userID, branchID uuid.UUID, expectedRevision int64, role, content string, promptSuffix *string) (Message, int64, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return Message{}, 0, fmt.Errorf("begin append message: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	convID, headID, curRev, err := lockBranch(ctx, tx, userID, branchID)
	if err != nil {
		return Message{}, 0, err
	}
	if expectedRevision > 0 && curRev != expectedRevision {
		return Message{}, curRev, ErrRevisionConflict
	}
	if err := branchBusy(ctx, tx, branchID); err != nil {
		return Message{}, curRev, err
	}

	msgID := newUUIDv7()
	var msg Message
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (id, conversation_id, parent_id, role, content, prompt_suffix, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'complete')
		RETURNING id, conversation_id, parent_id, role, content, prompt_suffix, thinking, model, intent, route_source, status, created_at
	`, msgID, convID, headID, role, content, promptSuffix).Scan(
		&msg.ID, &msg.ConversationID, &msg.ParentID, &msg.Role, &msg.Content, &msg.PromptSuffix,
		&msg.Thinking, &msg.Model, &msg.Intent, &msg.RouteSource, &msg.Status, &msg.CreatedAt,
	)
	if err != nil {
		return Message{}, 0, wrapErr("insert message", err)
	}

	newRev := curRev + 1
	if _, err := tx.Exec(ctx, `UPDATE branches SET head_message_id = $1, revision = $2 WHERE id = $3`, msgID, newRev, branchID); err != nil {
		return Message{}, 0, fmt.Errorf("advance branch head: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE conversations SET updated_at = now() WHERE id = $1`, convID); err != nil {
		return Message{}, 0, fmt.Errorf("touch conversation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Message{}, 0, fmt.Errorf("commit append message: %w", err)
	}
	return msg, newRev, nil
}

// ForkBranch creates a new branch pointing at a chosen immutable message (1-row insert).
// The message must belong to the same conversation as sourceBranchID.
func (d *DB) ForkBranch(ctx context.Context, userID, sourceBranchID, sourceMessageID uuid.UUID, name string) (Branch, error) {
	if name == "" {
		name = "fork"
	}
	var convID uuid.UUID
	err := d.Pool.QueryRow(ctx, `
		SELECT m.conversation_id
		  FROM messages m
		  JOIN conversations c ON c.id = m.conversation_id
		  JOIN branches b ON b.conversation_id = m.conversation_id AND b.id = $3
		 WHERE m.id = $1 AND c.user_id = $2
	`, sourceMessageID, userID, sourceBranchID).Scan(&convID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Branch{}, ErrNotFound
	}
	if err != nil {
		return Branch{}, fmt.Errorf("lookup fork message: %w", err)
	}

	branchID := newUUIDv7()
	var br Branch
	err = d.Pool.QueryRow(ctx, `
		INSERT INTO branches (id, conversation_id, name, head_message_id, revision)
		VALUES ($1, $2, $3, $4, 1)
		RETURNING id, conversation_id, name, head_message_id, revision, created_at
	`, branchID, convID, name, sourceMessageID).Scan(
		&br.ID, &br.ConversationID, &br.Name, &br.HeadMessageID, &br.Revision, &br.CreatedAt,
	)
	if err != nil {
		return Branch{}, wrapErr("insert forked branch", err)
	}
	return br, nil
}

// SearchMessages runs PostgreSQL tsvector GIN full-text search scoped to userID.
func (d *DB) SearchMessages(ctx context.Context, userID uuid.UUID, query string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT m.id, m.conversation_id, m.parent_id, m.role, m.content, m.prompt_suffix,
		       m.thinking, m.model, m.intent, m.route_source, m.status, m.created_at
		  FROM messages m
		  JOIN conversations c ON c.id = m.conversation_id
		 WHERE c.user_id = $1
		   AND m.search_tsv @@ plainto_tsquery('english', $2)
		 ORDER BY ts_rank(m.search_tsv, plainto_tsquery('english', $2)) DESC, m.created_at DESC
		 LIMIT $3
	`, userID, query, limit)
	if err != nil {
		return nil, wrapErr("search messages", err)
	}
	defer rows.Close()

	out := make([]Message, 0)
	for rows.Next() {
		var m Message
		if err := rows.Scan(
			&m.ID, &m.ConversationID, &m.ParentID, &m.Role, &m.Content, &m.PromptSuffix,
			&m.Thinking, &m.Model, &m.Intent, &m.RouteSource, &m.Status, &m.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan search result: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("search messages", err)
	}
	return out, nil
}
