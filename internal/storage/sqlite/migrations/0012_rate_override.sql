-- B032: rates a person entered. Money is derived from tokens with a rate; the shipped card is the
-- default, and a person may state a rate of their own (a negotiated price, a model the card lacks).
-- Append-only: changing or clearing a rate adds a row, so what an estimate used can always be shown.
CREATE TABLE rate_override(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 provider TEXT NOT NULL,
 model TEXT NOT NULL,
 from_date TEXT NOT NULL DEFAULT '',
 -- The rate as JSON; NULL means the override was cleared.
 rate TEXT,
 note TEXT NOT NULL DEFAULT '',
 by_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL);
CREATE INDEX rate_override_key ON rate_override(workspace_id, provider, model, from_date, id);
CREATE TRIGGER rate_override_no_update BEFORE UPDATE ON rate_override BEGIN SELECT RAISE(ABORT,'rate overrides are append-only'); END;
CREATE TRIGGER rate_override_no_delete BEFORE DELETE ON rate_override BEGIN SELECT RAISE(ABORT,'rate overrides are append-only'); END;
