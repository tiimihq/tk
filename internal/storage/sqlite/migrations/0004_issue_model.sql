-- B010/B011: issue type, priority, hierarchy, manual rank, relationships and the fields whose
-- requirements depend on the executor. Defaults keep every existing issue valid: type task,
-- priority unprioritized (not assessed), no estimate, nothing required until it enters Ready.
ALTER TABLE issue ADD COLUMN type TEXT NOT NULL DEFAULT 'task' CHECK(type IN ('epic','story','task','bug','spike'));
ALTER TABLE issue ADD COLUMN priority TEXT NOT NULL DEFAULT 'unprioritized' CHECK(priority IN ('urgent','high','medium','low','unprioritized'));
ALTER TABLE issue ADD COLUMN parent_id TEXT REFERENCES issue(id);
ALTER TABLE issue ADD COLUMN rank INTEGER NOT NULL DEFAULT 0;
ALTER TABLE issue ADD COLUMN story_points INTEGER CHECK(story_points IS NULL OR story_points BETWEEN 1 AND 100);
ALTER TABLE issue ADD COLUMN acceptance TEXT NOT NULL DEFAULT '[]';
ALTER TABLE issue ADD COLUMN context TEXT NOT NULL DEFAULT '';
ALTER TABLE issue ADD COLUMN validation_plan TEXT NOT NULL DEFAULT '';
ALTER TABLE issue ADD COLUMN execution_policy TEXT NOT NULL DEFAULT '';
ALTER TABLE issue ADD COLUMN work_kind TEXT NOT NULL DEFAULT 'other' CHECK(work_kind IN ('coding','other'));
ALTER TABLE issue ADD COLUMN repository TEXT NOT NULL DEFAULT '';
ALTER TABLE issue ADD COLUMN base_ref TEXT NOT NULL DEFAULT '';

-- Existing issues keep their creation order as their manual order, with gaps so a move rarely
-- needs to renumber its neighbors.
UPDATE issue SET rank = 1024 * (
  SELECT count(*) FROM issue j WHERE j.workspace_id = issue.workspace_id AND j.priority = issue.priority
    AND (j.created_at < issue.created_at OR (j.created_at = issue.created_at AND j.id <= issue.id)));

CREATE INDEX issue_parent ON issue(parent_id);
CREATE INDEX issue_rank ON issue(workspace_id, priority, rank);

-- Typed relationships. "blocks" must stay acyclic; "relates" is symmetric and stored once with
-- the smaller ID first; "duplicates" means from is a duplicate of to.
CREATE TABLE issue_link(
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 from_id TEXT NOT NULL REFERENCES issue(id), to_id TEXT NOT NULL REFERENCES issue(id),
 kind TEXT NOT NULL CHECK(kind IN ('blocks','relates','duplicates')),
 created_by TEXT NOT NULL REFERENCES actor(id), created_at TEXT NOT NULL,
 PRIMARY KEY(from_id, to_id, kind),
 CHECK(from_id <> to_id),
 CHECK(kind <> 'relates' OR from_id < to_id));
CREATE INDEX issue_link_to ON issue_link(to_id, kind);
