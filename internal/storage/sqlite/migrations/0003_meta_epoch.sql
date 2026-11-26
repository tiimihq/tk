-- B009: the epoch identifies this database generation. Change cursors are only meaningful
-- within one epoch, so replacing the database (restore, copy, rebuild) must rotate it.
CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO meta(key,value) VALUES('epoch', lower(hex(randomblob(16))));
