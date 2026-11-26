package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

type fakeClock struct{ ms atomic.Int64 }

func (f *fakeClock) now() time.Time          { return time.UnixMilli(f.ms.Load()) }
func (f *fakeClock) advance(d time.Duration) { f.ms.Add(d.Milliseconds()) }
func newFakeClock() *fakeClock               { f := &fakeClock{}; f.ms.Store(1_800_000_000_000); return f }

type claimEnv struct {
	t      *testing.T
	s      *Service
	db     *sql.DB
	person domain.Context // the human who owns and plans the work
	a1, a2 domain.Context // two agents
	clock  *fakeClock
}

func newClaimEnv(t *testing.T) *claimEnv {
	s, c, db := setup(t)
	e := &claimEnv{t: t, s: s, db: db, person: c, clock: newFakeClock()}
	s.clock = e.clock.now
	e.a1 = addActor(t, db, c.WorkspaceID, "agent-1", "agent")
	e.a2 = addActor(t, db, c.WorkspaceID, "agent-2", "agent")
	return e
}

// ready creates an issue that is Ready for the given agent, at the given priority.
func (e *claimEnv) ready(title, priority string, executor domain.Context) domain.Issue {
	e.t.Helper()
	i := newIssue(e.t, e.s, e.person, title)
	i = mustPatch(e.t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome for " + title)
		u.Priority = sptr(priority)
		u.OwnerID = sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"It works"}
		u.ExecutorID = sptr(executor.Actor.ID)
		u.Context = sptr("ctx")
		u.ValidationPlan = sptr("run tests")
		u.ExecutionPolicy = sptr("review-gated")
	})
	out, err := e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *claimEnv) claim(who domain.Context, i domain.Issue, lease int) (domain.ClaimResult, error) {
	return e.s.Claim(context.Background(), who, domain.ClaimRequest{OperationID: op(), ID: i.ID, LeaseSeconds: lease})
}

func (e *claimEnv) mustClaim(who domain.Context, i domain.Issue) domain.ClaimResult {
	e.t.Helper()
	r, err := e.claim(who, i, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *claimEnv) beat(who domain.Context, r domain.ClaimResult) (domain.Claim, error) {
	return e.s.Heartbeat(context.Background(), who, domain.Heartbeat{ID: r.Issue.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation})
}

func (e *claimEnv) issue(id string) domain.Issue {
	e.t.Helper()
	i, err := e.s.Get(context.Background(), e.person, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return i
}

func (e *claimEnv) active(issueID string) int {
	e.t.Helper()
	return count(e.t, e.db, "SELECT count(*) FROM claim WHERE issue_id=? AND state='active'", issueID)
}

// Every issue is in_progress exactly when it has an active claim.
func (e *claimEnv) checkInvariant() {
	e.t.Helper()
	// An issue is in review exactly when it has one pending submission.
	if n := count(e.t, e.db, "SELECT count(*) FROM issue i WHERE i.status='in_review' AND (SELECT count(*) FROM submission s WHERE s.issue_id=i.id AND s.state='pending')<>1"); n != 0 {
		e.t.Fatalf("%d in_review issues without exactly one pending submission", n)
	}
	if n := count(e.t, e.db, "SELECT count(*) FROM submission s JOIN issue i ON i.id=s.issue_id WHERE s.state='pending' AND i.status<>'in_review'"); n != 0 {
		e.t.Fatalf("%d pending submissions on issues that are not in review", n)
	}
	if n := count(e.t, e.db, "SELECT count(*) FROM issue i WHERE i.status='in_progress' AND NOT EXISTS(SELECT 1 FROM claim c WHERE c.issue_id=i.id AND c.state='active')"); n != 0 {
		e.t.Fatalf("%d in_progress issues have no active claim", n)
	}
	if n := count(e.t, e.db, "SELECT count(*) FROM claim c JOIN issue i ON i.id=c.issue_id WHERE c.state='active' AND i.status<>'in_progress'"); n != 0 {
		e.t.Fatalf("%d active claims sit on issues that are not in progress", n)
	}
}

func TestClaimTakesReadyWorkAndRecordsIt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("Fix login", "high", e.a1)
	headBefore, _ := e.s.WaitChanges(ctx, e.person, 0, "", 0)

	r := e.mustClaim(e.a1, i)
	if r.Issue.Status != "in_progress" || r.Issue.Revision != i.Revision+1 || r.Claim.Generation != 1 || r.Claim.HolderID != "agent-1" || r.Claim.State != "active" || r.Claim.LeaseSeconds != 900 {
		t.Fatalf("%+v", r)
	}
	if got := e.issue(i.ID); got.Status != "in_progress" {
		t.Fatalf("%+v", got)
	}
	after, _ := e.s.WaitChanges(ctx, e.person, headBefore.Head, "", 0)
	if len(after.Changes) != 1 || after.Changes[0].ActorID != "agent-1" {
		t.Fatalf("the claim must appear in the change feed attributed to the claimant: %+v", after.Changes)
	}
	list, err := e.s.Claims(ctx, e.person, i.Identifier)
	if err != nil || len(list) != 1 || list[0].ID != r.Claim.ID {
		t.Fatalf("%+v %v", list, err)
	}
	exp, _ := time.Parse(stampLayout, r.Claim.ExpiresAt)
	if got := exp.Sub(e.clock.now()); got != 900*time.Second {
		t.Fatalf("lease length %v", got)
	}
	e.checkInvariant()
}

func TestClaimEligibility(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()

	draft := newIssue(t, e.s, e.person, "not ready")
	_, err := e.claim(e.a1, draft, 0)
	code(t, err, "invalid_state")

	mine := e.ready("assigned to agent-1", "high", e.a1)
	_, err = e.claim(e.a2, mine, 0)
	code(t, err, "permission_denied") // only the assigned executor
	_, err = e.claim(e.person, mine, 0)
	code(t, err, "permission_denied") // a person takes over by reassigning, not by claiming

	// Blocked work cannot be claimed; the refusal names the blocker.
	blocker := newIssue(t, e.s, e.person, "blocker")
	if _, err = e.s.Link(ctx, e.person, domain.Link{OperationID: op(), FromID: blocker.ID, ToID: mine.ID, Kind: "blocks"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.claim(e.a1, e.issue(mine.ID), 0)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "blocked" {
		t.Fatalf("%v", err)
	}
	if d, _ := de.Details.(map[string]any); d == nil || fmt.Sprint(d["blockedBy"]) != "["+blocker.Identifier+"]" {
		t.Fatalf("details: %#v", de.Details)
	}
	// Resolving the blocker (canceling it) frees the work.
	if _, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: blocker.ID, ExpectedRevision: e.issue(blocker.ID).Revision, To: "canceled"}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.claim(e.a1, e.issue(mine.ID), 0); err != nil {
		t.Fatal(err)
	}

	// A container is not executable: a Ready story that later gained a child.
	story := e.ready("story", "low", e.a1)
	child := newIssue(t, e.s, e.person, "child")
	mustPatch(t, e.s, e.person, child, func(u *domain.Update) { u.ParentID = sptr(story.ID) })
	_, err = e.claim(e.a1, e.issue(story.ID), 0)
	code(t, err, "not_executable")

	// Readiness is revalidated at claim time, not trusted from when it became Ready.
	stale := e.ready("edited behind the scenes", "low", e.a1)
	if _, err = e.db.Exec("UPDATE issue SET acceptance='[]' WHERE id=?", stale.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.claim(e.a1, e.issue(stale.ID), 0)
	if r := details(t, err); missing(r) != "acceptance" {
		t.Fatalf("missing=%s", missing(r))
	}

	// A claim based on a stale view fails; a bad lease is refused.
	fresh := e.ready("fresh", "low", e.a1)
	_, err = e.s.Claim(ctx, e.a1, domain.ClaimRequest{OperationID: op(), ID: fresh.ID, ExpectedRevision: fresh.Revision - 1})
	code(t, err, "revision_conflict")
	for _, lease := range []int{5, 29, 3601} {
		_, err = e.claim(e.a1, fresh, lease)
		code(t, err, "validation_failed")
	}
	if got := e.issue(fresh.ID); got.Status != "ready" || e.active(fresh.ID) != 0 {
		t.Fatal("a refused claim changed the issue")
	}
	e.checkInvariant()
}

func TestRacingClaimsHaveExactlyOneWinner(t *testing.T) {
	e := newClaimEnv(t)
	i := e.ready("contended", "urgent", e.a1)

	// Distinct operations from the same identity (two workers launched by one agent).
	var wg sync.WaitGroup
	results := make(chan error, 30)
	for n := 0; n < 30; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.claim(e.a1, i, 0)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	won, held := 0, 0
	for err := range results {
		var de *domain.Error
		switch {
		case err == nil:
			won++
		case errors.As(err, &de) && de.Code == "claim_held":
			held++
			if d, ok := de.Details.(map[string]any); !ok || d["holderId"] != "agent-1" || d["expiresAt"] == "" {
				t.Fatalf("a refused claim must say who holds it and until when: %#v", de.Details)
			}
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if won != 1 || held != 29 || e.active(i.ID) != 1 {
		t.Fatalf("won=%d held=%d active=%d", won, held, e.active(i.ID))
	}
	if g := count(t, e.db, "SELECT claim_generation FROM issue WHERE id=?", i.ID); g != 1 {
		t.Fatalf("generation %d: losers must not consume a fencing token", g)
	}

	// The same operation sent many times at once (a retrying client) is one claim.
	j := e.ready("retried", "urgent", e.a1)
	in := domain.ClaimRequest{OperationID: "retry-claim-0001", ID: j.ID}
	ids := make(chan string, 20)
	var wg2 sync.WaitGroup
	for n := 0; n < 20; n++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			r, err := e.s.Claim(context.Background(), e.a1, in)
			if err != nil {
				ids <- "error: " + err.Error()
				return
			}
			ids <- r.Claim.ID
		}()
	}
	wg2.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 || e.active(j.ID) != 1 || count(t, e.db, "SELECT count(*) FROM claim WHERE issue_id=?", j.ID) != 1 {
		t.Fatalf("retries must collapse to one claim: %v", seen)
	}
	e.checkInvariant()
}

func TestLostResponseRetryAndOperationReuse(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("retry me", "high", e.a1)
	other := e.ready("someone else's op id", "high", e.a1)

	in := domain.ClaimRequest{OperationID: "claim-op-00001", ID: i.ID}
	first, err := e.s.Claim(ctx, e.a1, in)
	if err != nil {
		t.Fatal(err)
	}
	// The worker never saw the response and retries: it gets the same claim and token.
	again, err := e.s.Claim(ctx, e.a1, in)
	if err != nil || again.Claim.ID != first.Claim.ID || again.Claim.Generation != first.Claim.Generation {
		t.Fatalf("%+v %v", again, err)
	}
	// Even after the lease later lapses the receipt replays what happened; using the stale
	// token is what fails, not the retry.
	e.clock.advance(2 * time.Hour)
	e.s.ExpireClaims(ctx)
	replay, err := e.s.Claim(ctx, e.a1, in)
	if err != nil || replay.Claim.ID != first.Claim.ID {
		t.Fatalf("%+v %v", replay, err)
	}
	_, err = e.beat(e.a1, replay)
	code(t, err, "stale_claim")
	// The same operation ID with different input is refused outright.
	_, err = e.s.Claim(ctx, e.a1, domain.ClaimRequest{OperationID: "claim-op-00001", ID: other.ID})
	code(t, err, "operation_conflict")
	if e.active(other.ID) != 0 {
		t.Fatal("a refused request took a claim")
	}
	// Operation IDs belong to the actor: another identity can use the same string.
	if _, err = e.s.Claim(ctx, e.a2, domain.ClaimRequest{OperationID: "claim-op-00001", ID: other.ID}); err == nil {
		t.Fatal("agent-2 is not the executor and must not be able to claim")
	}
}

func TestStaleHolderCannotMutateANewerClaim(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("fenced", "high", e.a1)
	old := e.mustClaim(e.a1, i)

	// The worker stalls; its lease lapses; the work is claimed again by the same identity.
	e.clock.advance(901 * time.Second)
	fresh, err := e.claim(e.a1, i, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Claim.Generation != 2 || fresh.Claim.ID == old.Claim.ID {
		t.Fatalf("%+v", fresh.Claim)
	}
	// The stalled worker wakes up and tries everything with its old token.
	_, err = e.beat(e.a1, old)
	code(t, err, "stale_claim")
	_, err = e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: i.ID, ClaimID: old.Claim.ID, Generation: old.Claim.Generation})
	code(t, err, "stale_claim")
	_, err = e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: i.ID, ClaimID: old.Claim.ID, Generation: fresh.Claim.Generation}) // right generation, wrong claim
	code(t, err, "stale_claim")
	_, err = e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: i.ID, ClaimID: fresh.Claim.ID, Generation: old.Claim.Generation}) // right claim, old generation
	code(t, err, "stale_claim")
	if e.active(i.ID) != 1 || e.issue(i.ID).Status != "in_progress" {
		t.Fatal("a stale holder disturbed the newer claim")
	}
	// A valid token in the wrong hands is refused too.
	_, err = e.s.Heartbeat(ctx, e.a2, domain.Heartbeat{ID: i.ID, ClaimID: fresh.Claim.ID, Generation: fresh.Claim.Generation})
	code(t, err, "permission_denied")
	// The current holder is unaffected.
	if _, err = e.beat(e.a1, fresh); err != nil {
		t.Fatal(err)
	}
	// Presenting another issue's claim is refused.
	other := e.ready("other", "high", e.a1)
	_, err = e.s.Heartbeat(ctx, e.a1, domain.Heartbeat{ID: other.ID, ClaimID: fresh.Claim.ID, Generation: fresh.Claim.Generation})
	code(t, err, "stale_claim")
	// RequireClaim is the check later fenced mutations (progress, handoff, evidence) use.
	func() {
		tx, _ := e.db.BeginTx(ctx, nil) // the pool has one connection: release it before querying again
		defer tx.Rollback()
		if err = e.s.RequireClaim(ctx, tx, e.a1, i.ID, fresh.Claim.ID, fresh.Claim.Generation); err != nil {
			t.Fatal(err)
		}
		code(t, e.s.RequireClaim(ctx, tx, e.a1, i.ID, old.Claim.ID, old.Claim.Generation), "stale_claim")
	}()
	e.checkInvariant()
}

func TestLeaseHeartbeatAndExpiry(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("leased", "high", e.a1)
	r, err := e.claim(e.a1, i, 60)
	if err != nil || r.Claim.LeaseSeconds != 60 {
		t.Fatalf("%+v %v", r, err)
	}
	revision := e.issue(i.ID).Revision
	histBefore := count(t, e.db, "SELECT count(*) FROM history WHERE issue_id=?", i.ID)
	receipts := count(t, e.db, "SELECT count(*) FROM receipt")

	// Heartbeats keep it alive, extend from now, and keep the token.
	for n := 0; n < 5; n++ {
		e.clock.advance(50 * time.Second)
		hb, err := e.beat(e.a1, r)
		if err != nil || hb.Generation != r.Claim.Generation || hb.ID != r.Claim.ID {
			t.Fatalf("%+v %v", hb, err)
		}
		exp, _ := time.Parse(stampLayout, hb.ExpiresAt)
		if exp.Sub(e.clock.now()) != 60*time.Second {
			t.Fatalf("lease not extended from now: %v", exp.Sub(e.clock.now()))
		}
	}
	// A heartbeat is not an issue change: no revision, no history row, no receipt.
	if e.issue(i.ID).Revision != revision || count(t, e.db, "SELECT count(*) FROM history WHERE issue_id=?", i.ID) != histBefore || count(t, e.db, "SELECT count(*) FROM receipt") != receipts {
		t.Fatal("heartbeats must not write issue history")
	}
	// It can also change the lease length.
	hb, err := e.s.Heartbeat(ctx, e.a1, domain.Heartbeat{ID: i.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation, LeaseSeconds: 120})
	if err != nil || hb.LeaseSeconds != 120 {
		t.Fatalf("%+v %v", hb, err)
	}
	_, err = e.s.Heartbeat(ctx, e.a1, domain.Heartbeat{ID: i.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation, LeaseSeconds: 7})
	code(t, err, "validation_failed")

	// Past expiry but before the sweep: refused, with no side effect from the refusal.
	e.clock.advance(121 * time.Second)
	_, err = e.beat(e.a1, r)
	code(t, err, "claim_expired")
	if e.active(i.ID) != 1 {
		t.Fatal("a refused heartbeat must not end the claim")
	}
	// The sweep then recovers the work.
	n, err := e.s.ExpireClaims(ctx)
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	got := e.issue(i.ID)
	if got.Status != "ready" || e.active(i.ID) != 0 {
		t.Fatalf("%+v", got)
	}
	var state, reason string
	e.db.QueryRow("SELECT state,end_reason FROM claim WHERE id=?", r.Claim.ID).Scan(&state, &reason)
	if state != "expired" || reason == "" {
		t.Fatalf("%s %q", state, reason)
	}
	// Attributed to the system, not to the worker that went quiet.
	var kind string
	e.db.QueryRow("SELECT a.kind FROM history h JOIN actor a ON a.id=h.actor_id WHERE h.issue_id=? AND h.revision=?", i.ID, got.Revision).Scan(&kind)
	if kind != "system" {
		t.Fatalf("expiry attributed to %q", kind)
	}
	if n, _ = e.s.ExpireClaims(ctx); n != 0 {
		t.Fatal("expiry is not repeatable")
	}
	e.checkInvariant()
}

func TestExpiryDemotesWorkThatNoLongerQualifies(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("edited while running", "high", e.a1)
	e.mustClaim(e.a1, i)
	// In-progress work may be edited (only Ready work is guarded). Removing the validation
	// plan means it no longer meets the Ready requirements.
	cur := e.issue(i.ID)
	mustPatch(t, e.s, e.person, cur, func(u *domain.Update) { u.ValidationPlan = sptr("") })
	e.clock.advance(time.Hour)
	if n, _ := e.s.ExpireClaims(ctx); n != 1 {
		t.Fatal("not expired")
	}
	if got := e.issue(i.ID); got.Status != "triage" {
		t.Fatalf("work that no longer qualifies must not return to Ready: %s", got.Status)
	}
	e.checkInvariant()
}

func TestRestartRecoversLapsedClaims(t *testing.T) {
	e := newClaimEnv(t)
	i := e.ready("survives restart", "high", e.a1)
	r := e.mustClaim(e.a1, i)
	// "Restart": a fresh service over the same database, later in time.
	restarted := New(e.db)
	restarted.clock = func() time.Time { return e.clock.now().Add(2 * time.Hour) }
	restarted.dataDir = e.s.dataDir
	if n, err := restarted.ExpireClaims(context.Background()); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if got, _ := restarted.Get(context.Background(), e.person, i.ID); got.Status != "ready" {
		t.Fatal(got.Status)
	}
	// And before the lapse the claim is simply still there.
	j := e.ready("still held after restart", "high", e.a1)
	e.mustClaim(e.a1, j)
	again := New(e.db)
	again.clock = e.clock.now
	if n, _ := again.ExpireClaims(context.Background()); n != 0 {
		t.Fatal("a live claim was expired by a restart")
	}
	_ = r
}

func TestRelease(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	i := e.ready("release me", "high", e.a1)
	r := e.mustClaim(e.a1, i)

	out, err := e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation, Reason: "blocked on credentials"})
	if err != nil || out.Status != "ready" {
		t.Fatalf("%+v %v", out, err)
	}
	var state, reason string
	e.db.QueryRow("SELECT state,end_reason FROM claim WHERE id=?", r.Claim.ID).Scan(&state, &reason)
	if state != "released" || reason != "blocked on credentials" {
		t.Fatalf("%s %q", state, reason)
	}
	_, err = e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r.Claim.ID, Generation: r.Claim.Generation})
	code(t, err, "stale_claim") // already ended

	// A person can free a claim whose worker died; an agent cannot free another's.
	r2 := e.mustClaim(e.a1, i)
	_, err = e.s.Release(ctx, e.a2, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, Force: true})
	code(t, err, "permission_denied")
	_, err = e.s.Release(ctx, e.person, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation})
	code(t, err, "permission_denied") // without force even a person needs to be the holder
	freed, err := e.s.Release(ctx, e.person, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, Force: true})
	if err != nil || freed.Status != "ready" {
		t.Fatalf("%+v %v", freed, err)
	}
	e.db.QueryRow("SELECT end_reason FROM claim WHERE id=?", r2.Claim.ID).Scan(&reason)
	if !strings.Contains(reason, "person") {
		t.Fatalf("a forced release must say so: %q", reason)
	}
	// Forcing with a stale claim id must not end the newer claim.
	r3 := e.mustClaim(e.a1, i)
	_, err = e.s.Release(ctx, e.person, domain.Release{OperationID: op(), ID: i.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, Force: true})
	code(t, err, "stale_claim")
	if e.active(i.ID) != 1 {
		t.Fatal("a stale forced release ended the newer claim")
	}
	_ = r3
	e.checkInvariant()
}

func TestReassignmentAndCancellationEndTheClaim(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()

	// Reassigned to another agent that has a complete brief: back to Ready, old holder fenced out.
	i := e.ready("reassigned", "high", e.a1)
	r := e.mustClaim(e.a1, i)
	cur := e.issue(i.ID)
	moved := mustPatch(t, e.s, e.person, cur, func(u *domain.Update) { u.ExecutorID = sptr("agent-2") })
	if moved.Status != "ready" || e.active(i.ID) != 0 {
		t.Fatalf("%+v", moved)
	}
	var state string
	e.db.QueryRow("SELECT state FROM claim WHERE id=?", r.Claim.ID).Scan(&state)
	if state != "superseded" {
		t.Fatal(state)
	}
	_, err := e.beat(e.a1, r)
	code(t, err, "stale_claim")
	if _, err = e.claim(e.a1, moved, 0); err == nil {
		t.Fatal("the previous executor re-claimed work it no longer owns")
	}
	if _, err = e.claim(e.a2, moved, 0); err != nil {
		t.Fatal(err)
	}

	// Reassigned to a person who has no estimate: it cannot be Ready for them, so it goes to Triage.
	j := e.ready("to a person", "high", e.a1)
	e.mustClaim(e.a1, j)
	toPerson := mustPatch(t, e.s, e.person, e.issue(j.ID), func(u *domain.Update) { u.ExecutorID = sptr(e.person.Actor.ID) })
	if toPerson.Status != "triage" || e.active(j.ID) != 0 {
		t.Fatalf("%+v", toPerson)
	}

	// A person cancels running work: the claim ends with it.
	k := e.ready("canceled mid-run", "high", e.a1)
	rk := e.mustClaim(e.a1, k)
	if _, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: k.ID, ExpectedRevision: e.issue(k.ID).Revision, To: "canceled"}); err != nil {
		t.Fatal(err)
	}
	if e.active(k.ID) != 0 || e.issue(k.ID).Status != "canceled" {
		t.Fatal("cancel left a live claim behind")
	}
	_, err = e.beat(e.a1, rk)
	code(t, err, "stale_claim")
	// An agent may not pull running work out from under a holder.
	l := e.ready("agent cannot yank", "high", e.a1)
	e.mustClaim(e.a1, l)
	_, err = e.s.Transition(ctx, e.a2, domain.Transition{OperationID: op(), ID: l.ID, ExpectedRevision: e.issue(l.ID).Revision, To: "ready"})
	code(t, err, "permission_denied")
	// ...and an ordinary edit that changes nothing about the executor leaves the claim alone.
	mustPatch(t, e.s, e.person, e.issue(l.ID), func(u *domain.Update) { u.Context = sptr("more context") })
	if e.active(l.ID) != 1 || e.issue(l.ID).Status != "in_progress" {
		t.Fatal("an unrelated edit disturbed the claim")
	}
	e.checkInvariant()
}

func TestClaimNextRespectsPriorityRankAndEligibility(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	low := e.ready("low", "low", e.a1)
	highB := e.ready("high B", "high", e.a1)
	highA := e.ready("high A", "high", e.a1)
	urgentOther := e.ready("urgent but agent-2's", "urgent", e.a2)
	_ = urgentOther
	// Manual rank decides inside a priority group: put "high A" first.
	if _, err := e.s.Reorder(ctx, e.person, domain.Reorder{OperationID: op(), ID: highA.ID, ExpectedRevision: e.issue(highA.ID).Revision, Top: true}); err != nil {
		t.Fatal(err)
	}
	// A blocked high-priority issue is skipped, not claimed.
	blocked := e.ready("urgent and blocked", "urgent", e.a1)
	blocker := newIssue(t, e.s, e.person, "blocker")
	if _, err := e.s.Link(ctx, e.person, domain.Link{OperationID: op(), FromID: blocker.ID, ToID: blocked.ID, Kind: "blocks"}); err != nil {
		t.Fatal(err)
	}
	next := func() (domain.ClaimResult, error) {
		return e.s.ClaimNext(ctx, e.a1, domain.ClaimNext{OperationID: op()})
	}
	order := []string{}
	for n := 0; n < 3; n++ {
		r, err := next()
		if err != nil {
			t.Fatal(err)
		}
		order = append(order, r.Issue.Title)
	}
	if strings.Join(order, "|") != "high A|high B|low" {
		t.Fatalf("claim order: %v (the blocked urgent issue and another agent's work must be skipped)", order)
	}
	_, err := next()
	code(t, err, "no_eligible_work")
	_ = low
	_ = highB
	// A retried claim_next returns the same claim instead of taking another issue.
	e2 := newClaimEnv(t)
	e2.ready("only one", "high", e2.a1)
	e2.ready("a second", "high", e2.a1)
	in := domain.ClaimNext{OperationID: "claim-next-0001"}
	a, err := e2.s.ClaimNext(ctx, e2.a1, in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e2.s.ClaimNext(ctx, e2.a1, in)
	if err != nil || a.Claim.ID != b.Claim.ID || count(t, e2.db, "SELECT count(*) FROM claim WHERE state='active'") != 1 {
		t.Fatalf("%+v %v", b, err)
	}
	e.checkInvariant()
}

func TestOnlyActiveClaimsHaveTheInvariantAfterAMixedWorkload(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	var issues []domain.Issue
	for n := 0; n < 8; n++ {
		issues = append(issues, e.ready(fmt.Sprintf("work %d", n), "medium", e.a1))
	}
	var claims []domain.ClaimResult
	for _, i := range issues[:6] {
		claims = append(claims, e.mustClaim(e.a1, i))
	}
	e.s.Release(ctx, e.a1, domain.Release{OperationID: op(), ID: issues[0].ID, ClaimID: claims[0].Claim.ID, Generation: claims[0].Claim.Generation})
	e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: issues[1].ID, ExpectedRevision: e.issue(issues[1].ID).Revision, To: "triage"})
	mustPatch(t, e.s, e.person, e.issue(issues[2].ID), func(u *domain.Update) { u.ExecutorID = sptr("agent-2") })
	e.clock.advance(20 * time.Minute)
	e.s.ExpireClaims(ctx)
	e.mustClaim(e.a1, issues[6])
	e.checkInvariant()
	if n := count(t, e.db, "SELECT count(*) FROM claim WHERE state='active'"); n != 1 {
		t.Fatalf("expected one live claim, got %d", n)
	}
}

func TestStampsSortChronologically(t *testing.T) {
	base := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	times := []time.Time{base, base.Add(1), base.Add(1000), base.Add(500 * time.Millisecond), base.Add(500*time.Millisecond + 1), base.Add(time.Second)}
	for a := range times {
		for b := range times {
			if (times[a].Before(times[b])) != (stamp(times[a]) < stamp(times[b])) {
				t.Fatalf("%s vs %s", stamp(times[a]), stamp(times[b]))
			}
		}
	}
	// time.RFC3339Nano would have mis-ordered whole seconds against fractions.
	if base.Format(time.RFC3339Nano) < base.Add(1).Format(time.RFC3339Nano) {
		t.Skip("platform formatting happens to sort correctly")
	}
}
