-- F09 backlog and triage: decisions on incoming work are kept as records, never edited or deleted, so "why was this
-- declined?" and "who deferred it until when?" always have an answer. A deferred Triage issue leaves the triage queue
-- until its date (deferred_until, a local calendar date YYYY-MM-DD); any status change clears it.
CREATE TABLE triage_decision(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 kind TEXT NOT NULL CHECK(kind IN ('declined','deferred','undeferred')),
 reason TEXT NOT NULL DEFAULT '' CHECK(length(reason)<=2000),
 until TEXT CHECK(until IS NULL OR until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL,
 CHECK((kind='deferred')=(until IS NOT NULL)),
 CHECK(kind<>'declined' OR length(trim(reason))>0));
CREATE INDEX triage_decision_issue ON triage_decision(issue_id,at_ms);
CREATE TRIGGER triage_decision_no_update BEFORE UPDATE ON triage_decision BEGIN SELECT RAISE(ABORT,'triage decisions are immutable'); END;
CREATE TRIGGER triage_decision_no_delete BEFORE DELETE ON triage_decision BEGIN SELECT RAISE(ABORT,'triage decisions are immutable'); END;
ALTER TABLE issue ADD COLUMN deferred_until TEXT CHECK(deferred_until IS NULL OR deferred_until GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]');
