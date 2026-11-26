-- B040: each committed revision records when it was committed, by the service's clock.
-- An issue's own updatedAt cannot stand in for this: an imported issue keeps the time the source last changed it.
-- Revisions written before this migration have no recorded time (NULL); metrics place them by the snapshot's
-- updatedAt instead, and say so.
ALTER TABLE history ADD COLUMN at_ms INTEGER;
