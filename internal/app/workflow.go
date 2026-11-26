package app

import (
	"context"
	"database/sql"

	"github.com/tiimihq/tk/internal/domain"
)

// Readiness reports whether an issue could enter Ready now, with every unmet requirement.
// It is the same evaluation Transition applies, exposed so people and agents can fix the
// issue before asking.
func (s *Service) Readiness(ctx context.Context, c domain.Context, id string) (domain.Readiness, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return domain.Readiness{}, e
	}
	defer tx.Rollback()
	if e = authorize(ctx, tx, c); e != nil {
		return domain.Readiness{}, e
	}
	i, e := get(ctx, tx, c, id)
	if e != nil {
		return domain.Readiness{}, e
	}
	f, e := facts(ctx, tx, i)
	if e != nil {
		return domain.Readiness{}, e
	}
	return domain.EvaluateReady(i, f), nil
}

// Transition changes an issue's status within what the generic command may do today:
// draft, triage, ready and canceled. Entering Ready runs readiness; starting and finishing
// work are claims and reviews (B012, B030) and are not reachable from here.
func (s *Service) Transition(ctx context.Context, c domain.Context, in domain.Transition) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "transition", in, func(tx *sql.Tx) (domain.Issue, error) {
		i, e := get(ctx, tx, c, in.ID)
		if e != nil {
			return i, e
		}
		if i.Revision != in.ExpectedRevision {
			return i, domain.Fail("revision_conflict", "Issue changed; reload and reconcile", "expectedRevision")
		}
		if e = domain.TransitionAllowed(i.Status, in.To, c.Actor.Kind); e != nil {
			return i, e
		}
		if in.To == domain.StatusReady {
			f, e := facts(ctx, tx, i)
			if e != nil {
				return i, e
			}
			if r := domain.EvaluateReady(i, f); !r.Ready {
				return i, domain.FailWith("readiness_failed", "Not ready: "+r.Summary(), "to", r)
			}
		}
		// Accepted work is reopened through review, so the acceptance and the reason stay on record.
		if i.Status == domain.StatusDone {
			var accepted int
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM submission WHERE issue_id=? AND state='accepted'", i.ID).Scan(&accepted); e != nil {
				return i, e
			}
			if accepted > 0 {
				return i, domain.Fail("use_reopen", "This work was accepted through review; reopen it with a reason (reviews.reopen) so the acceptance and the reason stay on record", "to")
			}
		}
		// Leaving review any other way (canceled, moved back) withdraws the pending submission;
		// it is kept, never deleted.
		if i.Status == domain.StatusInReview {
			if e = s.withdrawPending(ctx, tx, c, i.ID, "status changed to "+in.To+" by "+c.Actor.Kind); e != nil {
				return i, e
			}
		}
		// Moving work out of in_progress (cancel, back to triage, back to ready) ends the claim,
		// so a worker cannot keep a right to something that is no longer being executed.
		cl, e := activeClaim(ctx, tx, i.ID)
		if e != nil {
			return i, e
		}
		if cl != nil {
			if e = s.endClaim(ctx, tx, *cl, domain.ClaimReleased, "status changed to "+in.To+" by "+c.Actor.Kind); e != nil {
				return i, e
			}
		}
		i.Status = in.To
		i.Revision++
		i.UpdatedAt = now()
		// Any status change ends a deferral: the issue has been decided on.
		i.DeferredUntil, i.DeferredTimezone = nil, nil
		_, e = tx.ExecContext(ctx, "UPDATE issue SET status=?,deferred_until=NULL,deferred_until_ms=NULL,deferred_timezone=NULL,revision=?,updated_at=? WHERE id=?", i.Status, i.Revision, i.UpdatedAt, i.ID)
		return i, e
	})
}
