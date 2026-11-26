package app

import (
	"context"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func i64(v int64) *int64    { return &v }
func strp(v string) *string { return &v }

func (e *claimEnv) forecast(who domain.Context, in domain.SetForecast) (domain.Forecast, error) {
	in.OperationID = op()
	return e.s.SetForecast(context.Background(), who, in)
}
func (e *claimEnv) mustForecast(who domain.Context, in domain.SetForecast) domain.Forecast {
	e.t.Helper()
	f, err := e.forecast(who, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return f
}
func (e *claimEnv) fview(issue string) domain.ForecastView {
	e.t.Helper()
	v, err := e.s.Forecasts(context.Background(), e.person, issue)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

var plan60k = domain.SetForecast{Kind: "manual", Tokens: domain.Range{Low: i64(40_000), Likely: i64(60_000), High: i64(90_000)}, Confidence: "medium", Method: "comparable tasks", Assumptions: []string{"One agent, no review returns"}}

func TestAPersonsForecastIsRecordedWithWhatItWasWrittenAgainst(t *testing.T) {
	e := newClaimEnv(t)
	_, _, r, _ := e.working("Atlas")
	in := plan60k
	in.IssueID = r.Issue.ID
	f := e.mustForecast(e.person, in)
	if f.Revision != 1 || f.Kind != "manual" || f.Status != "active" || f.Basis != "total" || f.ByID != e.person.Actor.ID || f.Confidence != "medium" || len(f.Assumptions) != 1 ||
		*f.Tokens.Likely != 60_000 || f.Model != "claude-sonnet" || f.ExecutorID == nil || f.ProfileRevision == nil || f.BriefRevision == "" || f.ObservedTokens == nil || *f.ObservedTokens != 0 || !f.ObservedComplete {
		t.Fatalf("%+v", f)
	}
	v := e.fview(r.Issue.ID)
	if v.Current == nil || v.Baseline == nil || v.Current.ID != f.ID || v.Assessment.Position != "within" || *v.Assessment.Remaining.Likely != 60_000 {
		t.Fatalf("%+v", v)
	}
	// A forecast is not an issue change and nothing about it reaches readiness.
	if got := e.issue(r.Issue.ID); got.Revision != r.Issue.Revision {
		t.Fatalf("recording a forecast must not edit the issue: %d -> %d", r.Issue.Revision, got.Revision)
	}
}

func TestTheOriginalPlanIsKeptAndEveryRevisionSaysWhy(t *testing.T) {
	e := newClaimEnv(t)
	_, _, r, _ := e.working("Atlas")
	in := plan60k
	in.IssueID = r.Issue.ID
	first := e.mustForecast(e.person, in)
	// Revising without saying why is refused.
	in2 := in
	in2.Tokens = domain.Range{Likely: i64(120_000), High: i64(200_000)}
	if _, err := e.forecast(e.person, in2); err == nil || err.(*domain.Error).Field != "reason" {
		t.Fatalf("%v", err)
	}
	in2.Reason = "The scope grew: a second integration was added"
	second := e.mustForecast(e.person, in2)
	if second.Revision != 2 || second.Reason != in2.Reason {
		t.Fatalf("%+v", second)
	}
	v := e.fview(r.Issue.ID)
	if v.Baseline.ID != first.ID || *v.Baseline.Tokens.Likely != 60_000 || v.Current.ID != second.ID || *v.Current.Tokens.Likely != 120_000 || len(v.Revisions) != 2 || v.Revisions[0].Revision != 2 {
		t.Fatalf("the baseline must stay the original plan: %+v", v)
	}
	// History cannot be rewritten.
	if _, err := e.db.Exec("UPDATE forecast SET tokens_likely=1"); err == nil {
		t.Fatal("forecasts must be append-only")
	}
	if _, err := e.db.Exec("DELETE FROM forecast"); err == nil {
		t.Fatal("forecasts must be append-only")
	}
}

func TestSayingItIsUnknownIsARecordNotAGap(t *testing.T) {
	e := newClaimEnv(t)
	_, _, r, _ := e.working("Atlas")
	f := e.mustForecast(e.person, domain.SetForecast{IssueID: r.Issue.ID, Kind: "unknown", Assumptions: []string{"New area; no comparable work"}})
	if f.Kind != "unknown" || f.Tokens.Likely != nil || f.Confidence != "" {
		t.Fatalf("%+v", f)
	}
	v := e.fview(r.Issue.ID)
	if v.Assessment.Position != "unknown" || v.Assessment.Total.Likely != nil {
		t.Fatalf("%+v", v.Assessment)
	}
	// An issue never forecast is distinct from one forecast as unknown.
	other := newIssue(t, e.s, e.person, "never forecast")
	if o := e.fview(other.ID); o.Current != nil || o.Assessment.Position != "none" || len(o.Revisions) != 0 {
		t.Fatalf("%+v", o)
	}
}

func TestAForecastIsNeverNeededForReadyAndNeverComesFromStoryPoints(t *testing.T) {
	e := newClaimEnv(t)
	i := e.ready("planned work", "high", e.a1)
	ready, err := e.s.Readiness(context.Background(), e.person, i.ID)
	if err != nil || !ready.Ready {
		t.Fatalf("an issue is Ready without any forecast: %+v %v", ready, err)
	}
	pts := newIssue(t, e.s, e.person, "human work")
	pts = mustPatch(t, e.s, e.person, pts, func(u *domain.Update) { u.StoryPoints = func() *int { v := 5; return &v }() })
	if v := e.fview(pts.ID); v.Current != nil || v.Assessment.Position != "none" || v.Observed.Tokens != 0 {
		t.Fatalf("story points must never turn into a token forecast: %+v", v)
	}
}

func TestAnAgentCanOnlyProposeAndAPersonDecides(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, _ := e.working("Atlas")
	in := plan60k
	in.IssueID = r.Issue.ID
	human := e.mustForecast(e.person, in)

	// The agent cannot claim to be a person...
	bad := in
	bad.Kind = "manual"
	if _, err := e.forecast(ag, bad); err == nil || err.(*domain.Error).Field != "kind" {
		t.Fatalf("%v", err)
	}
	// ...and its proposal does not replace the person's forecast.
	prop := e.mustForecast(ag, domain.SetForecast{IssueID: r.Issue.ID, Tokens: domain.Range{Likely: i64(300_000)}, Confidence: "low", Method: "agent estimate", Assumptions: []string{"Needs a migration"}})
	if prop.Kind != "agent_proposed" || prop.Status != "proposed" || prop.ByID != ag.Actor.ID || prop.Revision != 2 {
		t.Fatalf("%+v", prop)
	}
	v := e.fview(r.Issue.ID)
	if v.Current.ID != human.ID || len(v.Proposals) != 1 || v.Proposals[0].ID != prop.ID || v.Baseline.ID != human.ID {
		t.Fatalf("an unadopted proposal changes nothing: %+v", v)
	}
	// The agent cannot decide on its own proposal.
	if _, err := e.s.AdoptForecast(ctx, ag, domain.ForecastRef{OperationID: op(), ID: prop.ID}); err == nil || err.(*domain.Error).Code != "permission_denied" {
		t.Fatalf("%v", err)
	}
	// A person adopts it: a new active revision, attributed to the person, pointing at the proposal.
	adopted, err := e.s.AdoptForecast(ctx, e.person, domain.ForecastRef{OperationID: op(), ID: prop.ID, Note: "Agrees with the migration risk"})
	if err != nil || adopted.Status != "active" || adopted.ByID != e.person.Actor.ID || adopted.AdoptedFrom == nil || *adopted.AdoptedFrom != prop.ID || adopted.Revision != 3 || *adopted.Tokens.Likely != 300_000 || adopted.Reason != "Agrees with the migration risk" {
		t.Fatalf("%+v %v", adopted, err)
	}
	v = e.fview(r.Issue.ID)
	if v.Current.ID != adopted.ID || len(v.Proposals) != 0 || v.Baseline.ID != human.ID {
		t.Fatalf("%+v", v)
	}
	for _, x := range v.Revisions {
		if x.ID == prop.ID && (x.Decision == nil || x.Decision.Kind != "adopted" || x.Decision.ByID != e.person.Actor.ID) {
			t.Fatalf("%+v", x)
		}
	}
	if _, err = e.s.AdoptForecast(ctx, e.person, domain.ForecastRef{OperationID: op(), ID: prop.ID}); err == nil || err.(*domain.Error).Code != "already_decided" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.AdoptForecast(ctx, e.person, domain.ForecastRef{OperationID: op(), ID: human.ID}); err == nil {
		t.Fatal("only a proposal can be adopted")
	}
}

func TestADismissedProposalIsKeptAndChangesNothing(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, _ := e.working("Atlas")
	prop := e.mustForecast(ag, domain.SetForecast{IssueID: r.Issue.ID, Tokens: domain.Range{Likely: i64(10_000)}})
	// With no earlier forecast, a proposal still does not become the current one.
	if v := e.fview(r.Issue.ID); v.Current != nil || len(v.Proposals) != 1 {
		t.Fatalf("%+v", v)
	}
	if _, err := e.s.DismissForecast(ctx, ag, domain.ForecastRef{OperationID: op(), ID: prop.ID}); err == nil {
		t.Fatal("an agent cannot dismiss")
	}
	d, err := e.s.DismissForecast(ctx, e.person, domain.ForecastRef{OperationID: op(), ID: prop.ID, Note: "Too thin"})
	if err != nil || d.Decision == nil || d.Decision.Kind != "dismissed" || d.Decision.Note != "Too thin" {
		t.Fatalf("%+v %v", d, err)
	}
	v := e.fview(r.Issue.ID)
	if v.Current != nil || len(v.Proposals) != 0 || len(v.Revisions) != 1 {
		t.Fatalf("%+v", v)
	}
	if _, err = e.s.DismissForecast(ctx, e.person, domain.ForecastRef{OperationID: op(), ID: prop.ID}); err == nil {
		t.Fatal("a decided proposal cannot be decided again")
	}
}

func TestObservedUseComesFromTheLedgerAndIsCompared(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	in := plan60k
	in.IssueID = r.Issue.ID
	e.mustForecast(e.person, in)
	e.anth("a", "claude-sonnet-5-5", "s1", 0, 10_000, 15_000, 0, 0, 5_000, nil) // 30,000 tokens
	v := e.fview(r.Issue.ID)
	if v.Observed.Tokens != 30_000 || !v.Observed.Complete || v.Assessment.Position != "within" || *v.Assessment.Remaining.Likely != 30_000 {
		t.Fatalf("%+v %+v", v.Observed, v.Assessment)
	}
	e.anth("b", "claude-sonnet-5-5", "s1", 0, 20_000, 20_000, 0, 0, 5_000, nil) // +45,000 = 75,000
	if v = e.fview(r.Issue.ID); v.Assessment.Position != "over_likely" || *v.Assessment.Remaining.Likely != 0 || *v.Assessment.Remaining.High != 15_000 {
		t.Fatalf("%+v", v.Assessment)
	}
	e.anth("c", "claude-sonnet-5-5", "s1", 0, 30_000, 0, 0, 0, 0, nil) // +30,000 = 105,000
	if v = e.fview(r.Issue.ID); v.Assessment.Position != "over_high" {
		t.Fatalf("%+v", v.Assessment)
	}
	// Reasoning inside output is not counted twice toward observed use.
	e.mustReport(e.person, domain.RecordUsage{Source: "codex-log", SourceEventID: "r", Harness: "claude-code", SessionExternalID: "s1", RequestID: "r", OccurredAt: e.at(0), Shape: "canonical",
		Usage: map[string]any{"freshInput": 0.0, "cacheRead": 0.0, "cacheWrite5m": 0.0, "cacheWrite1h": 0.0, "output": 1000.0, "reasoning": 900.0}})
	if v = e.fview(r.Issue.ID); v.Observed.Tokens != 106_000 {
		t.Fatalf("%d", v.Observed.Tokens)
	}
}

func TestIncompleteUseIsAFloorNotAPromise(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	in := plan60k
	in.IssueID = r.Issue.ID
	e.mustForecast(e.person, in)
	e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "p", Harness: "claude-code", SessionExternalID: "s1", RequestID: "p", OccurredAt: e.at(0), Shape: "canonical", Usage: map[string]any{"output": 5000.0}})
	v := e.fview(r.Issue.ID)
	if v.Observed.Complete || !v.Assessment.ObservedIsFloor || v.Observed.Tokens != 5000 {
		t.Fatalf("%+v %+v", v.Observed, v.Assessment)
	}
}

func TestARemainingForecastTracksWhatIsStillToCome(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.anth("a", "claude-sonnet-5-5", "s1", 0, 10_000, 0, 0, 0, 0, nil) // 10,000 used when the forecast is made
	f := e.mustForecast(e.person, domain.SetForecast{IssueID: r.Issue.ID, Kind: "manual", Basis: "remaining", Tokens: domain.Range{Low: i64(20_000), Likely: i64(50_000), High: i64(80_000)}})
	if f.ObservedTokens == nil || *f.ObservedTokens != 10_000 || f.Basis != "remaining" {
		t.Fatalf("%+v", f)
	}
	v := e.fview(r.Issue.ID)
	if *v.Assessment.Total.Likely != 60_000 || *v.Assessment.Remaining.Likely != 50_000 {
		t.Fatalf("%+v", v.Assessment)
	}
	e.anth("b", "claude-sonnet-5-5", "s1", 0, 30_000, 0, 0, 0, 0, nil) // 40,000 used now
	if v = e.fview(r.Issue.ID); *v.Assessment.Total.Likely != 60_000 || *v.Assessment.Remaining.Likely != 20_000 || v.Assessment.Position != "within" {
		t.Fatalf("%+v", v.Assessment)
	}
}

func TestACostForecastSitsBesideTheRecordedEstimateAndNeverMergesWithIt(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.anth("a", "claude-sonnet-5-5", "s1", 0, 1_000_000, 0, 0, 0, 0, nil) // $2.00 at the list price
	f := e.mustForecast(e.person, domain.SetForecast{IssueID: r.Issue.ID, Kind: "manual", Tokens: domain.Range{Likely: i64(2_000_000)}, Cost: domain.CostRange{Low: strp("3.00"), Likely: strp("5.00"), High: strp("8.50")}})
	if f.CardVersion == "" || *f.Cost.Likely != "5.00" {
		t.Fatalf("a cost forecast records the rate card it had in mind: %+v", f)
	}
	v := e.fview(r.Issue.ID)
	if v.Cost == nil || *v.Cost.Forecast.Likely != "5.00" || v.Cost.Recorded == nil || *v.Cost.Recorded != "2.00" || v.Cost.RecordedStatus == "" || v.Cost.ForecastCardVersion != f.CardVersion {
		t.Fatalf("%+v", v.Cost)
	}
	// A token-only forecast has no cost comparison.
	e2 := newClaimEnv(t)
	_, _, r2, _ := e2.working("Borealis")
	in := plan60k
	in.IssueID = r2.Issue.ID
	e2.mustForecast(e2.person, in)
	if x := e2.fview(r2.Issue.ID); x.Cost != nil {
		t.Fatalf("%+v", x.Cost)
	}
}

func TestARetriedForecastIsRecordedOnce(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, _, r, _ := e.working("Atlas")
	in := plan60k
	in.IssueID, in.OperationID = r.Issue.ID, op()
	a, err1 := e.s.SetForecast(ctx, e.person, in)
	b, err2 := e.s.SetForecast(ctx, e.person, in)
	if err1 != nil || err2 != nil || a.ID != b.ID {
		t.Fatalf("%v %v", err1, err2)
	}
	var n int
	e.db.QueryRow("SELECT count(*) FROM forecast").Scan(&n)
	if n != 1 {
		t.Fatalf("%d", n)
	}
}

func TestForecastsAreExported(t *testing.T) {
	for _, tbl := range []string{"forecast", "forecast_decision"} {
		if r, ok := exportRule(tbl); !ok || r.Include == "" {
			t.Errorf("%s must be exported", tbl)
		}
	}
}
