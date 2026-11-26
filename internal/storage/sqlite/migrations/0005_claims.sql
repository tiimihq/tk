-- B012: exclusive, leased, fenced claims on issues; a per-workspace system actor so automatic
-- events (a lease expiring) are attributed to Tiimi rather than to whoever held the claim.
-- actor.kind's CHECK has to widen, so the table is rebuilt (the runner disables enforcement
-- during a migration and runs foreign_key_check before committing).
CREATE TABLE actor_new(
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id),
 kind TEXT NOT NULL CHECK(kind IN ('human','agent','system')),
 display_name TEXT, origin TEXT NOT NULL DEFAULT 'native' CHECK(origin IN ('native','import')));
INSERT INTO actor_new(id,workspace_id,kind,display_name,origin) SELECT id,workspace_id,kind,display_name,origin FROM actor;
DROP TABLE actor;
ALTER TABLE actor_new RENAME TO actor;
CREATE UNIQUE INDEX actor_one_system ON actor(workspace_id) WHERE kind='system';
INSERT INTO actor(id,workspace_id,kind,display_name,origin)
 SELECT lower(substr(hx,1,8)||'-'||substr(hx,9,4)||'-4'||substr(hx,14,3)||'-a'||substr(hx,18,3)||'-'||substr(hx,21,12)), id, 'system', 'Tiimi', 'native'
 FROM (SELECT id, hex(randomblob(16)) AS hx FROM workspace);

-- generation is the fencing token: it only ever increases for an issue, so a holder of an
-- older claim can never be mistaken for the current one.
ALTER TABLE issue ADD COLUMN claim_generation INTEGER NOT NULL DEFAULT 0;

-- Times are integer milliseconds since the epoch so lease comparisons are exact.
CREATE TABLE claim(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 holder_id TEXT NOT NULL REFERENCES actor(id),
 generation INTEGER NOT NULL,
 lease_seconds INTEGER NOT NULL CHECK(lease_seconds BETWEEN 30 AND 3600),
 acquired_ms INTEGER NOT NULL, heartbeat_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('active','released','expired','superseded')),
 ended_ms INTEGER, end_reason TEXT,
 UNIQUE(issue_id, generation));
-- The database itself refuses a second active claim on one issue.
CREATE UNIQUE INDEX claim_one_active ON claim(issue_id) WHERE state='active';
CREATE INDEX claim_expiry ON claim(expires_ms) WHERE state='active';
CREATE INDEX claim_holder ON claim(holder_id, state);
