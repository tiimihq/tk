-- B042 (project and sprint slice): notices for project health, milestone outcomes and sprint start and
-- close. These are about a project, milestone or sprint rather than one issue, so issue_id stays empty and
-- the subject names what the notice is about.
--
-- SQLite cannot widen a CHECK in place, so the table is rebuilt with the same columns, the same unique
-- key, the same index and the same two triggers. Every existing row is copied unchanged, in order, with
-- its sequence number, so a cursor held by a client stays valid.
CREATE TABLE inbox_item_new(
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 id TEXT NOT NULL UNIQUE,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 recipient_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('review_requested','input_requested','input_answered','work_accepted','work_returned','work_reopened','assigned','triage_filed','budget_alert','project_health','milestone_state','sprint_started','sprint_closed')),
 issue_id TEXT REFERENCES issue(id),
 subject_kind TEXT NOT NULL CHECK(subject_kind IN ('issue','submission','attempt','budget_alert','project','milestone','sprint')),
 subject_id TEXT NOT NULL,
 dedupe_key TEXT NOT NULL,
 summary TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '{}',
 by_id TEXT REFERENCES actor(id),
 created_ms INTEGER NOT NULL,
 read_ms INTEGER,
 done_ms INTEGER,
 UNIQUE(recipient_id, dedupe_key));
INSERT INTO inbox_item_new(seq,id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,detail,by_id,created_ms,read_ms,done_ms)
 SELECT seq,id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,detail,by_id,created_ms,read_ms,done_ms FROM inbox_item ORDER BY seq;
DROP TABLE inbox_item;
ALTER TABLE inbox_item_new RENAME TO inbox_item;
CREATE INDEX inbox_item_open ON inbox_item(recipient_id, done_ms, seq);

CREATE TRIGGER inbox_item_no_delete BEFORE DELETE ON inbox_item BEGIN SELECT RAISE(ABORT,'inbox items are never deleted'); END;
CREATE TRIGGER inbox_item_frozen BEFORE UPDATE ON inbox_item
 WHEN new.seq<>old.seq OR new.id<>old.id OR new.workspace_id<>old.workspace_id OR new.recipient_id<>old.recipient_id OR new.kind<>old.kind
   OR new.issue_id IS NOT old.issue_id OR new.subject_kind<>old.subject_kind OR new.subject_id<>old.subject_id OR new.dedupe_key<>old.dedupe_key
   OR new.summary<>old.summary OR new.detail<>old.detail OR new.by_id IS NOT old.by_id OR new.created_ms<>old.created_ms
BEGIN SELECT RAISE(ABORT,'an inbox item only changes whether it was read or handled'); END;
