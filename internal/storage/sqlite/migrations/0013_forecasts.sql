-- B038: forecasts of how much a task will consume. A forecast is a judgment recorded before or during
-- the work, kept apart from recorded usage (B031), the rate-card estimate (B032), billing and budgets.
-- It is a range for the task's cumulative tokens (and optionally cost), written by a person, proposed
-- by an agent, or explicitly Unknown. Revisions are appended; the first active one is the planning
-- baseline and is never overwritten. Nothing here is derived from story points.
CREATE TABLE forecast(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 revision INTEGER NOT NULL CHECK(revision>=1),
 kind TEXT NOT NULL CHECK(kind IN ('manual','agent_proposed','unknown')),
 -- A person's forecast is active at once. An agent's is only a proposal until a person adopts it.
 status TEXT NOT NULL CHECK(status IN ('active','proposed')),
 -- 'total' means the whole task; 'remaining' means what is still to come after observed_tokens.
 basis TEXT NOT NULL DEFAULT 'total' CHECK(basis IN ('total','remaining')),
 by_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL,
 method TEXT NOT NULL DEFAULT '',
 confidence TEXT NOT NULL DEFAULT '' CHECK(confidence IN ('','low','medium','high')),
 tokens_low INTEGER CHECK(tokens_low IS NULL OR tokens_low>=0),
 tokens_likely INTEGER CHECK(tokens_likely IS NULL OR tokens_likely>=0),
 tokens_high INTEGER CHECK(tokens_high IS NULL OR tokens_high>=0),
 cost_low TEXT, cost_likely TEXT, cost_high TEXT,
 assumptions TEXT NOT NULL DEFAULT '[]',
 reason TEXT NOT NULL DEFAULT '',
 -- What the world looked like when this was written, so a revision can be read in its context.
 brief_revision INTEGER NOT NULL,
 executor_id TEXT REFERENCES actor(id),
 profile_revision INTEGER,
 model TEXT NOT NULL DEFAULT '',
 card_version TEXT NOT NULL DEFAULT '',
 observed_tokens INTEGER,
 observed_complete INTEGER NOT NULL DEFAULT 1 CHECK(observed_complete IN (0,1)),
 adopted_from TEXT REFERENCES forecast(id),
 UNIQUE(issue_id, revision),
 CHECK(kind<>'unknown' OR (tokens_low IS NULL AND tokens_likely IS NULL AND tokens_high IS NULL AND cost_low IS NULL AND cost_likely IS NULL AND cost_high IS NULL AND confidence='')),
 CHECK(kind='unknown' OR tokens_low IS NOT NULL OR tokens_likely IS NOT NULL OR tokens_high IS NOT NULL OR cost_low IS NOT NULL OR cost_likely IS NOT NULL OR cost_high IS NOT NULL),
 CHECK(kind<>'agent_proposed' OR status='proposed' OR adopted_from IS NOT NULL));
CREATE INDEX forecast_issue ON forecast(issue_id, revision);
CREATE TRIGGER forecast_no_update BEFORE UPDATE ON forecast BEGIN SELECT RAISE(ABORT,'forecasts are append-only'); END;
CREATE TRIGGER forecast_no_delete BEFORE DELETE ON forecast BEGIN SELECT RAISE(ABORT,'forecasts are append-only'); END;

-- What a person decided about a proposal. A proposal with no decision is still open.
CREATE TABLE forecast_decision(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 forecast_id TEXT NOT NULL UNIQUE REFERENCES forecast(id),
 kind TEXT NOT NULL CHECK(kind IN ('adopted','dismissed')),
 by_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL,
 note TEXT NOT NULL DEFAULT '');
CREATE TRIGGER forecast_decision_no_update BEFORE UPDATE ON forecast_decision BEGIN SELECT RAISE(ABORT,'forecast decisions are append-only'); END;
CREATE TRIGGER forecast_decision_no_delete BEFORE DELETE ON forecast_decision BEGIN SELECT RAISE(ABORT,'forecast decisions are append-only'); END;
