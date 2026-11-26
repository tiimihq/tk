-- B025: attempts. A claim is the right to execute; an attempt is one concrete execution under
-- it. Its lifecycle is independent of the issue's: a process stopping never resets an issue.
CREATE TABLE attempt(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 number INTEGER NOT NULL CHECK(number>0),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 claim_id TEXT REFERENCES claim(id),
 state TEXT NOT NULL CHECK(state IN ('running','waiting','interrupted','succeeded','failed','canceled')),
 resumes_attempt_id TEXT REFERENCES attempt(id),
 -- Frozen when the attempt starts: what the executor was told and what it ran as.
 issue_revision INTEGER NOT NULL,
 brief TEXT NOT NULL,
 brief_sha256 TEXT NOT NULL,
 profile TEXT,
 profile_revision INTEGER,
 started_ms INTEGER NOT NULL,
 ended_ms INTEGER,
 end_reason TEXT NOT NULL DEFAULT '',
 summary TEXT NOT NULL DEFAULT '',
 UNIQUE(issue_id, number));
-- At most one attempt is executing an issue at a time; the database refuses a second.
CREATE UNIQUE INDEX attempt_one_active ON attempt(issue_id) WHERE state IN ('running','waiting');
CREATE INDEX attempt_claim ON attempt(claim_id);

-- External sessions (a Claude Code session, a T3 thread...) and the child executions beneath
-- them. An external session is attributed to exactly one attempt, so usage cannot be counted twice.
CREATE TABLE attempt_session(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 attempt_id TEXT NOT NULL REFERENCES attempt(id),
 parent_id TEXT REFERENCES attempt_session(id),
 kind TEXT NOT NULL CHECK(kind IN ('session','child')),
 harness TEXT NOT NULL,
 external_id TEXT NOT NULL,
 external_url TEXT NOT NULL DEFAULT '',
 label TEXT NOT NULL DEFAULT '',
 attached_ms INTEGER NOT NULL,
 ended_ms INTEGER,
 UNIQUE(workspace_id, harness, external_id));
CREATE INDEX attempt_session_attempt ON attempt_session(attempt_id);

-- Append-only. Events that arrive after an attempt ended are kept and flagged late; they never
-- change state. dedupe_key lets an externally sourced observation arrive more than once and
-- be attached once.
CREATE TABLE attempt_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 attempt_id TEXT NOT NULL REFERENCES attempt(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('started','progress','note','question','answer','session_attached','child_attached','child_ended','brief_changed','interrupted','finished','canceled')),
 late INTEGER NOT NULL DEFAULT 0 CHECK(late IN (0,1)),
 dedupe_key TEXT,
 session_id TEXT REFERENCES attempt_session(id),
 payload TEXT NOT NULL DEFAULT '{}');
CREATE UNIQUE INDEX attempt_event_dedupe ON attempt_event(attempt_id, dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE INDEX attempt_event_attempt ON attempt_event(attempt_id, id);
