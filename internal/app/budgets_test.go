package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) budget(in domain.SetBudget) domain.Budget {
	e.t.Helper()
	in.OperationID = op()
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	b, err := e.s.SetBudget(context.Background(), e.person, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *claimEnv) status(id string) domain.BudgetStatus {
	e.t.Helper()
	all, err := e.s.Budgets(context.Background(), e.person)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, s := range all {
		if s.Budget.ID == id {
			return s
		}
	}
	e.t.Fatalf("budget %s not listed", id)
	return domain.BudgetStatus{}
}

func (e *claimEnv) alerts() []domain.BudgetAlert {
	e.t.Helper()
	a, err := e.s.BudgetAlerts(context.Background(), e.person)
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (e *claimEnv) evaluate() {
	e.t.Helper()
	if err := e.s.EvaluateBudgets(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestATokenBudgetWarnsAsUseApproachesAndPassesItsLimit(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	b := e.budget(domain.SetBudget{Scope: "issue", ScopeID: r.Issue.ID, Metric: "tokens", Window: "lifetime", Limit: "100000", Note: "keep this task small"})
	if b.ScopeLabel == "" || !strings.Contains(b.ScopeLabel, r.Issue.Identifier) || b.WarnPercent != 80 || b.Timezone != "UTC" || b.RetiredAt != nil {
		t.Fatalf("%+v", b)
	}
	st := e.status(b.ID)
	if st.Level != "ok" || st.Measured.Value != "0" || !st.Measured.Complete || st.WindowStart != nil || st.Enforcement.CanStop || st.Enforcement.Mode != "observe_only" || !strings.Contains(st.Enforcement.Statement, "cannot stop a run") {
		t.Fatalf("%+v", st)
	}
	e.anth("a", "claude-sonnet-5-5", "s1", 0, 10_000, 15_000, 0, 0, 5_000, nil) // 30,000
	if st = e.status(b.ID); st.Level != "ok" || st.Measured.Value != "30000" || st.Fraction < 0.29 || st.Fraction > 0.31 || st.ObservedThrough == nil {
		t.Fatalf("%+v", st)
	}
	e.evaluate()
	if len(e.alerts()) != 0 {
		t.Fatal("no warning below the threshold")
	}
	e.anth("b", "claude-sonnet-5-5", "s1", 0, 30_000, 20_000, 0, 0, 5_000, nil) // +55,000 = 85,000
	if st = e.status(b.ID); st.Level != "approaching" {
		t.Fatalf("%+v", st)
	}
	e.evaluate()
	e.evaluate() // a second pass raises nothing new
	al := e.alerts()
	if len(al) != 1 || al[0].Level != "approaching" || al[0].Value != "85000" || !al[0].Complete || al[0].Ack != nil || al[0].Budget.ID != b.ID {
		t.Fatalf("%+v", al)
	}
	e.anth("c", "claude-sonnet-5-5", "s1", 0, 20_000, 0, 0, 0, 0, nil) // 105,000
	if st = e.status(b.ID); st.Level != "exceeded" || st.Fraction < 1.04 {
		t.Fatalf("%+v", st)
	}
	e.evaluate()
	e.evaluate()
	al = e.alerts()
	if len(al) != 2 || al[0].Level != "exceeded" || al[1].Level != "approaching" {
		t.Fatalf("each level fires once: %+v", al)
	}
}

func TestAnAlertIsAcknowledgedByAPersonAndKept(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	e.anth("a", "claude-sonnet-5-5", "", 0, 900, 0, 0, 0, 0, nil)
	e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "lifetime", Limit: "1000"})
	e.evaluate()
	al := e.alerts()
	if len(al) != 1 {
		t.Fatalf("%+v", al)
	}
	if _, err := e.s.AckBudgetAlert(ctx, e.a1, domain.AckAlert{OperationID: op(), ID: al[0].ID}); err == nil || err.(*domain.Error).Code != "permission_denied" {
		t.Fatalf("an agent cannot silence a warning: %v", err)
	}
	acked, err := e.s.AckBudgetAlert(ctx, e.person, domain.AckAlert{OperationID: op(), ID: al[0].ID})
	if err != nil || acked.Ack == nil || acked.Ack.ByID != e.person.Actor.ID {
		t.Fatalf("%+v %v", acked, err)
	}
	again, err := e.s.AckBudgetAlert(ctx, e.person, domain.AckAlert{OperationID: op(), ID: al[0].ID})
	if err != nil || again.Ack == nil || again.Ack.At != acked.Ack.At {
		t.Fatalf("acknowledging twice changes nothing: %+v %v", again, err)
	}
	if _, err = e.s.AckBudgetAlert(ctx, e.person, domain.AckAlert{OperationID: op(), ID: 99999}); err == nil {
		t.Fatal("unknown alert")
	}
	// A new, unacknowledged warning sorts before an acknowledged one.
	e.anth("b", "claude-sonnet-5-5", "", 0, 200, 0, 0, 0, 0, nil)
	e.evaluate()
	al = e.alerts()
	if len(al) != 2 || al[0].Level != "exceeded" || al[0].Ack != nil || al[1].Ack == nil {
		t.Fatalf("%+v", al)
	}
	if _, err = e.db.Exec("UPDATE budget_alert SET value='1'"); err == nil {
		t.Fatal("alerts are append-only")
	}
}

func TestUnmeasuredUseIsNeverReadAsWithinBudget(t *testing.T) {
	e := newClaimEnv(t)
	// Only output was reported, so the input side is unknown.
	e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "p", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "p", OccurredAt: e.at(0), Shape: "canonical", Usage: map[string]any{"output": 1000.0}})
	b := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "lifetime", Limit: "100000"})
	st := e.status(b.ID)
	if st.Level != "unverified" || st.Measured.Complete || st.Measured.Value != "1000" || st.Measured.Unmeasured == 0 || len(st.Notes) == 0 || !strings.Contains(st.Notes[0], "lower bound") {
		t.Fatalf("below the line but unmeasured is unverified, never ok: %+v", st)
	}
	e.evaluate()
	if len(e.alerts()) != 0 {
		t.Fatal("unverified is not a warning")
	}
	// Passing the limit is proven by even a partial measurement.
	e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "q", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "q", OccurredAt: e.at(0), Shape: "canonical", Usage: map[string]any{"output": 99000.0}})
	if st = e.status(b.ID); st.Level != "exceeded" || st.Measured.Complete {
		t.Fatalf("%+v", st)
	}
	e.evaluate()
	al := e.alerts()
	if len(al) != 1 || al[0].Level != "exceeded" || al[0].Complete {
		t.Fatalf("the warning records that the figure was a floor: %+v", al)
	}
}

func TestACostBudgetUsesTheRateCardEstimateAndAnUnpricedModelIsNotFree(t *testing.T) {
	e := newClaimEnv(t)
	b := e.budget(domain.SetBudget{Scope: "workspace", Metric: "estimated_cost", Window: "lifetime", Limit: "10.00", WarnPercent: 50})
	e.anth("a", "claude-sonnet-5-5", "", 0, 1_000_000, 0, 0, 0, 0, nil) // $2.00
	if st := e.status(b.ID); st.Level != "ok" || st.Measured.Value != "2.00" || !st.Measured.Complete {
		t.Fatalf("%+v", st)
	}
	e.anth("b", "claude-brand-new-9", "", 0, 5_000_000, 0, 0, 0, 0, nil) // no rate: cannot be priced
	st := e.status(b.ID)
	if st.Level != "unverified" || st.Measured.Value != "2.00" || st.Measured.Complete || st.Measured.Unmeasured != 1 || !strings.Contains(st.Notes[0], "could not be priced") {
		t.Fatalf("an unpriced model must not make the budget look healthy: %+v", st)
	}
	e.anth("c", "claude-sonnet-5-5", "", 0, 3_000_000, 0, 0, 0, 0, nil) // +$6.00 = $8.00 priced, past the 50% line
	if st = e.status(b.ID); st.Level != "approaching" || st.Measured.Value != "8.00" {
		t.Fatalf("%+v", st)
	}
}

func TestAWindowIsACalendarWindowAndAWarningFiresAgainInTheNextOne(t *testing.T) {
	e := newClaimEnv(t) // the test clock is 2027-01-15 08:00 UTC
	b := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "day", Limit: "1000", Timezone: "UTC"})
	e.anth("yesterday", "claude-sonnet-5-5", "", -20*time.Hour, 5_000, 0, 0, 0, 0, nil) // 2027-01-14 12:00
	e.anth("today", "claude-sonnet-5-5", "", 0, 900, 0, 0, 0, 0, nil)
	st := e.status(b.ID)
	if st.Measured.Value != "900" || st.Level != "approaching" || st.WindowStart == nil || !strings.HasPrefix(*st.WindowStart, "2027-01-15T00:00:00") || !strings.HasPrefix(*st.WindowEnd, "2027-01-16T00:00:00") {
		t.Fatalf("only today's use counts toward a daily budget: %+v", st)
	}
	e.evaluate()
	if n := len(e.alerts()); n != 1 {
		t.Fatalf("%d", n)
	}
	// The next day starts a new window with no use in it...
	e.clock.advance(24 * time.Hour)
	if st = e.status(b.ID); st.Measured.Value != "0" || st.Level != "ok" {
		t.Fatalf("%+v", st)
	}
	// ...and reaching the same level there warns again.
	e.anth("tomorrow", "claude-sonnet-5-5", "", 0, 950, 0, 0, 0, 0, nil)
	e.evaluate()
	if n := len(e.alerts()); n != 2 {
		t.Fatalf("each window warns once per level: %d", n)
	}
}

func TestAWindowFollowsThePoliciesTimeZone(t *testing.T) {
	for zone, want := range map[string]string{
		"Asia/Kolkata":     "800", // 08:00 UTC is 13:30 there; its day began at 18:30 UTC the day before, so the 03:00 UTC use counts
		"America/New_York": "100", // its day began at 05:00 UTC, so the 03:00 UTC use belongs to the evening before
		"UTC":              "800", // 03:00 UTC is the same UTC day
	} {
		e := newClaimEnv(t)
		e.anth("early", "claude-sonnet-5-5", "", -5*time.Hour, 700, 0, 0, 0, 0, nil)
		b := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "day", Limit: "10000", Timezone: zone})
		e.anth("now", "claude-sonnet-5-5", "", 0, 100, 0, 0, 0, 0, nil)
		if got := e.status(b.ID).Measured.Value; got != want {
			t.Errorf("%s: %s, want %s", zone, got, want)
		}
	}
}

func TestAnAgentBudgetCountsOnlyThatAgentsWork(t *testing.T) {
	e := newClaimEnv(t)
	tm, ag, _, d := e.working("Atlas")
	_, other, _, d2 := e.working("Borealis")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.bind(other, d2.Attempt.ID, "claude-code", "s2", "")
	e.anth("a", "claude-sonnet-5-5", "s1", 0, 400, 0, 0, 0, 0, nil)
	e.anth("b", "claude-sonnet-5-5", "s2", 0, 5_000, 0, 0, 0, 0, nil)
	e.anth("c", "claude-sonnet-5-5", "nobody", 0, 7_000, 0, 0, 0, 0, nil) // unattributed
	b := e.budget(domain.SetBudget{Scope: "agent", ScopeID: tm.ID, Metric: "tokens", Window: "lifetime", Limit: "1000"})
	if st := e.status(b.ID); st.Measured.Value != "400" || !strings.Contains(st.Budget.ScopeLabel, "Atlas") {
		t.Fatalf("%+v", st)
	}
	w := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "lifetime", Limit: "1000000"})
	if st := e.status(w.ID); st.Measured.Value != "12400" {
		t.Fatalf("the workspace budget includes unattributed use: %+v", st)
	}
}

func TestAChangeRetiresThePolicyItReplacesAndHistoryIsKept(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	first := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "month", Limit: "1000"})
	second := e.budget(domain.SetBudget{Scope: "workspace", Metric: "tokens", Window: "month", Limit: "5000", Note: "raised for the migration"})
	if second.Replaces == nil || *second.Replaces != first.ID {
		t.Fatalf("%+v", second)
	}
	all, _ := e.s.Budgets(ctx, e.person)
	if len(all) != 1 || all[0].Budget.ID != second.ID {
		t.Fatalf("only the live policy is listed: %+v", all)
	}
	var retired int
	e.db.QueryRow("SELECT count(*) FROM budget_policy WHERE retired_ms IS NOT NULL").Scan(&retired)
	if retired != 1 {
		t.Fatalf("%d", retired)
	}
	if _, err := e.db.Exec("UPDATE budget_policy SET limit_value='1' WHERE id=?", second.ID); err == nil {
		t.Fatal("a policy can only be retired, not edited")
	}
	if _, err := e.db.Exec("DELETE FROM budget_policy"); err == nil {
		t.Fatal("policies are kept")
	}
	// Retiring switches it off; its warnings stay readable with the policy as it was.
	e.anth("a", "claude-sonnet-5-5", "", 0, 4_900, 0, 0, 0, 0, nil)
	e.evaluate()
	if len(e.alerts()) != 1 {
		t.Fatal("expected a warning")
	}
	if _, err := e.s.RetireBudget(ctx, e.person, domain.RetireBudget{OperationID: op(), ID: second.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.RetireBudget(ctx, e.person, domain.RetireBudget{OperationID: op(), ID: second.ID}); err == nil {
		t.Fatal("already retired")
	}
	if all, _ = e.s.Budgets(ctx, e.person); len(all) != 0 {
		t.Fatalf("%+v", all)
	}
	e.anth("b", "claude-sonnet-5-5", "", 0, 500, 0, 0, 0, 0, nil)
	e.evaluate()
	al := e.alerts()
	if len(al) != 1 || al[0].Budget.Limit != "5000" || al[0].Budget.RetiredAt == nil || al[0].Budget.Note != "raised for the migration" {
		t.Fatalf("a retired policy raises nothing more, and its old warnings still read on their own: %+v", al)
	}
}

func TestAPolicyMustGovernSomethingReal(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	h := e.person
	bad := []domain.SetBudget{
		{Scope: "issue", ScopeID: "NOPE-1", Metric: "tokens", Window: "day", Limit: "10"},
		{Scope: "agent", ScopeID: h.Actor.ID, Metric: "tokens", Window: "day", Limit: "10"}, // a person is not an agent
		{Scope: "agent", ScopeID: "missing", Metric: "tokens", Window: "day", Limit: "10"},
		{Scope: "workspace", Metric: "tokens", Window: "day", Limit: "zero"},
	}
	for i, b := range bad {
		b.OperationID = op()
		if _, err := e.s.SetBudget(ctx, e.person, b); err == nil {
			t.Errorf("bad policy %d accepted", i)
		}
	}
	// A retried operation creates one policy.
	o := op()
	in := domain.SetBudget{OperationID: o, Scope: "workspace", Metric: "tokens", Window: "week", Limit: "50", Timezone: "UTC"}
	a, err1 := e.s.SetBudget(ctx, e.person, in)
	b, err2 := e.s.SetBudget(ctx, e.person, in)
	if err1 != nil || err2 != nil || a.ID != b.ID {
		t.Fatalf("%v %v", err1, err2)
	}
}

func TestBudgetsAreExported(t *testing.T) {
	for _, tbl := range []string{"budget_policy", "budget_alert", "budget_alert_ack"} {
		if r, ok := exportRule(tbl); !ok || r.Include == "" {
			t.Errorf("%s must be exported", tbl)
		}
	}
}
