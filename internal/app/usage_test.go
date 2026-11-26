package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) at(d time.Duration) string {
	return e.clock.now().Add(d).UTC().Format(time.RFC3339Nano)
}

func canon(fresh, cacheRead, out int) map[string]any {
	return map[string]any{"freshInput": float64(fresh), "cacheRead": float64(cacheRead), "output": float64(out)}
}

// report is a person-reported (collector) observation unless a source is given.
func (e *claimEnv) report(who domain.Context, in domain.RecordUsage) (domain.UsageRecorded, error) {
	if in.Harness == "" {
		in.Harness = "claude-code"
	}
	if in.Shape == "" {
		in.Shape = "canonical"
	}
	if in.OccurredAt == "" {
		in.OccurredAt = e.at(0)
	}
	return e.s.RecordUsage(context.Background(), who, in)
}

func (e *claimEnv) mustReport(who domain.Context, in domain.RecordUsage) domain.UsageRecorded {
	e.t.Helper()
	r, err := e.report(who, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *claimEnv) summary(issueID string) domain.UsageSummary {
	e.t.Helper()
	s, err := e.s.UsageSummary(context.Background(), e.person, domain.UsageQuery{IssueID: issueID})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *claimEnv) bind(who domain.Context, attemptID, harness, external, parent string) domain.AttemptSession {
	e.t.Helper()
	in := domain.SessionInput{Harness: harness, ExternalID: external}
	if parent != "" {
		in.Kind, in.ParentSessionID = "child", parent
	}
	x, err := e.s.AttachSession(context.Background(), who, domain.AttachSession{OperationID: op(), AttemptID: attemptID, SessionInput: in})
	if err != nil {
		e.t.Fatal(err)
	}
	return x
}

func ptrv(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestUsageIsAttributedThroughTheBoundSessionAndSummedPerIssue(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")

	a := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(100, 50, 20)})
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l2", SessionExternalID: "sess-1", RequestID: "msg_2", Provider: "anthropic", Usage: canon(10, 0, 5)})
	if !a.Created || a.Event.Attribution != "attempt" || a.Event.AttemptID == nil || *a.Event.AttemptID != d.Attempt.ID || a.Event.IssueID == nil || *a.Event.IssueID != r.Issue.ID {
		t.Fatalf("%+v", a)
	}
	s := e.summary(r.Issue.ID)
	if s.Totals.FreshInput != 110 || s.Totals.CacheRead != 50 || s.Totals.Output != 25 || s.Totals.Events != 2 || len(s.Attempts) != 1 || s.Attempts[0].Totals.Events != 2 {
		t.Fatalf("%+v", s.Totals)
	}
	// Categories nobody reported are unknown, not zero.
	if s.Totals.Complete || s.Totals.Unknown["cacheWrite5m"] != 2 || s.Totals.Unknown["cacheWrite1h"] != 2 || s.Totals.Unknown["output"] != 0 {
		t.Fatalf("%+v", s.Totals.Unknown)
	}
}

func TestTheSameObservationDeliveredTwiceCountsOnce(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	in := domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(100, 0, 20)}
	first := e.mustReport(e.person, in)
	second := e.mustReport(e.person, in)
	if !first.Created || !second.Duplicate || second.Created || second.Event.ID != first.Event.ID {
		t.Fatalf("%+v %+v", first, second)
	}
	if s := e.summary(r.Issue.ID); s.Totals.Events != 1 || s.Totals.FreshInput != 100 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestTwoSourcesReportingTheSameRequestCollapseIntoOneEvent(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	log := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(100, 0, 20)})
	t3 := e.mustReport(e.person, domain.RecordUsage{Source: "t3", SourceEventID: "t-77", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(100, 0, 20)})
	if !t3.Deduplicated || t3.Created || t3.Event.ID != log.Event.ID || t3.Event.Observations != 2 || t3.Event.Conflict {
		t.Fatalf("%+v", t3)
	}
	if s := e.summary(r.Issue.ID); s.Totals.Events != 1 || s.Totals.FreshInput != 100 || s.Totals.Output != 20 {
		t.Fatalf("a request seen twice must count once: %+v", s.Totals)
	}
	// Both reports are still there, exactly as received.
	var n int
	if err := e.db.QueryRow("SELECT count(*) FROM usage_observation WHERE event_id=?", log.Event.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestDisagreeingSourcesAreFlaggedAndTheMostTrustedWinsNeverSummed(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	// The worker's own estimate arrives first...
	e.mustReport(ag, domain.RecordUsage{SourceEventID: "self-1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(90, 0, 10)})
	// ...then the provider's log says otherwise.
	got := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(100, 0, 20)})
	if !got.Event.Conflict || ptrv(got.Event.Tokens.FreshInput) != 100 || ptrv(got.Event.Tokens.Output) != 20 || got.Event.Observations != 2 {
		t.Fatalf("%+v", got.Event)
	}
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 100 || s.Totals.Conflicts != 1 || s.Totals.Events != 1 {
		t.Fatalf("%+v", s.Totals)
	}
	// A less trusted source arriving later does not displace the better numbers.
	late := e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "m1", SessionExternalID: "sess-1", RequestID: "msg_1", Provider: "anthropic", Usage: canon(1, 0, 1)})
	if ptrv(late.Event.Tokens.FreshInput) != 100 || late.Event.Observations != 3 || !late.Event.Conflict {
		t.Fatalf("%+v", late.Event)
	}
}

func TestAnObservationKnowingMoreIsNotAConflict(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, _, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	e.mustReport(e.person, domain.RecordUsage{Source: "t3", SourceEventID: "t1", SessionExternalID: "sess-1", RequestID: "msg_1", Usage: map[string]any{"output": float64(20)}})
	got := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "msg_1", Usage: canon(100, 5, 20)})
	if got.Event.Conflict || ptrv(got.Event.Tokens.FreshInput) != 100 {
		t.Fatalf("%+v", got.Event)
	}
}

func TestRequestsWithoutAnIDMatchBySessionTimeModelAndTokens(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	at := e.at(0)
	a := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", Model: "m", OccurredAt: at, Usage: canon(5, 5, 5)})
	b := e.mustReport(e.person, domain.RecordUsage{Source: "t3", SourceEventID: "t1", SessionExternalID: "sess-1", Model: "m", OccurredAt: at, Usage: canon(5, 5, 5)})
	c := e.mustReport(e.person, domain.RecordUsage{Source: "t3", SourceEventID: "t2", SessionExternalID: "sess-1", Model: "m", OccurredAt: at, Usage: canon(6, 5, 5)}) // different tokens: a different request
	if b.Event.ID != a.Event.ID || c.Event.ID == a.Event.ID {
		t.Fatalf("%v %v %v", a.Event.ID, b.Event.ID, c.Event.ID)
	}
	if s := e.summary(r.Issue.ID); s.Totals.Events != 2 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestUsageNeverGuessesAnIssue(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	// No session at all; a session nobody bound.
	none := e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "m1", Usage: canon(1, 0, 1)})
	unbound := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "ghost", Usage: canon(2, 0, 2)})
	if none.Event.Attribution != "unattributed" || none.Event.UnattributedReason != "no_session" || unbound.Event.UnattributedReason != "session_not_bound" || none.Event.IssueID != nil {
		t.Fatalf("%+v %+v", none.Event, unbound.Event)
	}
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	// Bound, but the usage happened long before the attempt began, or long after it ended.
	before := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l2", SessionExternalID: "sess-1", OccurredAt: e.at(-time.Hour), Usage: canon(3, 0, 3)})
	if before.Event.UnattributedReason != "outside_attempt_window" || before.Event.Attribution != "unattributed" {
		t.Fatalf("%+v", before.Event)
	}
	// A few seconds of clock skew is tolerated.
	skew := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l3", SessionExternalID: "sess-1", OccurredAt: e.at(-3 * time.Second), Usage: canon(4, 0, 4)})
	if skew.Event.Attribution != "attempt" {
		t.Fatalf("%+v", skew.Event)
	}
	if _, err := e.s.FinishAttempt(context.Background(), ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	e.clock.advance(time.Hour)
	after := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l4", SessionExternalID: "sess-1", OccurredAt: e.at(-time.Minute / 2), Usage: canon(5, 0, 5)}) // ended an hour ago; this is "now - 30s"
	if after.Event.UnattributedReason != "outside_attempt_window" {
		t.Fatalf("%+v", after.Event)
	}
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 4 {
		t.Fatalf("only the in-window event counts: %+v", s.Totals)
	}
	list, err := e.s.UsageEvents(context.Background(), e.person, domain.UsageEventsQuery{Unattributed: true})
	if err != nil || len(list) != 4 {
		t.Fatalf("%d %v", len(list), err)
	}
}

func TestUsageReportedBeforeTheSessionIsBoundFindsItsAttempt(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	early := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-9", RequestID: "msg_1", Usage: canon(40, 0, 4)})
	if early.Event.UnattributedReason != "session_not_bound" {
		t.Fatalf("%+v", early.Event)
	}
	if s := e.summary(r.Issue.ID); s.Totals.Events != 0 {
		t.Fatalf("%+v", s.Totals)
	}
	sess := e.bind(ag, d.Attempt.ID, "claude-code", "sess-9", "")
	s := e.summary(r.Issue.ID)
	if s.Totals.FreshInput != 40 || s.Totals.Events != 1 {
		t.Fatalf("binding the session must attribute what was already reported: %+v", s.Totals)
	}
	list, _ := e.s.UsageEvents(context.Background(), e.person, domain.UsageEventsQuery{AttemptID: d.Attempt.ID})
	if len(list) != 1 || list[0].SessionID == nil || *list[0].SessionID != sess.ID || list[0].Attribution != "attempt" {
		t.Fatalf("%+v", list)
	}
}

func TestAnAgentReportsOnlyItsOwnUsageAsAgentReport(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	_, other, _, d2 := e.working("Borealis")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	e.bind(other, d2.Attempt.ID, "claude-code", "sess-2", "")

	// Its source is forced; it cannot claim a trusted one.
	if _, err := e.report(ag, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "x1", SessionExternalID: "sess-1", Usage: canon(1, 0, 1)}); err == nil || err.(*domain.Error).Code != "permission_denied" {
		t.Fatalf("%v", err)
	}
	own := e.mustReport(ag, domain.RecordUsage{SourceEventID: "x2", SessionExternalID: "sess-1", Usage: canon(7, 0, 3)})
	var src string
	if err := e.db.QueryRow("SELECT source FROM usage_observation WHERE event_id=?", own.Event.ID).Scan(&src); err != nil || src != "agent-report" || own.Event.Attribution != "attempt" {
		t.Fatalf("%q %v %+v", src, err, own.Event)
	}
	// It cannot put usage on another agent's attempt, by session or by naming the attempt.
	if _, err := e.report(ag, domain.RecordUsage{SourceEventID: "x3", SessionExternalID: "sess-2", Usage: canon(1, 0, 1)}); err == nil || err.(*domain.Error).Code != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err := e.report(ag, domain.RecordUsage{SourceEventID: "x4", AttemptID: d2.Attempt.ID, Usage: canon(1, 0, 1)}); err == nil || err.(*domain.Error).Code != "permission_denied" {
		t.Fatalf("%v", err)
	}
	// Naming its own attempt is fine, and a session bound elsewhere contradicts it.
	named := e.mustReport(ag, domain.RecordUsage{SourceEventID: "x5", AttemptID: d.Attempt.ID, Usage: canon(2, 0, 1)})
	if named.Event.Attribution != "attempt" || *named.Event.AttemptID != d.Attempt.ID {
		t.Fatalf("%+v", named.Event)
	}
	if _, err := e.report(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "x6", AttemptID: d.Attempt.ID, SessionExternalID: "sess-2", Usage: canon(1, 0, 1)}); err == nil || err.(*domain.Error).Code != "attribution_conflict" {
		t.Fatalf("%v", err)
	}
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 9 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestProviderSemanticsAreNormalizedWhenRecorded(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "codex", "cx-1", "")
	// OpenAI: input includes the cached part; output includes reasoning.
	got := e.mustReport(e.person, domain.RecordUsage{Source: "codex-log", SourceEventID: "c1", Harness: "codex", SessionExternalID: "cx-1", RequestID: "resp_1", Provider: "openai", Shape: "openai",
		Usage: map[string]any{"input_tokens": float64(1000), "input_tokens_details": map[string]any{"cached_tokens": float64(800)}, "output_tokens": float64(300), "output_tokens_details": map[string]any{"reasoning_tokens": float64(120)}}})
	tk := got.Event.Tokens
	if ptrv(tk.FreshInput) != 200 || ptrv(tk.CacheRead) != 800 || ptrv(tk.Output) != 300 || ptrv(tk.Reasoning) != 120 {
		t.Fatalf("%+v", tk)
	}
	s := e.summary(r.Issue.ID)
	if s.Totals.Output != 300 || s.Totals.Reasoning != 120 || s.Totals.TotalInput() != 1000 {
		t.Fatalf("reasoning is inside output and must not be added again: %+v", s.Totals)
	}
	// ACP context occupancy is not consumption.
	if _, err := e.report(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "a1", Shape: "acp", Usage: map[string]any{"used": float64(5), "size": float64(10)}}); err == nil || err.(*domain.Error).Code != "not_consumption" {
		t.Fatalf("%v", err)
	}
	// Nothing in it, or nonsense, is refused.
	for name, in := range map[string]domain.RecordUsage{
		"empty":      {Source: "manual", SourceEventID: "v1", Usage: map[string]any{}},
		"negative":   {Source: "manual", SourceEventID: "v2", Usage: map[string]any{"output": float64(-1)}},
		"badsource":  {Source: "nobody", SourceEventID: "v3", Usage: canon(1, 0, 1)},
		"nosource":   {SourceEventID: "v4", Usage: canon(1, 0, 1)},
		"future":     {Source: "manual", SourceEventID: "v5", OccurredAt: e.at(48 * time.Hour), Usage: canon(1, 0, 1)},
		"badharness": {Source: "manual", SourceEventID: "v6", Harness: "notepad", Usage: canon(1, 0, 1)},
		"noid":       {Source: "manual", SourceEventID: " ", Usage: canon(1, 0, 1)},
		"hugeraw":    {Source: "manual", SourceEventID: "v7", Usage: canon(1, 0, 1), Raw: json.RawMessage(`"` + strings.Repeat("x", domain.MaxUsageRaw) + `"`)},
	} {
		if _, err := e.report(e.person, in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAParentsInclusiveUsageIsNotAddedToItsChildren(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	parent := e.bind(ag, d.Attempt.ID, "claude-code", "root", "")
	e.bind(ag, d.Attempt.ID, "claude-code", "child-a", parent.ID)
	e.bind(ag, d.Attempt.ID, "claude-code", "child-b", parent.ID)
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "p1", SessionExternalID: "root", RequestID: "m1", Usage: canon(10, 0, 10)})
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "a1", SessionExternalID: "child-a", RequestID: "m2", Usage: canon(20, 0, 20)})
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "b1", SessionExternalID: "child-b", RequestID: "m3", Usage: canon(30, 0, 30)})
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 60 || s.Totals.Contained != 0 {
		t.Fatalf("children add up: %+v", s.Totals)
	}
	// The parent also reports a session total that already contains its children's usage.
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "p2", SessionExternalID: "root", Granularity: "session", Inclusive: true, Usage: canon(60, 0, 60), OccurredAt: e.at(0)})
	s := e.summary(r.Issue.ID)
	if s.Totals.FreshInput != 60 || s.Totals.Output != 60 || s.Totals.Contained != 3 || s.Totals.Events != 1 {
		t.Fatalf("the inclusive total replaces what it contains, never adds to it: %+v", s.Totals)
	}
	list, _ := e.s.UsageEvents(context.Background(), e.person, domain.UsageEventsQuery{IssueID: r.Issue.ID})
	if len(list) != 4 {
		t.Fatalf("contained events are still retained: %d", len(list))
	}
}

func TestFailedAndInterruptedAttemptsStillCostWhatTheyCost(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "m1", Usage: canon(100, 0, 10)})
	if _, err := e.s.FinishAttempt(context.Background(), ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "failed", Summary: "tests red"}); err != nil {
		t.Fatal(err)
	}
	// The same agent tries again.
	d2 := e.startFor(ag, r)
	e.bind(ag, d2.Attempt.ID, "claude-code", "sess-2", "")
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l2", SessionExternalID: "sess-2", RequestID: "m2", Usage: canon(50, 0, 5)})
	s := e.summary(r.Issue.ID)
	if s.Totals.FreshInput != 150 || len(s.Attempts) != 2 || s.Attempts[0].State != "failed" || s.Attempts[0].Totals.FreshInput != 100 || s.Attempts[1].Totals.FreshInput != 50 {
		t.Fatalf("%+v", s)
	}
	one, err := e.s.UsageSummary(context.Background(), e.person, domain.UsageQuery{AttemptID: d2.Attempt.ID})
	if err != nil || one.Totals.FreshInput != 50 || len(one.Attempts) != 1 {
		t.Fatalf("%+v %v", one, err)
	}
	if _, err = e.s.UsageSummary(context.Background(), e.person, domain.UsageQuery{}); err == nil {
		t.Fatal("a query must name an issue or an attempt")
	}
}

func TestBatchRecordingReportsEachItemAndRetriesSafely(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	mk := func(id string, u map[string]any) domain.RecordUsage {
		return domain.RecordUsage{Source: "claude-code-log", SourceEventID: id, Harness: "claude-code", SessionExternalID: "sess-1", RequestID: "req-" + id, OccurredAt: e.at(0), Shape: "canonical", Usage: u}
	}
	batch := domain.RecordUsageBatch{Events: []domain.RecordUsage{mk("a", canon(1, 0, 1)), mk("b", map[string]any{}), mk("c", canon(3, 0, 3))}}
	res, err := e.s.RecordUsageBatch(context.Background(), e.person, batch)
	if err != nil || res.Created != 2 || res.Failed != 1 || res.Results[1].Error == nil || res.Results[1].Error.Field != "usage" {
		t.Fatalf("%+v %v", res, err)
	}
	again, err := e.s.RecordUsageBatch(context.Background(), e.person, batch)
	if err != nil || again.Duplicate != 2 || again.Created != 0 || again.Failed != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 4 || s.Totals.Events != 2 {
		t.Fatalf("%+v", s.Totals)
	}
	if _, err = e.s.RecordUsageBatch(context.Background(), e.person, domain.RecordUsageBatch{}); err == nil {
		t.Fatal("an empty batch is refused")
	}
}

func TestAPersonCanCorrectAttributionAndItIsAudited(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	other := e.ready("other work", "low", e.a1)
	_ = ag
	ev := e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "m1", Usage: canon(8, 0, 8)})
	ctx := context.Background()

	if _, err := e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, AttemptID: d.Attempt.ID}); err == nil || err.(*domain.Error).Field != "reason" {
		t.Fatalf("a reason is required: %v", err)
	}
	moved, err := e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, AttemptID: d.Attempt.ID, Reason: "pairing session, belongs here"})
	if err != nil || moved.Attribution != "adjusted" || *moved.AttemptID != d.Attempt.ID || *moved.IssueID != r.Issue.ID {
		t.Fatalf("%+v %v", moved, err)
	}
	if s := e.summary(r.Issue.ID); s.Totals.FreshInput != 8 {
		t.Fatalf("%+v", s.Totals)
	}
	// An attempt from another issue contradicts the issue; the same place twice is no change.
	if _, err = e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, AttemptID: d.Attempt.ID, IssueID: other.ID, Reason: "x"}); err == nil || err.(*domain.Error).Field != "attemptId" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, AttemptID: d.Attempt.ID, Reason: "again"}); err == nil || err.(*domain.Error).Code != "no_change" {
		t.Fatalf("%v", err)
	}
	// Move to the issue alone, then back to unattributed.
	if _, err = e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, IssueID: other.ID, Reason: "was for the other task"}); err != nil {
		t.Fatal(err)
	}
	if s := e.summary(other.ID); s.Totals.FreshInput != 8 || s.IssueLevel.FreshInput != 8 {
		t.Fatalf("%+v", s)
	}
	if s := e.summary(r.Issue.ID); s.Totals.Events != 0 {
		t.Fatalf("%+v", s.Totals)
	}
	if _, err = e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, Reason: "not ours after all"}); err != nil {
		t.Fatal(err)
	}
	adj, err := e.s.UsageAdjustments(ctx, e.person, ev.Event.ID)
	if err != nil || len(adj) != 3 || adj[0].FromAttribution != "unattributed" || adj[1].ToIssueID == nil || adj[2].ToIssueID != nil || adj[0].Reason != "pairing session, belongs here" {
		t.Fatalf("%+v %v", adj, err)
	}
	// History cannot be edited.
	if _, err = e.db.Exec("UPDATE usage_adjustment SET reason='x'"); err == nil {
		t.Fatal("adjustments must be append-only")
	}
	if _, err = e.db.Exec("UPDATE usage_observation SET output=1"); err == nil {
		t.Fatal("observations must be immutable")
	}
	// A later session binding does not undo a person's decision, even for usage that names that session.
	carried := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "z1", SessionExternalID: "sess-z", RequestID: "mz", Usage: canon(5, 0, 5)})
	if carried.Event.Attribution != "unattributed" {
		t.Fatalf("%+v", carried.Event)
	}
	if _, err = e.s.AllocateUsage(ctx, e.person, domain.AllocateUsage{OperationID: op(), EventID: carried.Event.ID, IssueID: other.ID, Reason: "belongs to the other task"}); err != nil {
		t.Fatal(err)
	}
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-z", "")
	got, err := e.s.UsageEvents(ctx, e.person, domain.UsageEventsQuery{IssueID: other.ID})
	if err != nil || len(got) != 1 || got[0].ID != carried.Event.ID || got[0].AttemptID != nil || got[0].Attribution != "adjusted" {
		t.Fatalf("%+v %v", got, err)
	}
	if list, _ := e.s.UsageEvents(ctx, e.person, domain.UsageEventsQuery{Unattributed: true}); len(list) != 1 || list[0].Attribution != "adjusted" {
		t.Fatalf("%+v", list)
	}
}

func TestTheLegacyUsageLedgerNormalizesWithoutLosingTheRaw(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	issue := newIssue(t, e.s, e.person, "legacy-linked work")
	if _, err := e.db.Exec("INSERT INTO import_run(id,workspace_id,actor_id,source_kind,source_path,started_at,finished_at,summary,backup_dir) VALUES('r1',?,?,'tk','/x','t','t','{}','')", e.person.WorkspaceID, e.person.Actor.ID); err != nil {
		t.Fatal(err)
	}
	ins := func(key, dedupe, payload string, issueID any) {
		if _, err := e.db.Exec("INSERT INTO raw_usage_event(id,workspace_id,issue_key,issue_id,source,dedupe_key,payload,run_id) VALUES(?,?,?,?,'tk',?,?,'r1')", newID(), e.person.WorkspaceID, key, issueID, dedupe, payload); err != nil {
			t.Fatal(err)
		}
	}
	ins("LOC-1", "key:a", `{"idempotencyKey":"a","provider":"anthropic","model":"m","inputTokens":150,"cachedInputTokens":50,"outputTokens":20,"occurredAt":"2027-01-01T00:00:00.000Z","tokens":{"freshInput":100,"cacheRead":50,"cacheWrite5m":30,"cacheWrite1h":20,"output":20,"replies":4}}`, issue.ID)
	ins("LOC-1", "key:b", `{"idempotencyKey":"b","provider":"anthropic","model":"m","inputTokens":9,"cachedInputTokens":1,"outputTokens":2,"occurredAt":"2027-01-02T00:00:00.000Z"}`, issue.ID)
	ins("ENG-9", "key:c", `{"idempotencyKey":"c","provider":"anthropic","model":"m","outputTokens":7,"occurredAt":"2027-01-03T00:00:00.000Z","tokens":{"output":7,"replies":1}}`, nil)
	ins("LOC-1", "key:d", `{"idempotencyKey":"d"}`, issue.ID) // unreadable: stays raw

	res, err := e.s.NormalizeLegacyUsage(ctx, e.person, op())
	if err != nil || res.Normalized != 3 || res.Invalid != 1 || res.Unattributed != 1 || res.AlreadyNormalized != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	s := e.summary(issue.ID)
	// Event a has the exact split; b can only say what the legacy fields said: fresh is unknown, not 9.
	if s.Totals.CacheRead != 51 || s.Totals.CacheWrite5m != 30 || s.Totals.CacheWrite1h != 20 || s.Totals.FreshInput != 100 || s.Totals.Output != 22 || s.Totals.Events != 2 {
		t.Fatalf("%+v", s.Totals)
	}
	if s.Totals.Unknown["freshInput"] != 1 || s.Totals.Complete || len(s.Attempts) != 0 || s.IssueLevel.Events != 2 {
		t.Fatalf("%+v", s)
	}
	// Again: nothing new, and the raw rows are all still there.
	res, err = e.s.NormalizeLegacyUsage(ctx, e.person, op())
	if err != nil || res.Normalized != 0 || res.AlreadyNormalized != 3 || res.Invalid != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	var raw int
	if err = e.db.QueryRow("SELECT count(*) FROM raw_usage_event").Scan(&raw); err != nil || raw != 4 {
		t.Fatalf("%d %v", raw, err)
	}
	// The unmatched event finds its issue once that issue exists.
	late := newIssue(t, e.s, e.person, "imported later")
	if _, err = e.db.Exec("INSERT INTO issue_alias(workspace_id,issue_id,alias,source) VALUES(?,?,'ENG-9','tk')", e.person.WorkspaceID, late.ID); err != nil {
		t.Fatal(err)
	}
	if res, err = e.s.NormalizeLegacyUsage(ctx, e.person, op()); err != nil || res.AlreadyNormalized != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if s := e.summary(late.ID); s.Totals.Output != 7 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestUsageEventsPageThroughTheLedgerInOrder(t *testing.T) {
	e := newClaimEnv(t)
	for i := 0; i < 5; i++ {
		e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: string(rune('a' + i)), Usage: canon(i+1, 0, 1)})
	}
	ctx := context.Background()
	p1, err := e.s.UsageEvents(ctx, e.person, domain.UsageEventsQuery{Limit: 2})
	if err != nil || len(p1) != 2 {
		t.Fatalf("%d %v", len(p1), err)
	}
	p2, _ := e.s.UsageEvents(ctx, e.person, domain.UsageEventsQuery{Limit: 10, After: p1[1].Seq})
	if len(p2) != 3 || p2[0].Seq <= p1[1].Seq || ptrv(p2[0].Tokens.FreshInput) != 3 || len(p2[0].Sources) != 1 || p2[0].Sources[0] != "manual" {
		t.Fatalf("%+v", p2)
	}
	if _, err = e.s.UsageEvents(ctx, e.person, domain.UsageEventsQuery{Limit: 9999}); err == nil {
		t.Fatal("limit is bounded")
	}
}

func TestUsageIsPartOfTheExportAndCredentialsStillAreNot(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, _, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "sess-1", "")
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "l1", SessionExternalID: "sess-1", RequestID: "m1", Usage: canon(11, 0, 1)})
	var n int
	for _, tbl := range []string{"usage_event", "usage_observation", "usage_adjustment"} {
		if rule, ok := exportRule(tbl); !ok || rule.Include == "" {
			t.Errorf("%s must be exported", tbl)
		}
	}
	if err := e.db.QueryRow("SELECT count(*) FROM usage_observation").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
