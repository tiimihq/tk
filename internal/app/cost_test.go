package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

func f64(n int) float64 { return float64(n) }

// anth reports a Claude request as the provider log would, with its tier fields.
func (e *claimEnv) anth(id, model string, session string, at time.Duration, in, read, w5, w1, out int, extra map[string]any) domain.UsageEvent {
	e.t.Helper()
	u := map[string]any{"input_tokens": f64(in), "cache_read_input_tokens": f64(read), "output_tokens": f64(out),
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": f64(w5), "ephemeral_1h_input_tokens": f64(w1)},
		"service_tier":   "standard", "speed": "standard", "inference_geo": "global"}
	for k, v := range extra {
		if v == nil {
			delete(u, k)
		} else {
			u[k] = v
		}
	}
	r := e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: id, Harness: "claude-code", Provider: "anthropic", Model: model, SessionExternalID: session, RequestID: id, OccurredAt: e.at(at), Shape: "anthropic", Usage: u})
	return r.Event
}

func (e *claimEnv) cost(q domain.CostQuery) domain.CostSummary {
	e.t.Helper()
	c, err := e.s.UsageCost(context.Background(), e.person, q)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}
func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestACostIsExactAndCarriesItsBasis(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.anth("m1", "claude-opus-5-5", "s1", 0, 1200, 8000, 200, 100, 450, nil)
	c := e.cost(domain.CostQuery{IssueID: r.Issue.ID})
	if str(c.Amount) != "0.0172" || c.Status != "complete" || c.Events != 1 || c.Priced != 1 || c.Currency != "USD" {
		t.Fatalf("%+v", c)
	}
	m := c.Models[0]
	if m.Provider != "anthropic" || m.Model != "claude-opus-5-5" || str(m.Amount) != "0.0172" || m.Status != "complete" || len(m.Rates) != 1 {
		t.Fatalf("%+v", m)
	}
	rate := m.Rates[0]
	if rate.Origin != "card" || !strings.Contains(rate.Source, "platform.claude.com") || rate.CheckedAt != "2026-11-19" || rate.Base.Input != "4" {
		t.Fatalf("every figure carries where its rate came from: %+v", rate)
	}
	if c.Card.Version == "" || c.Card.CheckedAt == "" || !strings.Contains(c.Basis, "invoice") || len(c.Card.NotModeled) == 0 || len(c.Card.Sources) < 2 {
		t.Fatalf("%+v", c.Card)
	}
	if !strings.Contains(strings.Join(c.Notes, " "), "not an invoice") || m.AssumedStandard != 0 {
		t.Fatalf("%v", c.Notes)
	}
	// The attempt scope prices the same usage; an issue with no usage says "none", not zero.
	if a := e.cost(domain.CostQuery{AttemptID: d.Attempt.ID}); str(a.Amount) != "0.0172" {
		t.Fatalf("%+v", a)
	}
	other := newIssue(t, e.s, e.person, "no usage")
	if n := e.cost(domain.CostQuery{IssueID: other.ID}); n.Status != "none" || n.Amount != nil || n.Events != 0 {
		t.Fatalf("no usage is not a zero cost: %+v", n)
	}
	if _, err := e.s.UsageCost(context.Background(), e.person, domain.CostQuery{IssueID: "x", AttemptID: "y"}); err == nil {
		t.Fatal("one scope at a time")
	}
}

func TestAModelWithNoRateIsUnpricedUntilAPersonStatesOneAndThenHistoryIsRepriced(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.anth("m1", "claude-brand-new-9", "s1", 0, 1_000_000, 0, 0, 0, 1_000_000, nil)
	c := e.cost(domain.CostQuery{IssueID: r.Issue.ID})
	if c.Status != "unpriced" || c.Amount != nil || c.Unpriced != 1 || c.Models[0].Status != "unpriced" || c.Models[0].Amount != nil {
		t.Fatalf("an unknown model is not free: %+v", c)
	}
	if got := c.Models[0].Reasons; len(got) != 1 || got["no rate for this model on 2027-01-15"] != 1 {
		t.Fatalf("%v", got)
	}
	// A person states the rate, with why. Validation first.
	bad := []domain.SetRate{
		{Provider: "anthropic", Model: "claude-brand-new-9", Base: pricing.Prices{Input: "3", Output: "9"}},             // no note
		{Provider: "anthropic", Model: "claude-brand-new-9", Base: pricing.Prices{Input: "three"}, Note: "x"},           // not a number
		{Provider: "anthropic", Model: "claude-brand-new-9", Base: pricing.Prices{}, Note: "x"},                         // no price
		{Provider: "anthropic", Model: "claude-brand-new-9", From: "soon", Base: pricing.Prices{Input: "1"}, Note: "x"}, // not a date
		{Provider: "", Model: "m", Base: pricing.Prices{Input: "1"}, Note: "x"},                                         // no provider
	}
	for i, b := range bad {
		b.OperationID = op()
		if _, err := e.s.SetRate(ctx, e.person, b); err == nil {
			t.Errorf("bad rate %d accepted", i)
		}
	}
	o := op()
	in := domain.SetRate{OperationID: o, Provider: "Anthropic", Model: "Claude-Brand-New-9", Base: pricing.Prices{Input: "3", CacheRead: "0.3", CacheWrite5m: "3.75", CacheWrite1h: "6", Output: "9"}, Note: "price page, 2027-01-10"}
	m1, err := e.s.SetRate(ctx, e.person, in)
	m2, err2 := e.s.SetRate(ctx, e.person, in)
	if err != nil || err2 != nil || m1.At != m2.At || m1.Rate.Provider != "anthropic" || m1.Rate.Model != "claude-brand-new-9" || m1.Rate.Origin != "manual" || m1.ByID != e.person.Actor.ID {
		t.Fatalf("%+v %v %v", m1, err, err2)
	}
	var rows int
	e.db.QueryRow("SELECT count(*) FROM rate_override").Scan(&rows)
	if rows != 1 {
		t.Fatalf("a retried operation must not add a second row: %d", rows)
	}
	c = e.cost(domain.CostQuery{IssueID: r.Issue.ID})
	if str(c.Amount) != "12.00" || c.Status != "complete" || c.Models[0].Rates[0].Origin != "manual" || c.Models[0].Rates[0].Note != "price page, 2027-01-10" || c.Models[0].Rates[0].Source != "entered by a person" {
		t.Fatalf("the same tokens are repriced with the person's rate, and say whose it is: %+v", c.Models[0])
	}
	view, err := e.s.PricingRates(ctx, e.person)
	if err != nil || len(view.Manual) != 1 || view.Manual[0].Note != "price page, 2027-01-10" || len(view.Rates) < 40 || view.Card.Version == "" {
		t.Fatalf("%+v %v", view, err)
	}
	// Clearing returns it to unpriced and keeps the history.
	if _, err = e.s.ClearRate(ctx, e.person, domain.ClearRate{OperationID: op(), Provider: "anthropic", Model: "claude-brand-new-9"}); err != nil {
		t.Fatal(err)
	}
	if c = e.cost(domain.CostQuery{IssueID: r.Issue.ID}); c.Status != "unpriced" {
		t.Fatalf("%+v", c)
	}
	e.db.QueryRow("SELECT count(*) FROM rate_override").Scan(&rows)
	if rows != 2 {
		t.Fatalf("history is kept: %d", rows)
	}
	if _, err = e.s.ClearRate(ctx, e.person, domain.ClearRate{OperationID: op(), Provider: "anthropic", Model: "claude-brand-new-9"}); err == nil {
		t.Fatal("there is nothing left to clear")
	}
	if _, err = e.db.Exec("UPDATE rate_override SET note='x'"); err == nil {
		t.Fatal("overrides must be append-only")
	}
}

func TestAPersonsRateBeatsTheCardFromItsDateOnly(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	e.anth("m1", "claude-sonnet-5-5", "", 0, 1_000_000, 0, 0, 0, 0, nil) // $2 at the card
	if got := str(e.cost(domain.CostQuery{}).Amount); got != "2.00" {
		t.Fatal(got)
	}
	set := func(from string) {
		if _, err := e.s.SetRate(ctx, e.person, domain.SetRate{OperationID: op(), Provider: "anthropic", Model: "claude-sonnet-5-5", From: from, Base: pricing.Prices{Input: "1", CacheRead: "0.1", CacheWrite5m: "1", CacheWrite1h: "1", Output: "5"}, Note: "contract"}); err != nil {
			t.Fatal(err)
		}
	}
	set("2030-01-01")
	if got := str(e.cost(domain.CostQuery{}).Amount); got != "2.00" {
		t.Fatalf("a rate that starts later must not apply: %s", got)
	}
	set("")
	c := e.cost(domain.CostQuery{})
	if str(c.Amount) != "1.00" || c.Models[0].Rates[0].Origin != "manual" {
		t.Fatalf("%+v", c.Models[0])
	}
}

func TestAPartialFigureIsAFloorAndSaysWhy(t *testing.T) {
	e := newClaimEnv(t)
	// Only output was reported: the input side is unknown, not zero.
	e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "p1", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", RequestID: "p1", OccurredAt: e.at(0), Shape: "canonical", Usage: map[string]any{"output": f64(1_000_000)}})
	c := e.cost(domain.CostQuery{})
	m := c.Models[0]
	if c.Status != "partial" || str(c.Amount) != "10.00" || m.Partial != 1 || m.Status != "partial" {
		t.Fatalf("%+v", c)
	}
	if m.Reasons["not reported: fresh input, cache reads, 5-minute cache writes, 1-hour cache writes"] != 1 {
		t.Fatalf("%v", m.Reasons)
	}
	if !strings.Contains(strings.Join(c.Notes, " "), "at least this much, not the whole cost") {
		t.Fatalf("%v", c.Notes)
	}
	// It said nothing about its tier, so standard was assumed and the figure says so.
	if m.AssumedStandard != 1 || !strings.Contains(strings.Join(c.Notes, " "), "did not say their service tier") {
		t.Fatalf("%+v %v", m, c.Notes)
	}
}

func keys(m map[string]int) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestModesThatAreNotModelledAreNotPriced(t *testing.T) {
	e := newClaimEnv(t)
	e.anth("f1", "claude-opus-5-5", "", 0, 1000, 0, 0, 0, 1000, map[string]any{"speed": "fast"})
	e.anth("p1", "claude-opus-5-5", "", 0, 1000, 0, 0, 0, 1000, map[string]any{"service_tier": "priority"})
	e.anth("g1", "claude-opus-5-5", "", 0, 1000, 0, 0, 0, 1000, map[string]any{"inference_geo": "us"})
	e.anth("ok", "claude-opus-5-5", "", 0, 1_000_000, 0, 0, 0, 0, nil)
	c := e.cost(domain.CostQuery{})
	m := c.Models[0]
	if m.Unpriced != 3 || m.Priced != 1 || str(m.Amount) != "4.00" || c.Status != "partial" {
		t.Fatalf("%+v", m)
	}
	joined := strings.Join(keys(m.Reasons), "|")
	for _, want := range []string{"fast mode is not priced", "service tier priority is not priced", "inference geography us carries a multiplier that is not priced"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing reason %q in %v", want, m.Reasons)
		}
	}
}

func TestPromptLengthTiersAndReasoningAreHandledAsTheProviderDoes(t *testing.T) {
	e := newClaimEnv(t)
	// Haiku 5.5: a prompt over 100k pays the higher price for the whole request, and cache reads count toward the prompt.
	e.anth("h1", "claude-haiku-5-5", "", 0, 60_000, 60_000, 0, 0, 0, nil) // 120k prompt: 60k*$0.50/M + 60k*$0.05/M
	if got := str(e.cost(domain.CostQuery{}).Amount); got != "0.033" {
		t.Fatal(got)
	}
	e.anth("h2", "claude-haiku-5-5", "", 0, 40_000, 40_000, 0, 0, 0, nil) // 80k prompt: base prices, 40k*$0.10/M + 40k*$0.01/M
	if got := str(e.cost(domain.CostQuery{}).Amount); got != "0.0374" {
		t.Fatal(got)
	}
	// Reasoning tokens are inside output and must never be charged twice.
	e.mustReport(e.person, domain.RecordUsage{Source: "codex-log", SourceEventID: "c1", Harness: "codex", Provider: "openai", Model: "gpt-6-luna", RequestID: "c1", OccurredAt: e.at(0), Shape: "canonical",
		Usage: map[string]any{"freshInput": f64(0), "cacheRead": f64(0), "cacheWrite5m": f64(0), "cacheWrite1h": f64(0), "output": f64(1_000_000), "reasoning": f64(400_000)}})
	var luna *domain.ModelCost
	for _, m := range e.cost(domain.CostQuery{}).Models {
		if m.Model == "gpt-6-luna" {
			mm := m
			luna = &mm
		}
	}
	if luna == nil || str(luna.Amount) != "0.50" || luna.Tokens.Reasoning != 400_000 || luna.Tokens.Output != 1_000_000 {
		t.Fatalf("1M output tokens at $0.50/M, reasoning shown but not added: %+v", luna)
	}
}

func TestAParentsInclusiveUsageIsPricedOnceNotWithItsChildren(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	parent := e.bind(ag, d.Attempt.ID, "claude-code", "root", "")
	e.bind(ag, d.Attempt.ID, "claude-code", "kid", parent.ID)
	e.anth("a", "claude-sonnet-5-5", "kid", 0, 1_000_000, 0, 0, 0, 0, nil)
	e.mustReport(e.person, domain.RecordUsage{Source: "claude-code-log", SourceEventID: "tot", Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet-5-5", SessionExternalID: "root", OccurredAt: e.at(0), Granularity: "session", Inclusive: true, Shape: "anthropic",
		Usage: map[string]any{"input_tokens": f64(1_000_000), "cache_read_input_tokens": f64(0), "output_tokens": f64(0), "cache_creation": map[string]any{"ephemeral_5m_input_tokens": f64(0), "ephemeral_1h_input_tokens": f64(0)}, "service_tier": "standard"}})
	c := e.cost(domain.CostQuery{IssueID: r.Issue.ID})
	if str(c.Amount) != "2.00" || c.Events != 1 || c.Contained != 1 {
		t.Fatalf("the parent's total already includes the child: %+v", c)
	}
}

func TestASummedBatchIsPricedAtTheBaseTierAndSaysSo(t *testing.T) {
	e := newClaimEnv(t)
	four := 4
	e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "b1", Harness: "claude-code", Provider: "anthropic", Model: "claude-haiku-5-5", OccurredAt: e.at(0), Granularity: "batch", Replies: &four, Shape: "canonical",
		Usage: map[string]any{"freshInput": f64(400_000), "cacheRead": f64(0), "cacheWrite5m": f64(0), "cacheWrite1h": f64(0), "output": f64(0)}})
	c := e.cost(domain.CostQuery{})
	// 400k fresh at the base $0.10/M = $0.04; at the high tier it would have been $0.20.
	if str(c.Amount) != "0.04" || c.Models[0].Approximate != 1 || !strings.Contains(strings.Join(c.Notes, " "), "summed batches") {
		t.Fatalf("%+v %v", c.Models[0], c.Notes)
	}
}

func TestRatesApplyFromTheirDateAcrossHistory(t *testing.T) {
	e := newClaimEnv(t)
	// gemini-3.8-flash: $0.75/M until 2027-01-01, $1.50/M from then. The test clock is 2027-01-15.
	g := func(id string, at time.Duration) {
		e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: id, Harness: "gemini", Provider: "gemini", Model: "gemini-3.8-flash", RequestID: id, OccurredAt: e.at(at), Shape: "canonical",
			Usage: map[string]any{"freshInput": f64(1_000_000), "cacheRead": f64(0), "output": f64(0)}})
	}
	g("old", -20*24*time.Hour) // 2026-12-26
	g("new", 0)
	c := e.cost(domain.CostQuery{})
	m := c.Models[0]
	if m.Provider != "google" || str(m.Amount) != "2.25" || len(m.Rates) != 2 { // 0.75 + 1.50
		t.Fatalf("a price change inside the usage is applied to each request by its own date: %+v", m)
	}
}

func TestTheWorkspaceScopeIncludesUsageNoIssueClaims(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.anth("in", "claude-sonnet-5-5", "s1", 0, 1_000_000, 0, 0, 0, 0, nil)
	e.anth("out", "claude-sonnet-5-5", "nobody", 0, 1_000_000, 0, 0, 0, 0, nil) // unlinked: unattributed
	if got := str(e.cost(domain.CostQuery{IssueID: r.Issue.ID}).Amount); got != "2.00" {
		t.Fatal(got)
	}
	if got := str(e.cost(domain.CostQuery{}).Amount); got != "4.00" {
		t.Fatalf("the workspace total includes unattributed usage: %s", got)
	}
}

func TestAnOldRateCardIsWarnedAbout(t *testing.T) {
	e := newClaimEnv(t)
	e.anth("m1", "claude-sonnet-5-5", "", 0, 1000, 0, 0, 0, 0, nil)
	c := e.cost(domain.CostQuery{})
	if c.Card.AgeDays != 57 || !strings.Contains(strings.Join(c.Notes, " "), "last checked 57 days ago") { // card checked 2026-11-19; the test clock is 2027-01-15
		t.Fatalf("%d %v", c.Card.AgeDays, c.Notes)
	}
}

func TestRateOverridesAreExported(t *testing.T) {
	if r, ok := exportRule("rate_override"); !ok || r.Include == "" {
		t.Fatalf("%+v", r)
	}
}
