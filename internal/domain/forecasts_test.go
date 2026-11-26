package domain

import (
	"strings"
	"testing"
)

func i64p(v int64) *int64   { return &v }
func strp(v string) *string { return &v }
func fcode(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Field
	}
	return ""
}

func TestAPersonsForecastIsNormalizedAndChecked(t *testing.T) {
	in := SetForecast{IssueID: " TI-1 ", Kind: "manual", Tokens: Range{Low: i64p(40_000), Likely: i64p(60_000), High: i64p(90_000)}, Confidence: "medium", Method: " comparable tasks ", Assumptions: []string{" one ", "", "two"}}
	out, err := in.Normalize("human")
	if err != nil || out.Basis != BasisTotal || out.IssueID != "TI-1" || out.Method != "comparable tasks" || len(out.Assumptions) != 2 || out.Assumptions[0] != "one" {
		t.Fatalf("%+v %v", out, err)
	}
	bad := map[string]SetForecast{
		"order":        {Kind: "manual", Tokens: Range{Low: i64p(10), Likely: i64p(5)}},
		"high<likely":  {Kind: "manual", Tokens: Range{Likely: i64p(10), High: i64p(5)}},
		"negative":     {Kind: "manual", Tokens: Range{Likely: i64p(-1)}},
		"huge":         {Kind: "manual", Tokens: Range{Likely: i64p(MaxForecastTokens + 1)}},
		"lone low":     {Kind: "manual", Tokens: Range{Low: i64p(5)}},
		"nothing":      {Kind: "manual"},
		"kind":         {Kind: "guess", Tokens: Range{Likely: i64p(1)}},
		"nokind":       {Tokens: Range{Likely: i64p(1)}},
		"agent kind":   {Kind: "agent_proposed", Tokens: Range{Likely: i64p(1)}},
		"confidence":   {Kind: "manual", Tokens: Range{Likely: i64p(1)}, Confidence: "certain"},
		"cost format":  {Kind: "manual", Cost: CostRange{Likely: strp("12,5")}},
		"cost order":   {Kind: "manual", Cost: CostRange{Low: strp("9"), Likely: strp("5")}},
		"basis":        {Kind: "manual", Basis: "half", Tokens: Range{Likely: i64p(1)}},
		"remaining+$":  {Kind: "manual", Basis: "remaining", Tokens: Range{Likely: i64p(1)}, Cost: CostRange{Likely: strp("1")}},
		"remaining 0":  {Kind: "manual", Basis: "remaining", Cost: CostRange{Likely: strp("1")}},
		"assumptions":  {Kind: "manual", Tokens: Range{Likely: i64p(1)}, Assumptions: make([]string, MaxAssumptions+1)},
		"long assume":  {Kind: "manual", Tokens: Range{Likely: i64p(1)}, Assumptions: []string{strings.Repeat("x", MaxAssumptionLen+1)}},
		"reason":       {Kind: "manual", Tokens: Range{Likely: i64p(1)}, Reason: strings.Repeat("x", 501)},
		"unknown+fig":  {Kind: "unknown", Tokens: Range{Likely: i64p(1)}},
		"unknown+conf": {Kind: "unknown", Confidence: "low"},
	}
	for name, b := range bad {
		if b.Assumptions != nil && name == "assumptions" {
			for i := range b.Assumptions {
				b.Assumptions[i] = "a"
			}
		}
		if _, err := b.Normalize("human"); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	u, err := (SetForecast{Kind: "unknown"}).Normalize("human")
	if err != nil || u.Kind != ForecastUnknown {
		t.Fatalf("saying it is unknown is a complete record: %+v %v", u, err)
	}
}

func TestAnAgentCanOnlyPropose(t *testing.T) {
	out, err := (SetForecast{Tokens: Range{Likely: i64p(5)}}).Normalize("agent")
	if err != nil || out.Kind != ForecastAgentProposed {
		t.Fatalf("%+v %v", out, err)
	}
	if o, err := (SetForecast{Kind: "agent_proposed", Tokens: Range{Likely: i64p(5)}}).Normalize("agent"); err != nil || o.Kind != ForecastAgentProposed {
		t.Fatalf("%+v %v", o, err)
	}
	if o, err := (SetForecast{Kind: "unknown"}).Normalize("agent"); err != nil || o.Kind != ForecastUnknown {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := (SetForecast{Kind: "manual", Tokens: Range{Likely: i64p(5)}}).Normalize("agent"); fcode(err) != "kind" {
		t.Fatalf("an agent's forecast is never a person's: %v", err)
	}
}

func TestObservedUseIsComparedWithTheForecast(t *testing.T) {
	f := &Forecast{Kind: ForecastManual, Basis: BasisTotal, Tokens: Range{Low: i64p(40), Likely: i64p(60), High: i64p(90)}}
	obs := func(n int64, complete bool) Observed { return Observed{Tokens: n, Complete: complete} }
	cases := []struct {
		observed  int64
		position  string
		remLikely int64
	}{{0, PositionWithin, 60}, {30, PositionWithin, 30}, {60, PositionWithin, 0}, {61, PositionOverLikely, 0}, {90, PositionOverLikely, 0}, {91, PositionOverHigh, 0}}
	for _, c := range cases {
		a := Assess(f, obs(c.observed, true))
		if a.Position != c.position || *a.Remaining.Likely != c.remLikely || a.ObservedIsFloor {
			t.Errorf("observed %d: %+v", c.observed, a)
		}
	}
	if a := Assess(f, obs(10, false)); !a.ObservedIsFloor || a.Position != PositionWithin {
		t.Fatalf("incomplete use is a floor: %+v", a)
	}
	if a := Assess(nil, obs(5, true)); a.Position != PositionNone {
		t.Fatalf("%+v", a)
	}
	if a := Assess(&Forecast{Kind: ForecastUnknown}, obs(5, true)); a.Position != PositionUnknown || a.Total.Likely != nil {
		t.Fatalf("an unknown forecast compares with nothing: %+v", a)
	}
	// Only a cost was forecast: there is no token figure to compare with.
	if a := Assess(&Forecast{Kind: ForecastManual, Cost: CostRange{Likely: strp("5")}}, obs(5, true)); a.Position != PositionUnknown {
		t.Fatalf("%+v", a)
	}
	// A high figure alone still bounds it.
	if a := Assess(&Forecast{Kind: ForecastManual, Basis: BasisTotal, Tokens: Range{High: i64p(10)}}, obs(11, true)); a.Position != PositionOverHigh {
		t.Fatalf("%+v", a)
	}
}

func TestARemainingForecastIsAddedToWhatHadBeenUsedWhenItWasMade(t *testing.T) {
	f := &Forecast{Kind: ForecastManual, Basis: BasisRemaining, ObservedTokens: i64p(10_000), Tokens: Range{Low: i64p(20_000), Likely: i64p(50_000), High: i64p(80_000)}}
	a := Assess(f, Observed{Tokens: 40_000, Complete: true})
	if *a.Total.Likely != 60_000 || *a.Total.Low != 30_000 || *a.Total.High != 90_000 || *a.Remaining.Likely != 20_000 || a.Position != PositionWithin {
		t.Fatalf("%+v", a)
	}
	// The same numbers as a total mean something else.
	g := &Forecast{Kind: ForecastManual, Basis: BasisTotal, ObservedTokens: i64p(10_000), Tokens: f.Tokens}
	if b := Assess(g, Observed{Tokens: 40_000, Complete: true}); *b.Total.Likely != 50_000 || *b.Remaining.Likely != 10_000 {
		t.Fatalf("%+v", b)
	}
}
