ALTER TABLE workspaces ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
UPDATE workspaces SET position=(SELECT count(*) FROM workspaces AS earlier WHERE earlier.rowid<=workspaces.rowid);
