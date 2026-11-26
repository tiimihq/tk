-- B029 (authentication part): scoped, revocable credentials that let an agent act as its own
-- identity. Only a hash of the secret is stored; the secret is shown once, when issued.
-- Times are integer milliseconds so expiry comparisons are exact.
CREATE TABLE agent_credential(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 agent_id TEXT NOT NULL REFERENCES actor(id),
 label TEXT NOT NULL,
 prefix TEXT NOT NULL,
 secret_hash TEXT NOT NULL,
 scopes TEXT NOT NULL,
 created_at TEXT NOT NULL,
 created_by TEXT NOT NULL REFERENCES actor(id),
 expires_ms INTEGER NOT NULL,
 revoked_ms INTEGER,
 revoked_by TEXT REFERENCES actor(id),
 revoke_reason TEXT NOT NULL DEFAULT '',
 last_used_ms INTEGER);
CREATE INDEX agent_credential_agent ON agent_credential(agent_id);
