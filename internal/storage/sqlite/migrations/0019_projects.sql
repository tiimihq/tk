-- B021: projects and milestones. A project is the goal that linked work serves: an objective, an accountable
-- person, an optional target date, repository references, an explicit health the owner sets (never derived or
-- predicted), and a cover (a sticker and a tone picked from fixed lists). Archiving keeps everything: an
-- archived project is still found by search and still exported, and the issues linked to it stay linked.
-- A milestone belongs to one project, has a target date and an outcome (open, reached or dropped).
--
-- Progress is never stored. It is counted from the issues linked to the project, each issue once (see
-- domain.Progress), so there is nothing to drift, and no number can be shown without its denominator.
CREATE TABLE project(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 name TEXT NOT NULL,
 objective TEXT NOT NULL DEFAULT '',
 owner_id TEXT REFERENCES actor(id),
 -- A calendar date (YYYY-MM-DD) with no time or zone: a target is a day, not an instant.
 target_date TEXT,
 -- Set by a person: '', on_track, at_risk, off_track. who/when say how current it is.
 health TEXT NOT NULL DEFAULT '' CHECK(health IN ('','on_track','at_risk','off_track')),
 health_note TEXT NOT NULL DEFAULT '',
 health_by TEXT REFERENCES actor(id),
 health_ms INTEGER,
 repositories TEXT NOT NULL DEFAULT '[]',
 cover_sticker TEXT NOT NULL DEFAULT 'none',
 cover_tone TEXT NOT NULL DEFAULT 'sand',
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL,
 archived_ms INTEGER,
 archived_by TEXT REFERENCES actor(id));
CREATE UNIQUE INDEX project_name ON project(workspace_id, lower(name)) WHERE archived_ms IS NULL;

CREATE TABLE milestone(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 project_id TEXT NOT NULL REFERENCES project(id),
 name TEXT NOT NULL,
 -- What "reached" means, in the owner's words: an acceptance summary, not a checked fact.
 description TEXT NOT NULL DEFAULT '',
 target_date TEXT,
 state TEXT NOT NULL DEFAULT 'open' CHECK(state IN ('open','reached','dropped')),
 state_note TEXT NOT NULL DEFAULT '',
 state_ms INTEGER,
 state_by TEXT REFERENCES actor(id),
 revision INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 updated_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX milestone_name ON milestone(project_id, lower(name));

-- Append-only history of everything done to projects and their milestones. A milestone change is a new row,
-- so what was recorded before it (and any later record that cites it) is never rewritten.
CREATE TABLE project_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 project_id TEXT NOT NULL REFERENCES project(id),
 milestone_id TEXT REFERENCES milestone(id),
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','health_set','archived','restored','milestone_created','milestone_updated','milestone_state')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX project_event_project ON project_event(project_id, id);
CREATE TRIGGER project_event_no_update BEFORE UPDATE ON project_event BEGIN SELECT RAISE(ABORT,'project events are append-only'); END;
CREATE TRIGGER project_event_no_delete BEFORE DELETE ON project_event BEGIN SELECT RAISE(ABORT,'project events are append-only'); END;
CREATE TRIGGER project_no_delete BEFORE DELETE ON project BEGIN SELECT RAISE(ABORT,'projects are archived, never deleted'); END;
CREATE TRIGGER milestone_no_delete BEFORE DELETE ON milestone BEGIN SELECT RAISE(ABORT,'milestones are closed, never deleted'); END;
CREATE TRIGGER milestone_frozen BEFORE UPDATE ON milestone
 WHEN new.id<>old.id OR new.project_id<>old.project_id OR new.workspace_id<>old.workspace_id OR new.created_ms<>old.created_ms
BEGIN SELECT RAISE(ABORT,'a milestone stays in its project'); END;

-- An issue belongs to at most one project and, within it, at most one milestone. The database refuses a
-- milestone from a different project, whatever code tried it.
ALTER TABLE issue ADD COLUMN project_id TEXT REFERENCES project(id);
ALTER TABLE issue ADD COLUMN milestone_id TEXT REFERENCES milestone(id);
CREATE INDEX issue_project ON issue(project_id) WHERE project_id IS NOT NULL;
CREATE INDEX issue_milestone ON issue(milestone_id) WHERE milestone_id IS NOT NULL;
CREATE TRIGGER issue_milestone_in_project BEFORE UPDATE OF project_id, milestone_id ON issue
 WHEN new.milestone_id IS NOT NULL AND (SELECT project_id FROM milestone WHERE id=new.milestone_id) IS NOT new.project_id
BEGIN SELECT RAISE(ABORT,'an issue''s milestone must belong to its project'); END;
