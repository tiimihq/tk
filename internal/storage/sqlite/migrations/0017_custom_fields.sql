-- B028: typed custom fields. A definition has a stable ID that never changes (labels and option labels can be
-- renamed without breaking a saved view or an agent's call), a type fixed at creation, and an archive flag:
-- archiving hides a field but keeps every stored value. Values live on the issue as JSON keyed by field ID, so
-- they change atomically with the issue's revision and appear in its history.
CREATE TABLE custom_field(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 label TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 type TEXT NOT NULL CHECK(type IN ('text','number','boolean','date','select','multi_select','url')),
 -- [{"id","label","archived"}], select and multi_select only. Option IDs are stable.
 options TEXT NOT NULL DEFAULT '[]',
 default_value TEXT,
 -- Issue types the field applies to; empty means all.
 issue_types TEXT NOT NULL DEFAULT '[]',
 -- {"onReady":bool,"executorKind":""|"human"|"agent"} or null: a bounded declarative rule, never a script.
 required_when TEXT,
 agent_editable INTEGER NOT NULL DEFAULT 1 CHECK(agent_editable IN (0,1)),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX custom_field_label ON custom_field(workspace_id, lower(label)) WHERE archived=0;

-- Append-only history of definition changes; its row count is the schema revision an agent can compare.
CREATE TABLE custom_field_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 field_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','archived','restored')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX custom_field_event_field ON custom_field_event(field_id, id);
CREATE TRIGGER custom_field_event_no_update BEFORE UPDATE ON custom_field_event BEGIN SELECT RAISE(ABORT,'custom field events are append-only'); END;
CREATE TRIGGER custom_field_event_no_delete BEFORE DELETE ON custom_field_event BEGIN SELECT RAISE(ABORT,'custom field events are append-only'); END;

ALTER TABLE issue ADD COLUMN custom_fields TEXT NOT NULL DEFAULT '{}';
