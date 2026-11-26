-- B008: workflow status categories, comments, aliases and lossless legacy import records.
-- SQLite cannot alter a CHECK, so issue is rebuilt (SQLite's documented 12-step procedure;
-- the runner disables enforcement during the migration and runs foreign_key_check before commit).

CREATE TABLE issue_new(
 id TEXT PRIMARY KEY, identifier TEXT NOT NULL UNIQUE, workspace_id TEXT NOT NULL REFERENCES workspace(id),
 title TEXT NOT NULL, description TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('draft','triage','ready','in_progress','in_review','done','canceled')),
 creator_id TEXT NOT NULL REFERENCES actor(id), owner_id TEXT REFERENCES actor(id), executor_id TEXT REFERENCES actor(id), reviewer_id TEXT REFERENCES actor(id),
 revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 origin TEXT NOT NULL DEFAULT 'native' CHECK(origin IN ('native','import')));
INSERT INTO issue_new(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at)
 SELECT id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at FROM issue;
DROP TRIGGER issue_insert;
DROP TRIGGER issue_update;
DROP TABLE issue;
ALTER TABLE issue_new RENAME TO issue;
CREATE TRIGGER issue_insert AFTER INSERT ON issue BEGIN INSERT INTO issue_fts(id,title,description) VALUES(new.id,new.title,new.description); END;
CREATE TRIGGER issue_update AFTER UPDATE ON issue BEGIN DELETE FROM issue_fts WHERE id=old.id; INSERT INTO issue_fts(id,title,description) VALUES(new.id,new.title,new.description); END;
CREATE INDEX issue_workspace_created ON issue(workspace_id, created_at);

ALTER TABLE actor ADD COLUMN display_name TEXT;
ALTER TABLE actor ADD COLUMN origin TEXT NOT NULL DEFAULT 'native' CHECK(origin IN ('native','import'));

CREATE TABLE comment(
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), issue_id TEXT NOT NULL REFERENCES issue(id),
 author_id TEXT NOT NULL REFERENCES actor(id), body TEXT NOT NULL, created_at TEXT NOT NULL,
 origin TEXT NOT NULL DEFAULT 'native' CHECK(origin IN ('native','import')));
CREATE INDEX comment_issue ON comment(issue_id, created_at);

-- Former identifiers (for example LOC-12) keep resolving to the imported issue.
CREATE TABLE issue_alias(
 workspace_id TEXT NOT NULL REFERENCES workspace(id), alias TEXT NOT NULL, issue_id TEXT NOT NULL REFERENCES issue(id),
 source TEXT NOT NULL, PRIMARY KEY(workspace_id, alias));

CREATE TABLE import_run(
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), actor_id TEXT NOT NULL REFERENCES actor(id),
 source_kind TEXT NOT NULL, source_path TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT NOT NULL,
 summary TEXT NOT NULL, backup_dir TEXT NOT NULL, finalized_at TEXT);

-- Source identity -> Tiimi entity, with the original record kept verbatim so fields Tiimi
-- does not model yet (such as legacy priority) are preserved, not dropped.
CREATE TABLE import_map(
 workspace_id TEXT NOT NULL REFERENCES workspace(id), source_kind TEXT NOT NULL, source_id TEXT NOT NULL,
 entity_kind TEXT NOT NULL CHECK(entity_kind IN ('issue','comment','actor')), entity_id TEXT NOT NULL,
 run_id TEXT NOT NULL REFERENCES import_run(id), source_sha256 TEXT NOT NULL, payload TEXT NOT NULL,
 PRIMARY KEY(workspace_id, source_kind, source_id, entity_kind));

-- Raw legacy usage observations exactly as recorded. Not normalized, priced or allocated
-- (B031). dedupe_key is the original idempotencyKey, or a content hash when there was none.
CREATE TABLE raw_usage_event(
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), issue_key TEXT NOT NULL,
 issue_id TEXT REFERENCES issue(id), source TEXT NOT NULL, dedupe_key TEXT NOT NULL, payload TEXT NOT NULL,
 run_id TEXT NOT NULL REFERENCES import_run(id), UNIQUE(workspace_id, issue_key, dedupe_key));
