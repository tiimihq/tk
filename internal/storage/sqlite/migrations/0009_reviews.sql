-- B030: handoffs, evidence and review decisions.
-- A submission freezes what a worker offers for review. A person's decision is bound to it by a
-- review token (a digest of the brief it was judged against plus the exact evidence), so an
-- approval cannot outlive a change to the work or to the evidence.
CREATE TABLE submission(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 number INTEGER NOT NULL CHECK(number>0),
 attempt_id TEXT NOT NULL REFERENCES attempt(id),
 submitted_by TEXT NOT NULL REFERENCES actor(id),
 state TEXT NOT NULL CHECK(state IN ('pending','accepted','returned','withdrawn','reopened')),
 brief TEXT NOT NULL,                 -- the brief the work is to be judged against, as it was then
 brief_sha256 TEXT NOT NULL,
 attempt_brief_changed TEXT NOT NULL DEFAULT '[]', -- what changed between the attempt starting and the submission
 issue_revision INTEGER NOT NULL,
 review_token TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 submitted_ms INTEGER NOT NULL,
 decided_ms INTEGER,
 decided_by TEXT REFERENCES actor(id),
 decision_reason TEXT NOT NULL DEFAULT '',
 UNIQUE(issue_id, number));
-- One submission awaits a decision per issue; the database refuses a second.
CREATE UNIQUE INDEX submission_one_pending ON submission(issue_id) WHERE state='pending';
CREATE INDEX submission_pending ON submission(workspace_id, state, submitted_ms);

-- Evidence is immutable once submitted. The triggers make that true even for a writer that
-- goes around the application.
CREATE TABLE evidence(
 id TEXT PRIMARY KEY,
 submission_id TEXT NOT NULL REFERENCES submission(id),
 position INTEGER NOT NULL CHECK(position>=0),
 kind TEXT NOT NULL CHECK(kind IN ('check','commit','link','artifact','note')),
 label TEXT NOT NULL,
 detail TEXT NOT NULL,
 UNIQUE(submission_id, position));
CREATE TRIGGER evidence_no_update BEFORE UPDATE ON evidence BEGIN SELECT RAISE(ABORT,'evidence is immutable'); END;
CREATE TRIGGER evidence_no_delete BEFORE DELETE ON evidence BEGIN SELECT RAISE(ABORT,'evidence is immutable'); END;

-- What the next worker (or reviewer) needs to know. A "pause" handoff is left when stopping
-- without submitting; a "submission" handoff accompanies a submission.
CREATE TABLE handoff(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 attempt_id TEXT NOT NULL REFERENCES attempt(id),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 submission_id TEXT REFERENCES submission(id),
 kind TEXT NOT NULL CHECK(kind IN ('pause','submission')),
 done TEXT NOT NULL DEFAULT '',
 next TEXT NOT NULL DEFAULT '',
 failed_approaches TEXT NOT NULL DEFAULT '[]',
 questions TEXT NOT NULL DEFAULT '[]',
 created_ms INTEGER NOT NULL);
CREATE INDEX handoff_issue ON handoff(issue_id, created_ms);

-- Append-only history of everything that happened to a submission, including reopening accepted work.
CREATE TABLE review_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 submission_id TEXT NOT NULL REFERENCES submission(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('submitted','accepted','returned','withdrawn','reopened','brief_changed')),
 payload TEXT NOT NULL DEFAULT '{}');
CREATE INDEX review_event_submission ON review_event(submission_id, id);
