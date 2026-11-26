package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tiimihq/tk/internal/domain"
)

// Triage decisions (F09): declining incoming work with a reason, and deferring it to a date. Both are a person's calls
// (the method table makes them human-only); each is kept in triage_decision and shown in the issue's provenance.

// Decline cancels a Triage or Draft issue and records the reason, which is required.
func (s *Service) Decline(ctx context.Context, c domain.Context, in domain.Decline) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "decline", in, func(tx *sql.Tx) (domain.Issue, error) {
		reason := strings.TrimSpace(in.Reason)
		if reason == "" {
			return domain.Issue{}, domain.Fail("validation_failed", "Say why it is declined; the reason stays on the issue", "reason")
		}
		if utf8.RuneCountInString(reason) > domain.MaxDecisionReason {
			return domain.Issue{}, domain.Fail("validation_failed", "The reason is too long (2,000 characters at most)", "reason")
		}
		i, e := get(ctx, tx, c, in.ID)
		if e != nil {
			return i, e
		}
		if i.Revision != in.ExpectedRevision {
			return i, domain.Fail("revision_conflict", "Issue changed; reload and reconcile", "expectedRevision")
		}
		if i.Status != domain.StatusTriage && i.Status != domain.StatusDraft {
			return i, domain.Fail("validation_failed", "Only incoming work (Triage or Draft) is declined; "+i.Identifier+" is "+i.Status+". Cancel it instead.", "id")
		}
		if e = decide(ctx, tx, c, i.ID, domain.DecisionDeclined, reason, nil, nil, s.nowMS()); e != nil {
			return i, e
		}
		i.Status, i.DeferredUntil, i.DeferredTimezone = domain.StatusCanceled, nil, nil
		i.Revision++
		i.UpdatedAt = now()
		_, e = tx.ExecContext(ctx, "UPDATE issue SET status=?,deferred_until=NULL,deferred_until_ms=NULL,deferred_timezone=NULL,revision=?,updated_at=? WHERE id=?", i.Status, i.Revision, i.UpdatedAt, i.ID)
		return i, e
	})
}

// Defer takes a Triage issue out of the triage queue until a date, or brings it back now when Until is empty.
func (s *Service) Defer(ctx context.Context, c domain.Context, in domain.Defer) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "defer", in, func(tx *sql.Tx) (domain.Issue, error) {
		reason := strings.TrimSpace(in.Reason)
		if utf8.RuneCountInString(reason) > domain.MaxDecisionReason {
			return domain.Issue{}, domain.Fail("validation_failed", "The reason is too long (2,000 characters at most)", "reason")
		}
		var until, zone *string
		var untilMS *int64
		if in.Until != "" {
			name := strings.TrimSpace(in.Timezone)
			if name == "" {
				name = localZoneName()
			}
			loc, e := time.LoadLocation(name)
			if e != nil || len(name) > 64 || name == "Local" {
				return domain.Issue{}, domain.Fail("validation_failed", "timezone must be an IANA name such as Europe/London", "timezone")
			}
			d, e := time.ParseInLocation(time.DateOnly, in.Until, loc)
			if e != nil || d.Format(time.DateOnly) != in.Until {
				return domain.Issue{}, domain.Fail("validation_failed", "until is a date written YYYY-MM-DD", "until")
			}
			// "Today" and "a year from now" are read in the deferral's own zone, as its date is.
			nowThere := time.UnixMilli(s.nowMS()).In(loc)
			if today := nowThere.Format(time.DateOnly); in.Until <= today {
				return domain.Issue{}, domain.Fail("validation_failed", "Defer to a date after today ("+today+" in "+name+")", "until")
			}
			if last := nowThere.AddDate(0, 0, domain.MaxDeferDays).Format(time.DateOnly); in.Until > last {
				return domain.Issue{}, domain.Fail("validation_failed", "Defer by a year at most (until "+last+")", "until")
			}
			ms := d.UnixMilli()
			until, zone, untilMS = &in.Until, &name, &ms
		}
		i, e := get(ctx, tx, c, in.ID)
		if e != nil {
			return i, e
		}
		if i.Revision != in.ExpectedRevision {
			return i, domain.Fail("revision_conflict", "Issue changed; reload and reconcile", "expectedRevision")
		}
		if i.Status != domain.StatusTriage {
			return i, domain.Fail("validation_failed", "Only Triage issues are deferred; "+i.Identifier+" is "+i.Status, "id")
		}
		kind := domain.DecisionDeferred
		if until == nil {
			if i.DeferredUntil == nil {
				return i, domain.Fail("validation_failed", i.Identifier+" is not deferred", "until")
			}
			kind = domain.DecisionUndeferred
		}
		if e = decide(ctx, tx, c, i.ID, kind, reason, until, zone, s.nowMS()); e != nil {
			return i, e
		}
		i.DeferredUntil, i.DeferredTimezone = until, zone
		i.Revision++
		i.UpdatedAt = now()
		_, e = tx.ExecContext(ctx, "UPDATE issue SET deferred_until=?,deferred_until_ms=?,deferred_timezone=?,revision=?,updated_at=? WHERE id=?", until, untilMS, zone, i.Revision, i.UpdatedAt, i.ID)
		return i, e
	})
}

func decide(ctx context.Context, tx *sql.Tx, c domain.Context, issueID, kind, reason string, until, zone *string, atMS int64) error {
	_, e := tx.ExecContext(ctx, "INSERT INTO triage_decision(id,workspace_id,issue_id,kind,reason,until,timezone,actor_id,at_ms) VALUES(?,?,?,?,?,?,?,?,?)",
		newID(), c.WorkspaceID, issueID, kind, reason, until, zone, c.Actor.ID, atMS)
	return e
}

// decisions lists an issue's triage decisions, oldest first.
func decisions(ctx context.Context, tx *sql.Tx, issueID string) ([]domain.TriageDecision, error) {
	out := []domain.TriageDecision{}
	rows, e := tx.QueryContext(ctx, "SELECT kind,reason,until,timezone,actor_id,at_ms FROM triage_decision WHERE issue_id=? ORDER BY at_ms,rowid", issueID)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var d domain.TriageDecision
		var until, zone sql.NullString
		var at int64
		if e = rows.Scan(&d.Kind, &d.Reason, &until, &zone, &d.ByID, &at); e != nil {
			return out, e
		}
		d.Until, d.Timezone, d.At = nstr(until), nstr(zone), msStamp(at)
		out = append(out, d)
	}
	return out, rows.Err()
}

// Split breaks an issue into children in one step: all are created, or none (F09).
func (s *Service) Split(ctx context.Context, c domain.Context, in domain.Split) (domain.SplitResult, error) {
	return run(s, ctx, c, in.OperationID, "split", in, func(tx *sql.Tx) (domain.SplitResult, *domain.Issue, error) {
		var zero domain.SplitResult
		if len(in.Children) == 0 || len(in.Children) > domain.MaxSplitChildren {
			return zero, nil, domain.Fail("validation_failed", fmt.Sprintf("Split into 1 to %d children", domain.MaxSplitChildren), "children")
		}
		parent, err := get(ctx, tx, c, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if parent.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Issue changed; reload and reconcile", "expectedRevision")
		}
		if parent.Status == domain.StatusDone || parent.Status == domain.StatusCanceled {
			return zero, nil, domain.Fail("validation_failed", parent.Identifier+" is "+parent.Status+"; split open work", "id")
		}
		depth, _, err := ancestors(ctx, tx, parent.ID, "")
		if err != nil {
			return zero, nil, err
		}
		at := s.nowMS()
		out := domain.SplitResult{Children: []domain.Issue{}}
		for n, ch := range in.Children {
			typ := ch.Type
			if typ == "" {
				typ = domain.TypeTask
			}
			if err = domain.ValidateHierarchy(typ, parent.Type, depth, 0); err != nil {
				return zero, nil, at0(err, n)
			}
			child, err := createIssue(ctx, tx, c, domain.Create{Title: ch.Title, Type: typ, Priority: parent.Priority})
			if err != nil {
				return zero, nil, at0(err, n)
			}
			child.ParentID, child.ProjectID = &parent.ID, parent.ProjectID
			if _, err = tx.ExecContext(ctx, "UPDATE issue SET parent_id=?,project_id=? WHERE id=?", parent.ID, parent.ProjectID, child.ID); err != nil {
				return zero, nil, err
			}
			if err = recordHistory(ctx, tx, c, child, at); err != nil {
				return zero, nil, err
			}
			out.Children = append(out.Children, child)
		}
		// The parent is now a container; its revision moves so open views know.
		if out.Parent, err = bump(ctx, tx, c, parent.ID, nil, at); err != nil {
			return zero, nil, err
		}
		return out, nil, nil
	})
}

// at0 names which child a refusal is about, so the person can fix that line.
func at0(err error, n int) error {
	var d *domain.Error
	if errors.As(err, &d) {
		cp := *d
		cp.Field = fmt.Sprintf("children[%d].%s", n, d.Field)
		cp.Message = fmt.Sprintf("Child %d: %s", n+1, d.Message)
		return &cp
	}
	return err
}
