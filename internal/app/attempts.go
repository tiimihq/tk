package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Attempts, sessions and events (B025).
//
// Invariants, each enforced where it changes and checked by tests:
//   - at most one attempt is executing an issue (a partial unique index also refuses a second);
//   - an attempt never changes the issue: finishing, failing or being interrupted leaves the
//     issue's status and its claim exactly as they were, and "succeeded" is not "accepted";
//   - the brief and profile are frozen when the attempt starts and never edited afterwards;
//   - when a claim ends for any reason its executing attempt becomes interrupted;
//   - events are append-only. One arriving after the attempt ended is kept and flagged late;
//     it can never change state or touch another attempt;
//   - an external session is attributed to one attempt only.

type attemptRow struct {
	id, workspaceID, issueID, actorID, state, briefJSON, briefSHA, endReason, summary string
	number                                                                            int
	claimID, resumes, profileJSON                                                     sql.NullString
	issueRevision                                                                     int64
	profileRevision, ended                                                            sql.NullInt64
	started                                                                           int64
}

const attemptCols = "id,workspace_id,issue_id,number,actor_id,claim_id,state,resumes_attempt_id,issue_revision,brief,brief_sha256,profile,profile_revision,started_ms,ended_ms,end_reason,summary"

func scanAttempt(row scanner) (attemptRow, error) {
	var a attemptRow
	err := row.Scan(&a.id, &a.workspaceID, &a.issueID, &a.number, &a.actorID, &a.claimID, &a.state, &a.resumes, &a.issueRevision, &a.briefJSON, &a.briefSHA,
		&a.profileJSON, &a.profileRevision, &a.started, &a.ended, &a.endReason, &a.summary)
	return a, err
}

func loadAttemptRow(ctx context.Context, tx *sql.Tx, workspaceID, id string) (attemptRow, error) {
	a, err := scanAttempt(tx.QueryRowContext(ctx, "SELECT "+attemptCols+" FROM attempt WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.Fail("not_found", "No such attempt", "attemptId")
	}
	return a, err
}

func (a attemptRow) frozenBrief() domain.Brief {
	var b domain.Brief
	json.Unmarshal([]byte(a.briefJSON), &b)
	if b.Acceptance == nil {
		b.Acceptance = []string{}
	}
	return b
}

func (a attemptRow) frozenProfile() *domain.Profile {
	if !a.profileJSON.Valid {
		return nil
	}
	var p domain.Profile
	if json.Unmarshal([]byte(a.profileJSON.String), &p) != nil {
		return nil
	}
	return &p
}

// publicAttempt describes an attempt, comparing its frozen brief with the issue as it is now.
func (s *Service) publicAttempt(ctx context.Context, tx *sql.Tx, a attemptRow) (domain.Attempt, error) {
	out := domain.Attempt{ID: a.id, IssueID: a.issueID, Number: a.number, ActorID: a.actorID, State: a.state, IssueRevision: a.issueRevision,
		StartedAt: msStamp(a.started), EndReason: a.endReason, Summary: a.summary}
	if a.claimID.Valid {
		v := a.claimID.String
		out.ClaimID = &v
	}
	if a.resumes.Valid {
		v := a.resumes.String
		out.ResumesAttemptID = &v
	}
	if a.profileRevision.Valid {
		v := int(a.profileRevision.Int64)
		out.ProfileRevision = &v
	}
	if a.ended.Valid {
		v := msStamp(a.ended.Int64)
		out.EndedAt = &v
	}
	if err := tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM attempt_session WHERE attempt_id=?1),(SELECT count(*) FROM attempt_event WHERE attempt_id=?1)", a.id).Scan(&out.Sessions, &out.Events); err != nil {
		return out, err
	}
	issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", a.issueID))
	if err != nil {
		return out, err
	}
	out.BriefStale = domain.BriefOf(issue).Hash() != a.briefSHA
	return out, nil
}

func scanEvent(row scanner) (domain.AttemptEvent, error) {
	var e domain.AttemptEvent
	var at int64
	var late int
	var payload string
	if err := row.Scan(&e.ID, &e.AttemptID, &e.ActorID, &at, &e.Kind, &late, &e.DedupeKey, &e.SessionID, &payload); err != nil {
		return e, err
	}
	e.At, e.Late = msStamp(at), late == 1
	var v any
	if json.Unmarshal([]byte(payload), &v) != nil {
		v = payload
	}
	e.Payload = v
	return e, nil
}

const eventCols = "id,attempt_id,actor_id,at_ms,kind,late,dedupe_key,session_id,payload"

// addEvent appends to an attempt's log. Agent-recorded kinds are capped per attempt; events the
// system writes (interrupted, finished, brief_changed...) are never refused, so the record of
// what happened is always complete. With a dedupe key, an event already recorded under it is
// returned unchanged instead of being added again.
func (s *Service) addEvent(ctx context.Context, tx *sql.Tx, a attemptRow, actorID, kind string, late bool, dedupe, sessionID *string, payload any) (domain.AttemptEvent, bool, error) {
	if dedupe != nil {
		existing, err := scanEvent(tx.QueryRowContext(ctx, "SELECT "+eventCols+" FROM attempt_event WHERE attempt_id=? AND dedupe_key=?", a.id, *dedupe))
		if err == nil {
			return existing, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return existing, false, err
		}
	}
	if kind == domain.EventProgress || kind == domain.EventNote || kind == domain.EventQuestion {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM attempt_event WHERE attempt_id=?", a.id).Scan(&n); err != nil {
			return domain.AttemptEvent{}, false, err
		}
		if n >= domain.MaxEventsPerAttempt {
			return domain.AttemptEvent{}, false, domain.Fail("events_exceeded", "This attempt has reached its event limit; summarise and start a new attempt", "attemptId")
		}
	}
	raw, _ := json.Marshal(payload)
	lateInt := 0
	if late {
		lateInt = 1
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO attempt_event(workspace_id,attempt_id,issue_id,actor_id,at_ms,kind,late,dedupe_key,session_id,payload) VALUES(?,?,?,?,?,?,?,?,?,?)",
		a.workspaceID, a.id, a.issueID, actorID, s.nowMS(), kind, lateInt, dedupe, sessionID, string(raw))
	if err != nil {
		return domain.AttemptEvent{}, false, err
	}
	id, _ := res.LastInsertId()
	e, err := scanEvent(tx.QueryRowContext(ctx, "SELECT "+eventCols+" FROM attempt_event WHERE id=?", id))
	return e, true, err
}

func (s *Service) setAttemptState(ctx context.Context, tx *sql.Tx, id, state, reason, summary string) error {
	var err error
	if domain.AttemptActive(state) {
		_, err = tx.ExecContext(ctx, "UPDATE attempt SET state=? WHERE id=?", state, id)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE attempt SET state=?,ended_ms=?,end_reason=?,summary=? WHERE id=?", state, s.nowMS(), reason, summary, id)
	}
	return err
}

func activeAttempt(ctx context.Context, tx *sql.Tx, issueID string) (*attemptRow, error) {
	a, err := scanAttempt(tx.QueryRowContext(ctx, "SELECT "+attemptCols+" FROM attempt WHERE issue_id=? AND state IN ('running','waiting')", issueID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// interruptAttemptsForClaim runs whenever a claim ends. An attempt cannot outlive the right to
// execute, but it must not vanish either: it becomes interrupted, with the reason, and a later
// worker resumes from the record. The issue itself is untouched here.
func (s *Service) interruptAttemptsForClaim(ctx context.Context, tx *sql.Tx, cl claimRow, state, reason string) error {
	rows, err := tx.QueryContext(ctx, "SELECT "+attemptCols+" FROM attempt WHERE claim_id=? AND state IN ('running','waiting')", cl.id)
	if err != nil {
		return err
	}
	var live []attemptRow
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			rows.Close()
			return err
		}
		live = append(live, a)
	}
	rows.Close()
	if len(live) == 0 {
		return nil
	}
	sys, err := systemContext(ctx, tx, cl.workspaceID)
	if err != nil {
		return err
	}
	for _, a := range live {
		why := "the claim ended: " + reason
		if err = s.setAttemptState(ctx, tx, a.id, domain.AttemptInterrupted, why, a.summary); err != nil {
			return err
		}
		if _, _, err = s.addEvent(ctx, tx, a, sys.Actor.ID, domain.EventInterrupted, false, nil, nil, map[string]any{"reason": why, "claimState": state}); err != nil {
			return err
		}
	}
	return nil
}

// noteBriefChange records, on the executing attempt, that an edit just changed the work it was
// given. Material scope changes must be visible to whoever is executing, not discovered later.
// It fires only for an edit that changed the brief (an unrelated edit while the attempt is
// already stale adds nothing), and says both what this edit changed and what differs since the
// attempt froze its copy.
func (s *Service) noteBriefChange(ctx context.Context, tx *sql.Tx, c domain.Context, before domain.Brief, i domain.Issue) error {
	now := domain.BriefOf(i)
	if now.Hash() == before.Hash() {
		return nil
	}
	if err := s.noteBriefChangeForReview(ctx, tx, c, i); err != nil {
		return err
	}
	a, err := activeAttempt(ctx, tx, i.ID)
	if err != nil || a == nil {
		return err
	}
	_, _, err = s.addEvent(ctx, tx, *a, c.Actor.ID, domain.EventBriefChanged, false, nil, nil, map[string]any{
		"fields": domain.DiffBrief(before, now), "sinceStart": domain.DiffBrief(a.frozenBrief(), now), "issueRevision": i.Revision})
	return err
}

func (s *Service) requireOwnAttempt(a attemptRow, c domain.Context) error {
	if a.actorID != c.Actor.ID {
		return domain.Fail("permission_denied", "This attempt belongs to another actor", "attemptId")
	}
	return nil
}

func endedError(a attemptRow) error {
	return domain.FailWith("attempt_ended", "This attempt has ended ("+a.state+"); start a new attempt to continue", "attemptId", map[string]any{"state": a.state, "endReason": a.endReason})
}

// ---- sessions ----

func publicSession(row scanner) (domain.AttemptSession, error) {
	var x domain.AttemptSession
	var attached int64
	var ended sql.NullInt64
	if err := row.Scan(&x.ID, &x.AttemptID, &x.ParentID, &x.Kind, &x.Harness, &x.ExternalID, &x.ExternalURL, &x.Label, &attached, &ended); err != nil {
		return x, err
	}
	x.AttachedAt = msStamp(attached)
	if ended.Valid {
		v := msStamp(ended.Int64)
		x.EndedAt = &v
	}
	return x, nil
}

const sessionCols = "id,attempt_id,parent_id,kind,harness,external_id,external_url,label,attached_ms,ended_ms"

// attachSession binds an external session (or child execution) to an attempt. The same external
// session can belong to only one attempt: attributing it twice would count its usage twice.
// Binding it again to the attempt that already owns it is a no-op, so retries are safe.
func (s *Service) attachSession(ctx context.Context, tx *sql.Tx, a attemptRow, actorID string, in domain.SessionInput) (domain.AttemptSession, error) {
	var zero domain.AttemptSession
	var parent *string
	if in.ParentSessionID != "" {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM attempt_session WHERE id=? AND attempt_id=?", in.ParentSessionID, a.id).Scan(&n); err != nil {
			return zero, err
		}
		if n == 0 {
			return zero, domain.Fail("validation_failed", "The parent must be a session of this attempt", "parentSessionId")
		}
		p := in.ParentSessionID
		parent = &p
	}
	existing, err := publicSession(tx.QueryRowContext(ctx, "SELECT "+sessionCols+" FROM attempt_session WHERE workspace_id=? AND harness=? AND external_id=?", a.workspaceID, in.Harness, in.ExternalID))
	if err == nil {
		if existing.AttemptID == a.id {
			return existing, nil
		}
		return zero, domain.FailWith("already_bound", "That session is already attributed to another attempt", "externalId", map[string]any{"attemptId": existing.AttemptID})
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}
	id := newID()
	if _, err = tx.ExecContext(ctx, "INSERT INTO attempt_session(id,workspace_id,attempt_id,parent_id,kind,harness,external_id,external_url,label,attached_ms) VALUES(?,?,?,?,?,?,?,?,?,?)",
		id, a.workspaceID, a.id, parent, in.Kind, in.Harness, in.ExternalID, in.ExternalURL, in.Label, s.nowMS()); err != nil {
		return zero, err
	}
	kind := domain.EventSessionAttached
	if in.Kind == "child" {
		kind = domain.EventChildAttached
	}
	sid := id
	if _, _, err = s.addEvent(ctx, tx, a, actorID, kind, false, nil, &sid, map[string]any{"harness": in.Harness, "externalId": in.ExternalID, "externalUrl": in.ExternalURL, "label": in.Label}); err != nil {
		return zero, err
	}
	// Usage reported before the session was bound finds its attempt now.
	if err = s.reattributeSession(ctx, tx, a, id, in.Harness, in.ExternalID); err != nil {
		return zero, err
	}
	return publicSession(tx.QueryRowContext(ctx, "SELECT "+sessionCols+" FROM attempt_session WHERE id=?", id))
}

func (s *Service) detail(ctx context.Context, tx *sql.Tx, a attemptRow, after int64, limit int) (domain.AttemptDetail, error) {
	var d domain.AttemptDetail
	pub, err := s.publicAttempt(ctx, tx, a)
	if err != nil {
		return d, err
	}
	d.Attempt, d.Brief, d.Profile = pub, a.frozenBrief(), a.frozenProfile()
	issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", a.issueID))
	if err != nil {
		return d, err
	}
	d.BriefChanged = domain.DiffBrief(d.Brief, domain.BriefOf(issue))
	d.Sessions = []domain.AttemptSession{}
	rows, err := tx.QueryContext(ctx, "SELECT "+sessionCols+" FROM attempt_session WHERE attempt_id=? ORDER BY attached_ms, id", a.id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		x, err := publicSession(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		d.Sessions = append(d.Sessions, x)
	}
	rows.Close()
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	d.Events = []domain.AttemptEvent{}
	erows, err := tx.QueryContext(ctx, "SELECT "+eventCols+" FROM attempt_event WHERE attempt_id=? AND id>? ORDER BY id LIMIT ?", a.id, after, limit+1)
	if err != nil {
		return d, err
	}
	defer erows.Close()
	for erows.Next() {
		e, err := scanEvent(erows)
		if err != nil {
			return d, err
		}
		d.Events = append(d.Events, e)
	}
	if len(d.Events) > limit {
		d.Events, d.HasMoreEvents = d.Events[:limit], true
	}
	return d, erows.Err()
}

// ---- commands ----

// StartAttempt begins executing an issue the caller holds the claim on. Nothing is launched:
// this records the execution, freezing the brief and the agent's profile as they are now.
func (s *Service) StartAttempt(ctx context.Context, c domain.Context, in domain.StartAttempt) (domain.AttemptDetail, error) {
	return run(s, ctx, c, in.OperationID, "attempt_start", in, func(tx *sql.Tx) (domain.AttemptDetail, *domain.Issue, error) {
		var zero domain.AttemptDetail
		issue, err := get(ctx, tx, c, in.IssueID)
		if err != nil {
			return zero, nil, err
		}
		// The caller must hold the current, unexpired claim: a stale or foreign worker starts nothing.
		cl, err := s.fence(ctx, tx, c, issue.ID, in.ClaimID, in.Generation, false)
		if err != nil {
			return zero, nil, err
		}
		if cur, err := activeAttempt(ctx, tx, issue.ID); err != nil {
			return zero, nil, err
		} else if cur != nil {
			return zero, nil, domain.FailWith("attempt_active", "This issue already has an attempt executing", "issueId", map[string]any{"attemptId": cur.id, "number": cur.number, "state": cur.state})
		}
		sessions := make([]domain.SessionInput, 0, len(in.Sessions))
		for _, si := range in.Sessions {
			v, err := domain.ValidateSession(si)
			if err != nil {
				return zero, nil, err
			}
			if v.Kind != "session" {
				return zero, nil, domain.Fail("validation_failed", "Attach child executions after the attempt has started", "sessions")
			}
			sessions = append(sessions, v)
		}
		var resumes sql.NullString
		if in.ResumeFrom != "" {
			prev, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.ResumeFrom)
			if err != nil || prev.issueID != issue.ID {
				return zero, nil, domain.Fail("validation_failed", "resumeFrom must be an earlier attempt on this issue", "resumeFrom")
			}
			if domain.AttemptActive(prev.state) {
				return zero, nil, domain.Fail("validation_failed", "That attempt is still executing", "resumeFrom")
			}
			resumes = sql.NullString{String: prev.id, Valid: true}
		}
		var number int
		if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(number),0)+1 FROM attempt WHERE issue_id=?", issue.ID).Scan(&number); err != nil {
			return zero, nil, err
		}
		brief := domain.BriefOf(issue)
		briefJSON, _ := json.Marshal(brief)
		var profileJSON sql.NullString
		var profileRevision sql.NullInt64
		if c.Actor.Kind == "agent" {
			if p, err := currentProfile(ctx, tx, c.Actor.ID); err != nil {
				return zero, nil, err
			} else if p != nil {
				raw, _ := json.Marshal(p)
				profileJSON, profileRevision = sql.NullString{String: string(raw), Valid: true}, sql.NullInt64{Int64: int64(p.Revision), Valid: true}
			}
		}
		a := attemptRow{id: newID(), workspaceID: c.WorkspaceID, issueID: issue.ID, number: number, actorID: c.Actor.ID, claimID: sql.NullString{String: cl.id, Valid: true},
			state: domain.AttemptRunning, resumes: resumes, issueRevision: issue.Revision, briefJSON: string(briefJSON), briefSHA: brief.Hash(),
			profileJSON: profileJSON, profileRevision: profileRevision, started: s.nowMS()}
		if _, err = tx.ExecContext(ctx, "INSERT INTO attempt(id,workspace_id,issue_id,number,actor_id,claim_id,state,resumes_attempt_id,issue_revision,brief,brief_sha256,profile,profile_revision,started_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			a.id, a.workspaceID, a.issueID, a.number, a.actorID, a.claimID, a.state, a.resumes, a.issueRevision, a.briefJSON, a.briefSHA, a.profileJSON, a.profileRevision, a.started); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return zero, nil, domain.Fail("attempt_active", "This issue already has an attempt executing", "issueId")
			}
			return zero, nil, err
		}
		if _, _, err = s.addEvent(ctx, tx, a, c.Actor.ID, domain.EventStarted, false, nil, nil,
			map[string]any{"number": number, "claimGeneration": cl.generation, "briefSha256": a.briefSHA, "profileRevision": profileRevision.Int64, "resumes": resumes.String}); err != nil {
			return zero, nil, err
		}
		for _, si := range sessions {
			if _, err = s.attachSession(ctx, tx, a, c.Actor.ID, si); err != nil {
				return zero, nil, err
			}
		}
		d, err := s.detail(ctx, tx, a, 0, 100)
		return d, nil, err
	})
}

// RecordEvent appends progress, a note or a question to the caller's own attempt. After the
// attempt ended, progress and notes are still kept, flagged late, and change nothing.
func (s *Service) RecordEvent(ctx context.Context, c domain.Context, in domain.RecordEvent) (domain.AttemptEvent, error) {
	return run(s, ctx, c, in.OperationID, "attempt_record", in, func(tx *sql.Tx) (domain.AttemptEvent, *domain.Issue, error) {
		var zero domain.AttemptEvent
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		if err = domain.ValidateRecordKind(in.Kind, a.state); err != nil {
			return zero, nil, err
		}
		text, err := domain.ValidateEventText(in.Text)
		if err != nil {
			return zero, nil, err
		}
		key, err := domain.ValidateDedupeKey(in.DedupeKey)
		if err != nil {
			return zero, nil, err
		}
		var dedupe, sessionID *string
		if key != "" {
			dedupe = &key
		}
		if in.SessionID != "" {
			var n int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM attempt_session WHERE id=? AND attempt_id=?", in.SessionID, a.id).Scan(&n); err != nil {
				return zero, nil, err
			}
			if n == 0 {
				return zero, nil, domain.Fail("validation_failed", "That session does not belong to this attempt", "sessionId")
			}
			sid := in.SessionID
			sessionID = &sid
		}
		active := domain.AttemptActive(a.state)
		e, created, err := s.addEvent(ctx, tx, a, c.Actor.ID, in.Kind, !active, dedupe, sessionID, map[string]any{"text": text})
		if err != nil {
			return zero, nil, err
		}
		if created && in.Kind == domain.EventQuestion && a.state == domain.AttemptRunning {
			if err = s.setAttemptState(ctx, tx, a.id, domain.AttemptWaiting, "", ""); err != nil {
				return zero, nil, err
			}
		}
		if created && in.Kind == domain.EventQuestion {
			issue, err := get(ctx, tx, c, a.issueID)
			if err != nil {
				return zero, nil, err
			}
			audience, err := s.personAudience(ctx, tx, c.WorkspaceID, c.Actor.ID, issue.OwnerID, issue.ReviewerID, &issue.CreatorID)
			if err != nil {
				return zero, nil, err
			}
			if _, err = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxInputRequested, recipients: audience, issue: &issue, subjectKind: "attempt", subjectID: a.id, dedupe: itoa64(e.ID), by: c.Actor.ID,
				summary: s.actorName(ctx, tx, c.Actor.ID) + " asked a question on " + issue.Identifier,
				detail:  map[string]any{"attemptId": a.id, "questionId": e.ID, "question": text}}); err != nil {
				return zero, nil, err
			}
		}
		return e, nil, nil
	})
}

// AttachSession binds an external session or child execution to the caller's active attempt.
func (s *Service) AttachSession(ctx context.Context, c domain.Context, in domain.AttachSession) (domain.AttemptSession, error) {
	return run(s, ctx, c, in.OperationID, "attempt_attach", in, func(tx *sql.Tx) (domain.AttemptSession, *domain.Issue, error) {
		var zero domain.AttemptSession
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		if !domain.AttemptActive(a.state) {
			return zero, nil, endedError(a)
		}
		v, err := domain.ValidateSession(in.SessionInput)
		if err != nil {
			return zero, nil, err
		}
		x, err := s.attachSession(ctx, tx, a, c.Actor.ID, v)
		return x, nil, err
	})
}

// EndSession marks a child execution ended. It is accepted after the attempt ended too (a child
// can finish after its parent was interrupted) and is then recorded as a late event.
func (s *Service) EndSession(ctx context.Context, c domain.Context, in domain.EndSession) (domain.AttemptSession, error) {
	return run(s, ctx, c, in.OperationID, "attempt_end_session", in, func(tx *sql.Tx) (domain.AttemptSession, *domain.Issue, error) {
		var zero domain.AttemptSession
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		x, err := publicSession(tx.QueryRowContext(ctx, "SELECT "+sessionCols+" FROM attempt_session WHERE id=? AND attempt_id=?", in.SessionID, a.id))
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil, domain.Fail("not_found", "No such session on this attempt", "sessionId")
		}
		if err != nil {
			return zero, nil, err
		}
		if x.Kind != "child" {
			return zero, nil, domain.Fail("validation_failed", "A top-level session ends with its attempt; finish the attempt instead", "sessionId")
		}
		if x.EndedAt != nil {
			return x, nil, nil // already ended: nothing to add
		}
		if _, err = tx.ExecContext(ctx, "UPDATE attempt_session SET ended_ms=? WHERE id=?", s.nowMS(), x.ID); err != nil {
			return zero, nil, err
		}
		sid := x.ID
		if _, _, err = s.addEvent(ctx, tx, a, c.Actor.ID, domain.EventChildEnded, !domain.AttemptActive(a.state), nil, &sid, map[string]any{"externalId": x.ExternalID}); err != nil {
			return zero, nil, err
		}
		ended, err := publicSession(tx.QueryRowContext(ctx, "SELECT "+sessionCols+" FROM attempt_session WHERE id=?", x.ID))
		return ended, nil, err
	})
}

// FinishAttempt records how the process ended. It deliberately does nothing else: the issue's
// status and the claim are untouched, and "succeeded" never means accepted. The caller must
// still hold the current claim, so a worker whose lease lapsed cannot report a result.
func (s *Service) FinishAttempt(ctx context.Context, c domain.Context, in domain.FinishAttempt) (domain.Attempt, error) {
	return run(s, ctx, c, in.OperationID, "attempt_finish", in, func(tx *sql.Tx) (domain.Attempt, *domain.Issue, error) {
		var zero domain.Attempt
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		if !domain.AttemptActive(a.state) {
			return zero, nil, endedError(a)
		}
		if err = domain.ValidateOutcome(in.Outcome); err != nil {
			return zero, nil, err
		}
		summary, err := domain.ValidateSummary(in.Summary)
		if err != nil {
			return zero, nil, err
		}
		if a.claimID.Valid {
			var gen int64
			if err = tx.QueryRowContext(ctx, "SELECT generation FROM claim WHERE id=?", a.claimID.String).Scan(&gen); err != nil {
				return zero, nil, err
			}
			if _, err = s.fence(ctx, tx, c, a.issueID, a.claimID.String, gen, false); err != nil {
				return zero, nil, err
			}
		}
		if err = s.setAttemptState(ctx, tx, a.id, in.Outcome, "finished as "+in.Outcome, summary); err != nil {
			return zero, nil, err
		}
		if _, _, err = s.addEvent(ctx, tx, a, c.Actor.ID, domain.EventFinished, false, nil, nil, map[string]any{"outcome": in.Outcome, "summary": summary}); err != nil {
			return zero, nil, err
		}
		a, _ = loadAttemptRow(ctx, tx, c.WorkspaceID, a.id)
		out, err := s.publicAttempt(ctx, tx, a)
		return out, nil, err
	})
}

// CancelAttempt is a person stopping an attempt. The claim is left alone; ending the work is a
// separate decision (release the claim, or move the issue).
func (s *Service) CancelAttempt(ctx context.Context, c domain.Context, in domain.CancelAttempt) (domain.Attempt, error) {
	if err := requireHuman(c); err != nil {
		return domain.Attempt{}, err
	}
	return run(s, ctx, c, in.OperationID, "attempt_cancel", in, func(tx *sql.Tx) (domain.Attempt, *domain.Issue, error) {
		var zero domain.Attempt
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if !domain.AttemptActive(a.state) {
			return zero, nil, endedError(a)
		}
		reason := clampReason(in.Reason, "canceled by a person")
		if err = s.setAttemptState(ctx, tx, a.id, domain.AttemptCanceled, reason, a.summary); err != nil {
			return zero, nil, err
		}
		if _, _, err = s.addEvent(ctx, tx, a, c.Actor.ID, domain.EventCanceled, false, nil, nil, map[string]any{"reason": reason}); err != nil {
			return zero, nil, err
		}
		a, _ = loadAttemptRow(ctx, tx, c.WorkspaceID, a.id)
		out, err := s.publicAttempt(ctx, tx, a)
		return out, nil, err
	})
}

// AnswerQuestion is a person answering an attempt's question, letting it continue.
func (s *Service) AnswerQuestion(ctx context.Context, c domain.Context, in domain.AnswerQuestion) (domain.AttemptEvent, error) {
	if err := requireHuman(c); err != nil {
		return domain.AttemptEvent{}, err
	}
	return run(s, ctx, c, in.OperationID, "attempt_answer", in, func(tx *sql.Tx) (domain.AttemptEvent, *domain.Issue, error) {
		var zero domain.AttemptEvent
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if a.state != domain.AttemptWaiting {
			return zero, nil, domain.Fail("invalid_state", "This attempt is not waiting for an answer ("+a.state+")", "attemptId")
		}
		text, err := domain.ValidateEventText(in.Text)
		if err != nil {
			return zero, nil, err
		}
		var kind string
		err = tx.QueryRowContext(ctx, "SELECT kind FROM attempt_event WHERE id=? AND attempt_id=?", in.QuestionID, a.id).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != domain.EventQuestion) {
			return zero, nil, domain.Fail("validation_failed", "questionId must be a question on this attempt", "questionId")
		}
		if err != nil {
			return zero, nil, err
		}
		var answered int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM attempt_event WHERE attempt_id=? AND kind='answer' AND json_extract(payload,'$.questionId')=?", a.id, in.QuestionID).Scan(&answered); err != nil {
			return zero, nil, err
		}
		if answered > 0 {
			return zero, nil, domain.Fail("already_exists", "That question has already been answered", "questionId")
		}
		e, _, err := s.addEvent(ctx, tx, a, c.Actor.ID, domain.EventAnswer, false, nil, nil, map[string]any{"questionId": in.QuestionID, "text": text})
		if err != nil {
			return zero, nil, err
		}
		var asker string
		if err = tx.QueryRowContext(ctx, "SELECT actor_id FROM attempt_event WHERE id=?", in.QuestionID).Scan(&asker); err != nil {
			return zero, nil, err
		}
		issue, err := get(ctx, tx, c, a.issueID)
		if err != nil {
			return zero, nil, err
		}
		if _, err = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxInputAnswered, recipients: []string{asker}, issue: &issue, subjectKind: "attempt", subjectID: a.id, dedupe: itoa64(in.QuestionID), by: c.Actor.ID,
			summary: s.actorName(ctx, tx, c.Actor.ID) + " answered your question on " + issue.Identifier,
			detail:  map[string]any{"attemptId": a.id, "questionId": in.QuestionID, "answer": text}}); err != nil {
			return zero, nil, err
		}
		// Back to running only once no unanswered question remains.
		var open int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM attempt_event q WHERE q.attempt_id=? AND q.kind='question' AND NOT EXISTS
 (SELECT 1 FROM attempt_event r WHERE r.attempt_id=q.attempt_id AND r.kind='answer' AND json_extract(r.payload,'$.questionId')=q.id)`, a.id).Scan(&open); err != nil {
			return zero, nil, err
		}
		if open == 0 {
			if err = s.setAttemptState(ctx, tx, a.id, domain.AttemptRunning, "", ""); err != nil {
				return zero, nil, err
			}
		}
		return e, nil, nil
	})
}

// ---- reads ----

// ListAttempts returns an issue's attempts, newest first.
func (s *Service) ListAttempts(ctx context.Context, c domain.Context, issueRef string) ([]domain.Attempt, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	issue, err := get(ctx, tx, c, issueRef)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+attemptCols+" FROM attempt WHERE issue_id=? ORDER BY number DESC", issue.ID)
	if err != nil {
		return nil, err
	}
	var all []attemptRow
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, a)
	}
	rows.Close()
	out := []domain.Attempt{}
	for _, a := range all {
		p, err := s.publicAttempt(ctx, tx, a)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// GetAttempt returns an attempt with what it was frozen with and a page of its events.
func (s *Service) GetAttempt(ctx context.Context, c domain.Context, q domain.AttemptQuery) (domain.AttemptDetail, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return domain.AttemptDetail{}, err
	}
	defer tx.Rollback()
	a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, q.ID)
	if err != nil {
		return domain.AttemptDetail{}, err
	}
	return s.detail(ctx, tx, a, q.AfterEventID, q.Limit)
}

// AttemptContext is the pack a worker taking an issue over reads first: the issue as it is, the
// executing attempt if any, and the earlier attempts with how they ended, what changed in the
// brief since, and their last events. It carries context; it does not promise that any provider
// conversation can be resumed.
func (s *Service) AttemptContext(ctx context.Context, c domain.Context, issueRef string) (domain.AttemptContext, error) {
	var out domain.AttemptContext
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	issue, err := get(ctx, tx, c, issueRef)
	if err != nil {
		return out, err
	}
	out.Issue, out.Previous = issue, []domain.AttemptSummary{}
	if h, err := scanHandoff(tx.QueryRowContext(ctx, "SELECT "+handoffCols+" FROM handoff WHERE issue_id=? ORDER BY created_ms DESC, rowid DESC LIMIT 1", issue.ID)); err == nil {
		out.LastHandoff = &h
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+attemptCols+" FROM attempt WHERE issue_id=? ORDER BY number DESC LIMIT 6", issue.ID)
	if err != nil {
		return out, err
	}
	var all []attemptRow
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			rows.Close()
			return out, err
		}
		all = append(all, a)
	}
	rows.Close()
	current := domain.BriefOf(issue)
	for _, a := range all {
		pub, err := s.publicAttempt(ctx, tx, a)
		if err != nil {
			return out, err
		}
		if domain.AttemptActive(a.state) {
			p := pub
			out.Active = &p
			continue
		}
		erows, err := tx.QueryContext(ctx, "SELECT "+eventCols+" FROM (SELECT * FROM attempt_event WHERE attempt_id=? ORDER BY id DESC LIMIT 5) ORDER BY id", a.id)
		if err != nil {
			return out, err
		}
		sum := domain.AttemptSummary{Attempt: pub, BriefChanged: domain.DiffBrief(a.frozenBrief(), current), LastEvents: []domain.AttemptEvent{}}
		for erows.Next() {
			e, err := scanEvent(erows)
			if err != nil {
				erows.Close()
				return out, err
			}
			sum.LastEvents = append(sum.LastEvents, e)
		}
		erows.Close()
		out.Previous = append(out.Previous, sum)
	}
	return out, nil
}
