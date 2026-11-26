-- B028: workspace readiness rules. See docs/tiimi-readiness-rules.md.
--
-- A rule adds requirements for entering Ready; it never removes a built-in one and grants nothing. Rules are
-- archived, never deleted, and every change is an append-only event.
CREATE TABLE readiness_rule(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 name TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 when_json TEXT NOT NULL DEFAULT '{}',
 requires TEXT NOT NULL,
 message TEXT NOT NULL DEFAULT '',
 -- Which built-in rule template this was adopted from, if any. The rule is independent of it afterwards.
 preset_id TEXT,
 preset_version INTEGER,
 archived_ms INTEGER,
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX readiness_rule_name ON readiness_rule(workspace_id, lower(name)) WHERE archived_ms IS NULL;
CREATE INDEX readiness_rule_active ON readiness_rule(workspace_id) WHERE archived_ms IS NULL;
CREATE TRIGGER readiness_rule_no_delete BEFORE DELETE ON readiness_rule BEGIN SELECT RAISE(ABORT,'rules are archived, never deleted'); END;

CREATE TABLE readiness_rule_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 rule_id TEXT NOT NULL REFERENCES readiness_rule(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','archived','restored','adopted')),
 revision INTEGER NOT NULL,
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX readiness_rule_event_rule ON readiness_rule_event(rule_id, id);
CREATE TRIGGER readiness_rule_event_no_update BEFORE UPDATE ON readiness_rule_event BEGIN SELECT RAISE(ABORT,'rule events are append-only'); END;
CREATE TRIGGER readiness_rule_event_no_delete BEFORE DELETE ON readiness_rule_event BEGIN SELECT RAISE(ABORT,'rule events are append-only'); END;
