package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

// metricUse reports a fully described Anthropic request against an attempt, so it is priced completely.
func (e *claimEnv) metricUse(attemptID, id string, in, out int) {
	e.t.Helper()
	u := map[string]any{"input_tokens": f64(in), "cache_read_input_tokens": f64(0), "output_tokens": f64(out),
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": f64(0), "ephemeral_1h_input_tokens": f64(0)},
		"service_tier":   "standard", "speed": "standard", "inference_geo": "global"}
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: id, Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5",
		RequestID: id, OccurredAt: e.at(0), Shape: "anthropic", Usage: u, AttemptID: attemptID})
}

// metricRun does one piece of agent work end to end and leaves the clock where it is.
type metricRun struct {
	issue   domain.Issue
	agent   domain.Context
	claim   domain.ClaimResult
	attempt domain.AttemptDetail
	sub     domain.SubmissionDetail
	started time.Time
}

func (e *claimEnv) metricStart(name string) metricRun {
	e.t.Helper()
	_, ag := e.newAgent(name, domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5"})
	r := e.mustClaim(ag, e.ready("work by "+name, "high", ag))
	return metricRun{issue: r.Issue, agent: ag, claim: r, attempt: e.startFor(ag, r), started: e.clock.now()}
}

// metricWork lets time pass while the worker keeps its claim alive, as a real one would.
func (e *claimEnv) metricWork(who domain.Context, r domain.ClaimResult, d time.Duration) {
	e.t.Helper()
	for d > 0 {
		step := 10 * time.Minute
		if d < step {
			step = d
		}
		e.clock.advance(step)
		d -= step
		if _, err := e.beat(who, r); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *claimEnv) metricSubmit(m *metricRun, work time.Duration, outcome string) {
	e.t.Helper()
	e.metricWork(m.agent, m.claim, work)
	if _, err := e.s.FinishAttempt(bg, m.agent, domain.FinishAttempt{OperationID: op(), AttemptID: m.attempt.Attempt.ID, Outcome: outcome, Summary: "done"}); err != nil {
		e.t.Fatal(err)
	}
	if outcome != "succeeded" {
		return
	}
	sub, err := e.submitWith(m.agent, m.attempt.Attempt.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	m.sub = sub
}

func (e *claimEnv) metricReturn(m *metricRun, wait time.Duration) {
	e.t.Helper()
	e.clock.advance(wait)
	if _, err := e.s.ReturnWork(bg, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: m.sub.Submission.ID, Reason: "Please add a test"}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *claimEnv) metricAccept(m *metricRun, wait time.Duration) time.Time {
	e.t.Helper()
	e.clock.advance(wait)
	if _, err := e.accept(m.sub, ""); err != nil {
		e.t.Fatal(err)
	}
	return e.clock.now()
}

type metricsWorld struct {
	from, to                           string
	atlas, beta, gamma, delta, epsilon metricRun
	human                              domain.Issue
	canceled, merged, imported         domain.Issue
	atlasCycle, atlasDelay             time.Duration
	humanAttempt                       string
}

// metricsWorld builds a small, known history inside one window:
//
//	Atlas    accepted (agent), forecast met, priced usage
//	Beta     returned once, then accepted (agent), forecast badly exceeded, usage on both attempts
//	Gamma    an attempt that failed (agent), nothing submitted
//	Delta    accepted (agent), then reopened, no usage, no forecast
//	Epsilon  submitted and waiting for review (agent)
//	Human    a person's own work, accepted, no usage
//	one canceled issue, one merged duplicate, one issue imported as done
func (e *claimEnv) metricsWorld() metricsWorld {
	e.t.Helper()
	w := metricsWorld{from: e.clock.now().Add(-time.Hour).UTC().Format(time.RFC3339)}

	w.atlas = e.metricStart("Atlas")
	e.metricUse(w.atlas.attempt.Attempt.ID, "atlas-1", 500, 300)
	e.mustForecast(e.person, domain.SetForecast{IssueID: w.atlas.issue.ID, Kind: "manual", Tokens: domain.Range{Low: i64(500), Likely: i64(1000), High: i64(2000)}, Confidence: "medium", Method: "guess"})
	e.metricSubmit(&w.atlas, 2*time.Hour, "succeeded")
	w.atlasDelay = 30 * time.Minute
	acc := e.metricAccept(&w.atlas, w.atlasDelay)
	w.atlasCycle = acc.Sub(w.atlas.started)

	w.beta = e.metricStart("Beta")
	e.metricUse(w.beta.attempt.Attempt.ID, "beta-1", 5000, 5000)
	e.mustForecast(e.person, domain.SetForecast{IssueID: w.beta.issue.ID, Kind: "manual", Tokens: domain.Range{Low: i64(500), Likely: i64(1000), High: i64(2000)}, Confidence: "low", Method: "guess"})
	e.metricSubmit(&w.beta, time.Hour, "succeeded")
	e.metricReturn(&w.beta, 20*time.Minute)
	r2 := e.mustClaim(w.beta.agent, e.issue(w.beta.issue.ID))
	d2, err := e.s.StartAttempt(bg, w.beta.agent, domain.StartAttempt{OperationID: op(), IssueID: w.beta.issue.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, ResumeFrom: w.beta.attempt.Attempt.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	w.beta.attempt, w.beta.claim = d2, r2
	e.metricUse(d2.Attempt.ID, "beta-2", 1000, 1000)
	e.metricSubmit(&w.beta, 30*time.Minute, "succeeded")
	e.metricAccept(&w.beta, 10*time.Minute)

	w.gamma = e.metricStart("Gamma")
	e.metricSubmit(&w.gamma, 10*time.Minute, "failed")

	w.delta = e.metricStart("Delta")
	e.metricSubmit(&w.delta, 15*time.Minute, "succeeded")
	e.metricAccept(&w.delta, 5*time.Minute)
	if _, err := e.s.ReopenWork(bg, e.person, domain.ReopenWork{OperationID: op(), IssueID: w.delta.issue.ID, Reason: "Regressed"}); err != nil {
		e.t.Fatal(err)
	}

	w.epsilon = e.metricStart("Epsilon")
	e.metricSubmit(&w.epsilon, 5*time.Minute, "succeeded")

	i := newIssue(e.t, e.s, e.person, "do it myself")
	i = mustPatch(e.t, e.s, e.person, i, func(u *domain.Update) {
		u.Description, u.Priority, u.OwnerID, u.ExecutorID = sptr("Outcome"), sptr("high"), sptr(e.person.Actor.ID), sptr(e.person.Actor.ID)
		u.Acceptance, u.StoryPoints = &[]string{"Done"}, iptr(3)
	})
	e.s.Transition(bg, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	mine := e.mustClaim(e.person, e.issue(i.ID))
	d := e.startFor(e.person, mine)
	w.humanAttempt = d.Attempt.ID
	e.metricWork(e.person, mine, time.Hour)
	e.s.FinishAttempt(bg, e.person, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"})
	sub, err := e.submitWith(e.person, d.Attempt.ID, domain.EvidenceInput{Kind: "note", Label: "manual check", Text: "Clicked through."})
	if err != nil {
		e.t.Fatal(err)
	}
	e.clock.advance(time.Minute)
	if _, err = e.accept(sub, ""); err != nil {
		e.t.Fatal(err)
	}
	w.human = e.issue(i.ID)

	// Usage that belongs to no issue.
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "stray", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "stray", OccurredAt: e.at(0), Shape: "canonical", Usage: canon(10, 0, 10)})

	// Canceled, a merged duplicate, and work imported as done.
	w.canceled = newIssue(e.t, e.s, e.person, "not needed")
	if _, err = e.s.Transition(bg, e.person, domain.Transition{OperationID: op(), ID: w.canceled.ID, ExpectedRevision: w.canceled.Revision, To: "canceled"}); err != nil {
		e.t.Fatal(err)
	}
	keep, dup := newIssue(e.t, e.s, e.person, "the real one"), newIssue(e.t, e.s, e.person, "the real one again")
	if _, err = e.merge(e.person, dup, keep, "same thing"); err != nil {
		e.t.Fatal(err)
	}
	w.merged = dup
	e.mustApply("github", payload(e.t, ghRec(1, map[string]any{"state": "closed", "title": "Closed at the source"})), domain.ImportMapping{})
	w.imported = e.importedIssue("github:acme/web#1")

	e.clock.advance(time.Hour) // the waiting submission ages
	w.to = e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)
	return w
}

func (e *claimEnv) metrics(q domain.MetricsQuery) domain.MetricsReport {
	e.t.Helper()
	r, err := e.s.Metrics(bg, e.person, q)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *claimEnv) metricRecords(q domain.MetricsQuery, metric string, limit, offset int) domain.MetricRecords {
	e.t.Helper()
	r, err := e.s.MetricRecords(bg, e.person, domain.MetricsRecordsQuery{MetricsQuery: q, Metric: metric, Limit: limit, Offset: offset})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func ms(d time.Duration) int64 { return d.Milliseconds() }

func TestMetricsComeFromTheRecordedEventsAndSayWhatTheyDoNotCover(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	r := e.metrics(domain.MetricsQuery{From: w.from, To: w.to})

	// Delivery: only a person's acceptance is throughput.
	d := r.Delivery
	if d.Accepted != 4 || d.ByExecutor["agent"] != 3 || d.ByExecutor["human"] != 1 || d.ByType["task"] != 4 {
		t.Fatalf("accepted: %+v", d)
	}
	if d.ReopenedSince != 1 || d.StillAccepted != 3 {
		t.Fatalf("reopened work is visible beside the count: %+v", d)
	}
	if d.Canceled != 2 || d.Merged != 1 {
		t.Fatalf("canceled work and merged duplicates are not throughput: %+v", d)
	}
	if d.ClosedWithoutReview != 1 {
		t.Fatalf("work imported as done has no acceptance and is shown apart: %+v", d)
	}

	// Cycle time: first attempt to acceptance, wall clock.
	if r.Cycle.Spread.N != 4 || r.Cycle.Unmeasured != 0 || r.Cycle.Spread.Enough {
		t.Fatalf("four measurements are too few for percentiles: %+v", r.Cycle)
	}
	if *r.Cycle.Spread.Max < ms(w.atlasCycle) {
		t.Fatalf("%v < %v", *r.Cycle.Spread.Max, ms(w.atlasCycle))
	}

	// Review: five responses (four accepted, one returned), one waiting.
	v := r.Review
	if v.Accepted != 4 || v.Returned != 1 || v.Withdrawn != 0 || v.ReturnRate != (domain.Ratio{Num: 1, Den: 5}) || v.ReopenRate != (domain.Ratio{Num: 1, Den: 4}) {
		t.Fatalf("%+v", v)
	}
	if !v.Delay.Enough || v.Delay.N != 5 || *v.Delay.Max != ms(30*time.Minute) || *v.Delay.Min != ms(time.Minute) {
		t.Fatalf("delay is submission to first response: %+v", v.Delay)
	}
	if v.Pending != 1 || v.PendingAge.N != 1 || *v.PendingAge.Max < ms(time.Hour) {
		t.Fatalf("the waiting one has been waiting: %+v", v)
	}

	// Agents: how runs ended is not what people made of the work.
	a := r.Agents
	if a.Total != 6 || a.Attempts["succeeded"] != 5 || a.Attempts["failed"] != 1 || a.HumanAttempts != 1 {
		t.Fatalf("%+v", a)
	}
	if a.ReviewedAccepted != 3 || a.ReviewedReturned != 1 {
		t.Fatalf("%+v", a)
	}

	// Cost of accepted work is the whole recorded cost, failed and reworked attempts included, never averaged over unpriced work.
	cp := r.CostPerAcc
	if cp.Issues != 4 || cp.Complete != 2 || cp.NoUsage != 2 || cp.Partial != 0 || cp.Unpriced != 0 || cp.CompleteTotal == nil || cp.Average == nil || cp.Currency != "USD" {
		t.Fatalf("%+v", cp)
	}
	atlas, beta := e.cost(domain.CostQuery{IssueID: w.atlas.issue.ID}), e.cost(domain.CostQuery{IssueID: w.beta.issue.ID})
	if atlas.Status != "complete" || beta.Status != "complete" || beta.Events != 2 {
		t.Fatalf("%+v %+v", atlas, beta)
	}
	if *cp.CompleteTotal != *cp.FloorTotal {
		t.Fatalf("with nothing partial the floor is the total: %v %v", *cp.CompleteTotal, *cp.FloorTotal)
	}

	// Usage incurred in the window is a separate figure, and the stray usage is counted apart.
	if r.Usage.Cost.Events != 4 || r.Usage.Unattributed != 1 || r.Usage.Filtered {
		t.Fatalf("%+v", r.Usage)
	}

	// Forecasts: the original plan against recorded tokens; missing forecasts are counted, not skipped.
	f := r.Forecast
	if f.Accepted != 4 || f.Baseline.Within != 1 || f.Baseline.OverHigh != 1 || f.Baseline.None != 2 || f.Baseline.IncompleteObserved != 0 || f.Current != f.Baseline {
		t.Fatalf("%+v", f)
	}
	if r.Empty || r.Version != domain.MetricsVersion || len(r.Notes) < 2 {
		t.Fatalf("%+v", r)
	}
}

func TestEveryFigureCanBeListedAsItsRecordsAndTheTotalsAgree(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	q := domain.MetricsQuery{From: w.from, To: w.to}
	r := e.metrics(q)
	want := map[string]int{
		domain.MetricAccepted:        r.Delivery.Accepted,
		domain.MetricCycleTime:       r.Cycle.Spread.N,
		domain.MetricReviewResponse:  r.Review.Accepted + r.Review.Returned + r.Review.Withdrawn,
		domain.MetricReturned:        r.Review.Returned,
		domain.MetricReopenedSince:   r.Delivery.ReopenedSince,
		domain.MetricReviewPending:   r.Review.Pending,
		domain.MetricAgentAttempts:   r.Agents.Total,
		domain.MetricCanceled:        r.Delivery.Canceled,
		domain.MetricClosedNoReview:  r.Delivery.ClosedWithoutReview,
		domain.MetricCostPerAccepted: r.CostPerAcc.Issues,
		domain.MetricForecast:        r.Forecast.Accepted,
	}
	if len(want) != len(domain.MetricNames) {
		t.Fatal("every metric has a reconciliation here")
	}
	for name, n := range want {
		recs := e.metricRecords(q, name, 200, 0)
		if recs.Total != n || len(recs.Records) != n || recs.Metric != name {
			t.Errorf("%s: %d records, figure says %d", name, recs.Total, n)
		}
		for _, x := range recs.Records {
			if x.IssueID == "" || x.Identifier == "" || x.At == "" || x.Metric != name {
				t.Errorf("%s: a record cannot be followed back to its issue: %+v", name, x)
			}
		}
	}
	// ...and against the events themselves, counted another way.
	var accepted, returned int
	e.db.QueryRow("SELECT count(DISTINCT issue_id) FROM review_event WHERE kind='accepted'").Scan(&accepted)
	e.db.QueryRow("SELECT count(*) FROM review_event WHERE kind='returned'").Scan(&returned)
	if accepted != r.Delivery.Accepted || returned != r.Review.Returned {
		t.Fatalf("%d %d", accepted, returned)
	}
	var started int
	e.db.QueryRow("SELECT count(*) FROM attempt WHERE ended_ms IS NOT NULL").Scan(&started)
	if started != r.Agents.Total+r.Agents.HumanAttempts {
		t.Fatalf("%d", started)
	}

	// Cost records carry the status and the amount, so a screen cannot show an unpriced figure bare.
	for _, x := range e.metricRecords(q, domain.MetricCostPerAccepted, 200, 0).Records {
		if (x.Label == "complete") != (x.Amount != nil) {
			t.Fatalf("%+v", x)
		}
	}
	// Cycle records carry their durations; reopened work is flagged.
	for _, x := range e.metricRecords(q, domain.MetricCycleTime, 200, 0).Records {
		if x.DurationMS == nil || *x.DurationMS <= 0 {
			t.Fatalf("%+v", x)
		}
	}
	// Paging walks the same list without gaps or repeats.
	seen := map[string]bool{}
	for off := 0; off < 4; off++ {
		p := e.metricRecords(q, domain.MetricAccepted, 1, off)
		if p.Total != 4 || len(p.Records) != 1 || seen[p.Records[0].IssueID] {
			t.Fatalf("%d %+v", off, p)
		}
		seen[p.Records[0].IssueID] = true
	}
	if past := e.metricRecords(q, domain.MetricAccepted, 10, 4); len(past.Records) != 0 || past.Total != 4 {
		t.Fatalf("%+v", past)
	}
	// Newest first.
	recs := e.metricRecords(q, domain.MetricAccepted, 200, 0).Records
	for i := 1; i < len(recs); i++ {
		if recs[i-1].At < recs[i].At {
			t.Fatalf("%v", recs)
		}
	}
}

func TestCanceledMergedImportedAndReopenedWorkAreTreatedAsDocumented(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	q := domain.MetricsQuery{From: w.from, To: w.to}
	ids := func(metric string) string {
		var out []string
		for _, x := range e.metricRecords(q, metric, 200, 0).Records {
			out = append(out, x.IssueID+":"+x.Label)
		}
		return strings.Join(out, ",")
	}
	accepted := ids(domain.MetricAccepted)
	for _, not := range []domain.Issue{w.canceled, w.merged, w.imported, w.gamma.issue, w.epsilon.issue} {
		if strings.Contains(accepted, not.ID) {
			t.Fatalf("%s is not throughput", not.Identifier)
		}
	}
	if !strings.Contains(accepted, w.delta.issue.ID) {
		t.Fatal("work accepted and later reopened was accepted in the window, and says so beside it")
	}
	if got := ids(domain.MetricReopenedSince); !strings.HasPrefix(got, w.delta.issue.ID) || strings.Count(got, ",") != 0 {
		t.Fatalf("%s", got)
	}
	cn := ids(domain.MetricCanceled)
	if !strings.Contains(cn, w.canceled.ID+":canceled") || !strings.Contains(cn, w.merged.ID+":merged duplicate") {
		t.Fatalf("%s", cn)
	}
	if got := ids(domain.MetricClosedNoReview); got != w.imported.ID+":done, no acceptance on record" {
		t.Fatalf("%s", got)
	}
	// An issue accepted twice in the window counts once, and its cycle ends at the later acceptance.
	e.clock.advance(time.Minute)
	if _, err := e.s.ReopenWork(bg, e.person, domain.ReopenWork{OperationID: op(), IssueID: w.atlas.issue.ID, Reason: "again"}); err != nil {
		t.Fatal(err)
	}
	r2 := e.mustClaim(w.atlas.agent, e.issue(w.atlas.issue.ID))
	d2, err := e.s.StartAttempt(bg, w.atlas.agent, domain.StartAttempt{OperationID: op(), IssueID: w.atlas.issue.ID, ClaimID: r2.Claim.ID, Generation: r2.Claim.Generation, ResumeFrom: w.atlas.attempt.Attempt.ID})
	if err != nil {
		t.Fatal(err)
	}
	w.atlas.attempt, w.atlas.claim = d2, r2
	e.metricSubmit(&w.atlas, 10*time.Minute, "succeeded")
	e.metricAccept(&w.atlas, time.Minute)
	q.To = e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)
	r := e.metrics(q)
	if r.Delivery.Accepted != 4 || r.Delivery.ReopenedSince != 1 {
		t.Fatalf("accepted twice, counted once; only Delta is still reopened: %+v", r.Delivery)
	}
	if r.Review.Accepted != 5 {
		t.Fatalf("every acceptance is still a review response: %+v", r.Review)
	}
}

func TestAnEmptyWindowIsEmptyAndNothingIsInvented(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	r := e.metrics(domain.MetricsQuery{From: "2020-01-01T00:00:00Z", To: "2020-02-01T00:00:00Z"})
	if !r.Empty || r.Delivery.Accepted != 0 || r.Cycle.Spread.N != 0 || r.Cycle.Spread.Min != nil || r.Cycle.Spread.Median != nil || r.Review.ReturnRate.Den != 0 ||
		r.Agents.Total != 0 || len(r.Commitment.Sprints) != 0 || r.Usage.Cost.Events != 0 || r.CostPerAcc.Issues != 0 || r.CostPerAcc.Average != nil || r.CostPerAcc.CompleteTotal != nil {
		t.Fatalf("%+v", r)
	}
	// A past window does not borrow today's queue as its own history: the pending figure is as of now, and says so.
	if r.Review.AsOf == "" || r.Review.Pending != 1 {
		t.Fatalf("%+v", r.Review)
	}
	// Only a window that holds the world is not empty.
	if e.metrics(domain.MetricsQuery{From: w.from, To: w.to}).Empty {
		t.Fatal("empty")
	}
	// The window includes from and excludes to.
	atlasAt := e.metricRecords(domain.MetricsQuery{From: w.from, To: w.to}, domain.MetricAccepted, 200, 0).Records
	at := atlasAt[len(atlasAt)-1].At // the oldest acceptance
	if n := e.metrics(domain.MetricsQuery{From: at, To: w.to}).Delivery.Accepted; n != 4 {
		t.Fatalf("from is included: %d", n)
	}
	if n := e.metrics(domain.MetricsQuery{From: w.from, To: at}).Delivery.Accepted; n != 0 {
		t.Fatalf("to is excluded: %d", n)
	}
}

func TestAQueryIsValidatedAndEveryFaultIsReported(t *testing.T) {
	e := newClaimEnv(t)
	bad := func(q domain.MetricsQuery, wantFields ...string) {
		t.Helper()
		_, err := e.s.Metrics(bg, e.person, q)
		var de *domain.Error
		if err == nil || !errors.As(err, &de) || de.Code != "validation_failed" {
			t.Fatalf("%+v: %v", q, err)
		}
		raw, _ := json.Marshal(de)
		for _, f := range wantFields {
			if !strings.Contains(string(raw), `"`+f+`"`) {
				t.Fatalf("%+v: %s", q, raw)
			}
		}
	}
	bad(domain.MetricsQuery{}, "from", "to")
	bad(domain.MetricsQuery{From: "2027-01-02T00:00:00Z", To: "2027-01-01T00:00:00Z"}, "to")
	bad(domain.MetricsQuery{From: "2027-01-01T00:00:00Z", To: "2027-01-01T00:00:00Z"}, "to")
	bad(domain.MetricsQuery{From: "2025-01-01T00:00:00Z", To: "2027-01-01T00:00:00Z"}, "to")
	bad(domain.MetricsQuery{From: "yesterday", To: "2027-01-01T00:00:00Z", Type: "saga", Executor: "robot"}, "from", "type", "executor")
	if _, err := e.s.Metrics(bg, e.person, domain.MetricsQuery{From: "2026-01-01T00:00:00Z", To: "2027-01-01T00:00:00Z"}); err != nil {
		t.Fatalf("365 days is allowed: %v", err)
	}
	for _, rq := range []domain.MetricsRecordsQuery{
		{MetricsQuery: domain.MetricsQuery{From: "2027-01-01T00:00:00Z", To: "2027-01-02T00:00:00Z"}, Metric: "leaderboard"},
		{MetricsQuery: domain.MetricsQuery{From: "2027-01-01T00:00:00Z", To: "2027-01-02T00:00:00Z"}, Metric: domain.MetricAccepted, Limit: 201},
		{MetricsQuery: domain.MetricsQuery{From: "2027-01-01T00:00:00Z", To: "2027-01-02T00:00:00Z"}, Metric: domain.MetricAccepted, Offset: -1},
	} {
		if _, err := e.s.MetricRecords(bg, e.person, rq); codeOf(t, err) != "validation_failed" {
			t.Fatalf("%+v: %v", rq, err)
		}
	}
}

func TestFiltersNarrowTheWorkAndSaySoWhereTheyDoNot(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	base := domain.MetricsQuery{From: w.from, To: w.to}

	human := base
	human.Executor = "human"
	r := e.metrics(human)
	if r.Delivery.Accepted != 1 || r.Delivery.ByExecutor["human"] != 1 || r.Agents.Total != 0 || r.Review.Accepted != 1 || r.Review.Pending != 0 || r.CostPerAcc.Issues != 1 || r.CostPerAcc.NoUsage != 1 {
		t.Fatalf("%+v", r)
	}
	agent := base
	agent.Executor = "agent"
	r = e.metrics(agent)
	if r.Delivery.Accepted != 3 || r.Agents.Total != 6 || r.Agents.HumanAttempts != 0 || r.Review.Pending != 1 || r.Review.Returned != 1 {
		t.Fatalf("%+v", r)
	}
	if !r.Usage.Filtered || r.Usage.Unattributed != 0 {
		t.Fatalf("usage that belongs to no issue is not in any filter: %+v", r.Usage)
	}
	if r.Usage.Cost.Events != 3 {
		t.Fatalf("usage tied to agent attempts: %+v", r.Usage.Cost.Events)
	}
	if !strings.Contains(strings.Join(r.Notes, " "), "Sprint commitment is never narrowed") {
		t.Fatalf("%v", r.Notes)
	}

	// An issue type narrows by the issue.
	mustPatch(t, e.s, e.person, e.issue(w.delta.issue.ID), func(u *domain.Update) { u.Type = sptr("bug") })
	bug := base
	bug.Type = "bug"
	r = e.metrics(bug)
	if r.Delivery.Accepted != 1 || r.Delivery.ByType["bug"] != 1 || r.Review.Accepted != 1 || r.Agents.Total != 1 || r.Delivery.ReopenedSince != 1 {
		t.Fatalf("%+v", r)
	}
	if got := e.metricRecords(bug, domain.MetricAccepted, 10, 0); got.Total != 1 || got.Records[0].IssueID != w.delta.issue.ID {
		t.Fatalf("%+v", got)
	}
	// The report's figures and its records use the same filter.
	for _, m := range domain.MetricNames {
		if m == domain.MetricReviewPending {
			continue
		}
		_ = e.metricRecords(bug, m, 10, 0)
	}

	// A project narrows by the issue's project.
	p, err := e.s.CreateProject(bg, e.person, domain.CreateProject{OperationID: op(), Name: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	cur := e.issue(w.atlas.issue.ID)
	mustPatch(t, e.s, e.person, cur, func(u *domain.Update) { u.ProjectID = sptr(p.ID) })
	proj := base
	proj.ProjectID = p.ID
	r = e.metrics(proj)
	if r.Delivery.Accepted != 1 || r.CostPerAcc.Issues != 1 || r.CostPerAcc.Complete != 1 || r.Agents.Total != 1 || r.Usage.Cost.Events != 1 {
		t.Fatalf("%+v", r)
	}
	none := base
	none.ProjectID = "no-such-project"
	if r = e.metrics(none); r.Delivery.Accepted != 0 || r.Usage.Cost.Events != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestCostIncurredInTheWindowIsNotTheCostOfWorkAcceptedInIt(t *testing.T) {
	e := newClaimEnv(t)
	m := e.metricStart("Atlas")
	e.metricUse(m.attempt.Attempt.ID, "early", 1000, 1000) // before the window below
	e.metricWork(m.agent, m.claim, 48*time.Hour)
	from := e.clock.now().UTC().Format(time.RFC3339)
	e.metricUse(m.attempt.Attempt.ID, "late", 2000, 2000)
	e.metricSubmit(&m, time.Hour, "succeeded")
	e.metricAccept(&m, time.Hour)
	to := e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)
	r := e.metrics(domain.MetricsQuery{From: from, To: to})
	whole := e.cost(domain.CostQuery{IssueID: m.issue.ID})
	if r.Usage.Cost.Events != 1 || whole.Events != 2 {
		t.Fatalf("one event in the window, two in the issue's life: %d %d", r.Usage.Cost.Events, whole.Events)
	}
	if r.CostPerAcc.CompleteTotal == nil || *r.CostPerAcc.CompleteTotal != *whole.Amount || *r.Usage.Cost.Amount == *whole.Amount {
		t.Fatalf("accepted work is costed whole, the window only by what happened in it: %v %v %v", r.CostPerAcc.CompleteTotal, r.Usage.Cost.Amount, whole.Amount)
	}
	if *r.CostPerAcc.Average != *whole.Amount {
		t.Fatalf("an average over one issue is that issue: %v", *r.CostPerAcc.Average)
	}
}

func TestUnpricedAndMissingCostIsCountedNeverAveragedIn(t *testing.T) {
	e := newClaimEnv(t)
	priced := e.metricStart("Priced")
	e.metricUse(priced.attempt.Attempt.ID, "p", 1000, 1000)
	e.metricSubmit(&priced, time.Hour, "succeeded")
	e.metricAccept(&priced, time.Minute)

	odd := e.metricStart("Odd")
	// A model with no rate cannot be priced.
	u := map[string]any{"input_tokens": f64(100), "cache_read_input_tokens": f64(0), "output_tokens": f64(100),
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": f64(0), "ephemeral_1h_input_tokens": f64(0)}, "service_tier": "standard", "speed": "standard", "inference_geo": "global"}
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "odd", Harness: "claude-code", Provider: "anthropic", Model: "claude-brand-new-9", RequestID: "odd", OccurredAt: e.at(0), Shape: "anthropic", Usage: u, AttemptID: odd.attempt.Attempt.ID})
	e.metricSubmit(&odd, time.Hour, "succeeded")
	e.metricAccept(&odd, time.Minute)

	part := e.metricStart("Part")
	// Usage that does not report every category can be priced only in part: a floor.
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "part", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "part", OccurredAt: e.at(0), Shape: "canonical", Usage: canon(400, 0, 300), AttemptID: part.attempt.Attempt.ID})
	e.metricSubmit(&part, time.Hour, "succeeded")
	e.metricAccept(&part, time.Minute)

	free := e.metricStart("Free")
	e.metricSubmit(&free, time.Hour, "succeeded")
	e.metricAccept(&free, time.Minute)

	r := e.metrics(domain.MetricsQuery{From: e.clock.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339), To: e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)})
	c := r.CostPerAcc
	if c.Issues != 4 || c.Complete != 1 || c.Unpriced != 1 || c.NoUsage != 1 || c.Partial != 1 {
		t.Fatalf("%+v", c)
	}
	one, floor := e.cost(domain.CostQuery{IssueID: priced.issue.ID}), e.cost(domain.CostQuery{IssueID: part.issue.ID})
	if floor.Status != "partial" || floor.Amount == nil {
		t.Fatalf("%+v", floor)
	}
	if *c.Average != *one.Amount || *c.CompleteTotal != *one.Amount {
		t.Fatalf("the average is over the one fully priced issue, not over all four: %+v", c)
	}
	sum := ratOf(one.Amount)
	sum.Add(sum, ratOf(floor.Amount))
	if *c.FloorTotal != pricing.Decimal(sum) {
		t.Fatalf("the floor adds what the partial issue could be priced for: %s", *c.FloorTotal)
	}
	// Records say which is which.
	labels := map[string]int{}
	for _, x := range e.metricRecords(domain.MetricsQuery{From: r.Window.From, To: r.Window.To}, domain.MetricCostPerAccepted, 10, 0).Records {
		labels[x.Label]++
	}
	if labels["complete"] != 1 || labels["unpriced"] != 1 || labels["none"] != 1 || labels["partial"] != 1 {
		t.Fatalf("%v", labels)
	}
}

func TestForecastsAreComparedInTokensAndIncompleteUseIsFlagged(t *testing.T) {
	e := newClaimEnv(t)
	m := e.metricStart("Atlas")
	e.mustForecast(e.person, domain.SetForecast{IssueID: m.issue.ID, Kind: "manual", Tokens: domain.Range{Low: i64(500), Likely: i64(1000), High: i64(2000)}, Confidence: "medium", Method: "guess"})
	// A revision: the original plan stays the baseline.
	e.mustForecast(e.person, domain.SetForecast{IssueID: m.issue.ID, Kind: "manual", Tokens: domain.Range{Likely: i64(100), High: i64(150)}, Confidence: "medium", Method: "tighter", Reason: "Scoped down"})
	// An agent's proposal nobody adopted is not a forecast of record.
	e.mustForecast(m.agent, domain.SetForecast{IssueID: m.issue.ID, Tokens: domain.Range{Likely: i64(100_000), High: i64(200_000)}, Confidence: "low", Method: "agent estimate"})
	// Usage that did not report every category is a floor.
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "f1", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "f1", OccurredAt: e.at(0), Shape: "canonical", Usage: canon(400, 0, 300), AttemptID: m.attempt.Attempt.ID})
	e.metricSubmit(&m, time.Hour, "succeeded")
	e.metricAccept(&m, time.Minute)
	r := e.metrics(domain.MetricsQuery{From: e.clock.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339), To: e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)})
	f := r.Forecast
	if f.Baseline.Within != 1 || f.Current.OverHigh != 1 || f.Baseline.IncompleteObserved != 1 || f.Current.IncompleteObserved != 1 {
		t.Fatalf("700 tokens: inside the original plan, over the revised one, and the use is a floor: %+v", f)
	}
	recs := e.metricRecords(domain.MetricsQuery{From: r.Window.From, To: r.Window.To}, domain.MetricForecast, 10, 0).Records
	if len(recs) != 1 || !strings.Contains(recs[0].Label, "original: within+floor") || !strings.Contains(recs[0].Label, "current: over_high+floor") {
		t.Fatalf("%+v", recs)
	}
}

func TestHumanCommitmentIsReadFromTheSprintCloseAndNeverMixedWithAgentWork(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	h1, h2, a1 := e.humanWork("Human one", 5), e.humanWork("Human two", 3), e.agentWork("Agent one", ag)
	e.mustAdd(sp, h1, h2, a1)
	e.mustStart(sp)
	late := e.humanWork("Late", 2)
	e.mustAdd(sp, late)
	e.setStatus(h1.ID, "done")
	e.setStatus(a1.ID, "done")
	e.clock.advance(5 * 24 * time.Hour)
	if _, err := e.closeWith(sp, domain.Carryover{Default: "backlog"}, "ok"); err != nil {
		t.Fatal(err)
	}
	q := domain.MetricsQuery{From: e.clock.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339), To: e.clock.now().Add(24 * time.Hour).UTC().Format(time.RFC3339)}
	r := e.metrics(q)
	if len(r.Commitment.Sprints) != 1 {
		t.Fatalf("%+v", r.Commitment)
	}
	s := r.Commitment.Sprints[0]
	if s.Name != "S" || s.CommittedHumanPoints != 8 || s.CompletedHumanPoints != 5 || s.CommittedHumanIssues != 2 || s.CompletedHumanIssues != 1 ||
		s.CommittedAgentIssues != 1 || s.CompletedAgentIssues != 1 || s.Added != 1 || s.HumanUnpointed != 0 || s.ClosedAt == "" {
		t.Fatalf("%+v", s)
	}
	if r.Empty {
		t.Fatal("a closed sprint is something that happened")
	}
	// A window that does not hold the close does not list it.
	if got := e.metrics(domain.MetricsQuery{From: "2027-01-01T00:00:00Z", To: "2027-01-02T00:00:00Z"}); len(got.Commitment.Sprints) != 0 {
		t.Fatalf("%+v", got.Commitment)
	}
	// Filters do not narrow it, and the report says so.
	f := q
	f.Executor = "agent"
	if got := e.metrics(f); len(got.Commitment.Sprints) != 1 {
		t.Fatalf("%+v", got.Commitment)
	}
}

func TestAReportWritesNothingAndTooMuchWorkIsRefusedNotTruncated(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	count := func() [4]int {
		var n [4]int
		e.db.QueryRow("SELECT count(*) FROM receipt").Scan(&n[0])
		e.db.QueryRow("SELECT count(*) FROM history").Scan(&n[1])
		e.db.QueryRow("SELECT count(*) FROM review_event").Scan(&n[2])
		e.db.QueryRow("SELECT count(*) FROM usage_event").Scan(&n[3])
		return n
	}
	before := count()
	q := domain.MetricsQuery{From: w.from, To: w.to}
	e.metrics(q)
	for _, m := range domain.MetricNames {
		e.metricRecords(q, m, 10, 0)
	}
	if _, err := e.s.MetricsDefinitions(bg, e.person); err != nil {
		t.Fatal(err)
	}
	if count() != before {
		t.Fatal("a report is a read")
	}
	if err := tooMany(domain.MaxMetricsIssues); err != nil {
		t.Fatal(err)
	}
	if err := tooMany(domain.MaxMetricsIssues + 1); codeOf(t, err) != "window_too_large" {
		t.Fatalf("%v", err)
	}
}

func TestEachDefinitionNamesARealMetricAndEveryMetricIsDefined(t *testing.T) {
	defs := domain.MetricDefinitions()
	ids, records := map[string]bool{}, map[string]bool{}
	for _, d := range defs {
		if d.ID == "" || d.Panel == "" || d.Name == "" || d.Counts == "" || d.Treatment == "" || ids[d.ID] {
			t.Fatalf("%+v", d)
		}
		ids[d.ID] = true
		if d.Records != "" {
			if !domain.ValidMetric(d.Records) {
				t.Fatalf("%s names a list that does not exist: %s", d.ID, d.Records)
			}
			records[d.Records] = true
		}
	}
	for _, m := range domain.MetricNames {
		if !records[m] {
			t.Errorf("%s can be listed but no definition says what it is", m)
		}
	}
	// Every panel in the report has a definition.
	raw, _ := json.Marshal(domain.MetricsReport{})
	var shape map[string]any
	json.Unmarshal(raw, &shape)
	panels := map[string]bool{}
	for _, d := range defs {
		panels[d.Panel] = true
	}
	for _, p := range []string{"delivery", "cycle", "review", "agents", "commitment", "usage", "costPerAccepted", "forecast"} {
		if _, ok := shape[p]; !ok || !panels[p] {
			t.Errorf("panel %s", p)
		}
	}
}

func TestSpreadOnlyShowsPercentilesWhenThereIsEnoughToSay(t *testing.T) {
	if s := domain.SpreadOf(nil); s.N != 0 || s.Min != nil || s.Enough {
		t.Fatalf("%+v", s)
	}
	four := domain.SpreadOf([]int64{40, 10, 30, 20})
	if four.Enough || four.Median != nil || *four.Min != 10 || *four.Max != 40 || four.N != 4 {
		t.Fatalf("%+v", four)
	}
	ten := domain.SpreadOf([]int64{100, 90, 80, 70, 60, 50, 40, 30, 20, 10})
	if !ten.Enough || *ten.P25 != 30 || *ten.Median != 50 || *ten.P75 != 80 || *ten.P90 != 90 {
		t.Fatalf("nearest rank, so each is a value that was seen: %d %d %d %d", *ten.P25, *ten.Median, *ten.P75, *ten.P90)
	}
	five := domain.SpreadOf([]int64{1, 2, 3, 4, 5})
	if !five.Enough || *five.Median != 3 || *five.P90 != 5 {
		t.Fatalf("%+v", five)
	}
	in := []int64{3, 1, 2}
	domain.SpreadOf(in)
	if in[0] != 3 {
		t.Fatal("the caller's slice was reordered")
	}
}

var _ = context.Background

func TestRevisionsFromBeforeTheirTimeWasRecordedArePlacedByTheirSnapshot(t *testing.T) {
	e := newClaimEnv(t)
	w := e.metricsWorld()
	// Every new revision records when it was committed, by the service clock.
	var missing int
	e.db.QueryRow("SELECT count(*) FROM history WHERE at_ms IS NULL").Scan(&missing)
	if missing != 0 {
		t.Fatalf("%d revisions without a time", missing)
	}
	// A revision written before schema 28 has none; its snapshot's updatedAt places it instead.
	if _, err := e.db.Exec("UPDATE history SET at_ms=NULL, snapshot=json_set(snapshot,'$.updatedAt','2020-06-01T12:00:00.000000000Z') WHERE issue_id=?", w.canceled.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.metrics(domain.MetricsQuery{From: w.from, To: w.to}).Delivery.Canceled; n != 1 {
		t.Fatalf("only the merged duplicate is still in the window: %d", n)
	}
	if got := e.metricRecords(domain.MetricsQuery{From: "2020-06-01T00:00:00Z", To: "2020-06-02T00:00:00Z"}, domain.MetricCanceled, 10, 0); got.Total != 1 || got.Records[0].IssueID != w.canceled.ID {
		t.Fatalf("%+v", got)
	}
	// One with no usable time at all is not guessed into any window.
	e.db.Exec("UPDATE history SET snapshot=json_set(snapshot,'$.updatedAt','not a time') WHERE issue_id=?", w.canceled.ID)
	if got := e.metricRecords(domain.MetricsQuery{From: "2020-06-01T00:00:00Z", To: "2020-06-02T00:00:00Z"}, domain.MetricCanceled, 10, 0); got.Total != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestWithdrawalsInterruptionsAndLaterEditsAreCountedOnceAndInTheirPlace(t *testing.T) {
	e := newClaimEnv(t)
	from := e.clock.now().Add(-time.Hour).UTC().Format(time.RFC3339)
	// Work pulled out of review by canceling it: a withdrawal, which is not a review response.
	m := e.metricStart("Atlas")
	e.metricSubmit(&m, 30*time.Minute, "succeeded")
	e.clock.advance(time.Minute)
	if _, err := e.s.Transition(bg, e.person, domain.Transition{OperationID: op(), ID: m.issue.ID, ExpectedRevision: e.issue(m.issue.ID).Revision, To: "canceled"}); err != nil {
		t.Fatal(err)
	}
	canceledAt := e.clock.now()
	// Editing the canceled issue later is not a second cancellation.
	e.clock.advance(time.Minute)
	mustPatch(t, e.s, e.person, e.issue(m.issue.ID), func(u *domain.Update) { u.Title = sptr("Not needed after all") })
	// An interrupted run.
	n := e.metricStart("Beta")
	e.metricSubmit(&n, 10*time.Minute, "interrupted")
	to := e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)
	q := domain.MetricsQuery{From: from, To: to}
	r := e.metrics(q)
	v := r.Review
	if v.Withdrawn != 1 || v.Accepted != 0 || v.Returned != 0 || v.ReturnRate.Den != 0 || v.Delay.N != 0 {
		t.Fatalf("a withdrawal has no delay and is not in the return rate: %+v", v)
	}
	if got := e.metricRecords(q, domain.MetricReviewResponse, 10, 0); got.Total != 1 || got.Records[0].DurationMS != nil || !strings.HasPrefix(got.Records[0].Label, "withdrawn") {
		t.Fatalf("%+v", got)
	}
	if got := e.metricRecords(q, domain.MetricReturned, 10, 0); got.Total != 0 {
		t.Fatalf("%+v", got)
	}
	a := r.Agents
	if a.Total != 2 || a.Attempts["succeeded"] != 1 || a.Attempts["interrupted"] != 1 || a.ReviewedAccepted+a.ReviewedReturned != 0 {
		t.Fatalf("%+v", a)
	}
	if r.Delivery.Canceled != 1 || r.Delivery.Accepted != 0 {
		t.Fatalf("one cancellation, however often the issue is edited afterwards: %+v", r.Delivery)
	}
	// The window excludes its end: a window ending at the cancellation does not hold it.
	upTo := domain.MetricsQuery{From: from, To: canceledAt.UTC().Format(time.RFC3339Nano)}
	if got := e.metricRecords(upTo, domain.MetricCanceled, 10, 0); got.Total != 0 {
		t.Fatalf("%+v", got)
	}
	// The pending queue and its ages are as of the report.
	if r.Review.AsOf != r.GeneratedAt || r.GeneratedAt != msStamp(e.clock.now().UnixMilli()) {
		t.Fatalf("%s %s", r.Review.AsOf, r.GeneratedAt)
	}
}

func TestWorkWithNoUsableStartIsUnmeasuredNotNegative(t *testing.T) {
	e := newClaimEnv(t)
	m := e.metricStart("Atlas")
	e.metricSubmit(&m, time.Hour, "succeeded")
	acc := e.metricAccept(&m, time.Minute)
	ok := e.metricStart("Beta")
	e.metricSubmit(&ok, time.Hour, "succeeded")
	e.metricAccept(&ok, time.Minute)
	// A start recorded after the acceptance (a clock that went backwards) cannot give a cycle time.
	if _, err := e.db.Exec("UPDATE attempt SET started_ms=? WHERE issue_id=?", acc.Add(time.Hour).UnixMilli(), m.issue.ID); err != nil {
		t.Fatal(err)
	}
	q := domain.MetricsQuery{From: e.clock.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339), To: e.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)}
	r := e.metrics(q)
	if r.Cycle.Unmeasured != 1 || r.Cycle.Spread.N != 1 || *r.Cycle.Spread.Min <= 0 {
		t.Fatalf("%+v", r.Cycle)
	}
	if got := e.metricRecords(q, domain.MetricCycleTime, 10, 0); got.Total != 1 || got.Records[0].IssueID != ok.issue.ID {
		t.Fatalf("%+v", got)
	}
}
