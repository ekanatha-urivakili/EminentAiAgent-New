-- Second sign-in step: authenticator app codes, passkeys (Touch ID, Face ID) and recovery codes.

CREATE TABLE user_mfa (
  user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  totp_nonce        BYTEA,   -- the secret is sealed with the data key, never stored in the clear
  totp_secret       BYTEA,
  totp_confirmed_at TIMESTAMPTZ,
  totp_last_step    BIGINT NOT NULL DEFAULT 0, -- a code works once
  failed_codes      INTEGER NOT NULL DEFAULT 0,
  locked_until      TIMESTAMPTZ
);

CREATE TABLE mfa_recovery_codes (
  user_id   UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash BYTEA NOT NULL,
  PRIMARY KEY (user_id, code_hash)
);

CREATE TABLE passkeys (
  id            UUID PRIMARY KEY,
  user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id BYTEA NOT NULL UNIQUE,
  public_key    BYTEA NOT NULL,
  sign_count    BIGINT NOT NULL DEFAULT 0,
  name          TEXT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_used_at  TIMESTAMPTZ
);
CREATE INDEX ix_passkeys_user ON passkeys (user_id);

-- Short-lived, single-use state between two steps. user_id is empty for a sign-in without a password.
CREATE TABLE auth_challenges (
  token_hash BYTEA PRIMARY KEY,
  user_id    UUID REFERENCES users(id) ON DELETE CASCADE,
  purpose    TEXT NOT NULL CHECK (purpose IN ('login','passkey_login','passkey_register')),
  challenge  BYTEA NOT NULL,
  attempts   INTEGER NOT NULL DEFAULT 0,
  expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX ix_auth_challenges_expiry ON auth_challenges (expires_at);

-- When the password was last confirmed in this session. Empty means at sign-in.
ALTER TABLE sessions ADD COLUMN reauth_at TIMESTAMPTZ;
