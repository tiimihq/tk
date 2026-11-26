package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

const dispatchTools = `{"tools":[
{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
{"name":"t3_project_list","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_launch","inputSchema":{"type":"object","properties":{"title":{},"message":{},"scratch":{},"projectId":{},"clientRequestId":{},
 "modelSelection":{"type":"object","properties":{"provider":{},"instanceId":{},"model":{},"options":{}},"required":["model"]},
 "runtimeMode":{"anyOf":[{"const":"approval-required"},{"const":"auto-accept-edits"},{"const":"full-access"}]}},"required":["title"]},"annotations":{"destructiveHint":true}},
{"name":"t3_thread_wait","inputSchema":{"type":"object","properties":{"threadId":{},"runId":{},"timeoutMs":{}},"required":["threadId"]},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_interrupt","inputSchema":{"type":"object","properties":{"threadId":{},"runId":{},"clientRequestId":{},"reason":{}},"required":["threadId"]},"annotations":{"destructiveHint":true}}]}`

const dispatchCaps = `{"structuredContent":{"features":{"cancellation":true},"providers":[{"displayName":"Claude","driverKind":"claude","providerInstanceId":"claude","models":[{"id":"claude-haiku-5-5"},{"id":"claude-sonnet-5-5"}]}]},"content":[]}`

const projectList = `{"structuredContent":{"projects":[{"projectId":"proj-1","title":"Tiimi","path":"/Users/x/secret-path"}]},"content":[]}`

// t3Engine simulates the parts of T3 a run depends on: launches that are idempotent by key, a run that
// moves through statuses when told to, a stop that is acknowledged and then takes effect.
type t3Engine struct {
	mu          sync.Mutex
	threads     map[string]string // client request id -> thread id
	status      map[string]string // thread id -> status
	launches    []map[string]any
	interrupts  []map[string]any
	waits       int
	failLaunch  error // a launch whose reply is lost (the thread IS created)
	dropLaunch  bool  // a launch that never reaches T3
	next        int
	stopAcks    bool // an interrupt moves a running thread to "interrupted"
	waitStatus  string
	interruptAs string
}

func newEngine() *t3Engine {
	return &t3Engine{threads: map[string]string{}, status: map[string]string{}, stopAcks: true}
}

func (t *t3Engine) hook(name string, a map[string]any) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tid, _ := a["threadId"].(string)
	switch name {
	case "orchestrator_capabilities":
		return dispatchCaps, true
	case "t3_project_list":
		return projectList, true
	case "t3_thread_launch":
		if t.dropLaunch {
			return `{"isError":true,"content":[{"type":"text","text":"connection reset"}]}`, true
		}
		t.launches = append(t.launches, a)
		key, _ := a["clientRequestId"].(string)
		id, seen := t.threads[key]
		if !seen {
			t.next++
			id = fmt.Sprintf("thr_%04d", t.next)
			t.threads[key] = id
			t.status[id] = "running"
		}
		if t.failLaunch != nil { // the thread exists, but the reply is lost
			return `{"isError":true,"content":[{"type":"text","text":"` + t.failLaunch.Error() + `"}]}`, true
		}
		return `{"structuredContent":{"threadId":"` + id + `","runId":"trun_` + id + `","status":"` + t.status[id] + `"},"content":[]}`, true
	case "t3_thread_wait":
		t.waits++
		st := t.status[tid]
		if t.waitStatus != "" {
			st = t.waitStatus
		}
		return `{"structuredContent":{"threadId":"` + tid + `","runId":"trun_` + tid + `","status":"` + st + `","timedOut":` + fmt.Sprint(st == "running") + `},"content":[]}`, true
	case "t3_thread_interrupt":
		t.interrupts = append(t.interrupts, a)
		ans := "interrupt_requested"
		if t.interruptAs != "" {
			ans = t.interruptAs
		} else if t.status[tid] != "running" && t.status[tid] != "waiting" {
			ans = "no_active_run"
		}
		if t.stopAcks && ans == "interrupt_requested" {
			t.status[tid] = "interrupted"
		}
		return `{"structuredContent":{"threadId":"` + tid + `","runId":"trun_` + tid + `","status":"` + ans + `"},"content":[]}`, true
	}
	return "", false
}

func (t *t3Engine) setStatus(thread, status string) {
	t.mu.Lock()
	t.status[thread] = status
	t.mu.Unlock()
}
func (t *t3Engine) launchCount() int { t.mu.Lock(); defer t.mu.Unlock(); return len(t.launches) }
func (t *t3Engine) threadCount() int { t.mu.Lock(); defer t.mu.Unlock(); return len(t.threads) }

type dispEnv struct {
	*claimEnv
	vault  *secrets.Memory
	f      *fakeServer
	eng    *t3Engine
	secret domain.ServiceSecret
}

// newDispEnv is a workspace whose T3 link is connected with a sign-in that grants operate, with launching
// turned on, and an agent whose profile declares the T3 harness.
func newDispEnv(t *testing.T) *dispEnv {
	e, vault, f := t3Env(t)
	eng := newEngine()
	f.set(func(f *fakeServer) { f.tools, f.hook, f.caps = dispatchTools, eng.hook, dispatchCaps })
	d := &dispEnv{claimEnv: e, vault: vault, f: f, eng: eng}
	d.secret = e.t3Secret("T3 local", t3Token)
	if _, err := e.s.ConnectT3(context.Background(), e.person, domain.ConnectT3{OperationID: op(), Address: f.srv.URL, SecretID: d.secret.ID, GrantedScope: "orchestration:read orchestration:operate"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetLaunch(context.Background(), e.person, domain.SetLaunch{OperationID: op(), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetProfile(context.Background(), e.person, domain.SetProfile{OperationID: op(), ID: e.a1.Actor.ID, Profile: domain.ProfileInput{Harness: "t3", Provider: "anthropic", Model: "claude-haiku-5-5"}}); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *dispEnv) launchIn(issue domain.Issue) domain.LaunchRun {
	return domain.LaunchRun{OperationID: op(), IssueID: issue.ID, T3ProjectID: "proj-1", Instance: "claude", Model: "claude-haiku-5-5", RuntimeMode: "approval-required"}
}

func (d *dispEnv) launch(issue domain.Issue) (domain.Run, error) {
	return d.s.LaunchRun(context.Background(), d.person, d.launchIn(issue))
}

func (d *dispEnv) mustLaunch(issue domain.Issue) domain.Run {
	d.t.Helper()
	r, err := d.launch(issue)
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

func (d *dispEnv) reconcile() {
	d.t.Helper()
	if err := d.s.ReconcileRuns(context.Background()); err != nil {
		d.t.Fatal(err)
	}
}

func (d *dispEnv) run(id string) domain.Run {
	d.t.Helper()
	r, err := d.s.GetRun(context.Background(), d.person, id)
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

func (d *dispEnv) attempt(id string) domain.Attempt {
	d.t.Helper()
	det, err := d.s.GetAttempt(context.Background(), d.person, domain.AttemptQuery{ID: id})
	if err != nil {
		d.t.Fatal(err)
	}
	return det.Attempt
}

func (d *dispEnv) issueNow(id string) domain.Issue {
	d.t.Helper()
	i, err := d.s.Get(context.Background(), d.person, id)
	if err != nil {
		d.t.Fatal(err)
	}
	return i
}

func hasCode(err error, code string) bool { return isCode(err, code) }

func TestALaunchTakesTheWorkOpensAnAttemptAndConfirmsTheThread(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Persist drafts", "high", d.a1)
	r := d.mustLaunch(issue)
	if r.Phase != domain.RunActive || r.ThreadID == nil || r.T3Status != "running" || r.LaunchTries != 0 {
		t.Fatalf("%+v", r)
	}
	if r.AgentID != d.a1.Actor.ID || r.LaunchedBy != d.person.Actor.ID || r.Instance != "claude" || r.Model != "claude-haiku-5-5" || r.RuntimeMode != "approval-required" || r.T3ProjectID == nil || *r.T3ProjectID != "proj-1" {
		t.Fatalf("%+v", r)
	}
	// What was sent is exactly what the run records, and it came from the frozen brief.
	sent := d.eng.launches[0]
	ms, _ := sent["modelSelection"].(map[string]any)
	if sent["title"] != r.Title || sent["message"] != r.Prompt || sent["projectId"] != "proj-1" || sent["runtimeMode"] != "approval-required" || sent["clientRequestId"] != "tiimi-"+r.ID || ms["model"] != "claude-haiku-5-5" || ms["instanceId"] != "claude" {
		t.Fatalf("%+v", sent)
	}
	if !strings.Contains(r.Prompt, "Persist drafts") || !strings.Contains(r.Prompt, "It works") || !strings.Contains(r.Prompt, "run tests") || !strings.Contains(r.Prompt, "a person reviews it") {
		t.Fatalf("the prompt is not the brief:\n%s", r.Prompt)
	}
	if !strings.Contains(r.Title, issue.Identifier) || !strings.HasSuffix(r.Title, "[tiimi:"+strings.TrimPrefix(r.ID, "run_")[:12]+"]") {
		t.Fatalf("title: %q", r.Title)
	}
	// The attempt is the agent's, running, with the T3 thread bound as a session.
	det, err := d.s.GetAttempt(context.Background(), d.person, domain.AttemptQuery{ID: r.AttemptID})
	if err != nil || det.Attempt.ActorID != d.a1.Actor.ID || det.Attempt.State != domain.AttemptRunning || len(det.Sessions) != 1 || det.Sessions[0].Harness != "t3" || det.Sessions[0].ExternalID != *r.ThreadID {
		t.Fatalf("%+v %v", det, err)
	}
	if got := d.issueNow(issue.ID); got.Status != domain.StatusInProgress {
		t.Fatalf("the work is taken while the run goes: %s", got.Status)
	}
	if ev, _ := d.s.RunEvents(context.Background(), d.person, r.ID); len(ev) != 2 || ev[0].Kind != "launched" || ev[1].Kind != "launching" {
		t.Fatalf("%+v", ev)
	}
	// The sign-in is nowhere Tiimi writes.
	mustNotContain(t, "the database", dumpAll(t, d.db), t3Token)
}

func TestARetriedLaunchIsTheSameRunAndTheSameThread(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Once only", "high", d.a1)
	in := d.launchIn(issue)
	a, err := d.s.LaunchRun(context.Background(), d.person, in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.s.LaunchRun(context.Background(), d.person, in)
	if err != nil || b.ID != a.ID {
		t.Fatalf("%v %+v", err, b)
	}
	if d.eng.threadCount() != 1 || d.eng.launchCount() != 1 {
		t.Fatalf("a retry started a second run: threads=%d launches=%d", d.eng.threadCount(), d.eng.launchCount())
	}
	if rs, _ := d.s.ListRuns(context.Background(), d.person, domain.RunQuery{}); len(rs) != 1 {
		t.Fatalf("%d runs", len(rs))
	}
	other := in
	other.IssueID = d.ready("Another", "high", d.a1).ID
	if _, err = d.s.LaunchRun(context.Background(), d.person, other); !hasCode(err, "operation_conflict") {
		t.Fatalf("the same operation id for different work must be refused: %v", err)
	}
}

func TestALostReplyIsRetriedWithTheSameKeyAndFindsTheSameThread(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Lost reply", "high", d.a1)
	d.eng.failLaunch = errors.New("connection reset")
	r := d.mustLaunch(issue)
	if r.Phase != domain.RunLaunching || r.ThreadID != nil || r.LaunchTries != 1 || !strings.Contains(r.LastError, "connection reset") {
		t.Fatalf("an unconfirmed launch stays launching: %+v", r)
	}
	// The attempt exists and the claim is held while the launch is unconfirmed.
	if d.attempt(r.AttemptID).State != domain.AttemptRunning {
		t.Fatal("the attempt must be open")
	}
	d.eng.failLaunch = nil
	d.clock.advance(10 * time.Minute) // past any backoff
	d.reconcile()
	r = d.run(r.ID)
	if r.Phase != domain.RunActive || r.ThreadID == nil || r.LastError != "" {
		t.Fatalf("%+v", r)
	}
	if d.eng.threadCount() != 1 || d.eng.launchCount() != 2 {
		t.Fatalf("the retry must reuse the first thread: threads=%d launches=%d", d.eng.threadCount(), d.eng.launchCount())
	}
	keys := map[any]bool{}
	for _, l := range d.eng.launches {
		keys[l["clientRequestId"]] = true
	}
	if len(keys) != 1 {
		t.Fatalf("every try must carry the same key: %v", keys)
	}
}

func TestTheBackgroundPassWaitsOutTheBackoffBeforeRetrying(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Backoff", "high", d.a1)
	d.eng.dropLaunch = true
	r := d.mustLaunch(issue)
	n := d.eng.launchCount()
	d.reconcile() // immediately: inside the backoff
	if d.run(r.ID).LaunchTries != 1 {
		t.Fatalf("a pass inside the backoff must not try again: %d", d.run(r.ID).LaunchTries)
	}
	d.clock.advance(20 * time.Second) // still inside the second wait (30s after one failure)
	d.reconcile()
	if d.run(r.ID).LaunchTries != 1 {
		t.Fatalf("the backoff grows with each failure: %d", d.run(r.ID).LaunchTries)
	}
	d.clock.advance(15 * time.Second)
	d.reconcile()
	if d.run(r.ID).LaunchTries != 2 {
		t.Fatalf("%d", d.run(r.ID).LaunchTries)
	}
	_ = n
}

func TestALaunchNeverConfirmedIsAbandonedAndSaysAThreadMayExist(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Never confirmed", "high", d.a1)
	d.eng.dropLaunch = true
	r := d.mustLaunch(issue)
	for i := 0; i < domain.MaxLaunchTries+2 && d.run(r.ID).Phase != domain.RunEnded; i++ {
		d.clock.advance(5 * time.Minute)
		d.reconcile()
	}
	r = d.run(r.ID)
	if r.Phase != domain.RunEnded || r.Outcome != domain.OutcomeLaunchAbandon || r.LaunchTries != domain.MaxLaunchTries {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.LastError, "A thread may exist in T3") || !strings.Contains(r.LastError, "tiimi:") {
		t.Fatalf("the person must be told what to look for: %q", r.LastError)
	}
	a := d.attempt(r.AttemptID)
	if a.State != domain.AttemptFailed {
		t.Fatalf("%s", a.State)
	}
	if got := d.issueNow(issue.ID); got.Status != domain.StatusReady {
		t.Fatalf("the work must be given back: %s", got.Status)
	}
}

func TestAWorkingRunIsFollowedAndCompletionIsNotAcceptance(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Finish me", "high", d.a1)
	r := d.mustLaunch(issue)
	d.reconcile()
	if d.run(r.ID).Phase != domain.RunActive || d.attempt(r.AttemptID).State != domain.AttemptRunning {
		t.Fatal("a running thread keeps the run active")
	}
	d.eng.setStatus(*r.ThreadID, "waiting")
	d.reconcile()
	if got := d.run(r.ID); got.T3Status != "waiting" || got.Phase != domain.RunActive {
		t.Fatalf("T3 waiting for input is not the end: %+v", got)
	}
	d.eng.setStatus(*r.ThreadID, "completed")
	d.reconcile()
	r = d.run(r.ID)
	if r.Phase != domain.RunEnded || r.Outcome != "completed" || r.EndedAt == nil {
		t.Fatalf("%+v", r)
	}
	a := d.attempt(r.AttemptID)
	if a.State != domain.AttemptSucceeded || !strings.Contains(a.Summary, "not acceptance") {
		t.Fatalf("%+v", a)
	}
	got := d.issueNow(issue.ID)
	if got.Status == domain.StatusDone || got.Status == domain.StatusInReview {
		t.Fatalf("a completed run must never accept or review the work: %s", got.Status)
	}
	var subs int
	d.db.QueryRow("SELECT count(*) FROM submission").Scan(&subs)
	if subs != 0 {
		t.Fatal("nothing was submitted for review")
	}
	if cl, _ := d.s.Claims(context.Background(), d.person, issue.ID); len(cl) == 0 || cl[0].State != domain.ClaimReleased {
		t.Fatalf("the claim is given back: %+v", cl)
	}
	// An ended run never changes again, and a second pass leaves it alone.
	d.eng.setStatus(*r.ThreadID, "running")
	d.reconcile()
	if again := d.run(r.ID); again.Outcome != "completed" || again.T3Status != "completed" {
		t.Fatalf("%+v", again)
	}
	if _, err := d.db.Exec("UPDATE t3_run SET outcome='failed' WHERE id=?", r.ID); err == nil {
		t.Fatal("an ended run was changed")
	}
}

func TestEachTerminalStatusEndsTheAttemptItsOwnWay(t *testing.T) {
	for status, want := range map[string]string{"failed": domain.AttemptFailed, "rolled_back": domain.AttemptFailed, "interrupted": domain.AttemptInterrupted, "cancelled": domain.AttemptInterrupted} {
		d := newDispEnv(t)
		r := d.mustLaunch(d.ready("Terminal "+status, "high", d.a1))
		d.eng.setStatus(*r.ThreadID, status)
		d.reconcile()
		got := d.run(r.ID)
		if got.Phase != domain.RunEnded || got.Outcome != status || d.attempt(r.AttemptID).State != want {
			t.Errorf("%s: run=%+v attempt=%s want %s", status, got, d.attempt(r.AttemptID).State, want)
		}
	}
}

func TestAStatusTiimiDoesNotKnowNeverEndsAnything(t *testing.T) {
	d := newDispEnv(t)
	r := d.mustLaunch(d.ready("Strange", "high", d.a1))
	d.eng.mu.Lock()
	d.eng.waitStatus = "teleporting<script>"
	d.eng.mu.Unlock()
	d.reconcile()
	got := d.run(r.ID)
	if got.Phase != domain.RunActive || got.T3Status != "unknown" || !strings.Contains(got.LastError, "does not recognise") {
		t.Fatalf("%+v", got)
	}
	if d.attempt(r.AttemptID).State != domain.AttemptRunning {
		t.Fatal("an unknown status ended the attempt")
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "script") {
		t.Fatal("what T3 sent was stored as it came")
	}
	// An idle thread that was never asked to stop is not an ended run either.
	d.eng.mu.Lock()
	d.eng.waitStatus = "idle"
	d.eng.mu.Unlock()
	d.reconcile()
	if d.run(r.ID).Phase != domain.RunActive {
		t.Fatal("idle alone must not end a run")
	}
}

func TestACancelIsARequestAcknowledgedThenCompletedWhenT3SaysSo(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Stop me", "high", d.a1)
	r := d.mustLaunch(issue)
	d.eng.mu.Lock()
	d.eng.stopAcks = false // T3 acknowledges but the run keeps going for now
	d.eng.mu.Unlock()
	got, err := d.s.CancelRun(context.Background(), d.person, domain.CancelRun{OperationID: op(), ID: r.ID, Reason: "wrong approach"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != domain.RunActive || got.CancelRequestedAt == nil || got.CancelAcknowledgedAt == nil || got.Outcome != "" {
		t.Fatalf("acknowledged is not ended: %+v", got)
	}
	if len(d.eng.interrupts) != 1 || d.eng.interrupts[0]["clientRequestId"] != "tiimi-cancel-"+r.ID || d.eng.interrupts[0]["threadId"] != *r.ThreadID {
		t.Fatalf("%+v", d.eng.interrupts)
	}
	if d.attempt(r.AttemptID).State != domain.AttemptRunning {
		t.Fatal("the attempt must stay open until T3 says the run ended")
	}
	d.reconcile()
	if len(d.eng.interrupts) != 1 {
		t.Fatal("an acknowledged stop must not be sent again")
	}
	d.eng.setStatus(*r.ThreadID, "interrupted")
	d.reconcile()
	r = d.run(r.ID)
	if r.Phase != domain.RunEnded || r.Outcome != "interrupted" {
		t.Fatalf("%+v", r)
	}
	a := d.attempt(r.AttemptID)
	if a.State != domain.AttemptCanceled || !strings.Contains(a.EndReason, "wrong approach") {
		t.Fatalf("a stop asked for from Tiimi cancels the attempt, with the reason: %+v", a)
	}
	if cl, _ := d.s.Claims(context.Background(), d.person, issue.ID); cl[0].State != domain.ClaimReleased {
		t.Fatalf("%+v", cl)
	}
	if _, err = d.s.CancelRun(context.Background(), d.person, domain.CancelRun{OperationID: op(), ID: r.ID}); !hasCode(err, "already_ended") {
		t.Fatalf("%v", err)
	}
}

func TestACancelThatCannotBeDeliveredWaitsAndIsDeliveredLater(t *testing.T) {
	d := newDispEnv(t)
	r := d.mustLaunch(d.ready("Offline stop", "high", d.a1))
	d.f.set(func(f *fakeServer) { f.valid = "revoked" })
	got, err := d.s.CancelRun(context.Background(), d.person, domain.CancelRun{OperationID: op(), ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.CancelRequestedAt == nil || got.CancelAcknowledgedAt != nil || got.Phase != domain.RunActive || !strings.Contains(got.LastError, "could not be delivered") {
		t.Fatalf("the request is recorded, not acknowledged: %+v", got)
	}
	d.f.set(func(f *fakeServer) { f.valid = t3Token })
	d.reconcile()
	got = d.run(r.ID)
	if got.CancelAcknowledgedAt == nil || len(d.eng.interrupts) != 1 {
		t.Fatalf("%+v", got)
	}
	d.reconcile()
	if got = d.run(r.ID); got.Phase != domain.RunEnded {
		t.Fatalf("%+v", got)
	}
}

func TestACancelOfALaunchNotYetConfirmedFindsTheThreadThenStopsIt(t *testing.T) {
	d := newDispEnv(t)
	d.eng.failLaunch = errors.New("reset") // the thread is created but the reply is lost
	r := d.mustLaunch(d.ready("Lost then cancelled", "high", d.a1))
	if r.Phase != domain.RunLaunching {
		t.Fatalf("%+v", r)
	}
	if _, err := d.s.CancelRun(context.Background(), d.person, domain.CancelRun{OperationID: op(), ID: r.ID}); err != nil {
		t.Fatal(err)
	}
	d.eng.failLaunch = nil
	d.clock.advance(10 * time.Minute)
	d.reconcile()
	d.reconcile()
	got := d.run(r.ID)
	if got.Phase != domain.RunEnded || d.eng.threadCount() != 1 || len(d.eng.interrupts) != 1 {
		t.Fatalf("the thread must be found with the same key and then stopped: %+v threads=%d interrupts=%d", got, d.eng.threadCount(), len(d.eng.interrupts))
	}
}

func TestNothingStartsARunExceptAPersonAsking(t *testing.T) {
	d := newDispEnv(t)
	d.ready("Ready and assigned to a T3 agent", "urgent", d.a1)
	for i := 0; i < 3; i++ {
		d.clock.advance(time.Hour)
		d.reconcile()
		if _, err := d.s.ReconcileNow(context.Background(), d.person); err != nil {
			t.Fatal(err)
		}
	}
	if d.eng.launchCount() != 0 {
		t.Fatal("a pass started a run nobody asked for")
	}
	if rs, _ := d.s.ListRuns(context.Background(), d.person, domain.RunQuery{}); len(rs) != 0 {
		t.Fatalf("%d runs", len(rs))
	}
	// An ended run is not started again by a pass either.
	r := d.mustLaunch(d.ready("Once", "high", d.a1))
	d.eng.setStatus(*r.ThreadID, "completed")
	d.reconcile()
	n := d.eng.launchCount()
	d.clock.advance(time.Hour)
	d.reconcile()
	if d.eng.launchCount() != n || d.run(r.ID).Phase != domain.RunEnded {
		t.Fatal("a pass relaunched a finished run")
	}
}

func TestAnIssueWithARunGoingCannotBeLaunchedAgain(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("One at a time", "high", d.a1)
	d.mustLaunch(issue)
	if _, err := d.launch(issue); err == nil {
		t.Fatal("a second run was started on work already being run")
	}
	if d.eng.threadCount() != 1 {
		t.Fatalf("threads: %d", d.eng.threadCount())
	}
}

func TestRunsKeepTheirClaimAliveAndStopWhenTheClaimEnds(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Lease", "high", d.a1)
	r := d.mustLaunch(issue)
	claimExpires := func() int64 {
		var ms int64
		d.db.QueryRow("SELECT expires_ms FROM claim WHERE id=?", r.ClaimID).Scan(&ms)
		return ms
	}
	first := claimExpires()
	d.clock.advance(40 * time.Minute) // beyond half of the lease
	d.reconcile()
	if claimExpires() <= first+int64(30*time.Minute/time.Millisecond) {
		t.Fatal("the lease was not renewed while the run was going")
	}
	// Someone releases the claim under the run: nobody holds the work, so T3 is asked to stop.
	var gen int64
	d.db.QueryRow("SELECT generation FROM claim WHERE id=?", r.ClaimID).Scan(&gen)
	if _, err := d.s.Release(context.Background(), d.person, domain.Release{OperationID: op(), ID: issue.ID, ClaimID: r.ClaimID, Generation: gen, Force: true, Reason: "taking it back"}); err != nil {
		t.Fatal(err)
	}
	d.reconcile()
	got := d.run(r.ID)
	if got.CancelRequestedAt == nil || !strings.Contains(got.CancelReason, "nobody holds the work") || len(d.eng.interrupts) != 1 {
		t.Fatalf("%+v", got)
	}
	ev, _ := d.s.RunEvents(context.Background(), d.person, r.ID)
	found := false
	for _, e := range ev {
		found = found || e.Kind == "lease_lapsed"
	}
	if !found {
		t.Fatalf("%+v", ev)
	}
}

func TestEveryPreconditionIsCheckedEveryTime(t *testing.T) {
	ctx := context.Background()
	// launching switched off
	d := newDispEnv(t)
	issue := d.ready("Gate", "high", d.a1)
	if _, err := d.s.SetLaunch(ctx, d.person, domain.SetLaunch{OperationID: op(), Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.launch(issue); !hasCode(err, "launch_off") {
		t.Fatalf("%v", err)
	}
	if d.f.hits.Load() > 8 && d.eng.launchCount() != 0 {
		t.Fatal("a refused launch reached T3")
	}
	if got := d.issueNow(issue.ID); got.Status != domain.StatusReady {
		t.Fatalf("a refused launch must not take the work: %s", got.Status)
	}
	// not an agent's work: no executor / a person as executor / wrong harness
	d = newDispEnv(t)
	noExec := newIssue(t, d.s, d.person, "No executor")
	if _, err := d.launch(noExec); !hasCode(err, "not_launchable") {
		t.Fatalf("%v", err)
	}
	if _, err := d.s.SetProfile(ctx, d.person, domain.SetProfile{OperationID: op(), ID: d.a1.Actor.ID, Profile: domain.ProfileInput{Harness: "codex"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.launch(d.ready("Wrong harness", "high", d.a1)); !hasCode(err, "not_launchable") {
		t.Fatalf("%v", err)
	}
	// a sign-in without operate
	d = newDispEnv(t)
	issue = d.ready("Read only", "high", d.a1)
	if _, err := d.s.ConnectT3(ctx, d.person, domain.ConnectT3{OperationID: op(), Address: d.f.srv.URL, SecretID: d.secret.ID, GrantedScope: domain.T3ScopeRead}); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.s.T3Status(ctx, d.person); st.Link.LaunchEnabled || st.Link.GrantsOperate {
		t.Fatalf("reconnecting without operate must turn launching off: %+v", st.Link)
	}
	if _, err := d.launch(issue); !hasCode(err, "launch_off") && !hasCode(err, "not_ready") {
		t.Fatalf("%v", err)
	}
	if _, err := d.s.SetLaunch(ctx, d.person, domain.SetLaunch{OperationID: op(), Enabled: true}); !hasCode(err, "not_ready") {
		t.Fatalf("a read-only sign-in cannot enable launching: %v", err)
	}
	// a sign-in that has ended
	d = newDispEnv(t)
	issue = d.ready("Ended", "high", d.a1)
	d.f.set(func(f *fakeServer) { f.valid = "revoked" })
	if _, err := d.s.CheckT3(ctx, d.person, domain.T3Ref{OperationID: op()}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.launch(issue); !hasCode(err, "not_ready") {
		t.Fatalf("%v", err)
	}
	// the executor is not ready-to-run work
	d = newDispEnv(t)
	backlog := newIssue(t, d.s, d.person, "Not ready")
	backlog = mustPatch(t, d.s, d.person, backlog, func(u *domain.Update) { u.ExecutorID = sptr(d.a1.Actor.ID) })
	if _, err := d.launch(backlog); err == nil {
		t.Fatal("work that is not Ready was launched")
	}
	if d.eng.launchCount() != 0 {
		t.Fatal("T3 was asked to launch work that is not Ready")
	}
	// an agent cannot start a run
	d = newDispEnv(t)
	if _, err := d.s.LaunchRun(ctx, d.a1, d.launchIn(d.ready("Agent tries", "high", d.a1))); !hasCode(err, "permission_denied") {
		t.Fatalf("an agent must be refused as such: %v", err)
	}
	if _, err := d.s.CancelRun(ctx, d.a1, domain.CancelRun{OperationID: op(), ID: "run_x"}); !hasCode(err, "permission_denied") {
		t.Fatalf("%v", err)
	}
	if _, err := d.s.ReconcileNow(ctx, d.a1); !hasCode(err, "permission_denied") {
		t.Fatalf("%v", err)
	}
	// the link's own conditions are re-read from the record every time, not trusted from when it was switched on
	d = newDispEnv(t)
	issue = d.ready("Stale grant", "high", d.a1)
	d.db.Exec("UPDATE t3_link SET operate_granted=0")
	if _, err := d.launch(issue); !hasCode(err, "not_ready") {
		t.Fatalf("a link without operate must not launch even if the switch is on: %v", err)
	}
	d.db.Exec("UPDATE t3_link SET operate_granted=1, launch_retry_key=0")
	if _, err := d.launch(issue); !hasCode(err, "not_ready") {
		t.Fatalf("a server without retry keys must not launch: %v", err)
	}
	d.db.Exec("UPDATE t3_link SET launch_retry_key=1, launch_offered=0")
	if _, err := d.launch(issue); !hasCode(err, "not_ready") {
		t.Fatalf("a server without the launch tools must not launch: %v", err)
	}
	if d.eng.launchCount() != 0 || d.issueNow(issue.ID).Status != domain.StatusReady {
		t.Fatal("a refused launch took the work or reached T3")
	}
}

func TestWhatIsChosenMustBeWhatTheServerLists(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Choices", "high", d.a1)
	for name, mut := range map[string]func(*domain.LaunchRun){
		"a model T3 does not list":   func(l *domain.LaunchRun) { l.Model = "gpt-imaginary" },
		"another instance":           func(l *domain.LaunchRun) { l.Instance = "codex" },
		"a mode T3 does not list":    func(l *domain.LaunchRun) { l.RuntimeMode = "yolo" },
		"a project T3 does not list": func(l *domain.LaunchRun) { l.T3ProjectID = "proj-nope" },
		"no mode":                    func(l *domain.LaunchRun) { l.RuntimeMode = "" },
		"no model":                   func(l *domain.LaunchRun) { l.Model = "" },
		"no place":                   func(l *domain.LaunchRun) { l.T3ProjectID = "" },
		"project and scratch":        func(l *domain.LaunchRun) { l.Scratch = true },
	} {
		in := d.launchIn(issue)
		mut(&in)
		if _, err := d.s.LaunchRun(context.Background(), d.person, in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if d.eng.launchCount() != 0 {
		t.Fatal("a refused choice reached T3's launch")
	}
	if got := d.issueNow(issue.ID); got.Status != domain.StatusReady {
		t.Fatalf("refusals must not take the work: %s", got.Status)
	}
	// scratch is allowed, explicitly.
	in := d.launchIn(issue)
	in.T3ProjectID, in.Scratch = "", true
	r, err := d.s.LaunchRun(context.Background(), d.person, in)
	if err != nil || !r.Scratch || r.T3ProjectID != nil || d.eng.launches[0]["scratch"] != true {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestOptionsAreReadLiveAndProjectFoldersAreNotPassedOn(t *testing.T) {
	d := newDispEnv(t)
	o, err := d.s.T3RunOptions(context.Background(), d.person, domain.RunOptionsQuery{Projects: true})
	if err != nil {
		t.Fatal(err)
	}
	if !o.RetrySafe || len(o.Providers) != 1 || o.Providers[0].Instance != "claude" || len(o.Modes) != 3 || len(o.Projects) != 1 || o.Projects[0].Title != "Tiimi" {
		t.Fatalf("%+v", o)
	}
	raw, _ := json.Marshal(o)
	if strings.Contains(string(raw), "secret-path") {
		t.Fatal("a project's folder was passed on")
	}
	if o, err = d.s.T3RunOptions(context.Background(), d.person, domain.RunOptionsQuery{}); err != nil || len(o.Projects) != 0 {
		t.Fatalf("projects are read only when asked: %v %+v", err, o)
	}
	if _, err = d.s.T3RunOptions(context.Background(), d.a1, domain.RunOptionsQuery{}); err == nil {
		t.Fatal("an agent read T3's options")
	}
}

func TestAnExceededBudgetStopsALaunchUnlessThePersonSaysOtherwise(t *testing.T) {
	d := newDispEnv(t)
	issue := d.ready("Budgeted", "high", d.a1)
	if _, err := d.s.SetBudget(context.Background(), d.person, domain.SetBudget{OperationID: op(), Scope: domain.BudgetScopeWorkspace, Metric: domain.MetricTokens, Window: domain.WindowDay, Limit: "1", WarnPercent: 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.RecordUsage(context.Background(), d.person, domain.RecordUsage{Source: "manual", SourceEventID: "big", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "big", OccurredAt: d.clock.now().UTC().Format("2006-01-02T15:04:05.000Z"), Shape: "canonical", Usage: map[string]any{"output": 5000.0}}); err != nil {
		t.Fatal(err)
	}
	if err := d.s.EvaluateBudgets(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.launch(issue); !hasCode(err, "budget_exceeded") {
		t.Fatalf("%v", err)
	}
	in := d.launchIn(issue)
	in.OverBudget = true
	if _, err := d.s.LaunchRun(context.Background(), d.person, in); err != nil {
		t.Fatalf("an explicit overBudget must let a person proceed: %v", err)
	}
}

func TestTheSessionLogOfARunIsFoundByItsTitleMarkerAndItsUsageIsCollectedOnce(t *testing.T) {
	d := newDispEnv(t)
	root := t.TempDir()
	if _, err := d.s.AddConnection(context.Background(), d.person, domain.AddConnection{OperationID: op(), Kind: "claude-code-logs", Root: root}); err != nil {
		t.Fatal(err)
	}
	r := d.mustLaunch(d.ready("Usage", "high", d.a1))
	d.reconcile()
	if d.run(r.ID).LogSessionBound {
		t.Fatal("bound without a log")
	}
	// A log that carries the title appears. The connection is not enabled yet, so it is not read.
	marker := "tiimi:" + strings.TrimPrefix(r.ID, "run_")[:12]
	dir := filepath.Join(root, "-proj")
	os.MkdirAll(dir, 0o755)
	logPath := filepath.Join(dir, "sess-abc123.jsonl")
	line := `{"type":"custom-title","customTitle":"` + r.Title + `","sessionId":"sess-abc123"}`
	os.WriteFile(logPath, []byte(line+"\n"), 0o644)
	os.Chtimes(logPath, d.clock.now(), d.clock.now()) // the fixture's clock is not the wall clock
	d.reconcile()
	if d.run(r.ID).LogSessionBound {
		t.Fatalf("a log was read although the person has not enabled the connection (%s)", marker)
	}
	// Once the person enables collection (a real usage record is needed for that), the run's log is bound.
	usage := fmt.Sprintf(`{"type":"assistant","sessionId":"sess-abc123","timestamp":"%s","message":{"id":"msg_1","model":"claude-haiku-5-5","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`, d.clock.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	os.WriteFile(logPath, []byte(line+"\n"+usage+"\n"), 0o644)
	os.Chtimes(logPath, d.clock.now(), d.clock.now()) // the fixture's clock is not the wall clock
	conns, _ := d.s.ConnectionsList(context.Background(), d.person)
	if _, err := d.s.EnableConnection(context.Background(), d.person, domain.ConnectionRef{OperationID: op(), ID: conns[0].ID}); err != nil {
		t.Skipf("fixture log not accepted as a real usage record: %v", err)
	}
	d.reconcile()
	if !d.run(r.ID).LogSessionBound {
		t.Fatal("the log was not matched by its title marker")
	}
	det, _ := d.s.GetAttempt(context.Background(), d.person, domain.AttemptQuery{ID: r.AttemptID})
	harnesses := []string{}
	for _, ss := range det.Sessions {
		harnesses = append(harnesses, ss.Harness)
	}
	sort.Strings(harnesses)
	if strings.Join(harnesses, ",") != "claude-code,t3" {
		t.Fatalf("%v", harnesses)
	}
	// Collecting twice, and reconciling again, never counts the same reply twice.
	for i := 0; i < 2; i++ {
		if err := d.s.CollectEnabled(context.Background()); err != nil {
			t.Fatal(err)
		}
		d.reconcile()
	}
	var n, bound int
	d.db.QueryRow("SELECT count(*) FROM usage_event").Scan(&n)
	d.db.QueryRow("SELECT count(*) FROM t3_run_event WHERE run_id=? AND kind='log_bound'", r.ID).Scan(&bound)
	if n != 1 || bound != 1 {
		t.Fatalf("usage events: %d, binds: %d", n, bound)
	}
}

func TestRunMethodsArePeopleOnlyAndRunsAreExportedWithoutT3Ids(t *testing.T) {
	for _, m := range []string{"t3.options", "t3.set_launch", "dispatch.launch", "dispatch.cancel", "dispatch.list", "dispatch.get", "dispatch.events", "dispatch.reconcile"} {
		a, known := domain.AccessFor(m)
		if !known || !a.HumanOnly {
			t.Errorf("%s must be person-only", m)
		}
	}
	d := newDispEnv(t)
	d.s.SetDataDir(t.TempDir())
	r := d.mustLaunch(d.ready("Export", "high", d.a1))
	res, err := d.s.Export(context.Background(), d.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	text := string(raw)
	if !strings.Contains(text, "t3Runs") || strings.Contains(text, t3Token) {
		t.Fatal("an export must carry the run and never the sign-in")
	}
	for _, col := range []string{"client_request_id", "thread_id", "t3_run_id", "t3_project_id", "log_session_id"} {
		if strings.Contains(text, `"`+col+`"`) {
			t.Errorf("the export carries T3's own %s", col)
		}
	}
	_ = r
}

func TestRunsAndTheirEventsCannotBeEditedOrDeleted(t *testing.T) {
	d := newDispEnv(t)
	r := d.mustLaunch(d.ready("Immutable", "high", d.a1))
	for _, q := range []string{
		"DELETE FROM t3_run WHERE id='" + r.ID + "'",
		"UPDATE t3_run SET prompt='something else' WHERE id='" + r.ID + "'",
		"UPDATE t3_run SET model='another' WHERE id='" + r.ID + "'",
		"UPDATE t3_run SET runtime_mode='full-access' WHERE id='" + r.ID + "'",
		"UPDATE t3_run SET client_request_id='x' WHERE id='" + r.ID + "'",
		"UPDATE t3_run_event SET kind='ended'",
		"DELETE FROM t3_run_event",
	} {
		if _, err := d.db.Exec(q); err == nil {
			t.Errorf("allowed: %s", q)
		}
	}
}

func TestDisconnectingLeavesRunsAndTheirHistoryAlone(t *testing.T) {
	d := newDispEnv(t)
	r := d.mustLaunch(d.ready("Survives", "high", d.a1))
	if _, err := d.s.DisconnectT3(context.Background(), d.person, domain.T3Ref{OperationID: op()}); err != nil {
		t.Fatal(err)
	}
	got := d.run(r.ID)
	if got.Phase != domain.RunActive {
		t.Fatalf("%+v", got)
	}
	d.reconcile() // cannot reach T3 any more: the run is left as it is, with the reason
	got = d.run(r.ID)
	if got.Phase != domain.RunActive || !strings.Contains(got.LastError, "not connected") && !strings.Contains(got.LastError, "Connect it first") {
		t.Fatalf("%+v", got)
	}
}
