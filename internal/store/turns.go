package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrBranchBusy          = errors.New("a reply is still being generated in this chat")
	ErrIdempotencyConflict = errors.New("idempotency key was already used with a different request")
	ErrInvalidTarget       = errors.New("that message cannot be edited or regenerated")
	ErrUnknownFile         = errors.New("an attached file no longer exists")
)

const activeGeneration = `status IN ('queued','running','cancel_requested')`

// TurnInput describes one chat turn. Exactly one of these applies:
//   - Replace and Retry nil: Content is a new message after the branch head.
//   - Replace set: Content is an edited sibling of that user message.
//   - Retry set: no new message; answer that user message (or the question behind that reply) again.
type TurnInput struct {
	BranchID         uuid.UUID
	ExpectedRevision int64
	Content          string
	PromptSuffix     string
	FileIDs          []uuid.UUID
	Replace          *uuid.UUID
	Retry            *uuid.UUID
	IdempotencyKey   string
	RequestHash      []byte
	Model            string
	Intent           string
	RouteSource      string
	Title            string // applied only while the conversation is still untitled
}

// Turn is a committed question whose answer is about to be generated.
type Turn struct {
	GenerationID   uuid.UUID
	ConversationID uuid.UUID
	UserMessageID  uuid.UUID
	Revision       int64
	Title          string
	Existing       bool // an idempotent repeat: the generation was already started
}

// lockBranch takes the branch row lock that serializes every write to a branch.
func lockBranch(ctx context.Context, tx pgx.Tx, userID, branchID uuid.UUID) (convID uuid.UUID, head *uuid.UUID, revision int64, err error) {
	err = tx.QueryRow(ctx, `
		SELECT b.conversation_id, b.head_message_id, b.revision
		  FROM branches b JOIN conversations c ON c.id = b.conversation_id
		 WHERE b.id = $1 AND c.user_id = $2
		   FOR UPDATE OF b
	`, branchID, userID).Scan(&convID, &head, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return convID, nil, 0, ErrNotFound
	}
	if err != nil {
		return convID, nil, 0, fmt.Errorf("lock branch: %w", err)
	}
	return convID, head, revision, nil
}

func branchBusy(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) error {
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM generations WHERE branch_id = $1 AND `+activeGeneration+`)`, branchID).Scan(&busy); err != nil {
		return fmt.Errorf("check active generation: %w", err)
	}
	if busy {
		return ErrBranchBusy
	}
	return nil
}

// BeginTurn saves the question and reserves the branch for one generation in a single transaction,
// so the turn survives a lost response, a closed tab and a restart.
func (d *DB) BeginTurn(ctx context.Context, userID uuid.UUID, in TurnInput) (Turn, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return Turn{}, fmt.Errorf("begin turn: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	convID, head, revision, err := lockBranch(ctx, tx, userID, in.BranchID)
	if err != nil {
		return Turn{}, err
	}

	// A retried request must find its own generation before the busy and revision checks reject it.
	turn := Turn{ConversationID: convID, Revision: revision}
	var hash []byte
	err = tx.QueryRow(ctx, `
		SELECT id, request_hash, user_message_id FROM generations WHERE user_id = $1 AND idempotency_key = $2
	`, userID, in.IdempotencyKey).Scan(&turn.GenerationID, &hash, &turn.UserMessageID)
	switch {
	case err == nil && bytes.Equal(hash, in.RequestHash):
		turn.Existing = true
		return turn, nil
	case err == nil:
		return Turn{}, ErrIdempotencyConflict
	case !errors.Is(err, pgx.ErrNoRows):
		return Turn{}, wrapErr("look up idempotency key", err)
	}

	if err := branchBusy(ctx, tx, in.BranchID); err != nil {
		return Turn{}, err
	}
	if in.ExpectedRevision > 0 && in.ExpectedRevision != revision {
		return Turn{Revision: revision}, ErrRevisionConflict
	}

	if in.Retry != nil {
		turn.UserMessageID, err = questionFor(ctx, tx, convID, *in.Retry)
	} else {
		turn.UserMessageID, err = insertQuestion(ctx, tx, userID, convID, head, in)
	}
	if err != nil {
		return Turn{}, err
	}

	turn.Revision++
	if _, err := tx.Exec(ctx, `UPDATE branches SET head_message_id = $1, revision = $2 WHERE id = $3`,
		turn.UserMessageID, turn.Revision, in.BranchID); err != nil {
		return Turn{}, fmt.Errorf("advance branch: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		UPDATE conversations
		   SET updated_at = now(),
		       title = CASE WHEN lower(btrim(title)) = 'new chat' AND $2 <> '' THEN $2 ELSE title END
		 WHERE id = $1 RETURNING title
	`, convID, in.Title).Scan(&turn.Title); err != nil {
		return Turn{}, wrapErr("touch conversation", err)
	}

	turn.GenerationID = newUUIDv7()
	_, err = tx.Exec(ctx, `
		INSERT INTO generations (id, user_id, branch_id, base_revision, idempotency_key, request_hash, status,
		                         user_message_id, model, intent, route_source)
		VALUES ($1, $2, $3, $4, $5, $6, 'queued', $7, $8, $9, $10)
	`, turn.GenerationID, userID, in.BranchID, turn.Revision, in.IdempotencyKey, in.RequestHash,
		turn.UserMessageID, in.Model, in.Intent, in.RouteSource)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // the same key raced in from another branch
		return Turn{}, ErrIdempotencyConflict
	}
	if err != nil {
		return Turn{}, wrapErr("insert generation", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Turn{}, fmt.Errorf("commit turn: %w", err)
	}
	return turn, nil
}

// questionFor resolves the user message to answer again: the message itself, or the parent of a reply.
func questionFor(ctx context.Context, tx pgx.Tx, convID, messageID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT q.id
		  FROM messages m
		  JOIN messages q ON q.conversation_id = m.conversation_id
		                 AND q.id = CASE WHEN m.role = 'user' THEN m.id ELSE m.parent_id END
		 WHERE m.id = $1 AND m.conversation_id = $2 AND m.role IN ('user','assistant') AND q.role = 'user'
	`, messageID, convID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrInvalidTarget
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find question: %w", err)
	}
	return id, nil
}

func insertQuestion(ctx context.Context, tx pgx.Tx, userID, convID uuid.UUID, parent *uuid.UUID, in TurnInput) (uuid.UUID, error) {
	if in.Replace != nil {
		err := tx.QueryRow(ctx, `SELECT parent_id FROM messages WHERE id = $1 AND conversation_id = $2 AND role = 'user'`,
			*in.Replace, convID).Scan(&parent)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrInvalidTarget
		}
		if err != nil {
			return uuid.Nil, fmt.Errorf("find edited message: %w", err)
		}
	}
	id := newUUIDv7()
	if _, err := tx.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, parent_id, role, content, prompt_suffix, status)
		VALUES ($1, $2, $3, 'user', $4, NULLIF($5, ''), 'complete')
	`, id, convID, parent, in.Content, in.PromptSuffix); err != nil {
		return uuid.Nil, wrapErr("insert question", err)
	}
	if len(in.FileIDs) > 0 {
		tag, err := tx.Exec(ctx, `
			INSERT INTO message_attachments (message_id, file_id, position)
			SELECT $1, f.id, t.ord
			  FROM unnest($2::uuid[]) WITH ORDINALITY AS t(id, ord)
			  JOIN files f ON f.id = t.id AND f.user_id = $3
		`, id, in.FileIDs, userID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("attach files: %w", err)
		}
		if tag.RowsAffected() != int64(len(in.FileIDs)) {
			return uuid.Nil, ErrUnknownFile
		}
	}
	return id, nil
}

// Checkpoint saves the partial reply so a crash loses at most the text since the last checkpoint.
func (d *DB) Checkpoint(ctx context.Context, generationID uuid.UUID, seq int64, content, thinking string) error {
	_, err := d.Pool.Exec(ctx, `
		UPDATE generations
		   SET status = 'running', checkpoint_seq = $2, partial_content = $3, partial_thinking = $4
		 WHERE id = $1 AND status IN ('queued','running') AND checkpoint_seq <= $2
	`, generationID, seq, storable(content), storable(thinking))
	if err != nil {
		return fmt.Errorf("checkpoint generation: %w", err)
	}
	return nil
}

// storable drops NUL characters, which a model can emit and PostgreSQL text cannot hold.
func storable(s string) string { return strings.ReplaceAll(s, "\x00", "") }

// TurnResult is the terminal outcome of a generation.
type TurnResult struct {
	Status        string // completed, cancelled, failed or interrupted
	Content       string
	Thinking      string
	ErrorClass    string
	PromptVersion string
	Seq           int64
	PromptTokens  int
	OutputTokens  int
	TTFT          time.Duration
	Total         time.Duration
}

// FinishTurn commits the reply, the branch head and the generation status together. It returns
// uuid.Nil when there was no text to keep, and ErrNotFound when the turn is already finished or deleted.
func (d *DB) FinishTurn(ctx context.Context, generationID uuid.UUID, res TurnResult) (uuid.UUID, int64, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("begin finish turn: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the branch before the generation, in the same order as BeginTurn.
	var userID, branchID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT user_id, branch_id FROM generations WHERE id = $1`, generationID).Scan(&userID, &branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, 0, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("find generation: %w", err)
	}
	convID, head, revision, err := lockBranch(ctx, tx, userID, branchID)
	if err != nil {
		return uuid.Nil, 0, err
	}

	var question uuid.UUID
	var model, intent, source *string
	err = tx.QueryRow(ctx, `
		UPDATE generations
		   SET status = $2, checkpoint_seq = $3, error_class = NULLIF($4, ''), completed_at = now(),
		       partial_content = '', partial_thinking = ''
		 WHERE id = $1 AND `+activeGeneration+`
		RETURNING user_message_id, model, intent, route_source
	`, generationID, res.Status, res.Seq, res.ErrorClass).Scan(&question, &model, &intent, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, 0, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("finish generation: %w", err)
	}

	replyID := uuid.Nil
	if content := storable(res.Content); strings.TrimSpace(content) != "" {
		status := map[string]string{"completed": "complete", "failed": "failed"}[res.Status]
		if status == "" {
			status = "interrupted"
		}
		replyID = newUUIDv7()
		if _, err := tx.Exec(ctx, `
			INSERT INTO messages (id, conversation_id, parent_id, role, content, thinking, model, prompt_version, intent,
			                      route_source, status, prompt_tokens, output_tokens, ttft_ms, total_ms)
			VALUES ($1, $2, $3, 'assistant', $4, NULLIF($5, ''), $6, NULLIF($7, ''), $8, $9, $10,
			        NULLIF($11, 0), NULLIF($12, 0), NULLIF($13, 0), NULLIF($14, 0))
		`, replyID, convID, question, content, storable(res.Thinking), model, res.PromptVersion, intent, source, status,
			res.PromptTokens, res.OutputTokens, int(res.TTFT.Milliseconds()), int(res.Total.Milliseconds())); err != nil {
			return uuid.Nil, 0, fmt.Errorf("insert reply: %w", err)
		}
		// The head moves only if it still points at the question, so a reply never hides newer work.
		if head != nil && *head == question {
			revision++
			if _, err := tx.Exec(ctx, `UPDATE branches SET head_message_id = $1, revision = $2 WHERE id = $3`, replyID, revision, branchID); err != nil {
				return uuid.Nil, 0, fmt.Errorf("advance branch to reply: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE conversations SET updated_at = now() WHERE id = $1`, convID); err != nil {
			return uuid.Nil, 0, fmt.Errorf("touch conversation: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, 0, fmt.Errorf("commit finish turn: %w", err)
	}
	return replyID, revision, nil
}

// RecoverInterrupted closes generations left active by a previous process and keeps their last
// checkpoint as an interrupted reply. Call it once at startup, before serving requests.
func (d *DB) RecoverInterrupted(ctx context.Context) (int, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT id, checkpoint_seq, partial_content, partial_thinking FROM generations WHERE `+activeGeneration)
	if err != nil {
		return 0, fmt.Errorf("find interrupted generations: %w", err)
	}
	type partial struct {
		id  uuid.UUID
		res TurnResult
	}
	left, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (partial, error) {
		p := partial{res: TurnResult{Status: "interrupted", ErrorClass: "restart"}}
		return p, row.Scan(&p.id, &p.res.Seq, &p.res.Content, &p.res.Thinking)
	})
	if err != nil {
		return 0, fmt.Errorf("read interrupted generations: %w", err)
	}
	for _, p := range left {
		if _, _, err := d.FinishTurn(ctx, p.id, p.res); err != nil && !errors.Is(err, ErrNotFound) {
			return 0, err
		}
	}
	return len(left), nil
}

// ActiveGenerations lists the generations still running in a conversation the user owns.
// A nil convID covers all of the user's conversations.
func (d *DB) ActiveGenerations(ctx context.Context, userID uuid.UUID, convID *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT g.id FROM generations g JOIN branches b ON b.id = g.branch_id
		 WHERE g.user_id = $1 AND ($2::uuid IS NULL OR b.conversation_id = $2) AND g.`+activeGeneration, userID, convID)
	if err != nil {
		return nil, fmt.Errorf("list active generations: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// Thread is what the chat view needs to render a branch and to rejoin a running reply.
type Thread struct {
	Messages     []Message  `json:"messages"`
	Revision     int64      `json:"revision"`
	GenerationID *uuid.UUID `json:"generation_id,omitempty"` // set while a reply is being generated
}

// LoadThread returns a branch with its alternatives and attachments.
func (d *DB) LoadThread(ctx context.Context, userID, branchID uuid.UUID) (Thread, error) {
	// Read the generation first: if it finishes in between, the client reconnects and gets a clean 404
	// instead of missing a reply that is in neither place.
	var t Thread
	var convID uuid.UUID
	err := d.Pool.QueryRow(ctx, `
		SELECT b.conversation_id, b.revision,
		       (SELECT g.id FROM generations g WHERE g.branch_id = b.id AND g.`+activeGeneration+` LIMIT 1)
		  FROM branches b JOIN conversations c ON c.id = b.conversation_id
		 WHERE b.id = $1 AND c.user_id = $2
	`, branchID, userID).Scan(&convID, &t.Revision, &t.GenerationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, ErrNotFound
	}
	if err != nil {
		return Thread{}, fmt.Errorf("load branch: %w", err)
	}
	if t.Messages, err = d.GetBranchPath(ctx, userID, branchID); err != nil {
		return Thread{}, err
	}

	index := make(map[uuid.UUID]*Message, len(t.Messages))
	for i := range t.Messages {
		index[t.Messages[i].ID] = &t.Messages[i]
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT array_agg(id ORDER BY created_at, id) FROM messages
		 WHERE conversation_id = $1 GROUP BY parent_id, role HAVING count(*) > 1
	`, convID)
	if err != nil {
		return Thread{}, fmt.Errorf("load alternatives: %w", err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowTo[[]uuid.UUID])
	if err != nil {
		return Thread{}, fmt.Errorf("read alternatives: %w", err)
	}
	for _, ids := range groups {
		for _, id := range ids {
			if m := index[id]; m != nil {
				m.Siblings = ids
			}
		}
	}
	files, err := d.messageFiles(ctx, userID, convID, false)
	if err != nil {
		return Thread{}, err
	}
	for id, list := range files {
		if m := index[id]; m != nil {
			m.Files = list
		}
	}
	return t, nil
}

// SelectAlternative moves the branch head to the newest message below the chosen edit or reply.
func (d *DB) SelectAlternative(ctx context.Context, userID, branchID, messageID uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin select alternative: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	convID, _, _, err := lockBranch(ctx, tx, userID, branchID)
	if err != nil {
		return err
	}
	if err := branchBusy(ctx, tx, branchID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		WITH RECURSIVE walk AS (
			SELECT id, 0 AS depth FROM messages WHERE id = $1 AND conversation_id = $2
			UNION ALL
			SELECT n.id, w.depth + 1
			  FROM walk w
			 CROSS JOIN LATERAL (
			       SELECT m.id FROM messages m
			        WHERE m.conversation_id = $2 AND m.parent_id = w.id
			        ORDER BY m.created_at DESC, m.id DESC LIMIT 1) n
		)
		UPDATE branches SET head_message_id = leaf.id, revision = revision + 1
		  FROM (SELECT id FROM walk ORDER BY depth DESC LIMIT 1) leaf
		 WHERE branches.id = $3
	`, messageID, convID, branchID)
	if err != nil {
		return fmt.Errorf("select alternative: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}
