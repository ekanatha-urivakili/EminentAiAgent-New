-- Server-owned chat turns: the gateway, not the browser, saves the question and the reply.

ALTER TABLE conversations ADD COLUMN pinned_at TIMESTAMPTZ;

ALTER TABLE generations
  ADD COLUMN user_message_id UUID REFERENCES messages(id) ON DELETE CASCADE,
  ADD COLUMN model           TEXT,
  ADD COLUMN intent          TEXT,
  ADD COLUMN route_source    TEXT;

-- One active writer per branch, enforced by the database and not only by the application.
CREATE UNIQUE INDEX uq_generations_active_branch ON generations (branch_id)
  WHERE status IN ('queued','running','cancel_requested');

CREATE INDEX ix_message_attachments_file ON message_attachments (file_id);
