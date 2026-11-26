-- B039: budget warnings. A budget policy names what it governs (a scope and a metric), over what
-- window, with a limit and a warning threshold. It only ever warns: Tiimi observes usage after it has
-- happened and cannot stop a run, so a policy never claims to. Policies are immutable except for being
-- retired; changing one retires it and adds its replacement, so what was in force is always known.
CREATE TABLE budget_policy(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 scope TEXT NOT NULL CHECK(scope IN ('issue','agent','workspace')),
 scope_id TEXT NOT NULL DEFAULT '',
 metric TEXT NOT NULL CHECK(metric IN ('tokens','estimated_cost')),
 win TEXT NOT NULL CHECK(win IN ('lifetime','day','week','month')),
 limit_value TEXT NOT NULL,
 warn_percent INTEGER NOT NULL CHECK(warn_percent BETWEEN 1 AND 99),
 timezone TEXT NOT NULL DEFAULT 'UTC',
 note TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL REFERENCES actor(id),
 created_ms INTEGER NOT NULL,
 retired_ms INTEGER,
 retired_by TEXT REFERENCES actor(id),
 replaces TEXT REFERENCES budget_policy(id),
 CHECK((scope='workspace' AND scope_id='') OR (scope<>'workspace' AND scope_id<>'')));
-- One live policy per thing governed, so two budgets cannot quietly disagree.
CREATE UNIQUE INDEX budget_policy_live ON budget_policy(workspace_id,scope,scope_id,metric,win) WHERE retired_ms IS NULL;
CREATE TRIGGER budget_policy_immutable BEFORE UPDATE ON budget_policy
 WHEN NOT (OLD.retired_ms IS NULL AND NEW.retired_ms IS NOT NULL AND NEW.retired_by IS NOT NULL
  AND OLD.id=NEW.id AND OLD.workspace_id=NEW.workspace_id AND OLD.scope=NEW.scope AND OLD.scope_id=NEW.scope_id AND OLD.metric=NEW.metric AND OLD.win=NEW.win
  AND OLD.limit_value=NEW.limit_value AND OLD.warn_percent=NEW.warn_percent AND OLD.timezone=NEW.timezone AND OLD.note=NEW.note
  AND OLD.created_by=NEW.created_by AND OLD.created_ms=NEW.created_ms AND OLD.replaces IS NEW.replaces)
 BEGIN SELECT RAISE(ABORT,'a budget policy can only be retired, not edited'); END;
CREATE TRIGGER budget_policy_no_delete BEFORE DELETE ON budget_policy BEGIN SELECT RAISE(ABORT,'budget policies are kept'); END;

-- A warning raised when measured use first reached a level within one window. Each level fires once per window.
CREATE TABLE budget_alert(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 policy_id TEXT NOT NULL REFERENCES budget_policy(id),
 window_start_ms INTEGER NOT NULL,
 level TEXT NOT NULL CHECK(level IN ('approaching','exceeded')),
 value TEXT NOT NULL,
 complete INTEGER NOT NULL CHECK(complete IN (0,1)),
 at_ms INTEGER NOT NULL,
 UNIQUE(policy_id,window_start_ms,level));
CREATE TRIGGER budget_alert_no_update BEFORE UPDATE ON budget_alert BEGIN SELECT RAISE(ABORT,'budget alerts are append-only'); END;
CREATE TRIGGER budget_alert_no_delete BEFORE DELETE ON budget_alert BEGIN SELECT RAISE(ABORT,'budget alerts are append-only'); END;

CREATE TABLE budget_alert_ack(
 alert_id INTEGER PRIMARY KEY REFERENCES budget_alert(id),
 by_id TEXT NOT NULL REFERENCES actor(id),
 at_ms INTEGER NOT NULL);
