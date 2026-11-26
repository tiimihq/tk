-- B027: where an issue came from, and what happened when one was merged into another.
-- Both tables are immutable history: a filing's provenance and a merge decision are never edited.
CREATE TABLE issue_source(
 issue_id TEXT PRIMARY KEY REFERENCES issue(id),
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 creator_id TEXT NOT NULL REFERENCES actor(id),
 created_via TEXT NOT NULL CHECK(created_via IN ('person','agent')),
 -- The run the filer was in when it found the work, and that run's issue. Verified to be the filer's own.
 source_attempt_id TEXT REFERENCES attempt(id),
 source_issue_id TEXT REFERENCES issue(id),
 -- The filer's own stable key for "this finding". The same filer repeating a key gets the same issue back.
 dedupe_key TEXT,
 created_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX issue_source_dedupe ON issue_source(workspace_id, creator_id, dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE TRIGGER issue_source_no_update BEFORE UPDATE ON issue_source BEGIN SELECT RAISE(ABORT,'issue provenance is immutable'); END;
CREATE TRIGGER issue_source_no_delete BEFORE DELETE ON issue_source BEGIN SELECT RAISE(ABORT,'issue provenance is immutable'); END;

CREATE TABLE issue_merge(
 duplicate_id TEXT PRIMARY KEY REFERENCES issue(id),
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 into_id TEXT NOT NULL REFERENCES issue(id),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 reason TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 CHECK(duplicate_id<>into_id));
CREATE INDEX issue_merge_into ON issue_merge(into_id);
CREATE TRIGGER issue_merge_no_update BEFORE UPDATE ON issue_merge BEGIN SELECT RAISE(ABORT,'merge decisions are immutable'); END;
CREATE TRIGGER issue_merge_no_delete BEFORE DELETE ON issue_merge BEGIN SELECT RAISE(ABORT,'merge decisions are immutable'); END;
