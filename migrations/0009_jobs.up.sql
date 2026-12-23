-- What a person looks for, and when the search runs. The key of the job board is encrypted.
CREATE TABLE job_profiles (
  user_id        UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  search_json    JSONB NOT NULL,
  scheduled      BOOLEAN NOT NULL DEFAULT false,
  run_at         TEXT NOT NULL DEFAULT '10:00',
  time_zone      TEXT NOT NULL DEFAULT 'Europe/London',
  scheduled_since TIMESTAMPTZ NOT NULL DEFAULT now(), -- a new schedule does not catch up on earlier days
  mail_digest    BOOLEAN NOT NULL DEFAULT false,
  cv_file_id     UUID REFERENCES files(id) ON DELETE SET NULL,
  key_nonce      BYTEA,
  key_cipher     BYTEA,
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE job_listings (
  id           UUID PRIMARY KEY,
  user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  source       TEXT NOT NULL CHECK (source IN ('reed','import')),
  external_id  TEXT NOT NULL,
  posting_json JSONB NOT NULL,
  state        TEXT NOT NULL DEFAULT 'new' CHECK (state IN ('new','saved','applied','hidden')),
  first_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_seen    TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, source, external_id)
);

-- occurrence is the local day of a planned run, and empty for one that a person started. It is unique, so a
-- restart or a second worker cannot run a day twice.
CREATE TABLE job_runs (
  id            UUID PRIMARY KEY,
  user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  occurrence    DATE,
  status        TEXT NOT NULL CHECK (status IN ('running','done','failed','skipped')),
  sources_json  JSONB NOT NULL DEFAULT '[]',
  rejected_json JSONB NOT NULL DEFAULT '{}',
  matched       INTEGER NOT NULL DEFAULT 0,
  recommended   INTEGER NOT NULL DEFAULT 0,
  fresh         INTEGER NOT NULL DEFAULT 0, -- recommended, and not seen in an earlier run
  mail_status   TEXT NOT NULL DEFAULT 'none' CHECK (mail_status IN ('none','pending','sending','sent','failed')),
  started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at   TIMESTAMPTZ,
  UNIQUE (user_id, occurrence)
);
CREATE INDEX ix_job_runs_user ON job_runs (user_id, started_at DESC);
CREATE UNIQUE INDEX uq_job_runs_running ON job_runs (user_id) WHERE status = 'running';

CREATE TABLE job_results (
  run_id     UUID NOT NULL REFERENCES job_runs(id) ON DELETE CASCADE,
  listing_id UUID NOT NULL REFERENCES job_listings(id) ON DELETE CASCADE,
  is_new     BOOLEAN NOT NULL,
  match_json JSONB NOT NULL,
  score      INTEGER NOT NULL,
  PRIMARY KEY (run_id, listing_id)
);
CREATE INDEX ix_job_results_listing ON job_results (listing_id);
