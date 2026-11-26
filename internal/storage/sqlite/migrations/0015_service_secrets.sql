-- B024: references to credentials for outside services (a T3 sign-in, a GitHub or Linear token).
-- The secret itself is NEVER stored here: it lives in the operating system's credential store (macOS
-- Keychain). This table holds only the opaque reference used to find it, a label, what service it is for,
-- and the scopes the person says it carries (their statement, not something Tiimi verified).
-- A backup or export therefore contains no secret; restoring on another Mac leaves the reference with
-- nothing behind it, which the screen reports as "missing" so the person reconnects.
CREATE TABLE service_secret(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 service TEXT NOT NULL CHECK(service IN ('github','linear','t3-code','other')),
 label TEXT NOT NULL,
 declared_scopes TEXT NOT NULL DEFAULT '[]',
 store TEXT NOT NULL,
 ref TEXT NOT NULL UNIQUE,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 replaced_ms INTEGER,
 UNIQUE(workspace_id, service, label));

-- Append-only. secret_id is deliberately not a foreign key: the history outlives a removal.
-- Nothing derived from a secret is ever recorded here: no value, hash, length or last characters.
CREATE TABLE service_secret_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 secret_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('added','replaced','removed')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX service_secret_event_secret ON service_secret_event(secret_id, id);
CREATE TRIGGER service_secret_event_no_update BEFORE UPDATE ON service_secret_event BEGIN SELECT RAISE(ABORT,'secret events are append-only'); END;
CREATE TRIGGER service_secret_event_no_delete BEFORE DELETE ON service_secret_event BEGIN SELECT RAISE(ABORT,'secret events are append-only'); END;
