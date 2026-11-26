-- A deferral ends at one exact moment wherever the workspace is read: the start of the chosen day in the chosen time
-- zone (deferred_until_ms). The day and the zone are kept as chosen, for people to read; the moment decides the queue.
ALTER TABLE issue ADD COLUMN deferred_until_ms INTEGER;
ALTER TABLE issue ADD COLUMN deferred_timezone TEXT CHECK(deferred_timezone IS NULL OR length(deferred_timezone) BETWEEN 1 AND 64);
ALTER TABLE triage_decision ADD COLUMN timezone TEXT CHECK(timezone IS NULL OR length(timezone) BETWEEN 1 AND 64);
-- Deferrals made before this were days on this Mac's calendar: the service's local time is that calendar.
UPDATE issue SET deferred_until_ms=CAST(strftime('%s',deferred_until,'utc') AS INTEGER)*1000 WHERE deferred_until IS NOT NULL;
