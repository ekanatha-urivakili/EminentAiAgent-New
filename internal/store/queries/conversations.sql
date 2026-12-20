-- name: GetBranchPath :many
WITH RECURSIVE path AS (
  SELECT m.id, m.parent_id, m.role, m.content, m.prompt_suffix, m.thinking, m.model, m.status, 0 AS depth
    FROM messages m
    JOIN branches b ON b.head_message_id = m.id
    JOIN conversations c ON c.id = b.conversation_id
   WHERE b.id = $1 AND c.user_id = $2
  UNION ALL
  SELECT m.id, m.parent_id, m.role, m.content, m.prompt_suffix, m.thinking, m.model, m.status, p.depth + 1
    FROM messages m
    JOIN path p ON m.id = p.parent_id
)
SELECT id, parent_id, role, content, prompt_suffix, thinking, model, status
  FROM path
 ORDER BY depth DESC;
