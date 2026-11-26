-- B028 (task templates): a template prefills the brief of a new issue. It is a starting point and nothing
-- more: an issue made from a template is independent of it (editing or archiving the template never changes
-- an issue), and a template cannot carry anything that grants authority: no owner, executor or reviewer, no
-- status, no execution policy, no points, no forecast or budget, no claim or credential. The columns below
-- are the whole list of what a template can hold.
CREATE TABLE issue_template(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 name TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 issue_type TEXT NOT NULL,
 title_prefix TEXT NOT NULL DEFAULT '',
 body TEXT NOT NULL DEFAULT '',
 priority TEXT NOT NULL DEFAULT '',
 acceptance TEXT NOT NULL DEFAULT '[]',
 context TEXT NOT NULL DEFAULT '',
 validation_plan TEXT NOT NULL DEFAULT '',
 custom_fields TEXT NOT NULL DEFAULT '{}',
 project_id TEXT REFERENCES project(id),
 archived_ms INTEGER,
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX issue_template_name ON issue_template(workspace_id, lower(name)) WHERE archived_ms IS NULL;

-- Append-only history of template changes. Each entry names what changed, never rewriting an earlier one.
CREATE TABLE issue_template_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 template_id TEXT NOT NULL REFERENCES issue_template(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','archived','restored')),
 revision INTEGER NOT NULL,
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX issue_template_event_template ON issue_template_event(template_id, id);
CREATE TRIGGER issue_template_event_no_update BEFORE UPDATE ON issue_template_event BEGIN SELECT RAISE(ABORT,'template events are append-only'); END;
CREATE TRIGGER issue_template_event_no_delete BEFORE DELETE ON issue_template_event BEGIN SELECT RAISE(ABORT,'template events are append-only'); END;
CREATE TRIGGER issue_template_no_delete BEFORE DELETE ON issue_template BEGIN SELECT RAISE(ABORT,'templates are archived, never deleted'); END;

-- Which template an issue was started from, and which revision of it. The issue keeps every value it was
-- given; this row is only the record of where they came from. Written once.
CREATE TABLE issue_template_use(
 issue_id TEXT PRIMARY KEY REFERENCES issue(id),
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 template_id TEXT NOT NULL REFERENCES issue_template(id),
 template_revision INTEGER NOT NULL,
 template_name TEXT NOT NULL,
 used_ms INTEGER NOT NULL);
CREATE TRIGGER issue_template_use_no_update BEFORE UPDATE ON issue_template_use BEGIN SELECT RAISE(ABORT,'template use is a record and does not change'); END;
CREATE TRIGGER issue_template_use_no_delete BEFORE DELETE ON issue_template_use BEGIN SELECT RAISE(ABORT,'template use is a record and does not change'); END;
