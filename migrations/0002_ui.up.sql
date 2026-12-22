-- Web UI support: uploaded images for chat turns and public, read-only conversation shares.

-- Image bytes uploaded by the chat composer. Owner-scoped; referenced from message content.
CREATE TABLE uploads (
  id         UUID PRIMARY KEY,
  user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_type TEXT NOT NULL CHECK (media_type IN ('image/png','image/jpeg','image/webp','image/gif')),
  bytes      BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_uploads_user ON uploads (user_id);

-- One active share per conversation. Only the SHA-256 of the bearer token is stored; re-sharing
-- rotates the token, which invalidates the previous link. snapshot_json is frozen at share time.
CREATE TABLE shares (
  token_hash      BYTEA PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id UUID NOT NULL UNIQUE REFERENCES conversations(id) ON DELETE CASCADE,
  snapshot_json   JSONB NOT NULL,
  upload_ids      UUID[] NOT NULL DEFAULT '{}',
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
