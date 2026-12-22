package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DeleteMessage removes one message and keeps the rest of the chat: what followed it moves up to
// its parent. Images and documents that nothing else uses go with it. A share link holds its own copy
// of the chat and is not changed. While a reply is being written in the chat it returns ErrBranchBusy.
func (d *DB) DeleteMessage(ctx context.Context, userID, messageID uuid.UUID) error {
	return d.tx(ctx, func(tx pgx.Tx) error {
		var convID uuid.UUID
		var parentID *uuid.UUID
		var role string
		var uploadIDs []string
		err := tx.QueryRow(ctx, `
			SELECT m.conversation_id, m.parent_id, m.role,
			       ARRAY(SELECT lower(ref[1]) FROM regexp_matches(m.content, $3, 'g') AS ref)
			  FROM messages m JOIN conversations c ON c.id = m.conversation_id
			 WHERE m.id = $1 AND c.user_id = $2
		`, messageID, userID, uploadIDPattern).Scan(&convID, &parentID, &role, &uploadIDs)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("find message: %w", err)
		}
		// The lock every new turn takes, on all branches of the chat, so none can start meanwhile.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM branches WHERE conversation_id = $1 ORDER BY id FOR UPDATE`, convID); err != nil {
			return fmt.Errorf("lock branches: %w", err)
		}
		var busy bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM generations g JOIN branches b ON b.id = g.branch_id
			                WHERE b.conversation_id = $1 AND g.`+activeGeneration+`)
		`, convID).Scan(&busy); err != nil {
			return fmt.Errorf("check for a running reply: %w", err)
		}
		if busy {
			return ErrBranchBusy
		}
		var fileIDs []uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(array_agg(file_id), '{}') FROM message_attachments WHERE message_id = $1
		`, messageID).Scan(&fileIDs); err != nil {
			return fmt.Errorf("find message files: %w", err)
		}

		// A branch that ends here ends at what followed it instead; failing that, at another version of
		// this message, so that it shows next; failing that, at the message before.
		if _, err := tx.Exec(ctx, `
			WITH RECURSIVE walk AS (
				(SELECT id, 0 AS depth FROM messages
				  WHERE conversation_id = $2 AND id <> $1 AND role = $4 AND parent_id IS NOT DISTINCT FROM $3
				    AND NOT EXISTS (SELECT 1 FROM messages x WHERE x.conversation_id = $2 AND x.parent_id = $1)
				  ORDER BY created_at DESC, id DESC LIMIT 1)
				UNION ALL
				SELECT n.id, w.depth + 1
				  FROM walk w
				 CROSS JOIN LATERAL (
				       SELECT m.id FROM messages m
				        WHERE m.conversation_id = $2 AND m.parent_id = w.id
				        ORDER BY m.created_at DESC, m.id DESC LIMIT 1) n
			)
			UPDATE branches SET head_message_id = COALESCE((SELECT id FROM walk ORDER BY depth DESC LIMIT 1), $3)
			 WHERE conversation_id = $2 AND head_message_id = $1
		`, messageID, convID, parentID, role); err != nil {
			return fmt.Errorf("move branch heads: %w", err)
		}
		// Deleting a message cascades to its replies, so they are moved first.
		for _, stmt := range []string{
			`UPDATE messages SET parent_id = $3 WHERE conversation_id = $2 AND parent_id = $1`,
			`DELETE FROM messages WHERE id = $1 AND conversation_id = $2 AND parent_id IS NOT DISTINCT FROM $3`,
		} {
			if _, err := tx.Exec(ctx, stmt, messageID, convID, parentID); err != nil {
				return fmt.Errorf("delete message: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE branches SET revision = revision + 1 WHERE conversation_id = $1`, convID); err != nil {
			return fmt.Errorf("advance revisions: %w", err)
		}
		return deleteUnused(ctx, tx, userID, uploadIDs, fileIDs)
	})
}
