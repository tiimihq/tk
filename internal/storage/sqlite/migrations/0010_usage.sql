-- B031: the canonical usage ledger.
-- Tokens are the permanent record; money is derived later (B032). Every source's report is kept
-- verbatim as an observation. Observations of the same provider request collapse into one
-- canonical event, so a request seen by two collectors cannot be counted twice. A category a
-- source did not report is NULL (unknown), never 0.
CREATE TABLE usage_event(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 canonical_key TEXT NOT NULL,
 harness TEXT NOT NULL,
 provider TEXT NOT NULL DEFAULT '',
 model TEXT NOT NULL DEFAULT '',
 session_external_id TEXT NOT NULL DEFAULT '',
 occurred_ms INTEGER NOT NULL,
 -- The chosen numbers: those of the most trusted observation. NULL means unknown.
 fresh_input INTEGER CHECK(fresh_input IS NULL OR fresh_input>=0),
 cache_read INTEGER CHECK(cache_read IS NULL OR cache_read>=0),
 cache_write_5m INTEGER CHECK(cache_write_5m IS NULL OR cache_write_5m>=0),
 cache_write_1h INTEGER CHECK(cache_write_1h IS NULL OR cache_write_1h>=0),
 output INTEGER CHECK(output IS NULL OR output>=0),
 reasoning INTEGER CHECK(reasoning IS NULL OR reasoning>=0), -- already inside output; never summed
 inclusive INTEGER NOT NULL DEFAULT 0 CHECK(inclusive IN (0,1)),
 granularity TEXT NOT NULL DEFAULT 'request' CHECK(granularity IN ('request','batch','session')),
 replies INTEGER,
 chosen_observation_id TEXT,
 conflict INTEGER NOT NULL DEFAULT 0 CHECK(conflict IN (0,1)),
 -- Where the usage is charged. An event is attributed to an attempt (and so its issue), to an
 -- issue only (usage from before attempts existed), or left unattributed with the reason.
 issue_id TEXT REFERENCES issue(id),
 attempt_id TEXT REFERENCES attempt(id),
 session_id TEXT REFERENCES attempt_session(id),
 attribution TEXT NOT NULL CHECK(attribution IN ('attempt','issue','unattributed','adjusted')),
 unattributed_reason TEXT NOT NULL DEFAULT '',
 created_ms INTEGER NOT NULL,
 UNIQUE(workspace_id, canonical_key),
 CHECK(attribution<>'attempt' OR (attempt_id IS NOT NULL AND issue_id IS NOT NULL)),
 CHECK(attribution<>'issue' OR (issue_id IS NOT NULL AND attempt_id IS NULL)),
 CHECK(attribution<>'unattributed' OR (issue_id IS NULL AND attempt_id IS NULL)),
 CHECK(attempt_id IS NULL OR issue_id IS NOT NULL));
CREATE INDEX usage_event_attempt ON usage_event(attempt_id);
CREATE INDEX usage_event_issue ON usage_event(issue_id);
CREATE INDEX usage_event_session ON usage_event(workspace_id, harness, session_external_id);
CREATE INDEX usage_event_unattributed ON usage_event(workspace_id, occurred_ms) WHERE issue_id IS NULL;

-- What each source actually said, exactly as it said it. Immutable: the triggers refuse edits.
CREATE TABLE usage_observation(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 event_id TEXT NOT NULL REFERENCES usage_event(id),
 source TEXT NOT NULL,
 source_event_id TEXT NOT NULL,
 trust INTEGER NOT NULL,
 reported_by TEXT NOT NULL REFERENCES actor(id),
 observed_ms INTEGER NOT NULL,
 occurred_ms INTEGER NOT NULL, model TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '',
 inclusive INTEGER NOT NULL DEFAULT 0, granularity TEXT NOT NULL DEFAULT 'request', replies INTEGER,
 fresh_input INTEGER, cache_read INTEGER, cache_write_5m INTEGER, cache_write_1h INTEGER, output INTEGER, reasoning INTEGER,
 raw TEXT NOT NULL,
 -- The same observation delivered twice is one observation.
 UNIQUE(workspace_id, source, source_event_id));
CREATE INDEX usage_observation_event ON usage_observation(event_id);
CREATE TRIGGER usage_observation_no_update BEFORE UPDATE ON usage_observation BEGIN SELECT RAISE(ABORT,'usage observations are immutable'); END;
CREATE TRIGGER usage_observation_no_delete BEFORE DELETE ON usage_observation BEGIN SELECT RAISE(ABORT,'usage observations are immutable'); END;

-- A corrected attribution is an auditable adjustment, never an edit of history.
CREATE TABLE usage_adjustment(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 event_id TEXT NOT NULL REFERENCES usage_event(id),
 at_ms INTEGER NOT NULL,
 by_id TEXT NOT NULL REFERENCES actor(id),
 reason TEXT NOT NULL,
 from_attribution TEXT NOT NULL,
 from_issue_id TEXT, from_attempt_id TEXT,
 to_issue_id TEXT REFERENCES issue(id), to_attempt_id TEXT REFERENCES attempt(id));
CREATE INDEX usage_adjustment_event ON usage_adjustment(event_id, id);
CREATE TRIGGER usage_adjustment_no_update BEFORE UPDATE ON usage_adjustment BEGIN SELECT RAISE(ABORT,'usage adjustments are append-only'); END;
CREATE TRIGGER usage_adjustment_no_delete BEFORE DELETE ON usage_adjustment BEGIN SELECT RAISE(ABORT,'usage adjustments are append-only'); END;
