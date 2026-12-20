-- EminentAI Local PostgreSQL 17 Initial Schema
-- Primary keys use application-generated UUIDv7 for time-ordered B-tree locality.

CREATE TABLE users (
  id            UUID PRIMARY KEY,
  email         TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  is_admin      BOOLEAN NOT NULL DEFAULT false,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_users_email ON users (LOWER(email));

CREATE TABLE sessions (
  token_hash   BYTEA PRIMARY KEY,
  user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at   TIMESTAMPTZ NOT NULL,
  revoked_at   TIMESTAMPTZ
);
CREATE INDEX ix_sessions_user ON sessions (user_id);

CREATE TABLE password_resets (
  token_hash BYTEA PRIMARY KEY,
  user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at TIMESTAMPTZ NOT NULL,
  used_at    TIMESTAMPTZ
);

CREATE TABLE conversations (
  id               UUID PRIMARY KEY,
  user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title            TEXT NOT NULL,
  archived         BOOLEAN NOT NULL DEFAULT false,
  active_branch_id UUID,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_conversations_list ON conversations (user_id, archived, updated_at DESC);

CREATE TABLE messages (
  id              UUID PRIMARY KEY,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  parent_id       UUID,
  role            TEXT NOT NULL CHECK (role IN ('user','assistant','tool','summary')),
  content         TEXT NOT NULL,
  prompt_suffix   TEXT,
  thinking        TEXT,
  model           TEXT,
  model_digest    TEXT,
  prompt_version  TEXT,
  intent          TEXT,
  route_source    TEXT,
  status          TEXT NOT NULL DEFAULT 'complete'
                  CHECK (status IN ('streaming','complete','interrupted','failed')),
  feedback        SMALLINT CHECK (feedback IN (-1, 1)),
  sources_json    JSONB,
  prompt_tokens   INTEGER,
  output_tokens   INTEGER,
  ttft_ms         INTEGER,
  total_ms        INTEGER,
  search_tsv      TSVECTOR GENERATED ALWAYS AS (to_tsvector('english', content)) STORED,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (conversation_id, id),
  FOREIGN KEY (conversation_id, parent_id) REFERENCES messages (conversation_id, id) ON DELETE CASCADE
);
CREATE INDEX ix_messages_parent ON messages (conversation_id, parent_id);
CREATE INDEX ix_messages_conversation ON messages (conversation_id, created_at);
CREATE INDEX ix_messages_search_tsv ON messages USING GIN (search_tsv);

CREATE TABLE branches (
  id              UUID PRIMARY KEY,
  conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  name            TEXT NOT NULL,
  head_message_id UUID,
  revision        BIGINT NOT NULL DEFAULT 1,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  FOREIGN KEY (conversation_id, head_message_id) REFERENCES messages (conversation_id, id) ON DELETE SET NULL
);
CREATE INDEX ix_branches_conversation ON branches (conversation_id);

CREATE TABLE generations (
  id              UUID PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  branch_id       UUID NOT NULL REFERENCES branches(id) ON DELETE CASCADE,
  base_revision   BIGINT NOT NULL,
  idempotency_key TEXT NOT NULL,
  request_hash    BYTEA NOT NULL,
  status          TEXT NOT NULL CHECK (status IN ('queued','running','cancel_requested','completed','cancelled','failed','interrupted')),
  checkpoint_seq  BIGINT NOT NULL DEFAULT 0,
  partial_content TEXT NOT NULL DEFAULT '',
  partial_thinking TEXT NOT NULL DEFAULT '',
  error_class     TEXT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at    TIMESTAMPTZ,
  UNIQUE (user_id, idempotency_key)
);
CREATE INDEX ix_generations_branch_status ON generations (branch_id, status);

CREATE TABLE files (
  id            UUID PRIMARY KEY,
  user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL CHECK (kind IN ('attachment','generated','cv')),
  sha256        BYTEA NOT NULL,
  storage_key   TEXT NOT NULL UNIQUE,
  media_type    TEXT NOT NULL,
  original_name TEXT NOT NULL,
  bytes         BIGINT NOT NULL,
  text_extract  TEXT,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_files_user_kind ON files (user_id, kind, created_at DESC);

CREATE TABLE message_attachments (
  message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  file_id    UUID NOT NULL REFERENCES files(id) ON DELETE RESTRICT,
  position   INTEGER NOT NULL,
  PRIMARY KEY (message_id, position)
);

CREATE TABLE agent_runs (
  id              UUID PRIMARY KEY,
  user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id UUID REFERENCES conversations(id) ON DELETE CASCADE,
  goal            TEXT NOT NULL,
  plan_json       JSONB,
  workspace       TEXT NOT NULL,
  state           TEXT NOT NULL,
  tainted         BOOLEAN NOT NULL DEFAULT false,
  step_budget     INTEGER NOT NULL CHECK (step_budget BETWEEN 1 AND 50),
  tokens_used     INTEGER NOT NULL DEFAULT 0,
  checkpoint_blob BYTEA,
  checkpoint_ver  INTEGER NOT NULL DEFAULT 1,
  halt_reason     TEXT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at     TIMESTAMPTZ
);
CREATE INDEX ix_agent_runs_conversation ON agent_runs (conversation_id, created_at DESC);

CREATE TABLE agent_steps (
  id               UUID PRIMARY KEY,
  run_id           UUID NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
  seq              INTEGER NOT NULL,
  tool             TEXT,
  args_json        JSONB,
  action_digest    BYTEA,
  decision         TEXT,
  result           TEXT,
  result_truncated BOOLEAN NOT NULL DEFAULT false,
  started_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  ended_at         TIMESTAMPTZ,
  UNIQUE (run_id, seq)
);

CREATE TABLE approvals (
  id                 UUID PRIMARY KEY,
  run_id             UUID NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
  step_id            UUID NOT NULL REFERENCES agent_steps(id) ON DELETE CASCADE,
  action_digest      BYTEA NOT NULL,
  workspace_revision TEXT NOT NULL,
  status             TEXT NOT NULL CHECK (status IN ('pending','approved','rejected','expired')),
  expires_at         TIMESTAMPTZ NOT NULL,
  decided_at         TIMESTAMPTZ,
  UNIQUE (run_id, step_id)
);

CREATE TABLE connectors (
  id             UUID PRIMARY KEY,
  user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name           TEXT NOT NULL,
  transport      TEXT NOT NULL CHECK (transport IN ('builtin','stdio','streamable_http')),
  config_json    JSONB NOT NULL,
  enabled        BOOLEAN NOT NULL DEFAULT false,
  policy_profile TEXT NOT NULL DEFAULT 'ask' CHECK (policy_profile IN ('read_only','ask','blocked')),
  UNIQUE (user_id, name)
);

CREATE TABLE connector_secrets (
  connector_id UUID NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  nonce        BYTEA NOT NULL,
  ciphertext   BYTEA NOT NULL,
  PRIMARY KEY (connector_id, name)
);

CREATE TABLE policy_rules (
  id           UUID PRIMARY KEY,
  connector_id UUID NOT NULL REFERENCES connectors(id) ON DELETE CASCADE,
  tool         TEXT NOT NULL,
  scope        TEXT NOT NULL,
  effect       TEXT NOT NULL CHECK (effect IN ('allow','ask','deny')),
  expires_at   TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE work_items (
  id              UUID PRIMARY KEY,
  work_key        TEXT NOT NULL UNIQUE,
  kind            TEXT NOT NULL,
  payload_json    JSONB NOT NULL,
  status          TEXT NOT NULL CHECK (status IN ('pending','leased','completed','failed','dead')),
  fencing_version BIGINT NOT NULL DEFAULT 1,
  attempts        INTEGER NOT NULL DEFAULT 0,
  max_attempts    INTEGER NOT NULL DEFAULT 5,
  next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  lease_expires_at TIMESTAMPTZ,
  last_error      TEXT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ix_work_items_ready ON work_items (status, next_attempt_at);

CREATE TABLE audit_events (
  id              UUID PRIMARY KEY,
  ts              TIMESTAMPTZ NOT NULL DEFAULT now(),
  user_id         UUID REFERENCES users(id) ON DELETE SET NULL,
  actor_type      TEXT NOT NULL CHECK (actor_type IN ('user','agent','system')),
  action          TEXT NOT NULL,
  resource_type   TEXT NOT NULL,
  resource_id     TEXT NOT NULL,
  model_digest    TEXT,
  prompt_version  TEXT,
  policy_decision TEXT,
  tainted         BOOLEAN NOT NULL DEFAULT false,
  outcome_hash    BYTEA
);
CREATE INDEX ix_audit_events_user_ts ON audit_events (user_id, ts DESC);

CREATE TABLE settings (
  user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  key        TEXT NOT NULL,
  value_json JSONB NOT NULL,
  revision   BIGINT NOT NULL DEFAULT 1,
  PRIMARY KEY (user_id, key)
);
