-- B033: appearance packages installed on this machine, and which one a person has chosen.
--
-- A package is stored whole (the zip, bounded to a few MiB) so installing is one transaction, "previous
-- known-good version" is a row, and a backup carries it. Nothing here is executable: the service validates
-- the zip on the way in and again on the way out, and compiles it to plain values.

CREATE TABLE theme_package(
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 id TEXT NOT NULL,
 version TEXT NOT NULL,
 name TEXT NOT NULL,
 publisher TEXT NOT NULL,
 appearance TEXT NOT NULL CHECK(appearance IN ('light','dark','high-contrast')),
 description TEXT NOT NULL DEFAULT '',
 author TEXT NOT NULL DEFAULT '',
 license TEXT NOT NULL,
 homepage TEXT NOT NULL DEFAULT '',
 source TEXT NOT NULL DEFAULT '',
 digest TEXT NOT NULL,
 bytes INTEGER NOT NULL,
 -- Every package so far was supplied by the person. A catalog (B044) will add its own source and may verify.
 source_kind TEXT NOT NULL DEFAULT 'local' CHECK(source_kind IN ('local')),
 verified INTEGER NOT NULL DEFAULT 0 CHECK(verified = 0),
 archive BLOB NOT NULL,
 installed_ms INTEGER NOT NULL,
 installed_by TEXT NOT NULL REFERENCES actor(id),
 PRIMARY KEY(workspace_id, id, version));
-- A version is immutable: to change a theme, publish a new version.
CREATE TRIGGER theme_package_immutable BEFORE UPDATE ON theme_package BEGIN SELECT RAISE(ABORT,'an installed theme version never changes'); END;

-- One row per person. theme_id 'tiimi.notebook' is the built-in theme (nothing is stored for it).
CREATE TABLE theme_choice(
 actor_id TEXT PRIMARY KEY REFERENCES actor(id),
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 theme_id TEXT NOT NULL,
 version TEXT NOT NULL,
 prev_id TEXT,
 prev_version TEXT,
 chosen_ms INTEGER NOT NULL);

CREATE TABLE theme_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('installed','activated','removed','reset','fallback')),
 theme_id TEXT NOT NULL,
 version TEXT NOT NULL DEFAULT '',
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX theme_event_ws ON theme_event(workspace_id, id);
CREATE TRIGGER theme_event_no_update BEFORE UPDATE ON theme_event BEGIN SELECT RAISE(ABORT,'theme events are append-only'); END;
CREATE TRIGGER theme_event_no_delete BEFORE DELETE ON theme_event BEGIN SELECT RAISE(ABORT,'theme events are append-only'); END;
