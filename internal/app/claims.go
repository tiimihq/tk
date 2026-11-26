package app

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Claims, leases and fencing (B012).
//
// Invariants, each enforced by the transaction that changes it and checked by tests:
//   - at most one active claim per issue (also refused by a partial unique index);
//   - an issue has an active claim exactly when its status is in_progress;
//   - generation only increases, so an older holder can never pass for the current one;
//   - when a claim ends by release, expiry, reassignment or cancellation the issue returns to
//     Ready if it still passes readiness, otherwise to Triage, so Ready stays trustworthy.

const maxReason = 200

func itoa(n int) string { return strconv.Itoa(n) }

func (s *Service) nowMS() int64 {
	if s.clock != nil {
		return s.clock().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func msStamp(ms int64) string { return stamp(time.UnixMilli(ms)) }

type claimRow struct {
	profileRevision                                      sql.NullInt64
	id, workspaceID, issueID, holderID, state, endReason string
	generation                                           int64
	lease                                                int
	acquired, heartbeat, expires                         int64
	ended                                                sql.NullInt64
}

const claimCols = "id,workspace_id,issue_id,holder_id,generation,lease_seconds,acquired_ms,heartbeat_ms,expires_ms,state,ended_ms,coalesce(end_reason,''),profile_revision"

func scanClaim(row scanner) (claimRow, error) {
	var c claimRow
	err := row.Scan(&c.id, &c.workspaceID, &c.issueID, &c.holderID, &c.generation, &c.lease, &c.acquired, &c.heartbeat, &c.expires, &c.state, &c.ended, &c.endReason, &c.profileRevision)
	return c, err
}

func (c claimRow) public() domain.Claim {
	out := domain.Claim{ID: c.id, IssueID: c.issueID, HolderID: c.holderID, Generation: c.generation, State: c.state, LeaseSeconds: c.lease,
		AcquiredAt: msStamp(c.acquired), HeartbeatAt: msStamp(c.heartbeat), ExpiresAt: msStamp(c.expires), EndReason: c.endReason}
	if c.ended.Valid {
		e := msStamp(c.ended.Int64)
		out.EndedAt = &e
	}
	if c.profileRevision.Valid {
		r := int(c.profileRevision.Int64)
		out.ProfileRevision = &r
	}
	return out
}

func activeClaim(ctx context.Context, tx *sql.Tx, issueID string) (*claimRow, error) {
	c, err := scanClaim(tx.QueryRowContext(ctx, "SELECT "+claimCols+" FROM claim WHERE issue_id=? AND state='active'", issueID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

func clampReason(reason, fallback string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fallback
	}
	if len(reason) > maxReason {
		reason = truncateUTF8(reason, maxReason)
	}
	return reason
}

// endClaim closes the claim and interrupts any attempt executing under it; callers decide what
// happens to the issue.
func (s *Service) endClaim(ctx context.Context, tx *sql.Tx, cl claimRow, state, reason string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE claim SET state=?,ended_ms=?,end_reason=? WHERE id=? AND state='active'", state, s.nowMS(), reason, cl.id); err != nil {
		return err
	}
	// The right to execute is gone, so the execution under it is interrupted (never silently dropped).
	return s.interruptAttemptsForClaim(ctx, tx, cl, state, reason)
}

// statusAfterClaim is where an issue goes when its claim ends: back to Ready if it still
// qualifies, otherwise to Triage for a person to look at.
func statusAfterClaim(ctx context.Context, tx *sql.Tx, i domain.Issue) (string, error) {
	f, err := facts(ctx, tx, i)
	if err != nil {
		return "", err
	}
	if domain.EvaluateReady(i, f).Ready {
		return domain.StatusReady, nil
	}
	return domain.StatusTriage, nil
}

// reopen moves the issue out of in_progress after its claim ended and advances its revision.
// The caller records the history row (so the right actor is attributed).
func (s *Service) reopen(ctx context.Context, tx *sql.Tx, id string) (domain.Issue, error) {
	i, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", id))
	if err != nil {
		return i, err
	}
	status := i.Status
	if status == domain.StatusInProgress {
		if status, err = statusAfterClaim(ctx, tx, i); err != nil {
			return i, err
		}
	}
	i.Status, i.Revision, i.UpdatedAt = status, i.Revision+1, now()
	_, err = tx.ExecContext(ctx, "UPDATE issue SET status=?,revision=?,updated_at=? WHERE id=?", i.Status, i.Revision, i.UpdatedAt, i.ID)
	return i, err
}

func systemContext(ctx context.Context, tx *sql.Tx, workspaceID string) (domain.Context, error) {
	c := domain.Context{WorkspaceID: workspaceID, Actor: domain.Actor{Kind: "system"}}
	err := tx.QueryRowContext(ctx, "SELECT id FROM actor WHERE workspace_id=? AND kind='system'", workspaceID).Scan(&c.Actor.ID)
	return c, err
}

// expireDue ends every active claim whose lease has run out, attributing the change to the
// workspace's system actor. issueID narrows it to one issue ("" for all). It returns how many.
func (s *Service) expireDue(ctx context.Context, tx *sql.Tx, issueID string) (int, error) {
	q := "SELECT " + claimCols + " FROM claim WHERE state='active' AND expires_ms<=?"
	args := []any{s.nowMS()}
	if issueID != "" {
		q += " AND issue_id=?"
		args = append(args, issueID)
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	var due []claimRow
	for rows.Next() {
		cl, err := scanClaim(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, cl)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, cl := range due {
		sys, err := systemContext(ctx, tx, cl.workspaceID)
		if err != nil {
			return 0, err
		}
		if err = s.endClaim(ctx, tx, cl, domain.ClaimExpired, "lease expired without a heartbeat"); err != nil {
			return 0, err
		}
		i, err := s.reopen(ctx, tx, cl.issueID)
		if err != nil {
			return 0, err
		}
		if err = recordHistory(ctx, tx, sys, i, s.nowMS()); err != nil {
			return 0, err
		}
	}
	return len(due), nil
}

// ExpireClaims is the background sweep (and runs at startup, so claims whose lease lapsed
// while the service was down are recovered). Returns the number expired.
func (s *Service) ExpireClaims(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := s.expireDue(ctx, tx, "")
	if err != nil || n == 0 {
		return n, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.feed.notify()
	return n, nil
}

func leaseOrDefault(seconds int) (int, error) {
	if !domain.ValidLease(seconds) {
		return 0, domain.Fail("validation_failed", "leaseSeconds must be 30–3600", "leaseSeconds")
	}
	if seconds == 0 {
		return domain.DefaultLeaseSeconds, nil
	}
	return seconds, nil
}

// claimIssue applies every eligibility rule inside the caller's transaction, so "is it
// available?" and "take it" cannot be separated by another writer. A search result is not a
// claim: everything is revalidated here.
func (s *Service) claimIssue(ctx context.Context, tx *sql.Tx, c domain.Context, i domain.Issue, leaseSeconds int) (domain.ClaimResult, *domain.Issue, error) {
	var zero domain.ClaimResult
	lease, err := leaseOrDefault(leaseSeconds)
	if err != nil {
		return zero, nil, err
	}
	if _, err = s.expireDue(ctx, tx, i.ID); err != nil {
		return zero, nil, err
	}
	if i, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", i.ID)); err != nil {
		return zero, nil, err
	}
	f, err := facts(ctx, tx, i)
	if err != nil {
		return zero, nil, err
	}
	if i.Type == domain.TypeEpic || f.HasChildren {
		return zero, nil, domain.Fail("not_executable", "This issue contains other work; claim one of its children", "id")
	}
	if held, err := activeClaim(ctx, tx, i.ID); err != nil {
		return zero, nil, err
	} else if held != nil {
		return zero, nil, domain.FailWith("claim_held", "Another worker holds this issue until its lease expires or it is released", "id",
			map[string]any{"holderId": held.holderID, "expiresAt": msStamp(held.expires), "generation": held.generation})
	}
	if i.Status != domain.StatusReady {
		return zero, nil, domain.Fail("invalid_state", "Only Ready work can be claimed; this issue is "+i.Status, "id")
	}
	if i.ExecutorID == nil || *i.ExecutorID != c.Actor.ID {
		return zero, nil, domain.Fail("permission_denied", "Only the assigned executor can claim this work; reassign it first", "id")
	}
	if len(f.OpenBlockers) > 0 {
		return zero, nil, domain.FailWith("blocked", "This issue is blocked by unresolved work: "+strings.Join(f.OpenBlockers, ", "), "id", map[string]any{"blockedBy": f.OpenBlockers})
	}
	if r := domain.EvaluateReady(i, f); !r.Ready {
		return zero, nil, domain.FailWith("readiness_failed", "This issue no longer meets the Ready requirements: "+r.Summary(), "id", r)
	}

	// The agent's execution profile limits how much it may hold at once, and the revision in
	// effect is recorded on the claim so a later model change does not rewrite this work's history.
	var profileRevision sql.NullInt64
	if profile, err := currentProfile(ctx, tx, c.Actor.ID); err != nil {
		return zero, nil, err
	} else if profile != nil {
		profileRevision = sql.NullInt64{Int64: int64(profile.Revision), Valid: true}
		var active int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM claim WHERE holder_id=? AND state='active'", c.Actor.ID).Scan(&active); err != nil {
			return zero, nil, err
		}
		if active >= profile.MaxConcurrent {
			return zero, nil, domain.FailWith("concurrency_limit", "This agent's profile allows at most "+itoa(profile.MaxConcurrent)+" active claim(s) and it already holds "+itoa(active), "id",
				map[string]any{"limit": profile.MaxConcurrent, "active": active})
		}
	}
	var gen int64
	if err = tx.QueryRowContext(ctx, "UPDATE issue SET claim_generation=claim_generation+1 WHERE id=? RETURNING claim_generation", i.ID).Scan(&gen); err != nil {
		return zero, nil, err
	}
	t := s.nowMS()
	cl := claimRow{id: newID(), workspaceID: i.WorkspaceID, issueID: i.ID, holderID: c.Actor.ID, generation: gen, lease: lease,
		acquired: t, heartbeat: t, expires: t + int64(lease)*1000, state: domain.ClaimActive, profileRevision: profileRevision}
	if _, err = tx.ExecContext(ctx, "INSERT INTO claim(id,workspace_id,issue_id,holder_id,generation,lease_seconds,acquired_ms,heartbeat_ms,expires_ms,state,profile_revision) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
		cl.id, cl.workspaceID, cl.issueID, cl.holderID, cl.generation, cl.lease, cl.acquired, cl.heartbeat, cl.expires, cl.state, cl.profileRevision); err != nil {
		// The unique index is the backstop if anything ever bypasses the check above.
		if strings.Contains(err.Error(), "UNIQUE") {
			return zero, nil, domain.Fail("claim_held", "Another worker holds this issue", "id")
		}
		return zero, nil, err
	}
	i.Status, i.Revision, i.UpdatedAt = domain.StatusInProgress, i.Revision+1, now()
	if _, err = tx.ExecContext(ctx, "UPDATE issue SET status=?,revision=?,updated_at=? WHERE id=?", i.Status, i.Revision, i.UpdatedAt, i.ID); err != nil {
		return zero, nil, err
	}
	return domain.ClaimResult{Claim: cl.public(), Issue: i}, &i, nil
}

// Claim takes an issue for the caller. Retrying with the same operation ID returns the
// original claim, which is what makes a lost response safe to retry.
func (s *Service) Claim(ctx context.Context, c domain.Context, in domain.ClaimRequest) (domain.ClaimResult, error) {
	if _, err := s.ExpireClaims(ctx); err != nil {
		return domain.ClaimResult{}, err
	}
	return run(s, ctx, c, in.OperationID, "claim", in, func(tx *sql.Tx) (domain.ClaimResult, *domain.Issue, error) {
		i, err := get(ctx, tx, c, in.ID)
		if err != nil {
			return domain.ClaimResult{}, nil, err
		}
		if in.ExpectedRevision != 0 && i.Revision != in.ExpectedRevision {
			return domain.ClaimResult{}, nil, domain.Fail("revision_conflict", "Issue changed since you read it; read it again and claim if it is still eligible", "expectedRevision")
		}
		return s.claimIssue(ctx, tx, c, i, in.LeaseSeconds)
	})
}

// ClaimNext claims the caller's highest-priority eligible issue: Ready, assigned to the
// caller, not a container, unblocked and unclaimed, ordered by priority then manual rank.
func (s *Service) ClaimNext(ctx context.Context, c domain.Context, in domain.ClaimNext) (domain.ClaimResult, error) {
	if _, err := s.ExpireClaims(ctx); err != nil {
		return domain.ClaimResult{}, err
	}
	return run(s, ctx, c, in.OperationID, "claim_next", in, func(tx *sql.Tx) (domain.ClaimResult, *domain.Issue, error) {
		rows, err := tx.QueryContext(ctx, "SELECT "+columns+` FROM issue i
 WHERE i.workspace_id=? AND i.status='ready' AND i.executor_id=? AND i.type<>'epic'
   AND NOT EXISTS(SELECT 1 FROM issue ch WHERE ch.parent_id=i.id)
   AND NOT EXISTS(SELECT 1 FROM claim cl WHERE cl.issue_id=i.id AND cl.state='active')
   AND NOT EXISTS(SELECT 1 FROM issue_link l JOIN issue b ON b.id=l.from_id WHERE l.to_id=i.id AND l.kind='blocks' AND b.status NOT IN ('done','canceled'))
 ORDER BY CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, i.rank, i.id LIMIT 20`,
			c.WorkspaceID, c.Actor.ID)
		if err != nil {
			return domain.ClaimResult{}, nil, err
		}
		var candidates []domain.Issue
		for rows.Next() {
			i, err := scan(rows)
			if err != nil {
				rows.Close()
				return domain.ClaimResult{}, nil, err
			}
			candidates = append(candidates, i)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return domain.ClaimResult{}, nil, err
		}
		for _, i := range candidates {
			res, issue, err := s.claimIssue(ctx, tx, c, i, in.LeaseSeconds)
			var de *domain.Error
			if errors.As(err, &de) && de.Code == "readiness_failed" {
				continue // edited since it became Ready; try the next one
			}
			return res, issue, err
		}
		return domain.ClaimResult{}, nil, domain.Fail("no_eligible_work", "No Ready, unblocked, unclaimed work is assigned to you", "")
	})
}

// fence checks a presented claim token against the current claim. It only reads, so a
// refusal never has side effects. Order matters: a token that is simply wrong (stale, ended,
// another issue's) is stale_claim; a valid token from the wrong actor is permission_denied;
// a valid, current token whose lease has run out is claim_expired.
func (s *Service) fence(ctx context.Context, tx *sql.Tx, c domain.Context, issueID, claimID string, generation int64, force bool) (claimRow, error) {
	cl, err := scanClaim(tx.QueryRowContext(ctx, "SELECT "+claimCols+" FROM claim WHERE id=? AND issue_id=?", claimID, issueID))
	if errors.Is(err, sql.ErrNoRows) {
		return cl, domain.Fail("stale_claim", "No such claim on this issue", "claimId")
	}
	if err != nil {
		return cl, err
	}
	if cl.generation != generation || cl.state != domain.ClaimActive {
		return cl, domain.FailWith("stale_claim", "This claim is no longer current ("+cl.state+"); another worker may hold the issue now", "claimId",
			map[string]any{"state": cl.state, "endReason": cl.endReason})
	}
	if cl.holderID != c.Actor.ID {
		if force && c.Actor.Kind == "human" {
			return cl, nil
		}
		return cl, domain.Fail("permission_denied", "This claim belongs to another actor", "claimId")
	}
	if cl.expires <= s.nowMS() && !force {
		return cl, domain.Fail("claim_expired", "The lease expired; claim the issue again before continuing", "claimId")
	}
	return cl, nil
}

// RequireClaim is the check every fenced mutation (heartbeat, release, and later progress,
// handoff and evidence) performs: the caller must hold the current, unexpired claim.
func (s *Service) RequireClaim(ctx context.Context, tx *sql.Tx, c domain.Context, issueID, claimID string, generation int64) error {
	_, err := s.fence(ctx, tx, c, issueID, claimID, generation, false)
	return err
}

// Heartbeat extends the lease from now. It does not change the issue, so it advances no
// revision and writes no history.
func (s *Service) Heartbeat(ctx context.Context, c domain.Context, in domain.Heartbeat) (domain.Claim, error) {
	var zero domain.Claim
	lease, err := leaseOrDefault(in.LeaseSeconds)
	if err != nil {
		return zero, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	i, err := get(ctx, tx, c, in.ID)
	if err != nil {
		return zero, err
	}
	cl, err := s.fence(ctx, tx, c, i.ID, in.ClaimID, in.Generation, false)
	if err != nil {
		return zero, err
	}
	if in.LeaseSeconds == 0 {
		lease = cl.lease
	}
	t := s.nowMS()
	cl.heartbeat, cl.expires, cl.lease = t, t+int64(lease)*1000, lease
	if _, err = tx.ExecContext(ctx, "UPDATE claim SET heartbeat_ms=?,expires_ms=?,lease_seconds=? WHERE id=? AND state='active'", cl.heartbeat, cl.expires, cl.lease, cl.id); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	return cl.public(), nil
}

// Release ends a claim and returns the issue to Ready (or Triage if it no longer qualifies).
func (s *Service) Release(ctx context.Context, c domain.Context, in domain.Release) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "release", in, func(tx *sql.Tx) (domain.Issue, error) {
		var zero domain.Issue
		i, err := get(ctx, tx, c, in.ID)
		if err != nil {
			return zero, err
		}
		cl, err := s.fence(ctx, tx, c, i.ID, in.ClaimID, in.Generation, in.Force)
		if err != nil {
			return zero, err
		}
		state, reason := domain.ClaimReleased, clampReason(in.Reason, "released by the holder")
		if cl.holderID != c.Actor.ID {
			reason = clampReason(in.Reason, "released by a person on the holder's behalf")
		}
		if cl.expires <= s.nowMS() {
			state = domain.ClaimExpired // forced on a lease that had already lapsed
		}
		if err = s.endClaim(ctx, tx, cl, state, reason); err != nil {
			return zero, err
		}
		return s.reopen(ctx, tx, i.ID)
	})
}

// Claims lists an issue's claims, newest first: the current one (if any) and what ended before.
func (s *Service) Claims(ctx context.Context, c domain.Context, issueRef string) ([]domain.Claim, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	i, err := get(ctx, tx, c, issueRef)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+claimCols+" FROM claim WHERE issue_id=? ORDER BY generation DESC LIMIT 20", i.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Claim{}
	for rows.Next() {
		cl, err := scanClaim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cl.public())
	}
	return out, rows.Err()
}
