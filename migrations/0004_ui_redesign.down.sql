DROP TABLE IF EXISTS notifications;

DROP INDEX IF EXISTS ix_files_user_space;
ALTER TABLE files DROP COLUMN IF EXISTS project_id;
ALTER TABLE files DROP CONSTRAINT IF EXISTS files_kind_check;
ALTER TABLE files ADD CONSTRAINT files_kind_check
  CHECK (kind IN ('attachment','generated','cv'));

DROP INDEX IF EXISTS ix_conversations_project;
ALTER TABLE conversations DROP COLUMN IF EXISTS project_id;

DROP TABLE IF EXISTS projects;
