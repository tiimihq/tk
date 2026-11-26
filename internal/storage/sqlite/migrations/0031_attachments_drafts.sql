-- B019: attachments and drafts.
-- An attachment is a file on an issue, kept in the database so a backup and a restore carry it. Its bytes, name, type,
-- size and checksum never change; it is never deleted, only detached (with who, when and why), so a brief frozen for a
-- run that referenced it still resolves.
CREATE TABLE attachment(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 issue_id TEXT NOT NULL REFERENCES issue(id),
 name TEXT NOT NULL,
 mime TEXT NOT NULL,
 size INTEGER NOT NULL CHECK(size>0),
 sha256 TEXT NOT NULL,
 data BLOB NOT NULL,
 added_by TEXT NOT NULL REFERENCES actor(id),
 added_ms INTEGER NOT NULL,
 detached_ms INTEGER,
 detached_by TEXT REFERENCES actor(id),
 detach_reason TEXT NOT NULL DEFAULT '',
 CHECK(length(data)=size));
CREATE INDEX attachment_issue ON attachment(issue_id, added_ms);
CREATE TRIGGER attachment_no_delete BEFORE DELETE ON attachment BEGIN SELECT RAISE(ABORT,'attachments are detached, never deleted'); END;
CREATE TRIGGER attachment_immutable BEFORE UPDATE ON attachment
 WHEN new.id<>old.id OR new.issue_id<>old.issue_id OR new.name<>old.name OR new.mime<>old.mime OR new.size<>old.size OR new.sha256<>old.sha256 OR new.data<>old.data
   OR new.added_by<>old.added_by OR new.added_ms<>old.added_ms OR (old.detached_ms IS NOT NULL)
BEGIN SELECT RAISE(ABORT,'an attachment never changes; it can only be detached once'); END;

-- A person's unsaved edit, kept as they type so a crash or a closed window does not lose it. One per person per issue
-- (or per new issue). It is not the issue and nothing reads it as work.
CREATE TABLE issue_draft(
 workspace_id TEXT NOT NULL REFERENCES workspace(id),
 actor_id TEXT NOT NULL REFERENCES actor(id),
 key TEXT NOT NULL,
 base_revision INTEGER NOT NULL,
 data TEXT NOT NULL,
 updated_ms INTEGER NOT NULL,
 PRIMARY KEY(actor_id, key));
