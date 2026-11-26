-- B036: sprints. An optional time box over the same issues: a goal, a calendar range in one time zone, the scope
-- chosen for it, a snapshot of what was committed when it started, a record of every change after that, and a
-- closing summary that is never rewritten.
--
-- Rules the database itself enforces, so no code path can break them:
--   * a sprint moves planned -> active -> closed (or planned -> canceled), never backwards, and a closed or canceled
--     sprint is frozen;
--   * at most one sprint is active at a time;
--   * an issue is in at most one open (planned or active) sprint;
--   * membership rows are history: once an issue leaves a sprint, its row never changes again;
--   * events and snapshots are append-only.
CREATE TABLE sprint(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 name TEXT NOT NULL,
 goal TEXT NOT NULL DEFAULT '',
 -- Calendar days (YYYY-MM-DD), both inclusive, in the sprint's own IANA time zone. The window is
 -- [start day 00:00, day after end day 00:00) local time, so a day is the day the people in it live.
 start_day TEXT NOT NULL,
 end_day TEXT NOT NULL,
 timezone TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'planned' CHECK(state IN ('planned','active','closed','canceled')),
 -- What a person says the sprint can hold. Declared, never derived: each is a separate, optional measure.
 capacity_points INTEGER CHECK(capacity_points IS NULL OR capacity_points BETWEEN 0 AND 10000),
 capacity_agent_runs INTEGER CHECK(capacity_agent_runs IS NULL OR capacity_agent_runs BETWEEN 0 AND 1000),
 capacity_reviews INTEGER CHECK(capacity_reviews IS NULL OR capacity_reviews BETWEEN 0 AND 1000),
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL,
 started_ms INTEGER, started_by TEXT REFERENCES actor(id),
 closed_ms INTEGER, closed_by TEXT REFERENCES actor(id), close_note TEXT NOT NULL DEFAULT '',
 canceled_ms INTEGER, canceled_by TEXT REFERENCES actor(id), cancel_reason TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX sprint_name ON sprint(workspace_id, lower(name));
CREATE UNIQUE INDEX sprint_one_active ON sprint(workspace_id) WHERE state='active';

CREATE TRIGGER sprint_no_delete BEFORE DELETE ON sprint BEGIN SELECT RAISE(ABORT,'sprints are closed or canceled, never deleted'); END;
CREATE TRIGGER sprint_frozen BEFORE UPDATE ON sprint
 WHEN old.state IN ('closed','canceled') OR new.id<>old.id OR new.workspace_id<>old.workspace_id OR new.created_ms<>old.created_ms
BEGIN SELECT RAISE(ABORT,'a closed or canceled sprint is never changed'); END;
CREATE TRIGGER sprint_forward_only BEFORE UPDATE OF state ON sprint
 WHEN NOT (new.state=old.state OR (old.state='planned' AND new.state IN ('active','canceled')) OR (old.state='active' AND new.state='closed'))
BEGIN SELECT RAISE(ABORT,'a sprint only moves forward: planned, active, closed'); END;

-- One row per time an issue is in a sprint. outcome stays NULL while the issue is in the sprint; leaving it
-- (removed, done at close, carried over, returned to the backlog) sets removed_ms and an outcome once.
CREATE TABLE sprint_member(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 sprint_id TEXT NOT NULL REFERENCES sprint(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 added_ms INTEGER NOT NULL,
 added_by TEXT NOT NULL REFERENCES actor(id),
 -- planned: part of the original plan; active: scope added after the sprint started.
 added_while TEXT NOT NULL CHECK(added_while IN ('planned','active')),
 status_at_add TEXT NOT NULL,
 points_at_add INTEGER,
 executor_at_add TEXT REFERENCES actor(id),
 removed_ms INTEGER,
 removed_by TEXT REFERENCES actor(id),
 outcome TEXT CHECK(outcome IS NULL OR outcome IN ('removed','done','canceled','carried_over','returned_to_backlog','sprint_canceled')),
 carried_to TEXT REFERENCES sprint(id),
 reason TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX sprint_member_open ON sprint_member(issue_id) WHERE removed_ms IS NULL;
CREATE INDEX sprint_member_sprint ON sprint_member(sprint_id, removed_ms);
CREATE TRIGGER sprint_member_no_delete BEFORE DELETE ON sprint_member BEGIN SELECT RAISE(ABORT,'sprint membership is history and is never deleted'); END;
CREATE TRIGGER sprint_member_only_open_sprints BEFORE INSERT ON sprint_member
 WHEN (SELECT state FROM sprint WHERE id=new.sprint_id) NOT IN ('planned','active')
BEGIN SELECT RAISE(ABORT,'work can only be added to a planned or active sprint'); END;
CREATE TRIGGER sprint_member_frozen BEFORE UPDATE ON sprint_member
 WHEN old.removed_ms IS NOT NULL OR new.id<>old.id OR new.workspace_id<>old.workspace_id OR new.sprint_id<>old.sprint_id OR new.issue_id<>old.issue_id
   OR new.added_ms<>old.added_ms OR new.added_by<>old.added_by OR new.added_while<>old.added_while OR new.status_at_add<>old.status_at_add
   OR new.points_at_add IS NOT old.points_at_add OR new.executor_at_add IS NOT old.executor_at_add
BEGIN SELECT RAISE(ABORT,'a sprint membership record only changes when the issue leaves the sprint'); END;

-- Everything done to a sprint and its scope. detail says from/to; the issue is named when one is involved.
CREATE TABLE sprint_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 sprint_id TEXT NOT NULL REFERENCES sprint(id),
 issue_id TEXT REFERENCES issue(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','scope_added','scope_removed','started','estimate_changed','executor_changed','carried_in','closed','canceled')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX sprint_event_sprint ON sprint_event(sprint_id, id);
CREATE TRIGGER sprint_event_no_update BEFORE UPDATE ON sprint_event BEGIN SELECT RAISE(ABORT,'sprint events are append-only'); END;
CREATE TRIGGER sprint_event_no_delete BEFORE DELETE ON sprint_event BEGIN SELECT RAISE(ABORT,'sprint events are append-only'); END;

-- The original commitment (written once, when the sprint starts) and the closing summary (written once, when it
-- closes). Neither is ever updated: later estimate or executor changes are events, not edits to the commitment.
CREATE TABLE sprint_snapshot(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 sprint_id TEXT NOT NULL REFERENCES sprint(id),
 kind TEXT NOT NULL CHECK(kind IN ('commitment','close')),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 data TEXT NOT NULL,
 UNIQUE(sprint_id, kind));
CREATE TRIGGER sprint_snapshot_no_update BEFORE UPDATE ON sprint_snapshot BEGIN SELECT RAISE(ABORT,'sprint snapshots are never changed'); END;
CREATE TRIGGER sprint_snapshot_no_delete BEFORE DELETE ON sprint_snapshot BEGIN SELECT RAISE(ABORT,'sprint snapshots are never deleted'); END;
