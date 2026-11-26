package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Handoffs, evidence and review decisions (B030).
//
// Invariants, each enforced where it changes and checked by tests:
//   - a process finishing is not acceptance: only a person's accept moves an issue to done;
//   - an issue is in_review exactly when it has one pending submission;
//   - a decision is bound to the review token it was made on: if the brief or the evidence is
//     not exactly what that token identifies, the decision is refused as stale;
//   - evidence is immutable once submitted (the database refuses edits as well);
//   - only the issue's reviewer (or its owner, when there is none) decides, and never an agent;
//   - leaving review by any other route withdraws the pending submission, and nothing that
//     was accepted is silently undone: reopening needs a reason and is recorded.

type submissionRow struct {
	id, workspaceID, issueID, attemptID, submittedBy, state, briefJSON, briefSHA, attemptBriefChanged, reviewToken, summary, decisionReason string
	number                                                                                                                                  int
	issueRevision, submitted                                                                                                                int64
	decided                                                                                                                                 sql.NullInt64
	decidedBy                                                                                                                               sql.NullString
}

const submissionCols = "id,workspace_id,issue_id,number,attempt_id,submitted_by,state,brief,brief_sha256,attempt_brief_changed,issue_revision,review_token,summary,submitted_ms,decided_ms,decided_by,decision_reason"

func scanSubmission(row scanner) (submissionRow, error) {
	var r submissionRow
	err := row.Scan(&r.id, &r.workspaceID, &r.issueID, &r.number, &r.attemptID, &r.submittedBy, &r.state, &r.briefJSON, &r.briefSHA, &r.attemptBriefChanged,
		&r.issueRevision, &r.reviewToken, &r.summary, &r.submitted, &r.decided, &r.decidedBy, &r.decisionReason)
	return r, err
}

func loadSubmissionRow(ctx context.Context, tx *sql.Tx, workspaceID, id string) (submissionRow, error) {
	r, err := scanSubmission(tx.QueryRowContext(ctx, "SELECT "+submissionCols+" FROM submission WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.Fail("not_found", "No such submission", "submissionId")
	}
	return r, err
}

func pendingSubmission(ctx context.Context, tx *sql.Tx, issueID string) (*submissionRow, error) {
	r, err := scanSubmission(tx.QueryRowContext(ctx, "SELECT "+submissionCols+" FROM submission WHERE issue_id=? AND state='pending'", issueID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (r submissionRow) frozenBrief() domain.Brief {
	var b domain.Brief
	json.Unmarshal([]byte(r.briefJSON), &b)
	if b.Acceptance == nil {
		b.Acceptance = []string{}
	}
	return b
}

// evidenceInputs loads a submission's evidence exactly as stored, in order.
func evidenceInputs(ctx context.Context, tx *sql.Tx, submissionID string) ([]domain.EvidenceItem, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,position,detail FROM evidence WHERE submission_id=? ORDER BY position", submissionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.EvidenceItem{}
	for rows.Next() {
		var it domain.EvidenceItem
		var detail string
		if err = rows.Scan(&it.ID, &it.Position, &detail); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(detail), &it.Evidence); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func inputsOf(items []domain.EvidenceItem) []domain.EvidenceInput {
	out := make([]domain.EvidenceInput, len(items))
	for i, it := range items {
		out[i] = it.Evidence
	}
	return out
}

func addReviewEvent(ctx context.Context, s *Service, tx *sql.Tx, sub submissionRow, actorID, kind string, payload any) error {
	raw, _ := json.Marshal(payload)
	_, err := tx.ExecContext(ctx, "INSERT INTO review_event(workspace_id,submission_id,issue_id,at_ms,actor_id,kind,payload) VALUES(?,?,?,?,?,?,?)",
		sub.workspaceID, sub.id, sub.issueID, s.nowMS(), actorID, kind, string(raw))
	return err
}

func (s *Service) publicSubmission(ctx context.Context, tx *sql.Tx, r submissionRow) (domain.Submission, error) {
	out := domain.Submission{ID: r.id, IssueID: r.issueID, Number: r.number, AttemptID: r.attemptID, SubmittedBy: r.submittedBy, State: r.state, Summary: r.summary,
		ReviewToken: r.reviewToken, IssueRevision: r.issueRevision, SubmittedAt: msStamp(r.submitted), DecisionReason: r.decisionReason, AttemptBriefChanged: []string{}}
	if r.decided.Valid {
		v := msStamp(r.decided.Int64)
		out.DecidedAt = &v
	}
	if r.decidedBy.Valid {
		v := r.decidedBy.String
		out.DecidedBy = &v
	}
	json.Unmarshal([]byte(r.attemptBriefChanged), &out.AttemptBriefChanged)
	if out.AttemptBriefChanged == nil {
		out.AttemptBriefChanged = []string{}
	}
	issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", r.issueID))
	if err != nil {
		return out, err
	}
	out.IssueIdentifier, out.IssueTitle, out.Priority = issue.Identifier, issue.Title, issue.Priority
	out.BriefStale = domain.BriefOf(issue).Hash() != r.briefSHA
	items, err := evidenceInputs(ctx, tx, r.id)
	if err != nil {
		return out, err
	}
	out.EvidenceCount = len(items)
	for _, it := range items {
		if it.Evidence.Kind == domain.EvidenceCheck && it.Evidence.Result == "fail" {
			out.FailedChecks++
		}
	}
	return out, nil
}

func (s *Service) submissionDetail(ctx context.Context, tx *sql.Tx, r submissionRow) (domain.SubmissionDetail, error) {
	var d domain.SubmissionDetail
	var err error
	if d.Submission, err = s.publicSubmission(ctx, tx, r); err != nil {
		return d, err
	}
	if d.Issue, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", r.issueID)); err != nil {
		return d, err
	}
	d.BriefChanged = domain.DiffBrief(r.frozenBrief(), domain.BriefOf(d.Issue))
	if d.Evidence, err = evidenceInputs(ctx, tx, r.id); err != nil {
		return d, err
	}
	h, err := scanHandoff(tx.QueryRowContext(ctx, "SELECT "+handoffCols+" FROM handoff WHERE submission_id=?", r.id))
	if err == nil {
		d.Handoff = &h
	} else if !errors.Is(err, sql.ErrNoRows) {
		return d, err
	}
	d.Events = []domain.ReviewEvent{}
	rows, err := tx.QueryContext(ctx, "SELECT id,at_ms,actor_id,kind,payload FROM review_event WHERE submission_id=? ORDER BY id", r.id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var e domain.ReviewEvent
		var at int64
		var payload string
		if err = rows.Scan(&e.ID, &at, &e.ActorID, &e.Kind, &payload); err != nil {
			return d, err
		}
		e.At = msStamp(at)
		var v any
		if json.Unmarshal([]byte(payload), &v) != nil {
			v = payload
		}
		e.Payload = v
		d.Events = append(d.Events, e)
	}
	return d, rows.Err()
}

// ---- handoffs ----

const handoffCols = "id,issue_id,attempt_id,actor_id,submission_id,kind,done,next,failed_approaches,questions,created_ms"

func scanHandoff(row scanner) (domain.Handoff, error) {
	var h domain.Handoff
	var failed, questions string
	var created int64
	if err := row.Scan(&h.ID, &h.IssueID, &h.AttemptID, &h.ActorID, &h.SubmissionID, &h.Kind, &h.Done, &h.Next, &failed, &questions, &created); err != nil {
		return h, err
	}
	h.CreatedAt = msStamp(created)
	if json.Unmarshal([]byte(failed), &h.FailedApproaches) != nil || h.FailedApproaches == nil {
		h.FailedApproaches = []string{}
	}
	if json.Unmarshal([]byte(questions), &h.Questions) != nil || h.Questions == nil {
		h.Questions = []string{}
	}
	return h, nil
}

func (s *Service) insertHandoff(ctx context.Context, tx *sql.Tx, a attemptRow, actorID string, submissionID *string, kind string, in domain.HandoffInput) (domain.Handoff, error) {
	id := newID()
	failed, _ := json.Marshal(append([]string{}, in.FailedApproaches...))
	questions, _ := json.Marshal(append([]string{}, in.Questions...))
	if _, err := tx.ExecContext(ctx, "INSERT INTO handoff(id,workspace_id,issue_id,attempt_id,actor_id,submission_id,kind,done,next,failed_approaches,questions,created_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
		id, a.workspaceID, a.issueID, a.id, actorID, submissionID, kind, in.Done, in.Next, string(failed), string(questions), s.nowMS()); err != nil {
		return domain.Handoff{}, err
	}
	return scanHandoff(tx.QueryRowContext(ctx, "SELECT "+handoffCols+" FROM handoff WHERE id=?", id))
}

// RecordHandoff leaves a structured handoff on the caller's own attempt: what was done, what is
// next, what was tried and failed, what is unanswered. It changes nothing else, so a worker can
// leave one when it stops without submitting, and one arriving after the attempt ended is kept.
func (s *Service) RecordHandoff(ctx context.Context, c domain.Context, in domain.RecordHandoff) (domain.Handoff, error) {
	return run(s, ctx, c, in.OperationID, "handoff_record", in, func(tx *sql.Tx) (domain.Handoff, *domain.Issue, error) {
		var zero domain.Handoff
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		h, err := domain.ValidateHandoff(in.HandoffInput)
		if err != nil {
			return zero, nil, err
		}
		if h.Empty() {
			return zero, nil, domain.Fail("validation_failed", "A handoff needs at least one of done, next, failedApproaches or questions", "handoff")
		}
		out, err := s.insertHandoff(ctx, tx, a, c.Actor.ID, nil, "pause", h)
		return out, nil, err
	})
}

// ---- submit ----

// SubmitWork offers finished work for review. The attempt must have finished as succeeded (the
// process says it is done), the caller must still hold the claim, and evidence is required. It
// freezes the evidence, ends the claim and moves the issue to in_review. It does not accept anything.
func (s *Service) SubmitWork(ctx context.Context, c domain.Context, in domain.SubmitWork) (domain.SubmissionDetail, error) {
	return run(s, ctx, c, in.OperationID, "review_submit", in, func(tx *sql.Tx) (domain.SubmissionDetail, *domain.Issue, error) {
		var zero domain.SubmissionDetail
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
		if err != nil {
			return zero, nil, err
		}
		if err = s.requireOwnAttempt(a, c); err != nil {
			return zero, nil, err
		}
		if a.state != domain.AttemptSucceeded {
			return zero, nil, domain.FailWith("invalid_state", "Only an attempt that finished as succeeded can be submitted; this one is "+a.state+". To stop without submitting, record a handoff and release the claim.", "attemptId", map[string]any{"state": a.state})
		}
		issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=? AND i.workspace_id=?", a.issueID, c.WorkspaceID))
		if err != nil {
			return zero, nil, err
		}
		if issue.Status != domain.StatusInProgress {
			return zero, nil, domain.Fail("invalid_state", "Only work in progress can be submitted; this issue is "+issue.Status, "attemptId")
		}
		// The worker must still hold the current claim: a lapsed or superseded one submits nothing.
		var gen int64
		if !a.claimID.Valid {
			return zero, nil, domain.Fail("invalid_state", "This attempt has no claim", "attemptId")
		}
		if err = tx.QueryRowContext(ctx, "SELECT generation FROM claim WHERE id=?", a.claimID.String).Scan(&gen); err != nil {
			return zero, nil, err
		}
		cl, err := s.fence(ctx, tx, c, issue.ID, a.claimID.String, gen, false)
		if err != nil {
			return zero, nil, err
		}
		if pending, err := pendingSubmission(ctx, tx, issue.ID); err != nil {
			return zero, nil, err
		} else if pending != nil {
			return zero, nil, domain.FailWith("submission_pending", "This issue already has a submission awaiting a decision", "attemptId", map[string]any{"submissionId": pending.id})
		}
		evidence, err := domain.ValidateEvidenceSet(c.Actor.Kind, issue.WorkKind, in.Evidence)
		if err != nil {
			return zero, nil, err
		}
		handoff, err := domain.ValidateHandoff(in.Handoff)
		if err != nil {
			return zero, nil, err
		}
		summary, err := domain.ValidateSummary(in.Summary)
		if err != nil {
			return zero, nil, err
		}

		brief := domain.BriefOf(issue)
		briefJSON, _ := json.Marshal(brief)
		changed, _ := json.Marshal(append([]string{}, domain.DiffBrief(a.frozenBrief(), brief)...))
		var number int
		if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(number),0)+1 FROM submission WHERE issue_id=?", issue.ID).Scan(&number); err != nil {
			return zero, nil, err
		}
		sub := submissionRow{id: newID(), workspaceID: c.WorkspaceID, issueID: issue.ID, number: number, attemptID: a.id, submittedBy: c.Actor.ID, state: domain.SubmissionPending,
			briefJSON: string(briefJSON), briefSHA: brief.Hash(), attemptBriefChanged: string(changed), issueRevision: issue.Revision,
			reviewToken: domain.ReviewToken(brief.Hash(), evidence), summary: summary, submitted: s.nowMS()}
		if _, err = tx.ExecContext(ctx, "INSERT INTO submission(id,workspace_id,issue_id,number,attempt_id,submitted_by,state,brief,brief_sha256,attempt_brief_changed,issue_revision,review_token,summary,submitted_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			sub.id, sub.workspaceID, sub.issueID, sub.number, sub.attemptID, sub.submittedBy, sub.state, sub.briefJSON, sub.briefSHA, sub.attemptBriefChanged, sub.issueRevision, sub.reviewToken, sub.summary, sub.submitted); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return zero, nil, domain.Fail("submission_pending", "This issue already has a submission awaiting a decision", "attemptId")
			}
			return zero, nil, err
		}
		failed := 0
		for n, e := range evidence {
			raw, _ := json.Marshal(e)
			if _, err = tx.ExecContext(ctx, "INSERT INTO evidence(id,submission_id,position,kind,label,detail) VALUES(?,?,?,?,?,?)", newID(), sub.id, n, e.Kind, e.Label, string(raw)); err != nil {
				return zero, nil, err
			}
			if e.Kind == domain.EvidenceCheck && e.Result == "fail" {
				failed++
			}
		}
		if !handoff.Empty() {
			sid := sub.id
			if _, err = s.insertHandoff(ctx, tx, a, c.Actor.ID, &sid, "submission", handoff); err != nil {
				return zero, nil, err
			}
		}
		if err = addReviewEvent(ctx, s, tx, sub, c.Actor.ID, domain.ReviewSubmitted, map[string]any{"attemptId": a.id, "evidence": len(evidence), "failedChecks": failed, "attemptBriefChanged": json.RawMessage(changed)}); err != nil {
			return zero, nil, err
		}
		// The worker is done: the claim is released and the issue waits for a person.
		if err = s.endClaim(ctx, tx, cl, domain.ClaimReleased, "submitted for review"); err != nil {
			return zero, nil, err
		}
		issue.Status, issue.Revision, issue.UpdatedAt = domain.StatusInReview, issue.Revision+1, now()
		if _, err = tx.ExecContext(ctx, "UPDATE issue SET status=?,revision=?,updated_at=? WHERE id=?", issue.Status, issue.Revision, issue.UpdatedAt, issue.ID); err != nil {
			return zero, nil, err
		}
		sub, err = loadSubmissionRow(ctx, tx, c.WorkspaceID, sub.id)
		if err != nil {
			return zero, nil, err
		}
		audience, err := s.personAudience(ctx, tx, c.WorkspaceID, c.Actor.ID, issue.ReviewerID, issue.OwnerID, &issue.CreatorID)
		if err != nil {
			return zero, nil, err
		}
		if _, err = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxReviewRequested, recipients: audience, issue: &issue, subjectKind: "submission", subjectID: sub.id, dedupe: sub.id, by: c.Actor.ID,
			summary: issue.Identifier + " was submitted for review by " + s.actorName(ctx, tx, c.Actor.ID),
			detail:  map[string]any{"submissionId": sub.id, "number": number, "evidence": len(evidence), "failedChecks": failed}}); err != nil {
			return zero, nil, err
		}
		d, err := s.submissionDetail(ctx, tx, sub)
		return d, &issue, err
	})
}

// ---- decisions ----

func (s *Service) loadPending(ctx context.Context, tx *sql.Tx, c domain.Context, submissionID string) (submissionRow, domain.Issue, error) {
	sub, err := loadSubmissionRow(ctx, tx, c.WorkspaceID, submissionID)
	if err != nil {
		return sub, domain.Issue{}, err
	}
	if sub.state != domain.SubmissionPending {
		return sub, domain.Issue{}, domain.FailWith("not_pending", "This submission is no longer awaiting a decision ("+sub.state+")", "submissionId", map[string]any{"state": sub.state})
	}
	issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", sub.issueID))
	if err != nil {
		return sub, issue, err
	}
	if !domain.CanDecide(issue, c.Actor) {
		return sub, issue, domain.Fail("permission_denied", "Only this issue's reviewer (or its owner, when no reviewer is set) can decide on it", "submissionId")
	}
	return sub, issue, nil
}

func (s *Service) decide(ctx context.Context, tx *sql.Tx, sub submissionRow, state string, by string, reason string) error {
	_, err := tx.ExecContext(ctx, "UPDATE submission SET state=?,decided_ms=?,decided_by=?,decision_reason=? WHERE id=?", state, s.nowMS(), by, reason, sub.id)
	return err
}

func (s *Service) setIssueStatus(ctx context.Context, tx *sql.Tx, issue domain.Issue, status string) (domain.Issue, error) {
	issue.Status, issue.Revision, issue.UpdatedAt = status, issue.Revision+1, now()
	_, err := tx.ExecContext(ctx, "UPDATE issue SET status=?,revision=?,updated_at=? WHERE id=?", issue.Status, issue.Revision, issue.UpdatedAt, issue.ID)
	return issue, err
}

// AcceptWork is a person accepting submitted work. It is the only way an issue reaches done
// through review, and it succeeds only on exactly what the reviewer was shown: the review token
// must match, the stored evidence must still hash to it, and the brief must not have changed
// since the work was submitted.
func (s *Service) AcceptWork(ctx context.Context, c domain.Context, in domain.AcceptWork) (domain.SubmissionDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SubmissionDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "review_accept", in, func(tx *sql.Tx) (domain.SubmissionDetail, *domain.Issue, error) {
		var zero domain.SubmissionDetail
		sub, issue, err := s.loadPending(ctx, tx, c, in.SubmissionID)
		if err != nil {
			return zero, nil, err
		}
		if issue.Status != domain.StatusInReview {
			return zero, nil, domain.Fail("invalid_state", "This issue is not in review ("+issue.Status+")", "submissionId")
		}
		note, err := domain.ValidDecisionReason(in.Note, false)
		if err != nil {
			return zero, nil, err
		}
		items, err := evidenceInputs(ctx, tx, sub.id)
		if err != nil {
			return zero, nil, err
		}
		// 1. The evidence on record must still be what was submitted.
		if domain.ReviewToken(sub.briefSHA, inputsOf(items)) != sub.reviewToken {
			return zero, nil, domain.Fail("evidence_altered", "The stored evidence no longer matches what was submitted; do not accept this work", "submissionId")
		}
		// 2. The reviewer must be deciding on this version.
		if in.ReviewToken != sub.reviewToken {
			return zero, nil, domain.FailWith("stale_submission", "You reviewed a different version of this submission; read it again before deciding", "reviewToken", map[string]any{"currentToken": sub.reviewToken})
		}
		// 3. The work must still be judged against the brief it was submitted against.
		if now := domain.BriefOf(issue); now.Hash() != sub.briefSHA {
			return zero, nil, domain.FailWith("stale_submission", "The brief changed after this work was submitted, so an approval would be of work judged against something that no longer holds. Return it, or have it resubmitted.", "submissionId",
				map[string]any{"briefChanged": domain.DiffBrief(sub.frozenBrief(), now)})
		}
		if err = s.decide(ctx, tx, sub, domain.SubmissionAccepted, c.Actor.ID, note); err != nil {
			return zero, nil, err
		}
		if err = addReviewEvent(ctx, s, tx, sub, c.Actor.ID, domain.ReviewAccepted, map[string]any{"note": note, "selfReview": sub.submittedBy == c.Actor.ID}); err != nil {
			return zero, nil, err
		}
		if issue, err = s.setIssueStatus(ctx, tx, issue, domain.StatusDone); err != nil {
			return zero, nil, err
		}
		if err = s.tellWorker(ctx, tx, c, sub, issue, domain.InboxWorkAccepted, " was accepted by ", note); err != nil {
			return zero, nil, err
		}
		sub, _ = loadSubmissionRow(ctx, tx, c.WorkspaceID, sub.id)
		d, err := s.submissionDetail(ctx, tx, sub)
		return d, &issue, err
	})
}

// ReturnWork is a person asking for changes. The reason is required: the worker needs to know
// what to change. The issue goes back to Ready (or Triage if it no longer qualifies) for another
// attempt; the earlier attempt and this submission stay on record.
func (s *Service) ReturnWork(ctx context.Context, c domain.Context, in domain.ReturnWork) (domain.SubmissionDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SubmissionDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "review_return", in, func(tx *sql.Tx) (domain.SubmissionDetail, *domain.Issue, error) {
		var zero domain.SubmissionDetail
		sub, issue, err := s.loadPending(ctx, tx, c, in.SubmissionID)
		if err != nil {
			return zero, nil, err
		}
		reason, err := domain.ValidDecisionReason(in.Reason, true)
		if err != nil {
			return zero, nil, err
		}
		if err = s.decide(ctx, tx, sub, domain.SubmissionReturned, c.Actor.ID, reason); err != nil {
			return zero, nil, err
		}
		if err = addReviewEvent(ctx, s, tx, sub, c.Actor.ID, domain.ReviewReturned, map[string]any{"reason": reason}); err != nil {
			return zero, nil, err
		}
		status, err := statusAfterClaim(ctx, tx, issue)
		if err != nil {
			return zero, nil, err
		}
		if issue, err = s.setIssueStatus(ctx, tx, issue, status); err != nil {
			return zero, nil, err
		}
		if err = s.tellWorker(ctx, tx, c, sub, issue, domain.InboxWorkReturned, " was returned by ", reason); err != nil {
			return zero, nil, err
		}
		sub, _ = loadSubmissionRow(ctx, tx, c.WorkspaceID, sub.id)
		d, err := s.submissionDetail(ctx, tx, sub)
		return d, &issue, err
	})
}

// tellWorker lets whoever submitted the work know how a person decided on it.
func (s *Service) tellWorker(ctx context.Context, tx *sql.Tx, c domain.Context, sub submissionRow, issue domain.Issue, kind, verb, words string) error {
	detail := map[string]any{"submissionId": sub.id}
	if words != "" {
		// What the person wrote: a note on acceptance, a reason for returning or reopening.
		key := "reason"
		if kind == domain.InboxWorkAccepted {
			key = "note"
		}
		detail[key] = words
	}
	_, err := s.raise(ctx, tx, c.WorkspaceID, notice{kind: kind, recipients: []string{sub.submittedBy}, issue: &issue, subjectKind: "submission", subjectID: sub.id, dedupe: sub.id, by: c.Actor.ID,
		summary: "Your work on " + issue.Identifier + verb + s.actorName(ctx, tx, c.Actor.ID), detail: detail})
	return err
}

// ReopenWork reopens accepted work with a reason. The acceptance stays on record, marked
// reopened; the issue returns to Ready (or Triage) so it can be worked again.
func (s *Service) ReopenWork(ctx context.Context, c domain.Context, in domain.ReopenWork) (domain.SubmissionDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SubmissionDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "review_reopen", in, func(tx *sql.Tx) (domain.SubmissionDetail, *domain.Issue, error) {
		var zero domain.SubmissionDetail
		issue, err := get(ctx, tx, c, in.IssueID)
		if err != nil {
			return zero, nil, err
		}
		if issue.Status != domain.StatusDone {
			return zero, nil, domain.Fail("invalid_state", "Only done work can be reopened; this issue is "+issue.Status, "issueId")
		}
		sub, err := scanSubmission(tx.QueryRowContext(ctx, "SELECT "+submissionCols+" FROM submission WHERE issue_id=? AND state='accepted' ORDER BY number DESC LIMIT 1", issue.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil, domain.Fail("no_accepted_work", "This issue was not accepted through review (for example it was imported as done); move it with a status change instead", "issueId")
		}
		if err != nil {
			return zero, nil, err
		}
		if !domain.CanDecide(issue, c.Actor) {
			return zero, nil, domain.Fail("permission_denied", "Only this issue's reviewer (or its owner, when no reviewer is set) can reopen it", "issueId")
		}
		reason, err := domain.ValidDecisionReason(in.Reason, true)
		if err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE submission SET state='reopened' WHERE id=?", sub.id); err != nil {
			return zero, nil, err
		}
		if err = addReviewEvent(ctx, s, tx, sub, c.Actor.ID, domain.ReviewReopened, map[string]any{"reason": reason, "acceptedBy": sub.decidedBy.String}); err != nil {
			return zero, nil, err
		}
		status, err := statusAfterClaim(ctx, tx, issue)
		if err != nil {
			return zero, nil, err
		}
		if issue, err = s.setIssueStatus(ctx, tx, issue, status); err != nil {
			return zero, nil, err
		}
		if err = s.tellWorker(ctx, tx, c, sub, issue, domain.InboxWorkReopened, " was reopened by ", reason); err != nil {
			return zero, nil, err
		}
		sub, _ = loadSubmissionRow(ctx, tx, c.WorkspaceID, sub.id)
		d, err := s.submissionDetail(ctx, tx, sub)
		return d, &issue, err
	})
}

// withdrawPending is called when an issue leaves review by any route other than a decision (a
// person cancels it or moves it back). The submission is kept, marked withdrawn, never deleted.
func (s *Service) withdrawPending(ctx context.Context, tx *sql.Tx, c domain.Context, issueID, reason string) error {
	sub, err := pendingSubmission(ctx, tx, issueID)
	if err != nil || sub == nil {
		return err
	}
	if err = s.decide(ctx, tx, *sub, domain.SubmissionWithdrawn, c.Actor.ID, reason); err != nil {
		return err
	}
	return addReviewEvent(ctx, s, tx, *sub, c.Actor.ID, domain.ReviewWithdrawn, map[string]any{"reason": reason})
}

// noteBriefChangeForReview records, on a pending submission, that an edit changed the brief it
// is to be judged against. The submission is not altered; accepting it will be refused as stale.
func (s *Service) noteBriefChangeForReview(ctx context.Context, tx *sql.Tx, c domain.Context, i domain.Issue) error {
	sub, err := pendingSubmission(ctx, tx, i.ID)
	if err != nil || sub == nil {
		return err
	}
	now := domain.BriefOf(i)
	if now.Hash() == sub.briefSHA {
		return nil
	}
	return addReviewEvent(ctx, s, tx, *sub, c.Actor.ID, domain.ReviewBriefChanged, map[string]any{"fields": domain.DiffBrief(sub.frozenBrief(), now), "issueRevision": i.Revision})
}

// ---- reads ----

// ListSubmissions powers the review inbox: pending work first, by priority then age, then the
// rest newest first. Age is how long it has waited, not an estimate of anyone's effort.
func (s *Service) ListSubmissions(ctx context.Context, c domain.Context, q domain.ReviewQuery) ([]domain.Submission, error) {
	if q.State != "" && q.State != domain.SubmissionPending && q.State != domain.SubmissionAccepted && q.State != domain.SubmissionReturned && q.State != domain.SubmissionWithdrawn && q.State != domain.SubmissionReopened {
		return nil, domain.Fail("validation_failed", "Unknown state", "state")
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	query := "SELECT " + strings.ReplaceAll(submissionCols, ",", ",s.") + " FROM submission s JOIN issue i ON i.id=s.issue_id WHERE s.workspace_id=?"
	query = strings.Replace(query, "SELECT id,", "SELECT s.id,", 1)
	args := []any{c.WorkspaceID}
	if q.State != "" {
		query += " AND s.state=?"
		args = append(args, q.State)
	}
	if q.IssueID != "" {
		issue, err := get(ctx, tx, c, q.IssueID)
		if err != nil {
			return nil, err
		}
		query += " AND s.issue_id=?"
		args = append(args, issue.ID)
	}
	query += ` ORDER BY (s.state<>'pending'),
 CASE WHEN s.state='pending' THEN CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END END,
 CASE WHEN s.state='pending' THEN s.submitted_ms END ASC, s.submitted_ms DESC, s.number DESC, s.id LIMIT ?`
	args = append(args, q.Limit)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var all []submissionRow
	for rows.Next() {
		r, err := scanSubmission(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, r)
	}
	rows.Close()
	out := []domain.Submission{}
	for _, r := range all {
		p, err := s.publicSubmission(ctx, tx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// GetSubmission returns everything a reviewer needs: the submission, the evidence exactly as
// submitted, the handoff sheet, the issue, what changed in the brief since, and the history.
func (s *Service) GetSubmission(ctx context.Context, c domain.Context, id string) (domain.SubmissionDetail, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return domain.SubmissionDetail{}, err
	}
	defer tx.Rollback()
	r, err := loadSubmissionRow(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return domain.SubmissionDetail{}, err
	}
	return s.submissionDetail(ctx, tx, r)
}
