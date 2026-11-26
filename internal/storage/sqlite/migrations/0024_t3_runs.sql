-- B048: runs Tiimi started in T3 Code.
--
-- A run is the dispatch of one attempt to T3: what was sent, the thread and run T3 reports, what was
-- asked of it (cancel), and how it ended. It does not replace the attempt: the attempt, the claim and
-- the issue keep their own lifecycles, and a run finishing is never acceptance.

-- The link records whether the sign-in includes the operate scope, and whether a person turned launching on.
-- Launching is off by default and is turned off again by any reconnect that no longer grants operate.
ALTER TABLE t3_link ADD COLUMN operate_granted INTEGER NOT NULL DEFAULT 0 CHECK(operate_granted IN (0,1));
ALTER TABLE t3_link ADD COLUMN launch_enabled INTEGER NOT NULL DEFAULT 0 CHECK(launch_enabled IN (0,1));

CREATE TABLE t3_run(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 attempt_id TEXT NOT NULL UNIQUE REFERENCES attempt(id),
 claim_id TEXT NOT NULL,
 agent_id TEXT NOT NULL REFERENCES actor(id),
 -- launching: the attempt exists, T3 has not confirmed the launch. active: T3 has a thread and a run.
 -- ended: T3 reported a final status, or a person or Tiimi ended it; outcome says how.
 phase TEXT NOT NULL CHECK(phase IN ('launching','active','ended')),
 -- The last status T3 reported for the thread, verbatim from a fixed set, or 'unknown' for anything else.
 t3_status TEXT NOT NULL DEFAULT '',
 outcome TEXT NOT NULL DEFAULT '' CHECK(outcome IN ('','completed','failed','cancelled','interrupted','rolled_back','launch_abandoned','lease_lapsed')),
 thread_id TEXT,
 t3_run_id TEXT,
 -- The retry key sent to T3 with the launch: the same key always returns the same thread.
 client_request_id TEXT NOT NULL UNIQUE,
 -- The thread title; it carries a unique marker, which is how the thread's session log is found later.
 title TEXT NOT NULL,
 title_marker TEXT NOT NULL UNIQUE,
 prompt TEXT NOT NULL,
 instance TEXT NOT NULL,
 driver TEXT NOT NULL DEFAULT '',
 model TEXT NOT NULL,
 runtime_mode TEXT NOT NULL,
 t3_project_id TEXT,
 scratch INTEGER NOT NULL DEFAULT 0 CHECK(scratch IN (0,1)),
 cancel_requested_ms INTEGER,
 cancel_acked_ms INTEGER,
 cancel_reason TEXT NOT NULL DEFAULT '',
 cancel_by TEXT REFERENCES actor(id),
 launch_tries INTEGER NOT NULL DEFAULT 0,
 last_try_ms INTEGER,
 last_error TEXT NOT NULL DEFAULT '',
 launched_by TEXT NOT NULL REFERENCES actor(id),
 created_ms INTEGER NOT NULL,
 launched_ms INTEGER,
 last_seen_ms INTEGER,
 ended_ms INTEGER,
 -- The provider session whose log was matched to this run by its title marker, once found.
 log_session_id TEXT,
 log_bound_ms INTEGER,
 CHECK((t3_project_id IS NOT NULL) <> (scratch = 1)));
CREATE INDEX t3_run_issue ON t3_run(issue_id, created_ms);
CREATE INDEX t3_run_open ON t3_run(workspace_id) WHERE phase <> 'ended';
CREATE TRIGGER t3_run_no_delete BEFORE DELETE ON t3_run BEGIN SELECT RAISE(ABORT,'T3 runs are kept'); END;
-- An ended run is final. Nothing about it changes afterwards, except binding its log session.
CREATE TRIGGER t3_run_final BEFORE UPDATE ON t3_run WHEN old.phase='ended'
 AND (new.phase<>old.phase OR new.outcome<>old.outcome OR new.t3_status<>old.t3_status OR new.thread_id IS NOT old.thread_id OR new.ended_ms IS NOT old.ended_ms OR new.attempt_id<>old.attempt_id)
BEGIN SELECT RAISE(ABORT,'an ended T3 run is final'); END;
-- What was sent never changes.
CREATE TRIGGER t3_run_sent_is_fixed BEFORE UPDATE ON t3_run
 WHEN new.prompt<>old.prompt OR new.title<>old.title OR new.model<>old.model OR new.runtime_mode<>old.runtime_mode OR new.client_request_id<>old.client_request_id OR new.instance<>old.instance
BEGIN SELECT RAISE(ABORT,'what was sent to T3 never changes'); END;

CREATE TABLE t3_run_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 run_id TEXT NOT NULL REFERENCES t3_run(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('launching','launch_retry','launched','status','cancel_requested','cancel_acknowledged','ended','log_bound','lease_lapsed','error')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX t3_run_event_run ON t3_run_event(run_id, id);
CREATE TRIGGER t3_run_event_no_update BEFORE UPDATE ON t3_run_event BEGIN SELECT RAISE(ABORT,'T3 run events are append-only'); END;
CREATE TRIGGER t3_run_event_no_delete BEFORE DELETE ON t3_run_event BEGIN SELECT RAISE(ABORT,'T3 run events are append-only'); END;

-- Turning launching on or off is part of the link's history, so the event kinds widen. SQLite cannot alter a
-- CHECK, so the (append-only) table is rebuilt with its rows, ids, index and triggers.
DROP TRIGGER t3_link_event_no_update;
DROP TRIGGER t3_link_event_no_delete;
ALTER TABLE t3_link_event RENAME TO t3_link_event_old;
CREATE TABLE t3_link_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 link_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('connected','reconnected','checked','disconnected','launch_enabled','launch_disabled')),
 detail TEXT NOT NULL DEFAULT '{}');
INSERT INTO t3_link_event(id,workspace_id,link_id,at_ms,actor_id,kind,detail) SELECT id,workspace_id,link_id,at_ms,actor_id,kind,detail FROM t3_link_event_old;
DROP TABLE t3_link_event_old;
CREATE INDEX t3_link_event_link ON t3_link_event(link_id, id);
CREATE TRIGGER t3_link_event_no_update BEFORE UPDATE ON t3_link_event BEGIN SELECT RAISE(ABORT,'T3 link events are append-only'); END;
CREATE TRIGGER t3_link_event_no_delete BEFORE DELETE ON t3_link_event BEGIN SELECT RAISE(ABORT,'T3 link events are append-only'); END;
