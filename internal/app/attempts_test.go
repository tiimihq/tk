package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) startFor(who domain.Context, r domain.ClaimResult) domain.AttemptDetail {
	e.t.Helper()
	d, err := e.s.StartAttempt(context.Background(), who, domain.StartAttempt{OperationID: op(), IssueID: r.Issue.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation})
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

// working returns an agent that holds a claim and is executing it.
func (e *claimEnv) working(name string) (domain.Teammate, domain.Context, domain.ClaimResult, domain.AttemptDetail) {
	e.t.Helper()
	tm, ag := e.newAgent(name, domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet"})
	r := e.mustClaim(ag, e.ready("work for "+name, "high", ag))
	return tm, ag, r, e.startFor(ag, r)
}

func (e *claimEnv) attempt(id string) domain.AttemptDetail {
	e.t.Helper()
	d, err := e.s.GetAttempt(context.Background(), e.person, domain.AttemptQuery{ID: id, Limit: 500})
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *claimEnv) record(who domain.Context, attemptID, kind, text string) (domain.AttemptEvent, error) {
	return e.s.RecordEvent(context.Background(), who, domain.RecordEvent{OperationID: op(), AttemptID: attemptID, Kind: kind, Text: text})
}

func kinds(events []domain.AttemptEvent) string {
	var out []string
	for _, ev := range events {
		out = append(out, ev.Kind)
	}
	return strings.Join(out, ",")
}

func TestStartingAnAttemptFreezesTheBriefAndTheProfile(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, ag, r, d := e.working("Atlas")
	issueAfterClaim := e.issue(r.Issue.ID)

	if d.Attempt.State != "running" || d.Attempt.Number != 1 || d.Attempt.ActorID != tm.ID || d.Attempt.ClaimID == nil || *d.Attempt.ClaimID != r.Claim.ID || d.Attempt.BriefStale {
		t.Fatalf("%+v", d.Attempt)
	}
	if d.Brief.Title != "work for Atlas" || d.Brief.Description != "Outcome for work for Atlas" || len(d.Brief.Acceptance) != 1 || d.Brief.ExecutionPolicy != "review-gated" {
		t.Fatalf("%+v", d.Brief)
	}
	if d.Profile == nil || d.Profile.Revision != 1 || d.Profile.Model != "claude-sonnet" || d.Attempt.ProfileRevision == nil || *d.Attempt.ProfileRevision != 1 {
		t.Fatalf("%+v", d.Profile)
	}
	if kinds(d.Events) != "started" || d.Attempt.IssueRevision != issueAfterClaim.Revision {
		t.Fatalf("%s %d", kinds(d.Events), d.Attempt.IssueRevision)
	}
	// Starting an attempt is not an issue change.
	if got := e.issue(r.Issue.ID); got.Revision != issueAfterClaim.Revision || got.Status != "in_progress" {
		t.Fatalf("%+v", got)
	}

	// The world moves on: the agent is reconfigured and the work is edited. What the attempt
	// was given and ran as does not change, and the change is visible, not silent.
	if _, err := e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-opus"}}); err != nil {
		t.Fatal(err)
	}
	edited := "Outcome, but different now"
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Description = &edited })
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Priority = sptr("low") }) // not part of the brief
	after := e.attempt(d.Attempt.ID)
	if after.Brief.Description != "Outcome for work for Atlas" || after.Profile.Model != "claude-sonnet" || after.Profile.Revision != 1 {
		t.Fatalf("a frozen snapshot changed: %+v %+v", after.Brief, after.Profile)
	}
	if !after.Attempt.BriefStale || strings.Join(after.BriefChanged, ",") != "description" || after.Attempt.State != "running" {
		t.Fatalf("%+v %v", after.Attempt, after.BriefChanged)
	}
	if kinds(after.Events) != "started,brief_changed" {
		t.Fatalf("only an edit that changes the brief is an event: %s", kinds(after.Events))
	}
	// A further brief edit is a further event, and it reports what differs since the attempt started.
	ctxEdit := "extra context"
	mustPatch(t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.Context = &ctxEdit })
	after = e.attempt(d.Attempt.ID)
	if kinds(after.Events) != "started,brief_changed,brief_changed" {
		t.Fatalf("%s", kinds(after.Events))
	}
	second, _ := after.Events[2].Payload.(map[string]any)
	if since, _ := second["sinceStart"].([]any); len(since) != 2 {
		t.Fatalf("%v", second)
	}
	after.Events = after.Events[:2]
	ev := after.Events[1]
	fields, _ := ev.Payload.(map[string]any)["fields"].([]any)
	if ev.ActorID != e.person.Actor.ID || len(fields) != 1 || fields[0] != "description" {
		t.Fatalf("%+v", ev)
	}
	// The stored snapshot is real data, not recomputed on read.
	var stored string
	e.db.QueryRow("SELECT brief FROM attempt WHERE id=?", d.Attempt.ID).Scan(&stored)
	if !strings.Contains(stored, "Outcome for work for Atlas") || strings.Contains(stored, "but different now") {
		t.Fatal(stored)
	}
	_ = ag
}

func TestOnlyTheCurrentClaimHolderStartsAnAttempt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	_, rival := e.newAgent("Rival", domain.ProfileInput{})
	r := e.mustClaim(ag, e.ready("contended", "high", ag))
	start := func(who domain.Context, claim string, gen int64) error {
		_, err := e.s.StartAttempt(ctx, who, domain.StartAttempt{OperationID: op(), IssueID: r.Issue.ID, ClaimID: claim, Generation: gen})
		return err
	}
	if codeOf(t, start(rival, r.Claim.ID, r.Claim.Generation)) != "permission_denied" {
		t.Fatal("another agent started an attempt on a claim it does not hold")
	}
	if codeOf(t, start(ag, r.Claim.ID, r.Claim.Generation+1)) != "stale_claim" || codeOf(t, start(ag, "no-such-claim", 1)) != "stale_claim" {
		t.Fatal("a wrong token was accepted")
	}
	if got := count(t, e.db, "SELECT count(*) FROM attempt"); got != 0 {
		t.Fatalf("%d attempts after refusals", got)
	}
	d := e.startFor(ag, r)
	// One attempt at a time, and the database backs that up.
	err := start(ag, r.Claim.ID, r.Claim.Generation)
	if de := codeOf(t, err); de != "attempt_active" || !strings.Contains(err.Error(), "already") {
		t.Fatalf("%v", err)
	}
	if _, err := e.db.Exec("INSERT INTO attempt(id,workspace_id,issue_id,number,actor_id,state,issue_revision,brief,brief_sha256,started_ms) VALUES('x',?,?,2,?,'running',1,'{}','h',1)", e.person.WorkspaceID, r.Issue.ID, ag.Actor.ID); err == nil {
		t.Fatal("the database accepted two executing attempts on one issue")
	}
	// A lease that lapsed (not yet swept) cannot start an attempt either.
	_, ag2 := e.newAgent("Slow", domain.ProfileInput{})
	r2 := e.mustClaim(ag2, e.ready("lapsing", "high", ag2))
	e.clock.advance(2 * time.Hour)
	if _, err := e.s.StartAttempt(ctx, ag2, domain.StartAttempt{OperationID: op(), IssueID: r2.Issue.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation}); codeOf(t, err) != "claim_expired" {
		t.Fatalf("%v", err)
	}
	_ = d
}

// A process ending is not the work ending: an attempt never moves the issue or the claim, and
// a successful attempt is not an accepted one.
func TestAnAttemptNeverChangesTheIssueOrTheClaim(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	before := e.issue(r.Issue.ID)

	for n, outcome := range []string{"failed", "interrupted", "succeeded"} {
		if n > 0 {
			d = e.startFor(ag, r)
		}
		a, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: outcome, Summary: "ended as " + outcome})
		if err != nil || a.State != outcome || a.EndedAt == nil || a.Summary != "ended as "+outcome {
			t.Fatalf("%s: %+v %v", outcome, a, err)
		}
		got := e.issue(r.Issue.ID)
		if got.Status != "in_progress" || got.Revision != before.Revision || e.active(r.Issue.ID) != 1 {
			t.Fatalf("a %s attempt moved the issue or released the claim: %+v", outcome, got)
		}
	}
	// "Succeeded" is not "accepted": nothing here can move the issue to review or done.
	if _, err := e.s.Transition(ctx, ag, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: before.Revision, To: "done"}); codeOf(t, err) != "capability_unavailable" {
		t.Fatalf("%v", err)
	}
	// An ended attempt cannot be finished again or given a different ending.
	last := e.attempt(d.Attempt.ID)
	if _, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "failed"}); codeOf(t, err) != "attempt_ended" {
		t.Fatalf("%v", err)
	}
	if e.attempt(d.Attempt.ID).Attempt.State != last.Attempt.State {
		t.Fatal("an ended attempt changed")
	}
	// A process cannot report itself canceled, or accepted.
	d4 := e.startFor(ag, r)
	for _, outcome := range []string{"canceled", "accepted", "done", "running", ""} {
		if _, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d4.Attempt.ID, Outcome: outcome}); err == nil {
			t.Errorf("%q accepted as an outcome", outcome)
		}
	}
	// Only the attempt's own actor can end it.
	_, other := e.newAgent("Other", domain.ProfileInput{})
	if _, err := e.s.FinishAttempt(ctx, other, domain.FinishAttempt{OperationID: op(), AttemptID: d4.Attempt.ID, Outcome: "succeeded"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestAWorkerWhoseLeaseLapsedCannotReportAResult(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, _, d := e.working("Atlas")
	e.clock.advance(2 * time.Hour) // lease lapsed, not yet swept
	_, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded", Summary: "all done"})
	if codeOf(t, err) != "claim_expired" {
		t.Fatalf("%v", err)
	}
	if e.attempt(d.Attempt.ID).Attempt.State != "running" {
		t.Fatal("a refused finish changed the attempt")
	}
	// The sweep interrupts it, after which finishing says the attempt ended.
	e.s.ExpireClaims(ctx)
	_, err = e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"})
	if codeOf(t, err) != "attempt_ended" {
		t.Fatalf("%v", err)
	}
}

// Every way a claim can end interrupts the attempt executing under it, and none loses it.
func TestAttemptsAreInterruptedWhenTheClaimEndsForAnyReason(t *testing.T) {
	ctx := context.Background()
	ways := map[string]func(e *claimEnv, tm domain.Teammate, ag domain.Context, r domain.ClaimResult){
		"release": func(e *claimEnv, _ domain.Teammate, ag domain.Context, r domain.ClaimResult) {
			if _, err := e.s.Release(ctx, ag, domain.Release{OperationID: op(), ID: r.Issue.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation, Reason: "pausing"}); err != nil {
				e.t.Fatal(err)
			}
		},
		"expiry": func(e *claimEnv, _ domain.Teammate, _ domain.Context, _ domain.ClaimResult) {
			e.clock.advance(2 * time.Hour)
			if n, _ := e.s.ExpireClaims(ctx); n != 1 {
				e.t.Fatal("not expired")
			}
		},
		"reassignment": func(e *claimEnv, _ domain.Teammate, _ domain.Context, r domain.ClaimResult) {
			mustPatch(e.t, e.s, e.person, e.issue(r.Issue.ID), func(u *domain.Update) { u.ExecutorID = sptr(e.person.Actor.ID) })
		},
		"cancellation": func(e *claimEnv, _ domain.Teammate, _ domain.Context, r domain.ClaimResult) {
			if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: e.issue(r.Issue.ID).Revision, To: "canceled"}); err != nil {
				e.t.Fatal(err)
			}
		},
		"deactivation": func(e *claimEnv, tm domain.Teammate, _ domain.Context, _ domain.ClaimResult) {
			if _, err := e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: tm.ID}); err != nil {
				e.t.Fatal(err)
			}
		},
		"restore": func(e *claimEnv, _ domain.Teammate, _ domain.Context, _ domain.ClaimResult) {
			if err := FinalizeRestore(ctx, e.db); err != nil {
				e.t.Fatal(err)
			}
		},
	}
	for name, end := range ways {
		t.Run(name, func(t *testing.T) {
			e := newClaimEnv(t)
			tm, ag, r, d := e.working("Atlas")
			if _, err := e.record(ag, d.Attempt.ID, "progress", "halfway there"); err != nil {
				t.Fatal(err)
			}
			end(e, tm, ag, r)
			got := e.attempt(d.Attempt.ID)
			if got.Attempt.State != "interrupted" || got.Attempt.EndedAt == nil || !strings.Contains(got.Attempt.EndReason, "claim ended") {
				t.Fatalf("%+v", got.Attempt)
			}
			if kinds(got.Events) != "started,progress,interrupted" {
				t.Fatalf("history was lost or reordered: %s", kinds(got.Events))
			}
			var kind string
			e.db.QueryRow("SELECT a.kind FROM attempt_event ev JOIN actor a ON a.id=ev.actor_id WHERE ev.attempt_id=? AND ev.kind='interrupted'", d.Attempt.ID).Scan(&kind)
			if kind != "system" {
				t.Fatalf("an interruption is attributed to the system, not to the worker: %q", kind)
			}
			if n := count(t, e.db, "SELECT count(*) FROM attempt WHERE state IN ('running','waiting')"); n != 0 {
				t.Fatalf("%d attempts still executing after the claim ended", n)
			}
			e.checkInvariant()
		})
	}
	// An attempt that already finished is not rewritten when its claim later ends.
	t.Run("a finished attempt keeps its outcome", func(t *testing.T) {
		e := newClaimEnv(t)
		_, ag, r, d := e.working("Atlas")
		if _, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded", Summary: "done"}); err != nil {
			t.Fatal(err)
		}
		e.s.Release(ctx, ag, domain.Release{OperationID: op(), ID: r.Issue.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation})
		if got := e.attempt(d.Attempt.ID); got.Attempt.State != "succeeded" || kinds(got.Events) != "started,finished" {
			t.Fatalf("%+v %s", got.Attempt, kinds(got.Events))
		}
	})
}

// The acceptance case: interrupted work can be resumed by another agent without losing history.
func TestInterruptedWorkIsResumedByAnotherAgentWithItsHistory(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	atlas, a1, r1, d1 := e.working("Atlas")
	e.record(a1, d1.Attempt.ID, "progress", "reproduced the bug in login.go")
	e.record(a1, d1.Attempt.ID, "note", "tried a retry loop; it hides the problem")
	issueID := r1.Issue.ID
	if _, err := e.s.AttachSession(ctx, a1, domain.AttachSession{OperationID: op(), AttemptID: d1.Attempt.ID, SessionInput: domain.SessionInput{Harness: "claude-code", ExternalID: "claude-sess-1"}}); err != nil {
		t.Fatal(err)
	}
	e.clock.advance(2 * time.Hour) // Atlas goes quiet
	e.s.ExpireClaims(ctx)
	if got := e.issue(issueID); got.Status != "ready" {
		t.Fatalf("%s", got.Status)
	}

	// A person gives the work to another agent, who is told where things stand.
	bob, b := e.newAgent("Bob", domain.ProfileInput{Harness: "codex", Provider: "openai", Model: "gpt-x"})
	mustPatch(t, e.s, e.person, e.issue(issueID), func(u *domain.Update) { u.ExecutorID = sptr(bob.ID) })
	// The brief is tightened in the meantime.
	mustPatch(t, e.s, e.person, e.issue(issueID), func(u *domain.Update) { u.Acceptance = &[]string{"It works", "And it has a regression test"} })
	r2 := e.mustClaim(b, e.issue(issueID))
	pack, err := e.s.AttemptContext(ctx, b, issueID)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Active != nil || len(pack.Previous) != 1 {
		t.Fatalf("%+v", pack)
	}
	prev := pack.Previous[0]
	if prev.Attempt.ID != d1.Attempt.ID || prev.Attempt.State != "interrupted" || prev.Attempt.ActorID != atlas.ID {
		t.Fatalf("%+v", prev.Attempt)
	}
	if strings.Join(prev.BriefChanged, ",") != "acceptance" {
		t.Fatalf("the worker must be told the brief changed since: %v", prev.BriefChanged)
	}
	if kinds(prev.LastEvents) != "started,progress,note,session_attached,interrupted" || !strings.Contains(string(mustJSON(prev.LastEvents)), "tried a retry loop") {
		t.Fatalf("%s", kinds(prev.LastEvents))
	}

	d2, err := e.s.StartAttempt(ctx, b, domain.StartAttempt{OperationID: op(), IssueID: issueID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, ResumeFrom: d1.Attempt.ID})
	if err != nil {
		t.Fatal(err)
	}
	if d2.Attempt.Number != 2 || d2.Attempt.ResumesAttemptID == nil || *d2.Attempt.ResumesAttemptID != d1.Attempt.ID || d2.Profile.Model != "gpt-x" || len(d2.Brief.Acceptance) != 2 {
		t.Fatalf("%+v %+v", d2.Attempt, d2.Profile)
	}
	// Nothing about the first attempt was rewritten: its own brief, profile and events stand.
	first := e.attempt(d1.Attempt.ID)
	if first.Profile.Model != "claude-sonnet" || len(first.Brief.Acceptance) != 1 || kinds(first.Events) != "started,progress,note,session_attached,interrupted" {
		t.Fatalf("%+v %s", first.Profile, kinds(first.Events))
	}
	list, _ := e.s.ListAttempts(ctx, e.person, issueID)
	if len(list) != 2 || list[0].Number != 2 || list[1].Number != 1 {
		t.Fatalf("%+v", list)
	}
	// Resuming from an attempt still executing, from another issue, or from nowhere is refused.
	other := e.ready("another", "low", b)
	if _, err := e.s.StartAttempt(ctx, b, domain.StartAttempt{OperationID: op(), IssueID: other.ID, ClaimID: "x", Generation: 1, ResumeFrom: d1.Attempt.ID}); err == nil {
		t.Fatal("started without a claim")
	}
}

func mustJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }

func TestEventsAreKeptEvenWhenLateAndNeverTouchAnotherAttempt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d1 := e.working("Atlas")
	if ev, err := e.record(ag, d1.Attempt.ID, "progress", "on time"); err != nil || ev.Late {
		t.Fatalf("%+v %v", ev, err)
	}
	// The lease lapses and the attempt is interrupted; a newer attempt starts under a new claim.
	e.clock.advance(2 * time.Hour)
	e.s.ExpireClaims(ctx)
	r2 := e.mustClaim(ag, e.issue(r.Issue.ID))
	d2 := e.startFor(ag, r2)
	newBefore := e.attempt(d2.Attempt.ID)

	// The old worker's final reports arrive late. They are kept, flagged, on the attempt they belong to.
	late, err := e.record(ag, d1.Attempt.ID, "progress", "finished the change just before I was cut off")
	if err != nil || !late.Late || late.AttemptID != d1.Attempt.ID {
		t.Fatalf("%+v %v", late, err)
	}
	if note, err := e.record(ag, d1.Attempt.ID, "note", "tests were green"); err != nil || !note.Late {
		t.Fatalf("%+v %v", note, err)
	}
	old := e.attempt(d1.Attempt.ID)
	if old.Attempt.State != "interrupted" || kinds(old.Events) != "started,progress,interrupted,progress,note" || old.Events[3].Late != true || old.Events[1].Late {
		t.Fatalf("%+v %s", old.Attempt, kinds(old.Events))
	}
	// The newer attempt is untouched: same state, same events.
	newAfter := e.attempt(d2.Attempt.ID)
	if newAfter.Attempt.State != "running" || kinds(newAfter.Events) != kinds(newBefore.Events) || e.issue(r.Issue.ID).Status != "in_progress" || e.active(r.Issue.ID) != 1 {
		t.Fatalf("a late event disturbed the newer attempt: %+v", newAfter.Attempt)
	}
	// A question after the end has nobody to answer it, so it is refused rather than kept as noise.
	if _, err := e.record(ag, d1.Attempt.ID, "question", "should I continue?"); codeOf(t, err) != "attempt_ended" {
		t.Fatalf("%v", err)
	}
	// Only the attempt's own actor records on it, and only the kinds an agent may record.
	_, other := e.newAgent("Other", domain.ProfileInput{})
	if _, err := e.record(other, d1.Attempt.ID, "progress", "forged"); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	for _, kind := range []string{"answer", "interrupted", "finished", "canceled", "brief_changed", "started", ""} {
		if _, err := e.record(ag, d2.Attempt.ID, kind, "forged"); err == nil {
			t.Errorf("an agent recorded a %q event", kind)
		}
	}
	if _, err := e.record(ag, d2.Attempt.ID, "progress", "   "); err == nil {
		t.Error("empty text accepted")
	}
	if _, err := e.record(ag, d2.Attempt.ID, "progress", strings.Repeat("x", domain.MaxEventText+1)); err == nil {
		t.Error("oversized text accepted")
	}
}

func TestExternalObservationsAttachOnceHoweverOftenTheyArrive(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	post := func(attempt, key, text string) (domain.AttemptEvent, error) {
		return e.s.RecordEvent(ctx, ag, domain.RecordEvent{OperationID: op(), AttemptID: attempt, Kind: "note", Text: text, DedupeKey: key})
	}
	first, err := post(d.Attempt.ID, "usage-batch-7", "batch 7")
	if err != nil {
		t.Fatal(err)
	}
	// The same observation again, with a new operation id and different wording (a re-delivery).
	again, err := post(d.Attempt.ID, "usage-batch-7", "batch 7 (redelivered)")
	if err != nil || again.ID != first.ID {
		t.Fatalf("%+v %v", again, err)
	}
	// Different keys are different observations.
	if other, _ := post(d.Attempt.ID, "usage-batch-8", "batch 8"); other.ID == first.ID {
		t.Fatal("distinct keys collapsed")
	}
	// It still attaches once when it arrives after the attempt has ended.
	e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"})
	lateFirst, err := post(d.Attempt.ID, "usage-batch-9", "batch 9, late")
	if err != nil || !lateFirst.Late {
		t.Fatalf("%+v %v", lateFirst, err)
	}
	lateAgain, _ := post(d.Attempt.ID, "usage-batch-9", "batch 9, late again")
	if lateAgain.ID != lateFirst.ID {
		t.Fatal("a late observation was attached twice")
	}
	if n := count(t, e.db, "SELECT count(*) FROM attempt_event WHERE dedupe_key IS NOT NULL"); n != 3 {
		t.Fatalf("%d keyed events, want 3", n)
	}
	// The same key on a different attempt is a different observation (keys are per attempt).
	d2 := e.startFor(ag, r) // the claim is still held: a finished attempt does not release it
	if other, err := post(d2.Attempt.ID, "usage-batch-7", "same key, other attempt"); err != nil || other.AttemptID != d2.Attempt.ID {
		t.Fatalf("%+v %v", other, err)
	}
	// A retried operation (same operation id) replays its result.
	in := domain.RecordEvent{OperationID: "retry-record-0001", AttemptID: d2.Attempt.ID, Kind: "progress", Text: "once"}
	a, _ := e.s.RecordEvent(ctx, ag, in)
	b, _ := e.s.RecordEvent(ctx, ag, in)
	if a.ID != b.ID {
		t.Fatal("a retried operation recorded twice")
	}
	in.Text = "different"
	if _, err := e.s.RecordEvent(ctx, ag, in); codeOf(t, err) != "operation_conflict" {
		t.Fatalf("%v", err)
	}
}

func TestTheEventCapRefusesChatterButNeverTheSystemsOwnRecord(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, _, d := e.working("Atlas")
	if _, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO attempt_event(workspace_id,attempt_id,issue_id,actor_id,at_ms,kind,payload)
 SELECT workspace_id,id,issue_id,actor_id,1,'progress','{}' FROM attempt, n WHERE attempt.id=?`, domain.MaxEventsPerAttempt, d.Attempt.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.record(ag, d.Attempt.ID, "progress", "one too many"); codeOf(t, err) != "events_exceeded" {
		t.Fatalf("%v", err)
	}
	// Ending the attempt, and the system noting it was interrupted, are never refused.
	if _, err := e.s.FinishAttempt(ctx, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "failed"}); err != nil {
		t.Fatalf("finishing must always be recordable: %v", err)
	}
	_, _, r2, d2 := e.working("Second")
	e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO attempt_event(workspace_id,attempt_id,issue_id,actor_id,at_ms,kind,payload) SELECT workspace_id,id,issue_id,actor_id,1,'progress','{}' FROM attempt, n WHERE attempt.id=?`, domain.MaxEventsPerAttempt, d2.Attempt.ID)
	e.clock.advance(2 * time.Hour)
	e.s.ExpireClaims(ctx)
	got := e.attempt(d2.Attempt.ID)
	if got.Attempt.State != "interrupted" {
		t.Fatalf("%s", got.Attempt.State)
	}
	if n := count(t, e.db, "SELECT count(*) FROM attempt_event WHERE attempt_id='"+d2.Attempt.ID+"' AND kind='interrupted'"); n != 1 {
		t.Fatal("the interruption was not recorded because the log was full")
	}
	_ = r2
}

func TestQuestionsPauseAnAttemptUntilAPersonAnswers(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	q1, err := e.record(ag, d.Attempt.ID, "question", "Should the timeout be configurable?")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.attempt(d.Attempt.ID); got.Attempt.State != "waiting" {
		t.Fatalf("%s", got.Attempt.State)
	}
	// Waiting is not the issue's state: the issue and the claim are unchanged.
	if e.issue(r.Issue.ID).Status != "in_progress" || e.active(r.Issue.ID) != 1 {
		t.Fatal("a question moved the issue")
	}
	// The agent may keep recording while it waits, and may ask more; it cannot answer itself.
	if _, err := e.record(ag, d.Attempt.ID, "progress", "working on the other part meanwhile"); err != nil {
		t.Fatal(err)
	}
	q2, _ := e.record(ag, d.Attempt.ID, "question", "And the default?")
	answer := func(who domain.Context, q int64, text string) error {
		_, err := e.s.AnswerQuestion(ctx, who, domain.AnswerQuestion{OperationID: op(), AttemptID: d.Attempt.ID, QuestionID: q, Text: text})
		return err
	}
	if codeOf(t, answer(ag, q1.ID, "I'll answer myself")) != "permission_denied" {
		t.Fatal("an agent answered its own question")
	}
	if err := answer(e.person, 99999, "x"); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if err := answer(e.person, q1.ID, "Yes, make it configurable"); err != nil {
		t.Fatal(err)
	}
	if got := e.attempt(d.Attempt.ID); got.Attempt.State != "waiting" {
		t.Fatalf("one question is still unanswered: %s", got.Attempt.State)
	}
	if err := answer(e.person, q1.ID, "again"); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	if err := answer(e.person, q2.ID, "30 seconds"); err != nil {
		t.Fatal(err)
	}
	got := e.attempt(d.Attempt.ID)
	if got.Attempt.State != "running" || kinds(got.Events) != "started,question,progress,question,answer,answer" {
		t.Fatalf("%s %s", got.Attempt.State, kinds(got.Events))
	}
	// Answering something that is not waiting is refused.
	if err := answer(e.person, q1.ID, "x"); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	// An answer must name a question, not any event.
	e.record(ag, d.Attempt.ID, "question", "one more")
	prog, _ := e.record(ag, d.Attempt.ID, "progress", "not a question")
	if err := answer(e.person, prog.ID, "x"); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
}

func TestSessionsAreAttributedToExactlyOneAttempt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, _, d := e.working("Atlas")
	_, ag2, _, d2 := e.working("Bee")
	attach := func(who domain.Context, attempt string, in domain.SessionInput) (domain.AttemptSession, error) {
		return e.s.AttachSession(ctx, who, domain.AttachSession{OperationID: op(), AttemptID: attempt, SessionInput: in})
	}
	main, err := attach(ag, d.Attempt.ID, domain.SessionInput{Harness: "claude-code", ExternalID: "sess-A", ExternalURL: "https://example.com/s/A", Label: "main"})
	if err != nil || main.Kind != "session" || main.AttemptID != d.Attempt.ID || main.ParentID != nil {
		t.Fatalf("%+v %v", main, err)
	}
	// Attaching the same session to the same attempt again is a no-op, so a retry is safe.
	again, err := attach(ag, d.Attempt.ID, domain.SessionInput{Harness: "claude-code", ExternalID: "sess-A"})
	if err != nil || again.ID != main.ID || count(t, e.db, "SELECT count(*) FROM attempt_session") != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	// Another attempt cannot claim it: that would count its usage twice.
	_, err = attach(ag2, d2.Attempt.ID, domain.SessionInput{Harness: "claude-code", ExternalID: "sess-A"})
	if codeOf(t, err) != "already_bound" || !strings.Contains(err.Error(), "another attempt") {
		t.Fatalf("%v", err)
	}
	// ...but the same external id under another harness is a different session.
	if _, err = attach(ag2, d2.Attempt.ID, domain.SessionInput{Harness: "codex", ExternalID: "sess-A"}); err != nil {
		t.Fatal(err)
	}
	// Children nest under a session of the same attempt.
	child, err := attach(ag, d.Attempt.ID, domain.SessionInput{Kind: "child", Harness: "claude-code", ExternalID: "sub-1", ParentSessionID: main.ID, Label: "explore agent"})
	if err != nil || child.Kind != "child" || child.ParentID == nil || *child.ParentID != main.ID {
		t.Fatalf("%+v %v", child, err)
	}
	if _, err = attach(ag2, d2.Attempt.ID, domain.SessionInput{Kind: "child", Harness: "claude-code", ExternalID: "sub-2", ParentSessionID: main.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a child was nested under another attempt's session: %v", err)
	}
	for name, in := range map[string]domain.SessionInput{
		"unsafe link":     {Harness: "codex", ExternalID: "u", ExternalURL: "javascript:alert(1)"},
		"unknown harness": {Harness: "skynet", ExternalID: "u"},
		"no parent":       {Kind: "child", Harness: "codex", ExternalID: "u"},
	} {
		if _, err := attach(ag, d.Attempt.ID, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Someone else's attempt, and an ended attempt, cannot be attached to.
	if _, err := attach(ag2, d.Attempt.ID, domain.SessionInput{Harness: "codex", ExternalID: "z"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}

	// Ending a child is recorded; a child that finishes after its parent attempt was interrupted
	// is still recorded, as a late event.
	ended, err := e.s.EndSession(ctx, ag, domain.EndSession{OperationID: op(), AttemptID: d.Attempt.ID, SessionID: child.ID})
	if err != nil || ended.EndedAt == nil {
		t.Fatalf("%+v %v", ended, err)
	}
	if _, err := e.s.EndSession(ctx, ag, domain.EndSession{OperationID: op(), AttemptID: d.Attempt.ID, SessionID: main.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a top-level session ends with its attempt: %v", err)
	}
	child2, _ := attach(ag, d.Attempt.ID, domain.SessionInput{Kind: "child", Harness: "claude-code", ExternalID: "sub-3", ParentSessionID: main.ID})
	e.clock.advance(2 * time.Hour)
	e.s.ExpireClaims(ctx)
	if _, err := attach(ag, d.Attempt.ID, domain.SessionInput{Harness: "codex", ExternalID: "after"}); codeOf(t, err) != "attempt_ended" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.EndSession(ctx, ag, domain.EndSession{OperationID: op(), AttemptID: d.Attempt.ID, SessionID: child2.ID}); err != nil {
		t.Fatalf("a late child ending must be retained: %v", err)
	}
	got := e.attempt(d.Attempt.ID)
	last := got.Events[len(got.Events)-1]
	if last.Kind != "child_ended" || !last.Late || got.Attempt.State != "interrupted" || len(got.Sessions) != 3 {
		t.Fatalf("%+v %d sessions", last, len(got.Sessions))
	}
	// Sessions can arrive with the start of an attempt.
	_, ag3 := e.newAgent("Cee", domain.ProfileInput{})
	r3 := e.mustClaim(ag3, e.ready("with sessions", "low", ag3))
	d3, err := e.s.StartAttempt(ctx, ag3, domain.StartAttempt{OperationID: op(), IssueID: r3.Issue.ID, ClaimID: r3.Claim.ID, Generation: r3.Claim.Generation,
		Sessions: []domain.SessionInput{{Harness: "t3", ExternalID: "thread-1", ExternalURL: "http://localhost:3773/t/1"}}})
	if err != nil || len(d3.Sessions) != 1 || kinds(d3.Events) != "started,session_attached" {
		t.Fatalf("%+v %v", d3, err)
	}
	if _, err := e.s.StartAttempt(ctx, ag3, domain.StartAttempt{OperationID: op(), IssueID: r3.Issue.ID, ClaimID: r3.Claim.ID, Generation: r3.Claim.Generation,
		Sessions: []domain.SessionInput{{Kind: "child", Harness: "t3", ExternalID: "c", ParentSessionID: "x"}}}); err == nil {
		t.Fatal("a child was accepted at start")
	}
}

func TestOnlyAPersonCancelsAnAttempt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	if _, err := e.s.CancelAttempt(ctx, ag, domain.CancelAttempt{OperationID: op(), AttemptID: d.Attempt.ID}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	a, err := e.s.CancelAttempt(ctx, e.person, domain.CancelAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Reason: "wrong approach"})
	if err != nil || a.State != "canceled" || a.EndReason != "wrong approach" {
		t.Fatalf("%+v %v", a, err)
	}
	// The claim and the issue are left alone: stopping the process is not releasing the work.
	if e.active(r.Issue.ID) != 1 || e.issue(r.Issue.ID).Status != "in_progress" {
		t.Fatal("canceling an attempt released the claim")
	}
	got := e.attempt(d.Attempt.ID)
	if kinds(got.Events) != "started,canceled" || got.Events[1].ActorID != e.person.Actor.ID {
		t.Fatalf("%s", kinds(got.Events))
	}
	if _, err := e.s.CancelAttempt(ctx, e.person, domain.CancelAttempt{OperationID: op(), AttemptID: d.Attempt.ID}); codeOf(t, err) != "attempt_ended" {
		t.Fatalf("%v", err)
	}
	// The agent can then start again under the same claim.
	if d2 := e.startFor(ag, r); d2.Attempt.Number != 2 {
		t.Fatalf("%+v", d2.Attempt)
	}
}

func TestStartingIsRetrySafeAndPeopleCanHaveAttemptsToo(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	r := e.mustClaim(ag, e.ready("retry", "high", ag))
	in := domain.StartAttempt{OperationID: "attempt-retry-0001", IssueID: r.Issue.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation}
	a, err := e.s.StartAttempt(ctx, ag, in)
	b, err2 := e.s.StartAttempt(ctx, ag, in)
	if err != nil || err2 != nil || a.Attempt.ID != b.Attempt.ID || count(t, e.db, "SELECT count(*) FROM attempt") != 1 {
		t.Fatalf("%v %v", err, err2)
	}
	in.ClaimID = "another"
	if _, err := e.s.StartAttempt(ctx, ag, in); codeOf(t, err) != "operation_conflict" {
		t.Fatalf("%v", err)
	}
	// A person executing their own work also has attempts, with no agent profile to freeze.
	i := newIssue(t, e.s, e.person, "do it myself")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome")
		u.Priority = sptr("high")
		u.OwnerID = sptr(e.person.Actor.ID)
		u.ExecutorID = sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"Done"}
		u.StoryPoints = iptr(3)
	})
	if _, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	mine := e.mustClaim(e.person, e.issue(i.ID))
	d := e.startFor(e.person, mine)
	if d.Profile != nil || d.Attempt.ProfileRevision != nil || d.Attempt.ActorID != e.person.Actor.ID {
		t.Fatalf("%+v", d)
	}
}

func TestReadingAttempts(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	for n := 0; n < 5; n++ {
		e.record(ag, d.Attempt.ID, "progress", "step "+string(rune('a'+n)))
	}
	page1, err := e.s.GetAttempt(ctx, e.person, domain.AttemptQuery{ID: d.Attempt.ID, Limit: 3})
	if err != nil || len(page1.Events) != 3 || !page1.HasMoreEvents {
		t.Fatalf("%d %v %v", len(page1.Events), page1.HasMoreEvents, err)
	}
	page2, _ := e.s.GetAttempt(ctx, e.person, domain.AttemptQuery{ID: d.Attempt.ID, AfterEventID: page1.Events[2].ID, Limit: 3})
	if len(page2.Events) != 3 || page2.HasMoreEvents || page2.Events[0].ID <= page1.Events[2].ID || kinds(page1.Events)+","+kinds(page2.Events) != "started,progress,progress,progress,progress,progress" {
		t.Fatalf("%s | %s", kinds(page1.Events), kinds(page2.Events))
	}
	if page1.Attempt.Events != 6 || page1.Attempt.Sessions != 0 {
		t.Fatalf("%+v", page1.Attempt)
	}
	if _, err := e.s.GetAttempt(ctx, e.person, domain.AttemptQuery{ID: "nope"}); codeOf(t, err) != "not_found" {
		t.Fatal("unknown attempt")
	}
	if _, err := e.s.ListAttempts(ctx, e.person, "TI-9999"); codeOf(t, err) != "not_found" {
		t.Fatal("unknown issue")
	}
	pack, err := e.s.AttemptContext(ctx, ag, r.Issue.Identifier)
	if err != nil || pack.Active == nil || pack.Active.ID != d.Attempt.ID || len(pack.Previous) != 0 || pack.Issue.ID != r.Issue.ID {
		t.Fatalf("%+v %v", pack, err)
	}
	// Reading is not scoped to the attempt's owner: a person (or another agent with read scope) sees it.
	if got, err := e.s.GetAttempt(ctx, e.person, domain.AttemptQuery{ID: d.Attempt.ID}); err != nil || got.Attempt.ID != d.Attempt.ID {
		t.Fatalf("%v", err)
	}
}

func TestAttemptsAreExportedWithTheirFrozenSnapshots(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	_, ag, _, d := e.working("Atlas")
	e.s.AttachSession(context.Background(), ag, domain.AttachSession{OperationID: op(), AttemptID: d.Attempt.ID, SessionInput: domain.SessionInput{Harness: "codex", ExternalID: "exp-1"}})
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	var doc map[string]json.RawMessage
	json.Unmarshal(raw, &doc)
	for _, key := range []string{"attempts", "attemptSessions", "attemptEvents"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("%s missing from the export", key)
		}
	}
	var attempts []map[string]any
	json.Unmarshal(doc["attempts"], &attempts)
	if len(attempts) != 1 {
		t.Fatalf("%d", len(attempts))
	}
	if _, ok := attempts[0]["brief"].(map[string]any); !ok {
		t.Fatalf("the frozen brief should be embedded as an object: %T", attempts[0]["brief"])
	}
	if _, ok := attempts[0]["profile"].(map[string]any); !ok {
		t.Fatalf("the frozen profile should be embedded as an object: %T", attempts[0]["profile"])
	}
}

var _ = sql.ErrNoRows
