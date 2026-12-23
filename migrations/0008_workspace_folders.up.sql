-- Project folders that a person lets agents use. path is relative to root, the folder of the Mac that is
-- mounted into workspace-runner. root is part of the permission: after WORKSPACE_ROOT changes, the same path
-- is another folder, so it has to be allowed again.
CREATE TABLE workspace_folders (
  id         UUID PRIMARY KEY,
  user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  root       TEXT NOT NULL,
  path       TEXT NOT NULL,
  access     TEXT NOT NULL CHECK (access IN ('read','write')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, root, path)
);
