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
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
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
	CreatedAt      time.Time  `json:"created_at"`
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
		INSERT INTO conversations (id, user_id, title, active_branch_id)
		VALUES ($1, $2, $3, $4)
		RETURNING id, user_id, title, archived, active_branch_id, created_at, updated_at
	`, convID, userID, title, branchID).Scan(
		&conv.ID, &conv.UserID, &conv.Title, &conv.Archived, &conv.ActiveBranchID, &conv.CreatedAt, &conv.UpdatedAt,
	)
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
	if limit <= 0 || limit > MaxConversationPage {
		limit = 50
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT id, user_id, title, archived, active_branch_id, created_at, updated_at
		  FROM conversations
		 WHERE user_id = $1
		   AND archived = $2
		   AND ($3 = '' OR strpos(lower(title), lower($3)) > 0)
		 ORDER BY updated_at DESC, id DESC
		 LIMIT $4 OFFSET $5
	`, userID, archived, titleFilter, limit, max(offset, 0))
	if err != nil {
		return nil, wrapErr("list conversations", err)
	}
	defer rows.Close()

	out := make([]Conversation, 0)
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &c.Archived, &c.ActiveBranchID, &c.CreatedAt, &c.UpdatedAt); err != nil {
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
	tag, err := tx.Exec(ctx, `DELETE FROM conversations WHERE id = $1 AND user_id = $2`, convID, userID)
	if err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if len(uploadIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM uploads u
			 WHERE u.user_id = $1 AND u.id::text = ANY($2::text[])
			   AND NOT EXISTS (
			         SELECT 1 FROM messages m JOIN conversations c ON c.id = m.conversation_id
			          WHERE c.user_id = $1 AND strpos(lower(m.content), u.id::text) > 0)
			   AND NOT EXISTS (SELECT 1 FROM shares s WHERE s.user_id = $1 AND u.id = ANY(s.upload_ids))
		`, userID, uploadIDs); err != nil {
			return fmt.Errorf("delete conversation images: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete conversation: %w", err)
	}
	return nil
}

// GetBranchPath loads the ordered root-to-head message ancestry for a branch via recursive CTE.
func (d *DB) GetBranchPath(ctx context.Context, userID, branchID uuid.UUID) ([]Message, error) {
	rows, err := d.Pool.Query(ctx, `
		WITH RECURSIVE path AS (
			SELECT m.id, m.conversation_id, m.parent_id, m.role, m.content, m.prompt_suffix,
			       m.thinking, m.model, m.intent, m.route_source, m.status, m.feedback, m.created_at, 0 AS depth
			  FROM messages m
			  JOIN branches b ON b.head_message_id = m.id
			  JOIN conversations c ON c.id = b.conversation_id
			 WHERE b.id = $1 AND c.user_id = $2
			UNION ALL
			SELECT m.id, m.conversation_id, m.parent_id, m.role, m.content, m.prompt_suffix,
			       m.thinking, m.model, m.intent, m.route_source, m.status, m.feedback, m.created_at, p.depth + 1
			  FROM messages m
			  JOIN path p ON m.id = p.parent_id AND m.conversation_id = p.conversation_id
		)
		SELECT id, conversation_id, parent_id, role, content, prompt_suffix,
		       thinking, model, intent, route_source, status, feedback, created_at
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
			&m.Thinking, &m.Model, &m.Intent, &m.RouteSource, &m.Status, &m.Feedback, &m.CreatedAt,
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

	var convID uuid.UUID
	var headID *uuid.UUID
	var curRev int64
	err = tx.QueryRow(ctx, `
		SELECT b.conversation_id, b.head_message_id, b.revision
		  FROM branches b
		  JOIN conversations c ON c.id = b.conversation_id
		 WHERE b.id = $1 AND c.user_id = $2
		 FOR UPDATE OF b
	`, branchID, userID).Scan(&convID, &headID, &curRev)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, 0, ErrNotFound
	}
	if err != nil {
		return Message{}, 0, fmt.Errorf("lock branch: %w", err)
	}
	if expectedRevision > 0 && curRev != expectedRevision {
		return Message{}, curRev, ErrRevisionConflict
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
