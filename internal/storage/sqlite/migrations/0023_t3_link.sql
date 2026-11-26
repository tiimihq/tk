-- B024/B048 groundwork: the link between this workspace and one T3 Code server.
--
-- A link holds a pointer to a sign-in kept in the operating system's credential store (service_secret),
-- never the sign-in itself, plus what the last check of the server found. It is observation only: nothing
-- here launches or stops work in T3. At most one link exists per workspace.
CREATE TABLE t3_link(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL UNIQUE REFERENCES workspace(id),
 address TEXT NOT NULL,
 secret_id TEXT NOT NULL UNIQUE REFERENCES service_secret(id),
 -- What the sign-in response said it granted ('' when it did not say).
 granted_scope TEXT NOT NULL DEFAULT '' CHECK(granted_scope IN ('','orchestration:read')),
 signed_in_ms INTEGER NOT NULL,
 -- When the sign-in stops working, from the server's own statement; NULL when it did not say.
 expires_ms INTEGER,
 status TEXT NOT NULL CHECK(status IN ('connected','sign_in_ended','credential_missing','unreachable','not_t3')),
 detail TEXT NOT NULL DEFAULT '',
 server_name TEXT NOT NULL DEFAULT '',
 server_version TEXT NOT NULL DEFAULT '',
 protocol TEXT NOT NULL DEFAULT '',
 features TEXT NOT NULL DEFAULT '{}',
 providers INTEGER NOT NULL DEFAULT 0,
 models INTEGER NOT NULL DEFAULT 0,
 tools INTEGER NOT NULL DEFAULT 0,
 launch_offered INTEGER NOT NULL DEFAULT 0 CHECK(launch_offered IN (0,1)),
 launch_retry_key INTEGER NOT NULL DEFAULT 0 CHECK(launch_retry_key IN (0,1)),
 checked_ms INTEGER,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id));

-- Append-only. link_id is deliberately not a foreign key: the history outlives a disconnect.
CREATE TABLE t3_link_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 link_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('connected','reconnected','checked','disconnected')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX t3_link_event_link ON t3_link_event(link_id, id);
CREATE TRIGGER t3_link_event_no_update BEFORE UPDATE ON t3_link_event BEGIN SELECT RAISE(ABORT,'T3 link events are append-only'); END;
CREATE TRIGGER t3_link_event_no_delete BEFORE DELETE ON t3_link_event BEGIN SELECT RAISE(ABORT,'T3 link events are append-only'); END;
