-- B049: imports from external trackers (GitHub, Linear), from a file a person saved.
--
-- external_record is the durable memory that makes an import safe to repeat: one row per external issue, keyed
-- by its source identity, holding the verbatim record, what was not mapped, and the issue revision the import
-- left, so a later import can tell "nobody touched this" from "someone edited it" and never overwrite work.
-- external_import_run is one apply of one payload with one mapping; the same payload and mapping is the same
-- run, so repeating or resuming it changes nothing twice.
CREATE TABLE external_import_run(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 source TEXT NOT NULL,
 source_ref TEXT NOT NULL DEFAULT '',
 digest TEXT NOT NULL,
 operation_id TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('running','completed','failed')),
 total INTEGER NOT NULL DEFAULT 0,
 created_n INTEGER NOT NULL DEFAULT 0,
 updated_n INTEGER NOT NULL DEFAULT 0,
 unchanged_n INTEGER NOT NULL DEFAULT 0,
 conflict_n INTEGER NOT NULL DEFAULT 0,
 skipped_n INTEGER NOT NULL DEFAULT 0,
 next_index INTEGER NOT NULL DEFAULT 0,
 mapping TEXT NOT NULL DEFAULT '{}',
 warnings TEXT NOT NULL DEFAULT '[]',
 skipped TEXT NOT NULL DEFAULT '[]',
 error TEXT NOT NULL DEFAULT '',
 started_ms INTEGER NOT NULL,
 finished_ms INTEGER,
 started_by TEXT NOT NULL REFERENCES actor(id),
 UNIQUE(workspace_id, digest));

CREATE TABLE external_record(
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 source TEXT NOT NULL,
 source_id TEXT NOT NULL,
 issue_id TEXT NOT NULL REFERENCES issue(id),
 first_run_id TEXT NOT NULL,
 run_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 raw TEXT NOT NULL,
 unmapped TEXT NOT NULL DEFAULT '[]',
 ref TEXT NOT NULL DEFAULT '',
 url TEXT NOT NULL DEFAULT '',
 external_status TEXT NOT NULL DEFAULT '',
 started_at_source INTEGER NOT NULL DEFAULT 0 CHECK(started_at_source IN (0,1)),
 labels TEXT NOT NULL DEFAULT '[]',
 assignees TEXT NOT NULL DEFAULT '[]',
 creator TEXT NOT NULL DEFAULT '',
 external_updated TEXT NOT NULL DEFAULT '',
 -- The issue's revision right after the import wrote it. If the issue is later at a higher revision, someone
 -- edited it, and a newer source version is reported as a conflict instead of being applied.
 imported_revision INTEGER NOT NULL,
 -- 1 when the source changed after Tiimi's copy was edited and the source's newer version was only recorded.
 diverged INTEGER NOT NULL DEFAULT 0 CHECK(diverged IN (0,1)),
 imported_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL,
 PRIMARY KEY(workspace_id, source, source_id));
CREATE INDEX external_record_issue ON external_record(issue_id);

CREATE TABLE external_record_event(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 source TEXT NOT NULL,
 source_id TEXT NOT NULL,
 run_id TEXT NOT NULL,
 at_ms INTEGER NOT NULL,
 actor_id TEXT NOT NULL REFERENCES actor(id),
 kind TEXT NOT NULL CHECK(kind IN ('created','updated','conflict')),
 detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX external_record_event_rec ON external_record_event(workspace_id, source, source_id, id);
CREATE TRIGGER external_record_event_no_update BEFORE UPDATE ON external_record_event BEGIN SELECT RAISE(ABORT,'import history is append-only'); END;
CREATE TRIGGER external_record_event_no_delete BEFORE DELETE ON external_record_event BEGIN SELECT RAISE(ABORT,'import history is append-only'); END;
CREATE TRIGGER external_record_no_delete BEFORE DELETE ON external_record BEGIN SELECT RAISE(ABORT,'import records are kept'); END;
