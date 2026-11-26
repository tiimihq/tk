package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func passing() domain.EvidenceInput {
	return domain.EvidenceInput{Kind: "check", Label: "unit tests", Result: "pass", Command: "go test ./..."}
}

func commitEvidence() domain.EvidenceInput {
	return domain.EvidenceInput{Kind: "commit", Label: "Fix the timeout", Repository: "github.com/acme/app", SHA: "abc1234def"}
}

// finished returns an agent that claimed work, executed it, and finished the attempt as succeeded:
// the process says it is done, which is not yet the same as submitting or being accepted.
func (e *claimEnv) finished(name, priority string) (domain.Context, domain.ClaimResult, domain.AttemptDetail) {
	e.t.Helper()
	_, ag := e.newAgent(name, domain.ProfileInput{Harness: "claude-code", Model: "m"})
	r := e.mustClaim(ag, e.ready("work by "+name, priority, ag))
	d := e.startFor(ag, r)
	if _, err := e.s.FinishAttempt(context.Background(), ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded", Summary: "done"}); err != nil {
		e.t.Fatal(err)
	}
	return ag, r, d
}

func (e *claimEnv) submitWith(who domain.Context, attempt string, ev ...domain.EvidenceInput) (domain.SubmissionDetail, error) {
	if len(ev) == 0 {
		ev = []domain.EvidenceInput{passing()}
	}
	return e.s.SubmitWork(context.Background(), who, domain.SubmitWork{OperationID: op(), AttemptID: attempt, Summary: "Fixed it", Evidence: ev,
		Handoff: domain.HandoffInput{Done: "Made the timeout configurable", Next: "Nothing", FailedApproaches: []string{"retry loop hid the bug"}}})
}

func (e *claimEnv) submitted(name, priority string) (domain.Context, domain.SubmissionDetail, domain.ClaimResult, domain.AttemptDetail) {
	e.t.Helper()
	ag, r, d := e.finished(name, priority)
	sub, err := e.submitWith(ag, d.Attempt.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return ag, sub, r, d
}

func (e *claimEnv) accept(sub domain.SubmissionDetail, note string) (domain.SubmissionDetail, error) {
	return e.s.AcceptWork(context.Background(), e.person, domain.AcceptWork{OperationID: op(), SubmissionID: sub.Submission.ID, ReviewToken: sub.Submission.ReviewToken, Note: note})
}

var tokenHex = len("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")

func TestSubmittingFreezesTheEvidenceAndMovesTheIssueToReview(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	ag, r, d := e.finished("Atlas", "high")
	before := e.issue(r.Issue.ID)
	if before.Status != "in_progress" || e.active(r.Issue.ID) != 1 {
		t.Fatal("setup: a finished attempt must leave the issue in progress and claimed")
	}
	submitIn := domain.SubmitWork{OperationID: "submit-retry-0001", AttemptID: d.Attempt.ID, Summary: "Timeout is configurable",
		Handoff:  domain.HandoffInput{Done: "Added the setting", Next: "Document it", FailedApproaches: []string{"a global constant"}, Questions: []string{"Should 0 mean never?"}},
		Evidence: []domain.EvidenceInput{passing(), {Kind: "link", Label: "PR", URL: "https://github.com/acme/app/pull/9"}, {Kind: "check", Label: "lint", Result: "fail", Output: "2 warnings"}}}
	sub, err := e.s.SubmitWork(ctx, ag, submitIn)
	if err != nil {
		t.Fatal(err)
	}
	s := sub.Submission
	if s.State != "pending" || s.Number != 1 || len(s.ReviewToken) != tokenHex || s.SubmittedBy != ag.Actor.ID || s.AttemptID != d.Attempt.ID || s.EvidenceCount != 3 || s.FailedChecks != 1 || s.BriefStale {
		t.Fatalf("%+v", s)
	}
	if sub.Issue.Status != "in_review" || sub.Issue.Revision != before.Revision+1 {
		t.Fatalf("%+v", sub.Issue)
	}
	// Submitting is the worker finishing with the work; its claim ends, and the attempt keeps its outcome.
	if e.active(r.Issue.ID) != 0 {
		t.Fatal("the claim should have been released on submission")
	}
	var reason string
	e.db.QueryRow("SELECT end_reason FROM claim WHERE id=?", r.Claim.ID).Scan(&reason)
	if reason != "submitted for review" || e.attempt(d.Attempt.ID).Attempt.State != "succeeded" {
		t.Fatalf("%q", reason)
	}
	// The evidence is exactly what was submitted, in order, and the handoff came with it.
	if len(sub.Evidence) != 3 || sub.Evidence[0].Evidence.Label != "unit tests" || sub.Evidence[2].Evidence.Result != "fail" || sub.Evidence[1].Evidence.URL == "" {
		t.Fatalf("%+v", sub.Evidence)
	}
	if sub.Handoff == nil || sub.Handoff.Kind != "submission" || sub.Handoff.Done != "Added the setting" || len(sub.Handoff.FailedApproaches) != 1 || len(sub.Handoff.Questions) != 1 {
		t.Fatalf("%+v", sub.Handoff)
	}
	if len(sub.Events) != 1 || sub.Events[0].Kind != "submitted" {
		t.Fatalf("%+v", sub.Events)
	}
	// The change is a normal, visible issue revision: subscribers see the move to review.
	if feed, _ := e.s.Changes(ctx, e.person, 0); len(feed) == 0 || feed[len(feed)-1].IssueID != r.Issue.ID || feed[len(feed)-1].Revision != sub.Issue.Revision {
		t.Fatal("the submission did not appear in the change feed")
	}
	// A retried submission (the response was lost) is the same submission, not a second one.
	again, err := e.s.SubmitWork(ctx, ag, submitIn)
	if err != nil || again.Submission.ID != s.ID || count(t, e.db, "SELECT count(*) FROM submission") != 1 || count(t, e.db, "SELECT count(*) FROM evidence") != 3 {
		t.Fatalf("%v", err)
	}
	submitIn.Summary = "different"
	if _, err := e.s.SubmitWork(ctx, ag, submitIn); codeOf(t, err) != "operation_conflict" {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestWhatMustBeTrueToSubmit(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	r := e.mustClaim(ag, e.ready("work", "high", ag))
	d := e.startFor(ag, r)
	submit := func(who domain.Context, attempt string, ev ...domain.EvidenceInput) error {
		_, err := e.submitWith(who, attempt, ev...)
		return err
	}
	// A process that has not finished, or finished badly, cannot be submitted.
	if codeOf(t, submit(ag, d.Attempt.ID)) != "invalid_state" {
		t.Fatal("a running attempt was submitted")
	}
	e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "failed"})
	if codeOf(t, submit(ag, d.Attempt.ID)) != "invalid_state" {
		t.Fatal("a failed attempt was submitted")
	}
	d2 := e.startFor(ag, r)
	e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d2.Attempt.ID, Outcome: "succeeded"})
	// Only the attempt's own actor submits it.
	_, other := e.newAgent("Other", domain.ProfileInput{})
	if codeOf(t, submit(other, d2.Attempt.ID)) != "permission_denied" {
		t.Fatal("another agent submitted someone else's attempt")
	}
	// Evidence is required, and an agent must show a check it ran.
	_, err := e.s.SubmitWork(ctx, ag, domain.SubmitWork{OperationID: op(), AttemptID: d2.Attempt.ID})
	if codeOf(t, err) != "evidence_required" {
		t.Fatalf("%v", err)
	}
	err = submit(ag, d2.Attempt.ID, domain.EvidenceInput{Kind: "note", Label: "trust me", Text: "it works"})
	var de *domain.Error
	if codeOf(t, err) != "evidence_required" {
		t.Fatalf("%v", err)
	}
	_ = de
	// Malformed evidence is refused with the field named.
	if err := submit(ag, d2.Attempt.ID, domain.EvidenceInput{Kind: "check", Label: "tests"}); err == nil {
		t.Fatal("a check with no result was accepted")
	}
	if err := submit(ag, d2.Attempt.ID, domain.EvidenceInput{Kind: "link", Label: "x", URL: "javascript:alert(1)"}); err == nil {
		t.Fatal("an unsafe link was accepted as evidence")
	}
	// Nothing was created by any of those refusals.
	if n := count(t, e.db, "SELECT count(*) FROM submission"); n != 0 || e.issue(r.Issue.ID).Status != "in_progress" {
		t.Fatal("a refused submission changed something")
	}
	// A worker whose lease lapsed cannot submit.
	e.clock.advance(2 * time.Hour)
	if codeOf(t, submit(ag, d2.Attempt.ID)) != "claim_expired" {
		t.Fatal("a lapsed lease submitted")
	}
	e.s.ExpireClaims(ctx)
	if codeOf(t, submit(ag, d2.Attempt.ID)) == "" {
		t.Fatal("work whose claim ended was submitted")
	}
	e.checkInvariant()

	// Coding work must also show the commit it produced.
	_, ag3 := e.newAgent("Coder", domain.ProfileInput{})
	i := newIssue(t, e.s, e.person, "coding task")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome")
		u.Priority = sptr("high")
		u.OwnerID = sptr(e.person.Actor.ID)
		u.ExecutorID = sptr(ag3.Actor.ID)
		u.Acceptance = &[]string{"Done"}
		u.Context = sptr("ctx")
		u.ValidationPlan = sptr("plan")
		u.ExecutionPolicy = sptr("review-gated")
		u.WorkKind = sptr("coding")
		u.Repository = sptr("github.com/acme/app")
		u.BaseRef = sptr("main")
	})
	if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	r3 := e.mustClaim(ag3, e.issue(i.ID))
	d3 := e.startFor(ag3, r3)
	e.s.FinishAttempt(ctx, ag3, domain.FinishAttempt{OperationID: op(), AttemptID: d3.Attempt.ID, Outcome: "succeeded"})
	err = submit(ag3, d3.Attempt.ID, passing())
	if codeOf(t, err) != "evidence_required" || !strings.Contains(err.Error(), "commit") {
		t.Fatalf("%v", err)
	}
	if err := submit(ag3, d3.Attempt.ID, passing(), commitEvidence()); err != nil {
		t.Fatal(err)
	}
	// Once submitted, a second submission for the same issue is refused.
	if err := submit(ag3, d3.Attempt.ID, passing(), commitEvidence()); err == nil {
		t.Fatal("a second submission was accepted while one is pending")
	}
	e.checkInvariant()
}

func TestHonestFailureIsAllowedAndVisible(t *testing.T) {
	e := newClaimEnv(t)
	ag, r, d := e.finished("Atlas", "high")
	sub, err := e.submitWith(ag, d.Attempt.ID, domain.EvidenceInput{Kind: "check", Label: "tests", Result: "fail", Output: "3 failures"})
	if err != nil || sub.Submission.FailedChecks != 1 {
		t.Fatalf("%+v %v", sub.Submission, err)
	}
	list, _ := e.s.ListSubmissions(context.Background(), e.person, domain.ReviewQuery{State: "pending"})
	if len(list) != 1 || list[0].FailedChecks != 1 || list[0].IssueIdentifier != r.Issue.Identifier || list[0].IssueTitle == "" {
		t.Fatalf("a reviewer must see a failed check in the inbox: %+v", list)
	}
}

func TestOnlyTheDesignatedPersonDecides(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	second := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	_, sub, r, _ := e.submitted("Atlas", "high")

	// Agents never decide, whatever they hold.
	ag := agentCtx(domain.Teammate{ID: *e.issue(r.Issue.ID).ExecutorID}, e.person.WorkspaceID)
	if _, err := e.s.AcceptWork(ctx, ag, domain.AcceptWork{OperationID: op(), SubmissionID: sub.Submission.ID, ReviewToken: sub.Submission.ReviewToken}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("an agent accepted its own work: %v", err)
	}
	if _, err := e.s.ReturnWork(ctx, ag, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "x"}); codeOf(t, err) != "permission_denied" {
		t.Fatal("an agent returned work")
	}
	// With a designated reviewer, the owner is not enough, and a stranger certainly is not.
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.ReviewerID = sptr(second.Actor.ID) })
	if _, err := e.accept(sub, ""); codeOf(t, err) != "permission_denied" {
		t.Fatalf("the owner accepted although a reviewer is designated: %v", err)
	}
	if _, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "x"}); codeOf(t, err) != "permission_denied" {
		t.Fatal("the owner returned work although a reviewer is designated")
	}
	if got := e.issue(r.Issue.ID); got.Status != "in_review" {
		t.Fatal("a refused decision changed the issue")
	}
	// The designated reviewer decides. Self-review is visible, not hidden.
	done, err := e.s.AcceptWork(ctx, second, domain.AcceptWork{OperationID: op(), SubmissionID: sub.Submission.ID, ReviewToken: sub.Submission.ReviewToken, Note: "looks right"})
	if err != nil || done.Issue.Status != "done" || done.Submission.State != "accepted" || done.Submission.DecidedBy == nil || *done.Submission.DecidedBy != second.Actor.ID {
		t.Fatalf("%+v %v", done.Submission, err)
	}
	last := done.Events[len(done.Events)-1]
	if last.Kind != "accepted" || last.ActorID != second.Actor.ID || last.Payload.(map[string]any)["selfReview"] != false {
		t.Fatalf("%+v", last)
	}
	e.checkInvariant()
}

func TestAcceptanceIsBoundToTheReviewToken(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, sub, r, _ := e.submitted("Atlas", "high")

	// Deciding on something other than what was submitted is refused, and says what to do.
	for name, token := range map[string]string{"empty": "", "wrong": strings.Repeat("0", 64), "truncated": sub.Submission.ReviewToken[:63]} {
		_, err := e.s.AcceptWork(ctx, e.person, domain.AcceptWork{OperationID: op(), SubmissionID: sub.Submission.ID, ReviewToken: token})
		if codeOf(t, err) != "stale_submission" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if e.issue(r.Issue.ID).Status != "in_review" {
		t.Fatal("a refused acceptance moved the issue")
	}
	done, err := e.accept(sub, "")
	if err != nil || done.Issue.Status != "done" {
		t.Fatalf("%+v %v", done, err)
	}
	// Decided means decided: no second decision, in either direction.
	if _, err := e.accept(sub, ""); codeOf(t, err) != "not_pending" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "changed my mind"}); codeOf(t, err) != "not_pending" {
		t.Fatalf("%v", err)
	}
	// A retried acceptance (same operation) replays; it does not decide twice.
	_, sub2, _, _ := e.submitted("Second", "low")
	in := domain.AcceptWork{OperationID: "accept-retry-0001", SubmissionID: sub2.Submission.ID, ReviewToken: sub2.Submission.ReviewToken}
	a, err := e.s.AcceptWork(ctx, e.person, in)
	b, err2 := e.s.AcceptWork(ctx, e.person, in)
	if err != nil || err2 != nil || a.Submission.ID != b.Submission.ID || count(t, e.db, "SELECT count(*) FROM review_event WHERE submission_id='"+sub2.Submission.ID+"' AND kind='accepted'") != 1 {
		t.Fatalf("%v %v", err, err2)
	}
	e.checkInvariant()
}

// A material change to the work after submission invalidates an approval of the old version.
func TestAScopeChangeInvalidatesApproval(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, sub, r, _ := e.submitted("Atlas", "high")
	orig := e.issue(r.Issue.ID).Acceptance

	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Acceptance = &[]string{"It works", "And is documented"} })
	got, _ := e.s.GetSubmission(ctx, e.person, sub.Submission.ID)
	if !got.Submission.BriefStale || strings.Join(got.BriefChanged, ",") != "acceptance" || got.Submission.State != "pending" {
		t.Fatalf("%+v %v", got.Submission, got.BriefChanged)
	}
	if kinds := func() string {
		var k []string
		for _, ev := range got.Events {
			k = append(k, ev.Kind)
		}
		return strings.Join(k, ",")
	}(); kinds != "submitted,brief_changed" {
		t.Fatalf("%s", kinds)
	}
	// The reviewer's token is right for what they read, and still the approval is refused.
	_, err := e.accept(sub, "")
	var de *domain.Error
	if codeOf(t, err) != "stale_submission" || !strings.Contains(err.Error(), "brief changed") {
		t.Fatalf("%v", err)
	}
	de = err.(*domain.Error)
	if d, _ := de.Details.(map[string]any); d == nil || len(d["briefChanged"].([]string)) != 1 {
		t.Fatalf("%#v", de.Details)
	}
	if e.issue(r.Issue.ID).Status != "in_review" {
		t.Fatal("a refused acceptance moved the issue")
	}
	// An unrelated edit does not matter; putting the brief back makes the same approval valid again.
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Priority = sptr("low") })
	if kindsOf(t, e, sub.Submission.ID) != "submitted,brief_changed" {
		t.Fatal("an unrelated edit was reported as a scope change")
	}
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Acceptance = &orig })
	if done, err := e.accept(sub, ""); err != nil || done.Issue.Status != "done" {
		t.Fatalf("an approval of the same brief and evidence must be valid: %v", err)
	}
}

func kindsOf(t *testing.T, e *claimEnv, submissionID string) string {
	t.Helper()
	d, err := e.s.GetSubmission(context.Background(), e.person, submissionID)
	if err != nil {
		t.Fatal(err)
	}
	var k []string
	for _, ev := range d.Events {
		k = append(k, ev.Kind)
	}
	return strings.Join(k, ",")
}

func TestAlteredEvidenceCanNeverBeAccepted(t *testing.T) {
	e := newClaimEnv(t)
	_, sub, r, _ := e.submitted("Atlas", "high")
	// The database itself refuses to change or remove submitted evidence...
	if _, err := e.db.Exec("UPDATE evidence SET label='doctored' WHERE submission_id=?", sub.Submission.ID); err == nil {
		t.Fatal("evidence was edited")
	}
	if _, err := e.db.Exec("DELETE FROM evidence WHERE submission_id=?", sub.Submission.ID); err == nil {
		t.Fatal("evidence was deleted")
	}
	// ...and if someone gets around that (editing the file directly), acceptance still refuses.
	e.db.Exec("DROP TRIGGER evidence_no_update")
	if _, err := e.db.Exec(`UPDATE evidence SET detail=json_set(detail,'$.result','pass'), label='unit tests' WHERE submission_id=? AND position=0`, sub.Submission.ID); err != nil {
		t.Fatal(err)
	}
	e.db.Exec("UPDATE evidence SET detail=replace(detail,'\"pass\"','\"fail\"') WHERE submission_id=?", sub.Submission.ID)
	_, err := e.accept(sub, "")
	if codeOf(t, err) != "evidence_altered" {
		t.Fatalf("tampered evidence was accepted: %v", err)
	}
	if e.issue(r.Issue.ID).Status != "in_review" {
		t.Fatal("a refused acceptance moved the issue")
	}
	// The reviewer can still send it back.
	if _, err := e.s.ReturnWork(context.Background(), e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "evidence does not match"}); err != nil {
		t.Fatal(err)
	}
}

func TestReturningSendsTheWorkBackForReworkAndKeepsEverything(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	ag, sub, r, d1 := e.submitted("Atlas", "high")

	// A reason is required: the worker needs to know what to change.
	for _, reason := range []string{"", "   "} {
		if _, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: reason}); codeOf(t, err) != "validation_failed" {
			t.Fatalf("%q: %v", reason, err)
		}
	}
	if _, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: strings.Repeat("x", 1001)}); err == nil {
		t.Fatal("an oversized reason was accepted")
	}
	ret, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "Please add a regression test"})
	if err != nil || ret.Submission.State != "returned" || ret.Submission.DecisionReason != "Please add a regression test" || ret.Issue.Status != "ready" {
		t.Fatalf("%+v %v", ret.Submission, err)
	}
	// The same agent picks it up again; the earlier attempt and submission stand.
	r2 := e.mustClaim(ag, e.issue(r.Issue.ID))
	pack, err := e.s.AttemptContext(ctx, ag, r.Issue.ID)
	if err != nil || pack.LastHandoff == nil || pack.LastHandoff.Done != "Made the timeout configurable" || len(pack.Previous) != 1 {
		t.Fatalf("a worker resuming after a return must see the handoff: %+v %v", pack, err)
	}
	d2, err := e.s.StartAttempt(ctx, ag, domain.StartAttempt{OperationID: op(), IssueID: r.Issue.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, ResumeFrom: d1.Attempt.ID})
	if err != nil || d2.Attempt.Number != 2 || d2.Attempt.ResumesAttemptID == nil {
		t.Fatalf("%+v %v", d2.Attempt, err)
	}
	e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d2.Attempt.ID, Outcome: "succeeded"})
	sub2, err := e.submitWith(ag, d2.Attempt.ID, passing(), domain.EvidenceInput{Kind: "check", Label: "regression test", Result: "pass"})
	if err != nil || sub2.Submission.Number != 2 || sub2.Submission.ReviewToken == sub.Submission.ReviewToken {
		t.Fatalf("a resubmission is a new submission with a new token: %+v %v", sub2.Submission, err)
	}
	// The first submission's token cannot be used to accept the second.
	if _, err := e.accept(sub, ""); codeOf(t, err) != "not_pending" {
		t.Fatalf("%v", err)
	}
	if done, err := e.accept(sub2, "Thanks"); err != nil || done.Issue.Status != "done" {
		t.Fatalf("%v", err)
	}
	all, _ := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{IssueID: r.Issue.Identifier})
	if len(all) != 2 || all[0].State != "accepted" || all[1].State != "returned" || all[1].EvidenceCount != 1 {
		t.Fatalf("both submissions stay on record: %+v", all)
	}
	e.checkInvariant()

	// If the work no longer qualifies for Ready when it is returned, it lands in Triage instead.
	ag3, sub3, r3, _ := e.submitted("Third", "low")
	_ = ag3
	mustPatch(t, e.s, e.person, e.issue(r3.Issue.ID), func(u *domain.Update) { u.ValidationPlan = sptr("") })
	back, err := e.s.ReturnWork(ctx, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub3.Submission.ID, Reason: "redo"})
	if err != nil || back.Issue.Status != "triage" {
		t.Fatalf("%v %v", back.Issue.Status, err)
	}
	e.checkInvariant()
}

func TestAcceptedWorkReopensOnlyWithAReasonAndStaysOnRecord(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, sub, r, _ := e.submitted("Atlas", "high")
	reopen := func(reason string) (domain.SubmissionDetail, error) {
		return e.s.ReopenWork(ctx, e.person, domain.ReopenWork{OperationID: op(), IssueID: r.Issue.ID, Reason: reason})
	}
	// Only done work reopens.
	if _, err := reopen("too early"); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err := e.accept(sub, ""); err != nil {
		t.Fatal(err)
	}
	// A generic status change cannot quietly undo an acceptance.
	if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: e.issue(r.Issue.ID).Revision, To: "triage"}); codeOf(t, err) != "use_reopen" {
		t.Fatalf("%v", err)
	}
	if _, err := reopen("  "); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a reason is required: %v", err)
	}
	re, err := reopen("The fix regressed on Safari")
	if err != nil || re.Submission.State != "reopened" || re.Issue.Status != "ready" {
		t.Fatalf("%+v %v", re.Submission, err)
	}
	if kindsOf(t, e, sub.Submission.ID) != "submitted,accepted,reopened" {
		t.Fatalf("%s", kindsOf(t, e, sub.Submission.ID))
	}
	last := re.Events[len(re.Events)-1]
	if last.Payload.(map[string]any)["reason"] != "The fix regressed on Safari" {
		t.Fatalf("%+v", last)
	}
	// The acceptance itself was never deleted or rewritten.
	var decidedBy, reason string
	e.db.QueryRow("SELECT decided_by, decision_reason FROM submission WHERE id=?", sub.Submission.ID).Scan(&decidedBy, &reason)
	if decidedBy != e.person.Actor.ID {
		t.Fatal("the original decision was erased")
	}
	// Only the person entitled to decide reopens; work not accepted through review is not reopened here.
	second := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	_, sub2, r2, _ := e.submitted("Second", "low")
	e.accept(sub2, "")
	if _, err := e.s.ReopenWork(ctx, second, domain.ReopenWork{OperationID: op(), IssueID: r2.Issue.ID, Reason: "no"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	legacy := newIssue(t, e.s, e.person, "imported as done")
	e.db.Exec("UPDATE issue SET status='done' WHERE id=?", legacy.ID)
	if _, err := e.s.ReopenWork(ctx, e.person, domain.ReopenWork{OperationID: op(), IssueID: legacy.ID, Reason: "x"}); codeOf(t, err) != "no_accepted_work" {
		t.Fatalf("%v", err)
	}
	// ...which a plain status change can still do, since there is no acceptance to preserve.
	if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: legacy.ID, ExpectedRevision: e.issue(legacy.ID).Revision, To: "triage"}); err != nil {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestLeavingReviewAnyOtherWayWithdrawsTheSubmission(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	ag, sub, r, _ := e.submitted("Atlas", "high")
	// An agent cannot pull its own work out of review.
	if _, err := e.s.Transition(ctx, ag, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: e.issue(r.Issue.ID).Revision, To: "ready"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: e.issue(r.Issue.ID).Revision, To: "canceled"}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.s.GetSubmission(ctx, e.person, sub.Submission.ID)
	if got.Submission.State != "withdrawn" || !strings.Contains(got.Submission.DecisionReason, "canceled") || kindsOf(t, e, sub.Submission.ID) != "submitted,withdrawn" {
		t.Fatalf("%+v %s", got.Submission, kindsOf(t, e, sub.Submission.ID))
	}
	// Nothing was deleted, and a withdrawn submission cannot be accepted afterwards.
	if _, err := e.accept(sub, ""); codeOf(t, err) != "not_pending" {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestHandoffsLetTheNextWorkerContinue(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	issueBefore := e.issue(r.Issue.ID)
	h, err := e.s.RecordHandoff(ctx, ag, domain.RecordHandoff{OperationID: op(), AttemptID: d.Attempt.ID, HandoffInput: domain.HandoffInput{
		Done: "Reproduced it", Next: "Try the config approach", FailedApproaches: []string{"retry loop"}, Questions: []string{"Is 0 valid?"}}})
	if err != nil || h.Kind != "pause" || h.SubmissionID != nil || h.Done != "Reproduced it" || len(h.Questions) != 1 {
		t.Fatalf("%+v %v", h, err)
	}
	// A handoff is information only: it does not move the issue or end anything.
	if got := e.issue(r.Issue.ID); got.Status != "in_progress" || got.Revision != issueBefore.Revision || e.active(r.Issue.ID) != 1 || e.attempt(d.Attempt.ID).Attempt.State != "running" {
		t.Fatal("a handoff changed the issue or the attempt")
	}
	// Empty, oversized and foreign handoffs are refused.
	if _, err := e.s.RecordHandoff(ctx, ag, domain.RecordHandoff{OperationID: op(), AttemptID: d.Attempt.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.RecordHandoff(ctx, ag, domain.RecordHandoff{OperationID: op(), AttemptID: d.Attempt.ID, HandoffInput: domain.HandoffInput{Done: strings.Repeat("x", 4001)}}); err == nil {
		t.Fatal("an oversized handoff was accepted")
	}
	_, stranger := e.newAgent("Stranger", domain.ProfileInput{})
	if _, err := e.s.RecordHandoff(ctx, stranger, domain.RecordHandoff{OperationID: op(), AttemptID: d.Attempt.ID, HandoffInput: domain.HandoffInput{Done: "x"}}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	// The worker is cut off, and a last handoff arrives afterwards: it is kept.
	e.clock.advance(2 * time.Hour)
	e.s.ExpireClaims(ctx)
	if _, err := e.s.RecordHandoff(ctx, ag, domain.RecordHandoff{OperationID: op(), AttemptID: d.Attempt.ID, HandoffInput: domain.HandoffInput{Next: "Left off in login.go", Done: "Config setting added"}}); err != nil {
		t.Fatalf("a late handoff must be retained: %v", err)
	}
	// Another agent takes the work over and starts from the latest handoff.
	bob, bobCtx := e.newAgent("Bob", domain.ProfileInput{})
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.ExecutorID = sptr(bob.ID) })
	pack, err := e.s.AttemptContext(ctx, bobCtx, r.Issue.ID)
	if err != nil || pack.LastHandoff == nil || pack.LastHandoff.Next != "Left off in login.go" || pack.LastHandoff.AttemptID != d.Attempt.ID {
		t.Fatalf("%+v %v", pack.LastHandoff, err)
	}
	if n := count(t, e.db, "SELECT count(*) FROM handoff WHERE issue_id=?", r.Issue.ID); n != 2 {
		t.Fatalf("every handoff is kept, not just the latest: %d", n)
	}
}

func TestTheReviewInboxIsOrderedByPriorityThenAge(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	var subs []domain.SubmissionDetail
	for _, p := range []string{"low", "urgent", "medium", "urgent", "high"} {
		_, sub, _, _ := e.submitted("Agent "+p+string(rune('a'+len(subs))), p)
		subs = append(subs, sub)
		e.clock.advance(time.Minute)
	}
	list, err := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{State: "pending"})
	if err != nil || len(list) != 5 {
		t.Fatalf("%d %v", len(list), err)
	}
	order := []string{}
	for _, s := range list {
		order = append(order, s.Priority)
	}
	if strings.Join(order, ",") != "urgent,urgent,high,medium,low" {
		t.Fatalf("%v", order)
	}
	// Within a priority, the one that has waited longest is first.
	if list[0].ID != subs[1].Submission.ID || list[1].ID != subs[3].Submission.ID {
		t.Fatalf("older urgent work must come first: %s %s", list[0].IssueTitle, list[1].IssueTitle)
	}
	// Decided work drops out of the pending view and follows it in the default view.
	e.accept(subs[0], "")
	pend, _ := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{State: "pending"})
	all, _ := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{})
	if len(pend) != 4 || len(all) != 5 || all[4].State != "accepted" {
		t.Fatalf("%d %d", len(pend), len(all))
	}
	if one, _ := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{Limit: 2}); len(one) != 2 {
		t.Fatal("limit")
	}
	if _, err := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{State: "approved"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.ListSubmissions(ctx, e.person, domain.ReviewQuery{IssueID: "TI-9999"}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.GetSubmission(ctx, e.person, "nope"); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestAPersonCanSubmitTheirOwnWorkToo(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := newIssue(t, e.s, e.person, "do it myself")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome")
		u.Priority = sptr("high")
		u.OwnerID = sptr(e.person.Actor.ID)
		u.ExecutorID = sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"Done"}
		u.StoryPoints = iptr(3)
	})
	e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	mine := e.mustClaim(e.person, e.issue(i.ID))
	d := e.startFor(e.person, mine)
	e.s.FinishAttempt(ctx, e.person, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"})
	// A person's evidence may be a note describing what they verified by hand.
	sub, err := e.submitWith(e.person, d.Attempt.ID, domain.EvidenceInput{Kind: "note", Label: "manual check", Text: "Clicked through login for two minutes."})
	if err != nil {
		t.Fatal(err)
	}
	// In local mode the person is everything; self-review is allowed but recorded.
	done, err := e.accept(sub, "")
	if err != nil || done.Issue.Status != "done" {
		t.Fatalf("%v", err)
	}
	if last := done.Events[len(done.Events)-1]; last.Payload.(map[string]any)["selfReview"] != true {
		t.Fatalf("a self-review must be visible in the history: %+v", last)
	}
}

func TestReviewRecordsAreExported(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	_, sub, _, _ := e.submitted("Atlas", "high")
	e.accept(sub, "ok")
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	var doc map[string]json.RawMessage
	json.Unmarshal(raw, &doc)
	for _, key := range []string{"submissions", "evidence", "handoffs", "reviewEvents"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("%s missing", key)
		}
	}
	var evidence []map[string]any
	json.Unmarshal(doc["evidence"], &evidence)
	if len(evidence) != 1 {
		t.Fatalf("%d", len(evidence))
	}
	if _, ok := evidence[0]["detail"].(map[string]any); !ok {
		t.Fatalf("evidence detail should be embedded as an object: %T", evidence[0]["detail"])
	}
}
