package domain

import (
	"strings"
	"testing"
	"time"
)

func TestSprintWindowIsWholeCalendarDaysInItsOwnZone(t *testing.T) {
	// A UTC week is seven whole days.
	s, e, err := SprintBounds("2027-05-03", "2027-05-09", "UTC")
	if err != nil || s.Format(time.RFC3339) != "2027-05-03T00:00:00Z" || e.Format(time.RFC3339) != "2027-05-10T00:00:00Z" {
		t.Fatalf("%v %v %v", s, e, err)
	}
	// One day long: start and end day the same.
	if s, e, _ = SprintBounds("2027-05-03", "2027-05-03", "UTC"); e.Sub(s) != 24*time.Hour {
		t.Fatalf("%v", e.Sub(s))
	}
	// Auckland is 12 hours ahead in June: its week starts at noon UTC the day before.
	s, e, err = SprintBounds("2027-06-01", "2027-06-07", "Pacific/Auckland")
	if err != nil || s.UTC().Format(time.RFC3339) != "2027-05-31T12:00:00Z" || e.UTC().Format(time.RFC3339) != "2027-06-07T12:00:00Z" {
		t.Fatalf("%v %v %v", s.UTC(), e.UTC(), err)
	}
	// The last local minute is inside, the first minute of the next local day is not.
	last := time.Date(2027, 6, 7, 23, 59, 0, 0, s.Location())
	next := time.Date(2027, 6, 8, 0, 0, 0, 0, s.Location())
	if !InWindow(last, s, e) || InWindow(next, s, e) || !InWindow(s, s, e) || InWindow(s.Add(-time.Nanosecond), s, e) {
		t.Fatal("boundaries are half open: [start, end)")
	}
	// The same instant is in different days in different zones, and the window follows the zone.
	utc := time.Date(2027, 6, 7, 11, 30, 0, 0, time.UTC) // 23:30 on the 7th in Auckland
	if !InWindow(utc, s, e) {
		t.Fatal("an instant late on the last local day belongs to the sprint")
	}
	if InWindow(time.Date(2027, 6, 7, 12, 0, 0, 0, time.UTC), s, e) {
		t.Fatal("the next local day does not")
	}
}

func TestADaylightSavingChangeDoesNotMoveOrStretchADay(t *testing.T) {
	// New York clocks go forward on 14 March 2027: that day has 23 hours.
	s, e, err := SprintBounds("2027-03-13", "2027-03-14", "America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if s.UTC().Format(time.RFC3339) != "2027-03-13T05:00:00Z" || e.UTC().Format(time.RFC3339) != "2027-03-15T04:00:00Z" {
		t.Fatalf("%v %v", s.UTC(), e.UTC())
	}
	if e.Sub(s) != 47*time.Hour {
		t.Fatalf("two days across the change are 47 hours, got %v", e.Sub(s))
	}
	// Clocks go back on 7 November 2027: 25 hours.
	s, e, _ = SprintBounds("2027-11-07", "2027-11-07", "America/New_York")
	if e.Sub(s) != 25*time.Hour {
		t.Fatalf("%v", e.Sub(s))
	}
	// The window still ends at local midnight.
	if h, m, _ := e.Clock(); h != 0 || m != 0 {
		t.Fatalf("%v", e)
	}
}

func TestSprintDatesAreValidated(t *testing.T) {
	for name, c := range map[string][3]string{
		"unknown zone": {"2027-05-03", "2027-05-09", "Mars/Olympus"}, "empty zone": {"2027-05-03", "2027-05-09", ""}, "end before start": {"2027-05-09", "2027-05-03", "UTC"},
		"no start": {"", "2027-05-09", "UTC"}, "no end": {"2027-05-03", "", "UTC"}, "bad day": {"2027-02-30", "2027-03-05", "UTC"}, "too long": {"2027-01-01", "2027-03-02", "UTC"},
	} {
		if _, _, err := SprintBounds(c[0], c[1], c[2]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, err := SprintBounds("2027-01-01", "2027-03-01", "UTC"); err != nil { // exactly 60 days
		t.Errorf("60 days is allowed: %v", err)
	}
	if _, _, err := SprintBounds("2027-01-01", "2027-03-02", "UTC"); err == nil {
		t.Error("61 days is not")
	}
	if _, err := ValidSprintName("  "); err == nil {
		t.Error("blank name")
	}
	if _, err := ValidSprintName(strings.Repeat("a", MaxSprintName+1)); err == nil {
		t.Error("long name")
	}
	if _, err := ValidSprintGoal(strings.Repeat("a", MaxSprintGoal+1)); err == nil {
		t.Error("long goal")
	}
	n := func(v int) *int { return &v }
	for _, ok := range []Capacity{{}, {HumanPoints: n(0)}, {HumanPoints: n(10000), AgentRuns: n(1000), Reviews: n(1000)}} {
		if err := ValidCapacity(ok); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []Capacity{{HumanPoints: n(-1)}, {HumanPoints: n(10001)}, {AgentRuns: n(1001)}, {Reviews: n(-5)}} {
		if err := ValidCapacity(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func pt(n int) *int { return &n }

func TestWhatStopsAnIssueBeingCommitted(t *testing.T) {
	ok := []SprintItem{
		{Identifier: "TI-1", Status: StatusReady, ExecutorKind: "human", Points: pt(3)},
		{Identifier: "TI-2", Status: StatusDraft, ExecutorKind: "agent"},
		{Identifier: "TI-3", Status: StatusTriage},                                      // unassigned: planned, executor chosen later
		{Identifier: "TI-4", Status: StatusReady, ExecutorKind: "agent", Blocked: true}, // blocked: planned but held back
	}
	for _, it := range ok {
		if p := CommitProblems(it); len(p) != 0 {
			t.Errorf("%s: %v", it.Identifier, p)
		}
	}
	bad := map[string]SprintItem{
		"container": {Identifier: "TI-5", Status: StatusReady, HasChildren: true, ExecutorKind: "human", Points: pt(2)},
		"done":      {Identifier: "TI-6", Status: StatusDone},
		"canceled":  {Identifier: "TI-7", Status: StatusCanceled},
		"no points": {Identifier: "TI-8", Status: StatusReady, ExecutorKind: "human"},
		"zero":      {Identifier: "TI-9", Status: StatusReady, ExecutorKind: "human", Points: pt(0)},
	}
	codes := map[string]string{"container": "container", "done": "finished", "canceled": "finished", "no points": "required", "zero": "required"}
	for name, it := range bad {
		p := CommitProblems(it)
		if len(p) != 1 || p[0].Code != codes[name] || !strings.Contains(p[0].Message, it.Identifier) {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

func TestSprintTotalsNeverCountAContainerOrMixAgentWorkIntoPoints(t *testing.T) {
	tot := CountSprint([]SprintItem{
		{Status: StatusReady, ExecutorKind: "human", Points: pt(3)},
		{Status: StatusReady, ExecutorKind: "human", Points: pt(5)},
		{Status: StatusReady, ExecutorKind: "human"},                // unpointed
		{Status: StatusReady, ExecutorKind: "agent", Points: pt(8)}, // an agent's points are not human capacity
		{Status: StatusReady, ExecutorKind: "agent", Blocked: true},
		{Status: StatusReady},
		{Status: StatusReady, HasChildren: true, ExecutorKind: "human", Points: pt(13)},
	})
	if tot.Issues != 6 || tot.HumanIssues != 3 || tot.HumanPoints != 8 || tot.HumanUnpointed != 1 || tot.AgentIssues != 2 || tot.Unassigned != 1 || tot.Blocked != 1 || tot.Containers != 1 {
		t.Fatalf("%+v", tot)
	}
	if tot.HumanIssues+tot.AgentIssues+tot.Unassigned != tot.Issues {
		t.Fatal("every counted issue is human, agent or unassigned")
	}
	if z := CountSprint(nil); z != (SprintTotals{}) {
		t.Fatalf("%+v", z)
	}
}

func TestCarryoverMustDecideEveryUnfinishedIssue(t *testing.T) {
	plan, err := PlanCarryover(Carryover{Default: CarryBacklog, Overrides: map[string]string{"b": CarryNext}, NextSprintID: "s2"}, []string{"a", "b", "c"})
	if err != nil || plan["a"] != CarryBacklog || plan["b"] != CarryNext || plan["c"] != CarryBacklog {
		t.Fatalf("%v %v", plan, err)
	}
	if plan, err = PlanCarryover(Carryover{}, nil); err != nil || len(plan) != 0 {
		t.Fatalf("nothing unfinished needs no decision: %v %v", plan, err)
	}
	for name, tc := range map[string]struct {
		c Carryover
		u []string
	}{
		"no decision":                {Carryover{}, []string{"a"}},
		"bad default":                {Carryover{Default: "later"}, []string{"a"}},
		"bad override":               {Carryover{Default: CarryBacklog, Overrides: map[string]string{"a": "later"}}, []string{"a"}},
		"next without a sprint":      {Carryover{Default: CarryNext}, []string{"a"}},
		"a sprint with no use":       {Carryover{Default: CarryBacklog, NextSprintID: "s2"}, []string{"a"}},
		"override of a stranger":     {Carryover{Default: CarryBacklog, Overrides: map[string]string{"zzz": CarryNext}}, []string{"a"}},
		"override only, partial":     {Carryover{Overrides: map[string]string{"a": CarryBacklog}}, []string{"a", "b"}},
		"a sprint but no unfinished": {Carryover{NextSprintID: "s2", Default: CarryNext}, nil},
	} {
		if _, err := PlanCarryover(tc.c, tc.u); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// An override can supply the decision for everything, so no default is needed.
	if _, err := PlanCarryover(Carryover{Overrides: map[string]string{"a": CarryBacklog, "b": CarryBacklog}}, []string{"a", "b"}); err != nil {
		t.Errorf("%v", err)
	}
	if got := SortedIDs(map[string]string{"b": "", "a": "", "c": ""}); strings.Join(got, "") != "abc" {
		t.Errorf("%v", got)
	}
}
