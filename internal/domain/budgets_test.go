package domain

import (
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestABudgetPolicyIsValidatedAndNeverClaimsToEnforce(t *testing.T) {
	ok := SetBudget{Scope: "issue", ScopeID: "TI-1", Metric: "tokens", Window: "lifetime", Limit: "500000", Timezone: "Europe/London"}
	out, loc, err := ok.Normalize("UTC")
	if err != nil || out.WarnPercent != 80 || loc.String() != "Europe/London" {
		t.Fatalf("%+v %v", out, err)
	}
	if o, _, err := (SetBudget{Scope: "workspace", Metric: "estimated_cost", Window: "month", Limit: "25.50", WarnPercent: 90}).Normalize("UTC"); err != nil || o.Timezone != "UTC" || o.WarnPercent != 90 {
		t.Fatalf("%+v %v", o, err)
	}
	bad := map[string]SetBudget{
		"scope":       {Scope: "team", ScopeID: "x", Metric: "tokens", Window: "day", Limit: "5"},
		"issue no id": {Scope: "issue", Metric: "tokens", Window: "day", Limit: "5"},
		"ws with id":  {Scope: "workspace", ScopeID: "x", Metric: "tokens", Window: "day", Limit: "5"},
		"metric":      {Scope: "workspace", Metric: "dollars", Window: "day", Limit: "5"},
		"window":      {Scope: "workspace", Metric: "tokens", Window: "hour", Limit: "5"},
		"zero tokens": {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "0"},
		"fractional":  {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "1.5"},
		"words":       {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "a lot"},
		"zero cost":   {Scope: "workspace", Metric: "estimated_cost", Window: "day", Limit: "0.00"},
		"cost format": {Scope: "workspace", Metric: "estimated_cost", Window: "day", Limit: "$5"},
		"warn high":   {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "5", WarnPercent: 100},
		"warn low":    {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "5", WarnPercent: -3},
		"zone":        {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "5", Timezone: "Mars/Olympus"},
		"note":        {Scope: "workspace", Metric: "tokens", Window: "day", Limit: "5", Note: strings.Repeat("x", 301)},
	}
	for name, b := range bad {
		if _, _, err := b.Normalize("UTC"); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if ObserveOnly.CanStop || ObserveOnly.Mode != "observe_only" || !strings.Contains(ObserveOnly.Statement, "cannot stop a run") {
		t.Fatalf("a budget must never claim to be a hard stop: %+v", ObserveOnly)
	}
}

func at(loc *time.Location, y int, m time.Month, d, h int) time.Time {
	return time.Date(y, m, d, h, 0, 0, 0, loc)
}

func TestWindowsAreCalendarWindowsInThePoliciesOwnZone(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	kol, _ := time.LoadLocation("Asia/Kolkata")
	// A moment just after midnight UTC is still the previous day in New York.
	now := time.Date(2027, 1, 15, 3, 0, 0, 0, time.UTC) // Fri 14 Jan 22:00 in New York
	s, e, ok := WindowBounds(WindowDay, ny, now)
	if !ok || !s.Equal(at(ny, 2027, 1, 14, 0)) || !e.Equal(at(ny, 2027, 1, 15, 0)) {
		t.Fatalf("%v %v", s, e)
	}
	// Weeks begin on Monday; 2027-01-15 is a Friday.
	s, e, _ = WindowBounds(WindowWeek, time.UTC, now)
	if !s.Equal(at(time.UTC, 2027, 1, 11, 0)) || !e.Equal(at(time.UTC, 2027, 1, 18, 0)) {
		t.Fatalf("%v %v", s, e)
	}
	sun := at(time.UTC, 2027, 1, 17, 23) // Sunday belongs to the week that began the Monday before
	if s, _, _ = WindowBounds(WindowWeek, time.UTC, sun); !s.Equal(at(time.UTC, 2027, 1, 11, 0)) {
		t.Fatalf("%v", s)
	}
	if s, _, _ = WindowBounds(WindowWeek, time.UTC, at(time.UTC, 2027, 1, 18, 0)); !s.Equal(at(time.UTC, 2027, 1, 18, 0)) {
		t.Fatalf("a window is half open: Monday midnight starts the next week: %v", s)
	}
	// Months roll over the year.
	s, e, _ = WindowBounds(WindowMonth, time.UTC, at(time.UTC, 2026, 12, 31, 23))
	if !s.Equal(at(time.UTC, 2026, 12, 1, 0)) || !e.Equal(at(time.UTC, 2027, 1, 1, 0)) {
		t.Fatalf("%v %v", s, e)
	}
	// A day that has a clock change is 23 hours long, not 24.
	s, e, _ = WindowBounds(WindowDay, ny, at(ny, 2027, 3, 14, 12)) // US spring forward
	if e.Sub(s) != 23*time.Hour {
		t.Fatalf("%v", e.Sub(s))
	}
	// India has no clock change and a half-hour offset: midnight is midnight there.
	s, _, _ = WindowBounds(WindowDay, kol, time.Date(2027, 1, 15, 20, 0, 0, 0, time.UTC)) // 01:30 on the 16th
	if !s.Equal(at(kol, 2027, 1, 16, 0)) {
		t.Fatalf("%v", s)
	}
	if _, _, ok := WindowBounds(WindowLifetime, time.UTC, now); ok {
		t.Fatal("a lifetime window is unbounded")
	}
}

func TestALevelIsNeverBetterThanTheEvidence(t *testing.T) {
	lim := big.NewRat(1000, 1)
	v := func(n int64) *big.Rat { return big.NewRat(n, 1) }
	cases := []struct {
		value    int64
		complete bool
		want     string
	}{
		{0, true, LevelOK}, {799, true, LevelOK}, {800, true, LevelApproaching}, {999, true, LevelApproaching}, {1000, true, LevelExceeded}, {5000, true, LevelExceeded},
		// With some use unmeasured, being past a threshold is still proven; being below it is not.
		{500, false, LevelUnverified}, {800, false, LevelApproaching}, {1000, false, LevelExceeded}, {0, false, LevelUnverified},
	}
	for _, c := range cases {
		if got := Evaluate(lim, 80, v(c.value), c.complete); got != c.want {
			t.Errorf("value %d complete=%v: %s, want %s", c.value, c.complete, got, c.want)
		}
	}
	if Evaluate(nil, 80, v(1), true) != LevelUnverified || Evaluate(big.NewRat(0, 1), 80, v(1), true) != LevelUnverified {
		t.Fatal("a missing limit proves nothing")
	}
	// A different warning threshold moves the line.
	if Evaluate(lim, 50, v(500), true) != LevelApproaching || Evaluate(lim, 95, v(900), true) != LevelOK {
		t.Fatal("warn percent")
	}
}
