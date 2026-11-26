-- B015: a workspace has a name people choose, stored with its data so a backup or an export carries it.
ALTER TABLE workspace ADD COLUMN name TEXT NOT NULL DEFAULT '';
