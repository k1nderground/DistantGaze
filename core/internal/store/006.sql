CREATE TABLE transfer_tasks(scope TEXT NOT NULL, instance TEXT NOT NULL, id TEXT PRIMARY KEY, direction TEXT NOT NULL, path TEXT NOT NULL, source_version TEXT NOT NULL, size INTEGER NOT NULL, state TEXT NOT NULL, bytes INTEGER NOT NULL DEFAULT 0, sha256 TEXT NOT NULL DEFAULT '', code TEXT NOT NULL DEFAULT '', lease TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL, updated INTEGER NOT NULL);
CREATE INDEX transfer_scope ON transfer_tasks(scope,instance,created);
CREATE TABLE transfer_settings(scope TEXT PRIMARY KEY, parallel INTEGER NOT NULL CHECK(parallel BETWEEN 1 AND 4));
ALTER TABLE explorer ADD COLUMN layout_revision INTEGER NOT NULL DEFAULT 0;
