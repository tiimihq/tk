package app

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tiimihq/tk/internal/domain"
)

// Ordering policy. Rank orders issues inside one priority group; a lower number sorts first.
// A move names a neighbor ("after X", "before X", top, bottom) rather than a number, so two
// people reordering different issues never overwrite each other: each move is applied to the
// state found inside its own transaction. If the named neighbor has left the group (changed
// priority, was removed) the move fails with rank_conflict and the caller reloads. A move
// that would leave the order unchanged fails with no_change. When two neighbors have no gap
// the group is renumbered first; renumbering preserves order and records a history row for
// every issue whose number changed, so subscribers see it.

// Reorder moves an issue within its priority group.
func (s *Service) Reorder(ctx context.Context, c domain.Context, in domain.Reorder) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "reorder", in, func(tx *sql.Tx) (domain.Issue, error) {
		i, err := get(ctx, tx, c, in.ID)
		if err != nil {
			return i, err
		}
		if i.Revision != in.ExpectedRevision {
			return i, domain.Fail("revision_conflict", "Issue changed; reload and reorder again", "expectedRevision")
		}
		chosen := 0
		for _, set := range []bool{in.AfterID != "", in.BeforeID != "", in.Top, in.Bottom} {
			if set {
				chosen++
			}
		}
		if chosen != 1 {
			return i, domain.Fail("validation_failed", "Give exactly one of afterId, beforeId, top or bottom", "placement")
		}
		for attempt := 0; attempt < 2; attempt++ {
			rank, ok, err := target(ctx, tx, c, i, in)
			if err != nil {
				return i, err
			}
			if !ok { // no gap: renumber the group, then place again against fresh numbers
				if err = rebalance(ctx, tx, c, i.WorkspaceID, i.Priority, s.nowMS()); err != nil {
					return i, err
				}
				if i, err = get(ctx, tx, c, i.ID); err != nil {
					return i, err
				}
				continue
			}
			if rank == i.Rank {
				return i, domain.Fail("no_change", "The issue is already in that position", "placement")
			}
			if _, err = tx.ExecContext(ctx, "UPDATE issue SET rank=?,revision=revision+1,updated_at=? WHERE id=?", rank, now(), i.ID); err != nil {
				return i, err
			}
			return scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", i.ID))
		}
		return i, errors.New("could not find room after renumbering")
	})
}

// neighbor returns the rank of a group member other than the mover.
func neighbor(ctx context.Context, tx *sql.Tx, c domain.Context, mover domain.Issue, ref string) (int64, error) {
	n, err := get(ctx, tx, c, ref)
	if err != nil {
		return 0, domain.Fail("rank_conflict", "The neighbor issue no longer exists; reload and reorder again", "placement")
	}
	if n.ID == mover.ID || n.Priority != mover.Priority {
		return 0, domain.Fail("rank_conflict", "The neighbor is not in this issue's priority group (it may have changed); reload and reorder again", "placement")
	}
	return n.Rank, nil
}

// target computes the new rank. ok is false when no integer fits between the neighbors.
func target(ctx context.Context, tx *sql.Tx, c domain.Context, i domain.Issue, in domain.Reorder) (rank int64, ok bool, err error) {
	var lo, hi sql.NullInt64 // bounding ranks of the other members around the destination
	switch {
	case in.Top:
		err = tx.QueryRowContext(ctx, "SELECT min(rank) FROM issue WHERE workspace_id=? AND priority=? AND id<>?", i.WorkspaceID, i.Priority, i.ID).Scan(&hi)
	case in.Bottom:
		err = tx.QueryRowContext(ctx, "SELECT max(rank) FROM issue WHERE workspace_id=? AND priority=? AND id<>?", i.WorkspaceID, i.Priority, i.ID).Scan(&lo)
	case in.AfterID != "":
		var r int64
		if r, err = neighbor(ctx, tx, c, i, in.AfterID); err != nil {
			return
		}
		lo = sql.NullInt64{Int64: r, Valid: true}
		err = tx.QueryRowContext(ctx, "SELECT min(rank) FROM issue WHERE workspace_id=? AND priority=? AND id<>? AND rank>?", i.WorkspaceID, i.Priority, i.ID, r).Scan(&hi)
	default:
		var r int64
		if r, err = neighbor(ctx, tx, c, i, in.BeforeID); err != nil {
			return
		}
		hi = sql.NullInt64{Int64: r, Valid: true}
		err = tx.QueryRowContext(ctx, "SELECT max(rank) FROM issue WHERE workspace_id=? AND priority=? AND id<>? AND rank<?", i.WorkspaceID, i.Priority, i.ID, r).Scan(&lo)
	}
	if err != nil {
		return
	}
	// Already sitting between the same neighbors: nothing to do.
	if (!lo.Valid || lo.Int64 < i.Rank) && (!hi.Valid || i.Rank < hi.Int64) {
		return i.Rank, true, nil
	}
	switch {
	case !lo.Valid && !hi.Valid:
		return i.Rank, true, nil // alone in its group
	case !lo.Valid:
		return hi.Int64 - rankGap, true, nil
	case !hi.Valid:
		return lo.Int64 + rankGap, true, nil
	case hi.Int64-lo.Int64 < 2:
		return 0, false, nil
	}
	return lo.Int64 + (hi.Int64-lo.Int64)/2, true, nil
}

// rebalance renumbers one priority group with even gaps, keeping its order.
func rebalance(ctx context.Context, tx *sql.Tx, c domain.Context, workspaceID, priority string, atMS int64) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,rank FROM issue WHERE workspace_id=? AND priority=? ORDER BY rank,id", workspaceID, priority)
	if err != nil {
		return err
	}
	type row struct {
		id   string
		rank int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.id, &r.rank); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for n, r := range all {
		want := int64(n+1) * rankGap
		if r.rank == want {
			continue
		}
		if _, err = bump(ctx, tx, c, r.id, &want, atMS); err != nil {
			return err
		}
	}
	return nil
}
