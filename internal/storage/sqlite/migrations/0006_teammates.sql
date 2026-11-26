-- B023: teammates. An actor keeps one stable ID for life; what changes over time (a model, a
-- harness) lives in append-only execution profile revisions, never on the identity itself.
ALTER TABLE actor ADD COLUMN role TEXT NOT NULL DEFAULT '';
ALTER TABLE actor ADD COLUMN steward_id TEXT REFERENCES actor(id);
ALTER TABLE actor ADD COLUMN active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1));
ALTER TABLE actor ADD COLUMN deactivated_at TEXT;
ALTER TABLE actor ADD COLUMN deactivated_by TEXT REFERENCES actor(id);
ALTER TABLE actor ADD COLUMN deactivation_reason TEXT NOT NULL DEFAULT '';
-- The person who set up this Mac had no name; give them a neutral one so rosters are readable.
UPDATE actor SET display_name='You' WHERE kind='human' AND display_name IS NULL;

-- Declared configuration, not a verified integration: nothing here proves a harness is
-- installed, authenticated or launchable. Revisions are immutable; a change adds a row.
CREATE TABLE execution_profile(
 agent_id TEXT NOT NULL REFERENCES actor(id),
 revision INTEGER NOT NULL CHECK(revision>0),
 harness TEXT NOT NULL,
 environment TEXT NOT NULL DEFAULT '',
 provider TEXT NOT NULL DEFAULT '',
 model TEXT NOT NULL DEFAULT '',
 instructions_ref TEXT NOT NULL DEFAULT '',
 policies TEXT NOT NULL DEFAULT '["review-gated"]',
 max_concurrent INTEGER NOT NULL DEFAULT 1 CHECK(max_concurrent BETWEEN 1 AND 20),
 note TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 PRIMARY KEY(agent_id, revision));

-- Why a teammate looks the way it does today: created, renamed, steward changed, profile
-- revised, deactivated, reactivated. Append-only.
CREATE TABLE actor_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 at TEXT NOT NULL,
 by_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','renamed','role_changed','steward_changed','profile_revised','deactivated','reactivated')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX actor_event_actor ON actor_event(actor_id, id);

-- Which profile revision was in effect when work was claimed, so changing a model later does
-- not rewrite what the earlier work was done with. NULL when the agent had no profile.
ALTER TABLE claim ADD COLUMN profile_revision INTEGER;
