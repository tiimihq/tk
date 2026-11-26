package app

import (
	"context"
	"database/sql"

	"github.com/tiimihq/tk/internal/domain"
)

// reaches reports whether `to` can be reached from `from` along "blocks" edges.
func reaches(ctx context.Context, tx *sql.Tx, from, to string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE r(id) AS (
  SELECT to_id FROM issue_link WHERE from_id=? AND kind='blocks'
  UNION SELECT l.to_id FROM issue_link l JOIN r ON l.from_id=r.id WHERE l.kind='blocks')
 SELECT count(*) FROM r WHERE id=?`, from, to).Scan(&n)
	return n > 0, err
}

func validLinkKind(k string) bool { return k == "blocks" || k == "relates" || k == "duplicates" }

// Link records a relationship between two issues in the workspace. Both issues advance a
// revision, because relationships are part of what each one shows (a blocker changes whether
// work can be claimed), so every subscriber sees the change and a stale editor is told.
// The returned issue is the "from" side.
func (s *Service) Link(ctx context.Context, c domain.Context, in domain.Link) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "link", in, func(tx *sql.Tx) (domain.Issue, error) {
		var zero domain.Issue
		from, to, kind, err := resolveLink(ctx, tx, c, in)
		if err != nil {
			return zero, err
		}
		switch kind {
		case "blocks":
			// Adding from→to closes a loop if `to` already (transitively) blocks `from`.
			loop, err := reaches(ctx, tx, to.ID, from.ID)
			if err != nil {
				return zero, err
			}
			if loop {
				return zero, domain.Fail("validation_failed", "That would make the dependencies circular: "+to.Identifier+" already (indirectly) blocks "+from.Identifier, "toId")
			}
		case "duplicates":
			var reverse int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM issue_link WHERE from_id=? AND to_id=? AND kind='duplicates'", to.ID, from.ID).Scan(&reverse); err != nil {
				return zero, err
			}
			if reverse > 0 {
				return zero, domain.Fail("validation_failed", to.Identifier+" is already marked as a duplicate of "+from.Identifier, "toId")
			}
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO issue_link(workspace_id,from_id,to_id,kind,created_by,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING",
			c.WorkspaceID, from.ID, to.ID, kind, c.Actor.ID, now())
		if err != nil {
			return zero, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return zero, domain.Fail("already_exists", "These issues are already linked that way", "kind")
		}
		if _, err = bump(ctx, tx, c, to.ID, nil, s.nowMS()); err != nil {
			return zero, err
		}
		return bumpPrimary(ctx, tx, from.ID)
	})
}

// Unlink removes a relationship; it advances both issues' revisions like Link.
func (s *Service) Unlink(ctx context.Context, c domain.Context, in domain.Link) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "unlink", in, func(tx *sql.Tx) (domain.Issue, error) {
		var zero domain.Issue
		from, to, kind, err := resolveLink(ctx, tx, c, in)
		if err != nil {
			return zero, err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM issue_link WHERE from_id=? AND to_id=? AND kind=?", from.ID, to.ID, kind)
		if err != nil {
			return zero, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return zero, domain.Fail("not_found", "These issues are not linked that way", "kind")
		}
		if _, err = bump(ctx, tx, c, to.ID, nil, s.nowMS()); err != nil {
			return zero, err
		}
		return bumpPrimary(ctx, tx, from.ID)
	})
}

// resolveLink loads both ends and canonicalises symmetric links (smaller ID first).
func resolveLink(ctx context.Context, tx *sql.Tx, c domain.Context, in domain.Link) (from, to domain.Issue, kind string, err error) {
	if !validLinkKind(in.Kind) {
		return from, to, "", domain.Fail("validation_failed", "kind must be blocks, relates or duplicates", "kind")
	}
	if from, err = get(ctx, tx, c, in.FromID); err != nil {
		return from, to, "", relabel(err, "fromId")
	}
	if to, err = get(ctx, tx, c, in.ToID); err != nil {
		return from, to, "", relabel(err, "toId")
	}
	if from.ID == to.ID {
		return from, to, "", domain.Fail("validation_failed", "An issue cannot be linked to itself", "toId")
	}
	if in.Kind == "relates" && from.ID > to.ID {
		from, to = to, from
	}
	return from, to, in.Kind, nil
}

func relabel(err error, field string) error {
	if de, ok := err.(*domain.Error); ok {
		return &domain.Error{Code: de.Code, Message: de.Message, Field: field}
	}
	return err
}

// bumpPrimary advances the revision of the issue the command returns. mutate() records its
// history row, so this only updates the row and rereads it.
func bumpPrimary(ctx context.Context, tx *sql.Tx, id string) (domain.Issue, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE issue SET revision=revision+1,updated_at=? WHERE id=?", now(), id); err != nil {
		return domain.Issue{}, err
	}
	return scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", id))
}
