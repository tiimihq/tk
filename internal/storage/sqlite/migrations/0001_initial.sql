CREATE TABLE workspace(id TEXT PRIMARY KEY, counter INTEGER NOT NULL DEFAULT 0);
CREATE TABLE actor(id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspace(id), kind TEXT NOT NULL CHECK(kind IN ('human','agent')));
CREATE TABLE issue(
 id TEXT PRIMARY KEY, identifier TEXT NOT NULL UNIQUE, workspace_id TEXT NOT NULL REFERENCES workspace(id),
 title TEXT NOT NULL, description TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('draft','triage')),
 creator_id TEXT NOT NULL REFERENCES actor(id), owner_id TEXT REFERENCES actor(id), executor_id TEXT REFERENCES actor(id), reviewer_id TEXT REFERENCES actor(id),
 revision INTEGER NOT NULL CHECK(revision>0), created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE history(cursor INTEGER PRIMARY KEY AUTOINCREMENT, issue_id TEXT NOT NULL REFERENCES issue(id), revision INTEGER NOT NULL, actor_id TEXT NOT NULL REFERENCES actor(id), snapshot TEXT NOT NULL, UNIQUE(issue_id,revision));
CREATE TABLE receipt(workspace_id TEXT NOT NULL REFERENCES workspace(id), actor_id TEXT NOT NULL REFERENCES actor(id), operation_id TEXT NOT NULL, input_hash TEXT NOT NULL, result TEXT NOT NULL, PRIMARY KEY(workspace_id,actor_id,operation_id));
CREATE VIRTUAL TABLE issue_fts USING fts5(id UNINDEXED,title,description,tokenize='unicode61');
CREATE TRIGGER issue_insert AFTER INSERT ON issue BEGIN INSERT INTO issue_fts(id,title,description) VALUES(new.id,new.title,new.description); END;
CREATE TRIGGER issue_update AFTER UPDATE ON issue BEGIN DELETE FROM issue_fts WHERE id=old.id; INSERT INTO issue_fts(id,title,description) VALUES(new.id,new.title,new.description); END;
