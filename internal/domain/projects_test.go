package domain

import (
	"strings"
	"testing"
)

func pts(n int) *int { return &n }

func TestProgressCountsEachIssueOnceAndShowsItsDenominator(t *testing.T) {
	p := CountProgress([]ProgressRow{
		{Status: StatusDone, Points: pts(3)},
		{Status: StatusDone, Points: pts(2)},
		{Status: StatusInProgress, Points: pts(5)},
		{Status: StatusReady},                                        // no points
		{Status: StatusReady, Points: pts(0)},                        // zero is "no points"
		{Status: StatusCanceled, Points: pts(8)},                     // shown, never counted
		{Status: StatusInReview, HasChildren: true, Points: pts(13)}, // a container: its children carry the work
		{Status: StatusDone, HasChildren: true},
	})
	if p.Issues != 5 || p.Done != 2 || p.Canceled != 1 || p.Containers != 2 {
		t.Fatalf("%+v", p)
	}
	if p.PointsDone != 5 || p.PointsTotal != 10 || p.PointedIssues != 3 || p.Unpointed != 2 {
		t.Fatalf("points %+v", p)
	}
	if p.ByStatus[StatusDone] != 2 || p.ByStatus[StatusReady] != 2 || p.ByStatus[StatusInProgress] != 1 || p.ByStatus[StatusCanceled] != 0 || p.ByStatus[StatusInReview] != 0 {
		t.Fatalf("%v", p.ByStatus)
	}
	// The denominators add up: every counted issue is pointed or not.
	if p.PointedIssues+p.Unpointed != p.Issues {
		t.Fatal("pointed + unpointed must equal the issues counted")
	}
	if e := CountProgress(nil); e.Issues != 0 || e.Done != 0 || e.ByStatus == nil {
		t.Fatalf("%+v", e)
	}
}

func TestProjectInputsAreNormalizedAndBounded(t *testing.T) {
	if n, err := ValidProjectName("  Launch  "); err != nil || n != "Launch" {
		t.Fatalf("%q %v", n, err)
	}
	for _, bad := range []string{"", "  ", strings.Repeat("a", MaxProjectName+1), "two\nlines", "bell\x07"} {
		if _, err := ValidProjectName(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := ValidProjectName(strings.Repeat("a", MaxProjectName)); err != nil {
		t.Error(err)
	}
	if _, err := ValidObjective(strings.Repeat("a", MaxObjective+1)); err == nil {
		t.Error("long objective")
	}
	if o, err := ValidObjective("line one\nline two"); err != nil || !strings.Contains(o, "\n") {
		t.Errorf("an objective may span lines: %q %v", o, err)
	}
	if _, err := ValidObjective("bad \xff utf8"); err == nil {
		t.Error("invalid utf8")
	}
}

func TestDaysAreCalendarDates(t *testing.T) {
	for _, ok := range []string{"", " 2027-02-28 ", "2028-02-29", "2000-01-01", "2200-12-31"} {
		if _, err := ValidDay("targetDate", ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	if d, _ := ValidDay("targetDate", " 2027-03-01 "); d != "2027-03-01" {
		t.Errorf("not trimmed: %q", d)
	}
	for _, bad := range []string{"2027-02-30", "2027-2-3", "2027-13-01", "tomorrow", "2027-03-01T00:00:00Z", "1999-12-31", "2201-01-01", "2027/03/01", "2027-02-29"} {
		if _, err := ValidDay("targetDate", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRepositoriesAreReferencesNotSentences(t *testing.T) {
	got, err := ValidRepositories([]string{" github.com/acme/app ", "GitHub.com/Acme/App", "https://git.example/x.git"})
	if err != nil || len(got) != 2 || got[0] != "github.com/acme/app" {
		t.Fatalf("%v %v", got, err)
	}
	if got, _ := ValidRepositories(nil); got == nil || len(got) != 0 {
		t.Fatalf("an empty list is an empty list, not nil: %#v", got)
	}
	for _, bad := range [][]string{{""}, {"has space"}, {"tab\there"}, {strings.Repeat("a", MaxRepositoryLen+1)}, {"ctl\x01"}} {
		if _, err := ValidRepositories(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	many := make([]string, MaxRepositories+1)
	for i := range many {
		many[i] = "r" + itoa(i)
	}
	if _, err := ValidRepositories(many); err == nil {
		t.Error("too many")
	}
	if _, err := ValidRepositories(many[:MaxRepositories]); err != nil {
		t.Error(err)
	}
}

func TestCoverHealthAndMilestoneStateChoices(t *testing.T) {
	if c, err := ValidCover(Cover{}); err != nil || c.Sticker != "none" || c.Tone != "sand" {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err := ValidCover(Cover{Sticker: "leaf", Tone: "rose"}); err != nil || c.Sticker != "leaf" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []Cover{{Sticker: "rocket"}, {Tone: "neon"}, {Sticker: "<img>"}} {
		if _, err := ValidCover(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	for in, want := range map[string]string{"on_track": "on_track", "at_risk": "at_risk", "off_track": "off_track", "none": "", "": ""} {
		if got, err := ValidHealth(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := ValidHealth("green"); err == nil {
		t.Error("an invented health")
	}
	if _, err := ValidHealthNote(strings.Repeat("a", MaxHealthNote+1)); err == nil {
		t.Error("long note")
	}
	if _, err := ValidMilestoneState(SetMilestoneState{State: "done"}); err == nil {
		t.Error("unknown state")
	}
	if _, err := ValidMilestoneState(SetMilestoneState{State: MilestoneDropped}); err == nil {
		t.Error("dropping needs a reason")
	}
	if _, err := ValidMilestoneState(SetMilestoneState{State: MilestoneDropped, Note: "  "}); err == nil {
		t.Error("blank reason")
	}
	for _, s := range []SetMilestoneState{{State: MilestoneReached}, {State: MilestoneOpen}, {State: MilestoneDropped, Note: "scope cut"}} {
		if _, err := ValidMilestoneState(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	if q, err := ValidateProjectQuery(ProjectQuery{Text: "  web  "}); err != nil || q.Text != "web" {
		t.Fatalf("%+v %v", q, err)
	}
	if _, err := ValidateProjectQuery(ProjectQuery{Text: strings.Repeat("a", 201)}); err == nil {
		t.Error("long text")
	}
}
