-- B042 (inbox slice): durable, per-recipient notices of things that need a person's (or an agent's) attention:
-- work submitted for review, a question from an agent, an answer, a decision on submitted work, an
-- assignment, new work filed into triage, and a budget warning.
--
-- An item is created in the same transaction as the change that caused it, so a notice can never be
-- missing for something that happened, or exist for something that did not. dedupe_key is unique per
-- recipient, so a retried or replayed change cannot create a second notice.
--
-- Only read_ms and done_ms ever change, and each only when the recipient says so. Nothing is deleted, and
-- nothing here stores free text written by another person beyond a short issue title and, for a returned
-- piece of work, the reviewer's reason: those are what the notice is about.
CREATE TABLE inbox_item(
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 id TEXT NOT NULL UNIQUE,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 recipient_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('review_requested','input_requested','input_answered','work_accepted','work_returned','work_reopened','assigned','triage_filed','budget_alert')),
 issue_id TEXT REFERENCES issue(id),
 subject_kind TEXT NOT NULL CHECK(subject_kind IN ('issue','submission','attempt','budget_alert')),
 subject_id TEXT NOT NULL,
 dedupe_key TEXT NOT NULL,
 summary TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '{}',
 by_id TEXT REFERENCES actor(id),
 created_ms INTEGER NOT NULL,
 read_ms INTEGER,
 done_ms INTEGER,
 UNIQUE(recipient_id, dedupe_key));
CREATE INDEX inbox_item_open ON inbox_item(recipient_id, done_ms, seq);

CREATE TRIGGER inbox_item_no_delete BEFORE DELETE ON inbox_item BEGIN SELECT RAISE(ABORT,'inbox items are never deleted'); END;
CREATE TRIGGER inbox_item_frozen BEFORE UPDATE ON inbox_item
 WHEN new.seq<>old.seq OR new.id<>old.id OR new.workspace_id<>old.workspace_id OR new.recipient_id<>old.recipient_id OR new.kind<>old.kind
   OR new.issue_id IS NOT old.issue_id OR new.subject_kind<>old.subject_kind OR new.subject_id<>old.subject_id OR new.dedupe_key<>old.dedupe_key
   OR new.summary<>old.summary OR new.detail<>old.detail OR new.by_id IS NOT old.by_id OR new.created_ms<>old.created_ms
BEGIN SELECT RAISE(ABORT,'an inbox item only changes whether it was read or handled'); END;

-- A person's choice about which kinds of notice they want. No row means the default (on). Agents have no
-- preferences: what reaches an agent is what it needs to do its work.
CREATE TABLE inbox_preference(
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL,
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 set_ms INTEGER NOT NULL,
 PRIMARY KEY(actor_id, kind));
