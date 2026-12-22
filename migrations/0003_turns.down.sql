DROP INDEX IF EXISTS ix_message_attachments_file;
DROP INDEX IF EXISTS uq_generations_active_branch;
ALTER TABLE generations
  DROP COLUMN IF EXISTS route_source,
  DROP COLUMN IF EXISTS intent,
  DROP COLUMN IF EXISTS model,
  DROP COLUMN IF EXISTS user_message_id;
ALTER TABLE conversations DROP COLUMN IF EXISTS pinned_at;
