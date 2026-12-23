-- What came from the earlier app, so that an import can be repeated without copies. An entry stays when the person
-- deletes the chat: importing again must not bring it back.
CREATE TABLE import_ledger (
  user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL CHECK (kind IN ('conversation','image','document')),
  legacy_id   TEXT NOT NULL,
  new_id      UUID NOT NULL,
  imported_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, kind, legacy_id)
);
