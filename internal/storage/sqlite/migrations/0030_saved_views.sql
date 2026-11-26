-- B016: saved views. A view is a named search a person saved for the workspace: the filters and text, never results.
CREATE TABLE saved_view(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 name TEXT NOT NULL,
 query TEXT NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1);
CREATE UNIQUE INDEX saved_view_name ON saved_view(workspace_id, lower(name));
