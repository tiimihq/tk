-- B024/B026: connections to the local tools whose session logs report usage.
-- A connection is a registered, explicitly enabled permission to read one tool's usage logs. It holds
-- no secret. Reading only ever concerns sessions a person or agent has bound to an attempt.
CREATE TABLE connection(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 kind TEXT NOT NULL CHECK(kind IN ('claude-code-logs','codex-logs')),
 label TEXT NOT NULL,
 root TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
 -- What the last check found. 'available' is recorded only after a real usage record was read.
 check_status TEXT NOT NULL DEFAULT 'unchecked' CHECK(check_status IN ('unchecked','not_found','unreadable','unverified','unrecognized','available')),
 check_detail TEXT NOT NULL DEFAULT '',
 checked_ms INTEGER,
 last_scan_ms INTEGER,
 last_scan TEXT NOT NULL DEFAULT '{}',
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 UNIQUE(workspace_id, kind));

-- Append-only. connection_id is deliberately not a foreign key: the history outlives a removal.
CREATE TABLE connection_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 connection_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('added','enabled','disabled','checked','removed')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX connection_event_connection ON connection_event(connection_id, id);
CREATE TRIGGER connection_event_no_update BEFORE UPDATE ON connection_event BEGIN SELECT RAISE(ABORT,'connection events are append-only'); END;
CREATE TRIGGER connection_event_no_delete BEFORE DELETE ON connection_event BEGIN SELECT RAISE(ABORT,'connection events are append-only'); END;

-- How far each bound session's log has been read. Bookkeeping only; safe to lose (a re-read is idempotent).
CREATE TABLE collector_file(
 connection_id TEXT NOT NULL REFERENCES connection(id),
 session_external_id TEXT NOT NULL,
 path TEXT NOT NULL,
 offset INTEGER NOT NULL DEFAULT 0,
 state TEXT NOT NULL DEFAULT '{}',
 lines_read INTEGER NOT NULL DEFAULT 0,
 observations INTEGER NOT NULL DEFAULT 0,
 updated_ms INTEGER NOT NULL,
 PRIMARY KEY(connection_id, session_external_id));
