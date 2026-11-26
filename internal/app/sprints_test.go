package app

import (
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// The shared test clock reads 2027-01-15T08:00Z. Sprints below are planned around it.
func (e *claimEnv) sprint(name, start, end string) domain.Sprint {
	e.t.Helper()
	sp, err := e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: name, StartDay: start, EndDay: end, Timezone: "UTC", Goal: "Make it real"})
	if err != nil {
		e.t.Fatal(err)
	}
	return sp
}

func (e *claimEnv) sprintNow(sp domain.Sprint) domain.Sprint {
	e.t.Helper()
	d, err := e.s.GetSprint(bg, e.person, sp.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return d.Sprint
}

func (e *claimEnv) detailOf(sp domain.Sprint) domain.SprintDetail {
	e.t.Helper()
	d, err := e.s.GetSprint(bg, e.person, sp.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

// humanWork is planned work a person will do: it has points.
func (e *claimEnv) humanWork(title string, points int) domain.Issue {
	e.t.Helper()
	i := newIssue(e.t, e.s, e.person, title)
	return mustPatch(e.t, e.s, e.person, i, func(u *domain.Update) { u.ExecutorID = sptr(e.person.Actor.ID); u.StoryPoints = iptr(points) })
}

func (e *claimEnv) agentWork(title string, ag domain.Context) domain.Issue {
	e.t.Helper()
	i := newIssue(e.t, e.s, e.person, title)
	return mustPatch(e.t, e.s, e.person, i, func(u *domain.Update) { u.ExecutorID = sptr(ag.Actor.ID) })
}

func (e *claimEnv) addTo(sp domain.Sprint, issues ...domain.Issue) (domain.SprintDetail, error) {
	ids := make([]string, len(issues))
	for n, i := range issues {
		ids[n] = i.ID
	}
	return e.s.AddToSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: ids})
}

func (e *claimEnv) mustAdd(sp domain.Sprint, issues ...domain.Issue) domain.SprintDetail {
	e.t.Helper()
	d, err := e.addTo(sp, issues...)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *claimEnv) start(sp domain.Sprint) (domain.SprintDetail, error) {
	return e.s.StartSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: e.sprintNow(sp).Revision})
}

func (e *claimEnv) mustStart(sp domain.Sprint) domain.SprintDetail {
	e.t.Helper()
	d, err := e.start(sp)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *claimEnv) closeWith(sp domain.Sprint, c domain.Carryover, note string) (domain.SprintReport, error) {
	return e.s.CloseSprint(bg, e.person, domain.CloseSprint{OperationID: op(), ID: sp.ID, ExpectedRevision: e.sprintNow(sp).Revision, Carryover: c, Note: note})
}

func problemCodes(t *testing.T, err error) []string {
	t.Helper()
	de, ok := err.(*domain.Error)
	if !ok {
		t.Fatalf("%v", err)
	}
	var out []string
	if d, ok := de.Details.(map[string]any); ok {
		if ps, ok := d["problems"].([]domain.Problem); ok {
			for _, p := range ps {
				out = append(out, p.Code)
			}
		}
	}
	return out
}

func TestPlanningASprintValidatesAndKeepsWhatWasSaid(t *testing.T) {
	e := newClaimEnv(t)
	sp, err := e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: "  Sprint 1 ", Goal: "Two people use it daily", StartDay: "2027-01-18", EndDay: "2027-01-31", Timezone: "Europe/London",
		Capacity: domain.Capacity{HumanPoints: iptr(20), AgentRuns: iptr(2)}})
	if err != nil {
		t.Fatal(err)
	}
	if sp.Name != "Sprint 1" || sp.State != "planned" || sp.Revision != 1 || sp.Timezone != "Europe/London" || *sp.Capacity.HumanPoints != 20 || sp.Capacity.Reviews != nil || sp.StartedAt != nil || sp.Overdue {
		t.Fatalf("%+v", sp)
	}
	if !strings.HasPrefix(sp.StartsAt, "2027-01-18T00:00:00") || !strings.HasPrefix(sp.EndsAt, "2027-02-01T00:00:00") {
		t.Fatalf("%s %s", sp.StartsAt, sp.EndsAt)
	}
	// A zone is stored per sprint, and empty means this machine's, which is always a real zone.
	other, err := e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: "Sprint 2", StartDay: "2027-03-01", EndDay: "2027-03-07"})
	if err != nil || other.Timezone == "" {
		t.Fatalf("%+v %v", other, err)
	}
	for field, bad := range map[string]domain.CreateSprint{
		"name": {Name: ""}, "timezone": {Name: "x", StartDay: "2027-03-01", EndDay: "2027-03-05", Timezone: "Mars/Base"}, "endDay": {Name: "x", StartDay: "2027-03-05", EndDay: "2027-03-01", Timezone: "UTC"},
		"startDay": {Name: "x", StartDay: "", EndDay: "2027-03-05", Timezone: "UTC"}, "capacity.humanPoints": {Name: "x", StartDay: "2027-03-01", EndDay: "2027-03-05", Timezone: "UTC", Capacity: domain.Capacity{HumanPoints: iptr(-1)}},
	} {
		bad.OperationID = op()
		_, err := e.s.CreateSprint(bg, e.person, bad)
		var de *domain.Error
		if !asErr(err, &de) || de.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	// Names are unique, case-insensitively.
	if _, err = e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: "SPRINT 1", StartDay: "2027-04-01", EndDay: "2027-04-07", Timezone: "UTC"}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	// A retry is the same sprint.
	in := domain.CreateSprint{OperationID: op(), Name: "Retry", StartDay: "2027-05-01", EndDay: "2027-05-07", Timezone: "UTC"}
	a, _ := e.s.CreateSprint(bg, e.person, in)
	b, err := e.s.CreateSprint(bg, e.person, in)
	if err != nil || a.ID != b.ID {
		t.Fatalf("%v", err)
	}
}

func TestSprintsMayNotOverlapEvenAcrossZonesAndACanceledOneDoesNotCount(t *testing.T) {
	e := newClaimEnv(t)
	e.sprint("A", "2027-03-01", "2027-03-14")
	try := func(name, start, end, zone string) error {
		_, err := e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: name, StartDay: start, EndDay: end, Timezone: zone})
		return err
	}
	if codeOf(t, try("B", "2027-03-10", "2027-03-20", "UTC")) != "sprint_overlap" {
		t.Fatal("overlap accepted")
	}
	if codeOf(t, try("C", "2027-02-20", "2027-03-01", "UTC")) != "sprint_overlap" {
		t.Fatal("a shared last day overlaps")
	}
	// Back to back is fine: one ends at midnight, the next begins at midnight.
	if err := try("D", "2027-03-15", "2027-03-21", "UTC"); err != nil {
		t.Fatal(err)
	}
	// Zones matter: the day before in Auckland (+13 in March) is still the same instants as part of A's first day in UTC.
	if codeOf(t, try("E", "2027-03-02", "2027-03-02", "Pacific/Auckland")) != "sprint_overlap" {
		t.Fatal("zone-shifted overlap accepted")
	}
	// A sprint that ends the day before in a zone far behind UTC can still touch.
	if err := try("F", "2027-02-20", "2027-02-27", "UTC"); err != nil {
		t.Fatal(err)
	}
	// Canceling frees the dates.
	x := e.sprint("X", "2027-06-01", "2027-06-07")
	if _, err := e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: x.ID, ExpectedRevision: 1, Reason: "plans changed"}); err != nil {
		t.Fatal(err)
	}
	if err := try("Y", "2027-06-01", "2027-06-07", "UTC"); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyAPersonPlansCommitsStartsClosesOrCancelsASprint(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	i := e.humanWork("Work", 3)
	for name, err := range map[string]error{
		"create": func() error {
			_, err := e.s.CreateSprint(bg, ag, domain.CreateSprint{OperationID: op(), Name: "x", StartDay: "2027-08-01", EndDay: "2027-08-07", Timezone: "UTC"})
			return err
		}(),
		"update": func() error {
			_, err := e.s.UpdateSprint(bg, ag, domain.UpdateSprint{OperationID: op(), ID: sp.ID, ExpectedRevision: 1, Name: sptr("y")})
			return err
		}(),
		"add": func() error {
			_, err := e.s.AddToSprint(bg, ag, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{i.ID}})
			return err
		}(),
		"remove": func() error {
			_, err := e.s.RemoveFromSprint(bg, ag, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{i.ID}})
			return err
		}(),
		"start": func() error {
			_, err := e.s.StartSprint(bg, ag, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 1})
			return err
		}(),
		"close": func() error {
			_, err := e.s.CloseSprint(bg, ag, domain.CloseSprint{OperationID: op(), ID: sp.ID, ExpectedRevision: 1})
			return err
		}(),
		"cancel": func() error {
			_, err := e.s.CancelSprint(bg, ag, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 1, Reason: "no"})
			return err
		}(),
	} {
		if codeOf(t, err) != "permission_denied" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An agent filing work never commits it to a sprint.
	f := e.mustFile(ag, domain.File{OperationID: op(), Title: "Found something"})
	if e.count("SELECT count(*) FROM sprint_member WHERE issue_id=?", f.Issue.ID) != 0 {
		t.Fatal("filing put work in a sprint")
	}
	// It can read them.
	if l, err := e.s.ListSprints(bg, ag, domain.SprintQuery{}); err != nil || len(l) != 1 {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := e.s.GetSprint(bg, ag, sp.ID); err != nil {
		t.Fatal(err)
	}
	if ev, err := e.s.SprintEvents(bg, ag, sp.ID); err != nil || len(ev) != 1 {
		t.Fatalf("%v %v", ev, err)
	}
}

func TestUpdatingASprintIsRevisionCheckedAndLimitedOnceActive(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	other := e.sprint("T", "2027-03-15", "2027-03-28")
	upd := func(s domain.Sprint, f func(*domain.UpdateSprint)) (domain.Sprint, error) {
		in := domain.UpdateSprint{OperationID: op(), ID: s.ID, ExpectedRevision: e.sprintNow(s).Revision}
		f(&in)
		return e.s.UpdateSprint(bg, e.person, in)
	}
	u, err := upd(sp, func(in *domain.UpdateSprint) {
		in.Name, in.Goal, in.EndDay = sptr("Sprint One"), sptr("New goal"), sptr("2027-03-10")
		in.Capacity = domain.Capacity{HumanPoints: iptr(15), Reviews: iptr(4)}
	})
	if err != nil || u.Name != "Sprint One" || u.EndDay != "2027-03-10" || *u.Capacity.HumanPoints != 15 || u.Revision != 2 {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err = e.s.UpdateSprint(bg, e.person, domain.UpdateSprint{OperationID: op(), ID: sp.ID, ExpectedRevision: 1, Name: sptr("stale")}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	// Capacity is changed and cleared by name; untouched measures stay.
	u, err = upd(sp, func(in *domain.UpdateSprint) {
		in.ClearCapacity = []string{"humanPoints"}
		in.Capacity = domain.Capacity{AgentRuns: iptr(3)}
	})
	if err != nil || u.Capacity.HumanPoints != nil || *u.Capacity.AgentRuns != 3 || *u.Capacity.Reviews != 4 {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err = upd(sp, func(in *domain.UpdateSprint) { in.ClearCapacity = []string{"velocity"} }); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	// Dates are re-checked for overlap.
	if _, err = upd(sp, func(in *domain.UpdateSprint) { in.EndDay = sptr("2027-03-20") }); codeOf(t, err) != "sprint_overlap" {
		t.Fatalf("%v", err)
	}
	// Nothing changed: no new revision, no history.
	events := e.count("SELECT count(*) FROM sprint_event")
	same, err := upd(sp, func(in *domain.UpdateSprint) { in.Name = sptr("Sprint One") })
	if err != nil || same.Revision != u.Revision || e.count("SELECT count(*) FROM sprint_event") != events {
		t.Fatalf("%+v %v", same, err)
	}
	// Once active, the dates are fixed but the goal can be reworded.
	e.mustAdd(sp, e.humanWork("W", 3))
	e.mustStart(sp)
	if _, err = upd(sp, func(in *domain.UpdateSprint) { in.EndDay = sptr("2027-03-09") }); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = upd(sp, func(in *domain.UpdateSprint) { in.Timezone = sptr("UTC") }); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if g, err := upd(sp, func(in *domain.UpdateSprint) { in.Goal = sptr("Sharper goal") }); err != nil || g.Goal != "Sharper goal" {
		t.Fatalf("%+v %v", g, err)
	}
	_ = other
}

func TestWhatCanBeCommittedAndAllProblemsAreReportedTogether(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	good := e.humanWork("Good human work", 3)
	agent := e.agentWork("Agent work", ag)
	loose := newIssue(t, e.s, e.person, "Unassigned work")
	noPoints := mustPatch(t, e.s, e.person, newIssue(t, e.s, e.person, "No points"), func(u *domain.Update) { u.ExecutorID = sptr(e.person.Actor.ID) })
	epic := newIssue(t, e.s, e.person, "Epic")
	kid := newIssue(t, e.s, e.person, "Kid")
	mustPatch(t, e.s, e.person, kid, func(u *domain.Update) { u.ParentID = &epic.ID })
	finished := newIssue(t, e.s, e.person, "Finished")
	e.setStatus(finished.ID, "done")
	// Everything wrong at once: nothing is added, and each problem is named.
	_, err := e.addTo(sp, good, noPoints, epic, finished)
	if codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	fields := problemFields(t, err)
	if len(fields) == 0 || e.count("SELECT count(*) FROM sprint_member") != 0 {
		t.Fatalf("a refused request added work: %v", fields)
	}
	codes := problemCodes(t, err)
	want := map[string]bool{"required": true, "container": true, "finished": true}
	for _, c := range codes {
		delete(want, c)
	}
	if len(want) != 0 || len(codes) != 3 {
		t.Fatalf("codes = %v", codes)
	}
	// The valid ones go in, in one step.
	d := e.mustAdd(sp, good, agent, loose, kid)
	if len(d.Members) != 4 || d.Totals.Issues != 4 || d.Totals.HumanPoints != 3 || d.Totals.AgentIssues != 1 || d.Totals.Unassigned != 2 || d.Totals.HumanUnpointed != 0 {
		t.Fatalf("%+v", d.Totals)
	}
	for _, m := range d.Members {
		if m.AddedAfterStart || m.StatusAtAdd == "" || m.AddedAt == "" || len(m.Problems) != 0 {
			t.Fatalf("%+v", m)
		}
	}
	// Adding again is harmless (a retry), and the same issue cannot be in two open sprints.
	if again := e.mustAdd(sp, good); len(again.Members) != 4 {
		t.Fatalf("%d", len(again.Members))
	}
	second := e.sprint("T", "2027-03-15", "2027-03-28")
	_, err = e.addTo(second, good)
	if codeOf(t, err) != "validation_failed" || !strings.Contains(err.Error(), "already in the sprint S") && !strings.Contains(strings.Join(problemMessages(err), " "), "already in the sprint S") {
		t.Fatalf("%v", err)
	}
	// Unknown issue and empty requests are refused.
	if _, err = e.s.AddToSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{"nope"}}); err == nil {
		t.Fatal("an unknown issue was accepted")
	}
	if _, err = e.s.AddToSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.AddToSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: "nope", IssueIDs: []string{good.ID}}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	// Blocked work can be planned: it is information, not a refusal.
	blocker := newIssue(t, e.s, e.person, "Blocker")
	blocked := e.humanWork("Blocked work", 2)
	if _, err = e.s.Link(bg, e.person, domain.Link{OperationID: op(), FromID: blocker.ID, ToID: blocked.ID, Kind: "blocks"}); err != nil {
		t.Fatal(err)
	}
	d = e.mustAdd(sp, blocked)
	if d.Totals.Blocked != 1 {
		t.Fatalf("%+v", d.Totals)
	}
	for _, m := range d.Members {
		if m.IssueID == blocked.ID && (len(m.BlockedBy) != 1 || !m.Blocked) {
			t.Fatalf("%+v", m)
		}
	}
}

func problemMessages(err error) []string {
	de, ok := err.(*domain.Error)
	if !ok {
		return nil
	}
	var out []string
	if d, ok := de.Details.(map[string]any); ok {
		if ps, ok := d["problems"].([]domain.Problem); ok {
			for _, p := range ps {
				out = append(out, p.Message)
			}
		}
	}
	return out
}

func TestRemovingKeepsTheRecordAndAllowsReAddingAndMovingElsewhere(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	other := e.sprint("T", "2027-03-15", "2027-03-28")
	a, b := e.humanWork("A", 2), e.humanWork("B", 3)
	e.mustAdd(sp, a, b)
	d, err := e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{a.ID}, Reason: "descoped"})
	if err != nil || len(d.Members) != 1 || d.Members[0].IssueID != b.ID {
		t.Fatalf("%+v %v", d, err)
	}
	// The record that it was in the sprint stays.
	var outcome, reason string
	if err = e.db.QueryRow("SELECT outcome,reason FROM sprint_member WHERE sprint_id=? AND issue_id=?", sp.ID, a.ID).Scan(&outcome, &reason); err != nil || outcome != "removed" || reason != "descoped" {
		t.Fatalf("%q %q %v", outcome, reason, err)
	}
	// It is free to go to another sprint, or back.
	e.mustAdd(other, a)
	if _, err = e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: other.ID, IssueIDs: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}
	e.mustAdd(sp, a)
	if n := e.count("SELECT count(*) FROM sprint_member WHERE issue_id=?", a.ID); n != 3 {
		t.Fatalf("history rows = %d", n)
	}
	// Removing what is not there names the issue, and removes nothing.
	_, err = e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{b.ID, e.humanWork("C", 1).ID}})
	if codeOf(t, err) != "validation_failed" || e.detailOf(sp).Totals.Issues != 2 {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{b.ID}, Reason: strings.Repeat("x", domain.MaxSprintNote+1)}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
}

func TestAtMostTwoHundredIssuesInASprint(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("Big", "2027-03-01", "2027-03-14")
	var all []domain.Issue
	for n := 0; n < domain.MaxSprintMembers+1; n++ {
		all = append(all, newIssue(t, e.s, e.person, "Item "+itoa(n)+" for the big sprint"))
	}
	if _, err := e.addTo(sp, all[:domain.MaxSprintMembers]...); err != nil {
		t.Fatal(err)
	}
	if _, err := e.addTo(sp, all[domain.MaxSprintMembers]); codeOf(t, err) != "limit_reached" {
		t.Fatalf("%v", err)
	}
}

func TestStartingFreezesTheCommitment(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	// Nothing to commit.
	if _, err := e.start(sp); codeOf(t, err) != "empty_sprint" {
		t.Fatalf("%v", err)
	}
	h, a := e.humanWork("Human", 5), e.agentWork("Agent", ag)
	e.mustAdd(sp, h, a)
	d := e.mustStart(sp)
	if d.State != "active" || d.StartedAt == nil || d.Revision != 2 || d.Committed == nil {
		t.Fatalf("%+v", d.Sprint)
	}
	c := d.Committed
	if len(c.Items) != 2 || c.Totals.HumanPoints != 5 || c.Totals.AgentIssues != 1 || c.ByID != e.person.Actor.ID || c.At == "" {
		t.Fatalf("%+v", c)
	}
	for _, it := range c.Items {
		if it.Identifier == "" || it.Status == "" {
			t.Fatalf("%+v", it)
		}
	}
	if _, err := e.start(sp); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.StartSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 1}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	// Only one sprint is active.
	next := e.sprint("T", "2027-02-01", "2027-02-14")
	e.mustAdd(next, e.humanWork("Later", 2))
	if _, err := e.start(next); codeOf(t, err) != "sprint_active" {
		t.Fatalf("%v", err)
	}
	if _, err := e.db.Exec("UPDATE sprint SET state='active' WHERE id=?", next.ID); err == nil {
		t.Fatal("the database allowed two active sprints")
	}
}

func TestStartingRechecksWhatWasPlannedBeforeCommitting(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	a, b := e.humanWork("A", 3), e.humanWork("B", 2)
	e.mustAdd(sp, a, b)
	// After planning, B's estimate was cleared: it cannot be committed as it is.
	mustPatch(t, e.s, e.person, b, func(u *domain.Update) { u.StoryPoints = iptr(0) })
	_, err := e.start(sp)
	if codeOf(t, err) != "validation_failed" || len(problemCodes(t, err)) != 1 || e.sprintNow(sp).State != "planned" {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(strings.Join(problemMessages(err), " "), "needs a story point estimate") {
		t.Fatalf("%v", problemMessages(err))
	}
	// The detail already says what is missing, so a planner can show it.
	for _, m := range e.detailOf(sp).Members {
		if m.IssueID == b.ID && len(m.Problems) != 1 {
			t.Fatalf("%+v", m.Problems)
		}
	}
}

func TestTheWindowDecidesWhetherASprintCanStillStart(t *testing.T) {
	e := newClaimEnv(t)
	// Auckland is ahead of UTC: a sprint ending on the 20th there ends at 11:00 UTC on the 20th in January (NZDT +13).
	sp, err := e.s.CreateSprint(bg, e.person, domain.CreateSprint{OperationID: op(), Name: "NZ", StartDay: "2027-01-18", EndDay: "2027-01-20", Timezone: "Pacific/Auckland"})
	if err != nil {
		t.Fatal(err)
	}
	e.mustAdd(sp, e.humanWork("W", 2))
	_, end, _ := domain.SprintBounds("2027-01-18", "2027-01-20", "Pacific/Auckland")
	// Starting early is fine; starting in the last instant is fine; at the end it is not.
	e.clock.ms.Store(end.UnixMilli() - 1)
	if r := e.sprintNow(sp); r.State != "planned" || r.Overdue {
		t.Fatalf("%+v", r)
	}
	e.clock.ms.Store(end.UnixMilli())
	if _, err = e.start(sp); codeOf(t, err) != "sprint_window_passed" {
		t.Fatalf("%v", err)
	}
	e.clock.ms.Store(end.UnixMilli() - 1)
	if _, err = e.start(sp); err != nil {
		t.Fatalf("%v", err)
	}
	// An active sprint is flagged overdue from the end instant, not before.
	if e.sprintNow(sp).Overdue {
		t.Fatal("overdue before its end")
	}
	e.clock.ms.Store(end.UnixMilli())
	if !e.sprintNow(sp).Overdue {
		t.Fatal("not overdue at its end")
	}
	// The window as instants is what the zone says.
	got := e.sprintNow(sp)
	if got.StartsAt != stamp(time.Date(2027, 1, 18, 0, 0, 0, 0, end.Location())) || got.EndsAt != stamp(end) {
		t.Fatalf("%s %s", got.StartsAt, got.EndsAt)
	}
}

func TestChangesAfterTheStartAreRecordedAndTheCommitmentStaysAsItWas(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	a, b := e.humanWork("A", 3), e.agentWork("B", ag)
	// Planning-phase edits are not "changes": the plan is being made.
	e.mustAdd(sp, a, b)
	mustPatch(t, e.s, e.person, a, func(u *domain.Update) { u.StoryPoints = iptr(4) })
	if n := e.count("SELECT count(*) FROM sprint_event WHERE kind IN ('estimate_changed','executor_changed')"); n != 0 {
		t.Fatalf("%d events before the start", n)
	}
	a, _ = e.s.Get(bg, e.person, a.ID)
	e.mustStart(sp)
	if d := e.detailOf(sp); len(d.Changes) != 0 {
		t.Fatalf("%+v", d.Changes)
	}
	// After the start: scope added, estimate changed, executor reassigned, scope removed.
	c := e.humanWork("Added late", 2)
	e.mustAdd(sp, c)
	a = mustPatch(t, e.s, e.person, a, func(u *domain.Update) { u.StoryPoints = iptr(8) })
	b = mustPatch(t, e.s, e.person, b, func(u *domain.Update) { u.ExecutorID = sptr(e.person.Actor.ID); u.StoryPoints = iptr(2) })
	if _, err := e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{c.ID}, Reason: "not needed"}); err != nil {
		t.Fatal(err)
	}
	d := e.detailOf(sp)
	kinds := map[string]int{}
	for _, ch := range d.Changes {
		kinds[ch.Kind]++
	}
	if kinds["scope_added"] != 1 || kinds["scope_removed"] != 1 || kinds["estimate_changed"] != 2 || kinds["executor_changed"] != 1 {
		t.Fatalf("%v", kinds)
	}
	for _, ch := range d.Changes {
		switch {
		case ch.Kind == "estimate_changed" && ch.IssueID == a.ID && (*ch.FromPoints != 4 || *ch.ToPoints != 8):
			t.Fatalf("%+v", ch)
		case ch.Kind == "executor_changed" && (ch.FromKind != "agent" || ch.ToKind != "human" || *ch.To != e.person.Actor.ID):
			t.Fatalf("%+v", ch)
		case ch.ActorID != e.person.Actor.ID || ch.Identifier == "" || ch.At == "":
			t.Fatalf("%+v", ch)
		}
	}
	// The commitment is exactly what it was at the start: 4 points (not 8), the agent's issue still with the agent.
	c0 := d.Committed
	if c0.Totals.HumanPoints != 4 || c0.Totals.AgentIssues != 1 || len(c0.Items) != 2 {
		t.Fatalf("%+v", c0.Totals)
	}
	// Live totals follow the issues; the commitment does not.
	if d.Totals.HumanPoints != 10 || d.Totals.AgentIssues != 0 {
		t.Fatalf("%+v", d.Totals)
	}
	// Changes to work outside the active sprint record nothing.
	events := e.count("SELECT count(*) FROM sprint_event")
	outside := e.humanWork("Outside", 1)
	mustPatch(t, e.s, e.person, outside, func(u *domain.Update) { u.StoryPoints = iptr(9) })
	if e.count("SELECT count(*) FROM sprint_event") != events {
		t.Fatal("a change outside the sprint was recorded")
	}
	// A change that is not an estimate or an executor is not a sprint event.
	mustPatch(t, e.s, e.person, a, func(u *domain.Update) { u.Title = sptr("Retitled") })
	if e.count("SELECT count(*) FROM sprint_event") != events {
		t.Fatal("a retitle was recorded")
	}
}

func TestClosingWritesAReportThatCarriesOrReturnsEachUnfinishedIssue(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	next := e.sprint("T", "2027-02-01", "2027-02-14")
	done1, done2 := e.humanWork("Done human", 5), e.agentWork("Done agent", ag)
	carry, back, gone := e.humanWork("Carry me", 3), e.humanWork("Back to backlog", 2), e.humanWork("Canceled", 1)
	e.mustAdd(sp, done1, done2, carry, back, gone)
	e.mustStart(sp)
	late := e.humanWork("Late addition", 2)
	e.mustAdd(sp, late)
	e.setStatus(done1.ID, "done")
	e.setStatus(done2.ID, "done")
	e.setStatus(gone.ID, "canceled")
	e.setStatus(late.ID, "done")
	mustPatch(t, e.s, e.person, back, func(u *domain.Update) { u.ExecutorID = sptr(ag.Actor.ID); u.StoryPoints = iptr(0) }) // reassigned mid-sprint

	// Every unfinished issue needs a decision.
	if _, err := e.closeWith(sp, domain.Carryover{}, ""); codeOf(t, err) != "validation_failed" || e.sprintNow(sp).State != "active" {
		t.Fatalf("%v", err)
	}
	if _, err := e.closeWith(sp, domain.Carryover{Default: "next", NextSprintID: sp.ID}, ""); codeOf(t, err) != "validation_failed" {
		t.Fatalf("carrying into itself: %v", err)
	}
	e.clock.advance(5 * 24 * time.Hour)
	rep, err := e.closeWith(sp, domain.Carryover{Default: "backlog", Overrides: map[string]string{carry.ID: "next"}, NextSprintID: next.ID}, "Good sprint")
	if err != nil {
		t.Fatal(err)
	}
	cl := rep.Closing
	if rep.State != "closed" || rep.ClosedAt == nil || cl.Note != "Good sprint" || !cl.Early || cl.Late {
		t.Fatalf("%+v %+v", rep.Sprint, cl)
	}
	if cl.Committed.Issues != 5 || cl.Committed.HumanPoints != 11 {
		t.Fatalf("committed: %+v", cl.Committed)
	}
	if cl.Completed.Issues != 3 || cl.Completed.HumanPoints != 7 || cl.Completed.AgentIssues != 1 {
		t.Fatalf("completed (done at close, human points only): %+v", cl.Completed)
	}
	if cl.Carried != 1 || cl.Returned != 1 || cl.Canceled != 1 || len(cl.Items) != 6 {
		t.Fatalf("%+v", cl)
	}
	outcomes := map[string]string{}
	for _, it := range cl.Items {
		outcomes[it.IssueID] = it.Outcome
		if it.IssueID == late.ID && !it.AddedAfterStart {
			t.Fatal("the late addition is not marked")
		}
		if it.IssueID == back.ID && !it.Reassigned {
			t.Fatal("the reassignment is not marked")
		}
		if it.IssueID == carry.ID && (it.CarriedTo == nil || *it.CarriedTo != next.ID) {
			t.Fatalf("%+v", it)
		}
	}
	if outcomes[done1.ID] != "done" || outcomes[carry.ID] != "carried_over" || outcomes[back.ID] != "returned_to_backlog" || outcomes[gone.ID] != "canceled" || outcomes[late.ID] != "done" {
		t.Fatalf("%v", outcomes)
	}
	if len(cl.Added) != 1 || cl.Added[0].IssueID != late.ID || len(cl.Reassigned) != 1 || cl.Reassigned[0].IssueID != back.ID || len(cl.Estimates) != 1 || len(cl.Removed) != 0 {
		t.Fatalf("added=%d reassigned=%d estimates=%d", len(cl.Added), len(cl.Reassigned), len(cl.Estimates))
	}
	if rep.Committed == nil || rep.Committed.Totals.HumanPoints != 11 {
		t.Fatalf("%+v", rep.Committed)
	}
	// The next sprint holds the carried issue as planned scope, with a record of where it came from.
	nd := e.detailOf(next)
	if len(nd.Members) != 1 || nd.Members[0].IssueID != carry.ID || nd.Members[0].AddedAfterStart {
		t.Fatalf("%+v", nd.Members)
	}
	if n := e.count("SELECT count(*) FROM sprint_event WHERE sprint_id=? AND kind='carried_in'", next.ID); n != 1 {
		t.Fatalf("%d", n)
	}
	// The closed sprint kept what it was: every member row has its outcome, none is open, and the original adds are intact.
	if e.count("SELECT count(*) FROM sprint_member WHERE sprint_id=? AND removed_ms IS NULL", sp.ID) != 0 {
		t.Fatal("a closed sprint still has open members")
	}
	var carriedTo string
	e.db.QueryRow("SELECT carried_to FROM sprint_member WHERE sprint_id=? AND issue_id=?", sp.ID, carry.ID).Scan(&carriedTo)
	if carriedTo != next.ID {
		t.Fatalf("%q", carriedTo)
	}
	// The issues themselves are free: the backlog issue is in no sprint, the carried one is in the next.
	if e.count("SELECT count(*) FROM sprint_member WHERE issue_id=? AND removed_ms IS NULL", back.ID) != 0 {
		t.Fatal("returned work is still in a sprint")
	}
	// The same frozen summary comes back from the report, however often it is asked for.
	r2, err := e.s.SprintReport(bg, e.person, sp.ID)
	if err != nil || r2.Closing.Completed != cl.Completed || len(r2.Closing.Items) != len(cl.Items) {
		t.Fatalf("%v", err)
	}
	// The closed sprint's detail lists its members as they were at close.
	cd := e.detailOf(sp)
	if len(cd.Members) != 6 || cd.Totals.Issues != 6 {
		t.Fatalf("%d %+v", len(cd.Members), cd.Totals)
	}
	// Closing twice, or editing a closed sprint, is refused; so is carrying into a closed one.
	if _, err = e.closeWith(sp, domain.Carryover{}, ""); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateSprint(bg, e.person, domain.UpdateSprint{OperationID: op(), ID: sp.ID, ExpectedRevision: e.sprintNow(sp).Revision, Name: sptr("x")}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.addTo(sp, e.humanWork("Too late", 1)); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
}

func TestClosingAfterTheEndIsLateAndCarryingNeedsAPlannedSprint(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-20")
	closedOne := e.sprint("Old", "2027-03-01", "2027-03-07")
	e.mustAdd(sp, e.humanWork("Unfinished", 2))
	e.mustStart(sp)
	// A planned sprint is required; a canceled one is not.
	if _, err := e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: closedOne.ID, ExpectedRevision: 1, Reason: "dropped"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.closeWith(sp, domain.Carryover{Default: "next", NextSprintID: closedOne.ID}, ""); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err := e.closeWith(sp, domain.Carryover{Default: "next", NextSprintID: "nope"}, ""); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	e.clock.advance(10 * 24 * time.Hour)
	rep, err := e.closeWith(sp, domain.Carryover{Default: "backlog"}, "")
	if err != nil || !rep.Closing.Late || rep.Closing.Early {
		t.Fatalf("%+v %v", rep.Closing, err)
	}
	// A sprint with nothing unfinished needs no decision at all.
	s2 := e.sprint("S2", "2027-02-10", "2027-02-20")
	w := e.humanWork("Easy", 1)
	e.mustAdd(s2, w)
	e.mustStart(s2)
	e.setStatus(w.ID, "done")
	if _, err = e.closeWith(s2, domain.Carryover{}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestWorkAcceptedAfterTheCloseIsReportedSeparatelyAndNeverChangesTheClose(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	ag, sub, r, d := e.submittedFor(sp)
	_ = ag
	_ = r
	_ = d
	// An issue the sprint did not finish and that is later marked done with no review on record: its
	// acceptance time is unknown, and the report says so instead of guessing.
	manual := e.humanWork("Manual", 2)
	if _, err := e.s.AddToSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{manual.ID}}); err != nil {
		t.Fatal(err)
	}
	rep, err := e.closeWith(sp, domain.Carryover{Default: "backlog"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Closing.Completed.Issues != 0 || rep.Closing.Returned != 2 || len(rep.AcceptedAfterClose) != 0 || rep.AcceptedUnknown != 0 {
		t.Fatalf("%+v", rep)
	}
	before := rep.Closing
	// The agent's work is accepted after the sprint closed: the report says so, and the closing summary is unchanged.
	e.clock.advance(48 * time.Hour)
	if _, err = e.accept(sub, "fine"); err != nil {
		t.Fatal(err)
	}
	e.setStatus(manual.ID, "done")
	after, err := e.s.SprintReport(bg, e.person, sp.ID)
	if err != nil || len(after.AcceptedAfterClose) != 1 || after.AcceptedAfterClose[0].AcceptedAt == nil || after.AcceptedUnknown != 1 {
		t.Fatalf("%+v %v", after, err)
	}
	if after.Closing.Completed != before.Completed || after.Closing.Returned != before.Returned || len(after.Closing.Items) != len(before.Items) {
		t.Fatal("accepting work later rewrote the close")
	}
	for _, it := range after.Closing.Items {
		if it.Outcome != "returned_to_backlog" {
			t.Fatalf("%+v", it)
		}
	}
	// Only a closed sprint has a report.
	open := e.sprint("Open", "2027-04-01", "2027-04-07")
	if _, err = e.s.SprintReport(bg, e.person, open.ID); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
}

// submittedFor puts agent work in the sprint, starts it, and carries the work to a submission awaiting review.
func (e *claimEnv) submittedFor(sp domain.Sprint) (domain.Context, domain.SubmissionDetail, domain.ClaimResult, domain.AttemptDetail) {
	e.t.Helper()
	_, ag := e.newAgent("Worker", domain.ProfileInput{Harness: "claude-code", Model: "m"})
	i := e.ready("sprint work", "high", ag)
	e.mustAdd(sp, i)
	e.mustStart(sp)
	r := e.mustClaim(ag, i)
	d := e.startFor(ag, r)
	if _, err := e.s.FinishAttempt(bg, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"}); err != nil {
		e.t.Fatal(err)
	}
	sub, err := e.submitWith(ag, d.Attempt.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return ag, sub, r, d
}

func TestCancelingAPlannedSprintReleasesItsScopeAndKeepsTheRecord(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	a := e.humanWork("A", 2)
	e.mustAdd(sp, a)
	if _, err := e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 1}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a reason is required: %v", err)
	}
	if _, err := e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 9, Reason: "x"}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	c, err := e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: sp.ID, ExpectedRevision: 1, Reason: "plans changed"})
	if err != nil || c.State != "canceled" || c.CanceledAt == nil || c.CancelReason != "plans changed" {
		t.Fatalf("%+v %v", c, err)
	}
	var outcome string
	e.db.QueryRow("SELECT outcome FROM sprint_member WHERE sprint_id=?", sp.ID).Scan(&outcome)
	if outcome != "sprint_canceled" {
		t.Fatalf("%q", outcome)
	}
	// The issue is free again; the canceled sprint accepts nothing and cannot be revived.
	other := e.sprint("T", "2027-03-15", "2027-03-28")
	e.mustAdd(other, a)
	if _, err = e.addTo(sp, e.humanWork("B", 1)); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.start(sp); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.db.Exec("UPDATE sprint SET state='planned' WHERE id=?", sp.ID); err == nil {
		t.Fatal("a canceled sprint was revived")
	}
	// An active sprint is closed, not canceled.
	e.mustStart(other)
	if _, err = e.s.CancelSprint(bg, e.person, domain.SprintRef{OperationID: op(), ID: other.ID, ExpectedRevision: e.sprintNow(other).Revision, Reason: "x"}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
}

func TestHistoryIsAppendOnlyAndTheDatabaseKeepsTheRules(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	a := e.humanWork("A", 2)
	e.mustAdd(sp, a)
	e.mustStart(sp)
	for q, why := range map[string]string{
		"DELETE FROM sprint_event":                       "append-only",
		"UPDATE sprint_event SET kind='created'":         "append-only",
		"DELETE FROM sprint_snapshot":                    "never deleted",
		"UPDATE sprint_snapshot SET data='{}'":           "never changed",
		"DELETE FROM sprint":                             "never deleted",
		"DELETE FROM sprint_member":                      "never deleted",
		"UPDATE sprint_member SET points_at_add=99":      "only changes when the issue leaves",
		"UPDATE sprint_member SET added_while='planned'": "",
		"UPDATE sprint SET state='planned'":              "only moves forward",
		"UPDATE sprint SET created_ms=1":                 "never changed",
	} {
		if q == "UPDATE sprint_member SET added_while='planned'" {
			continue // identical value for this row: not a change
		}
		if _, err := e.db.Exec(q); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v (want %q)", q, err, why)
		}
	}
	// A member who left can never be changed again.
	if _, err := e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec("UPDATE sprint_member SET outcome='done' WHERE issue_id=?", a.ID); err == nil || !strings.Contains(err.Error(), "only changes when the issue leaves") {
		t.Fatalf("%v", err)
	}
	// An issue cannot be in two open sprints, and nothing can be added to a sprint that is not open.
	other := e.sprint("T", "2027-02-10", "2027-02-20")
	e.mustAdd(other, a)
	if _, err := e.db.Exec("INSERT INTO sprint_member(workspace_id,sprint_id,issue_id,added_ms,added_by,added_while,status_at_add) VALUES(?,?,?,?,?,?,?)", e.person.WorkspaceID, sp.ID, a.ID, 1, e.person.Actor.ID, "active", "ready"); err == nil {
		t.Fatal("an issue joined two open sprints")
	}
	e.closeWith(sp, domain.Carryover{Default: "backlog"}, "")
	if _, err := e.db.Exec("INSERT INTO sprint_member(workspace_id,sprint_id,issue_id,added_ms,added_by,added_while,status_at_add) VALUES(?,?,?,?,?,?,?)", e.person.WorkspaceID, sp.ID, e.humanWork("Z", 1).ID, 1, e.person.Actor.ID, "active", "ready"); err == nil || !strings.Contains(err.Error(), "planned or active") {
		t.Fatalf("%v", err)
	}
	if _, err := e.db.Exec("UPDATE sprint SET goal='x' WHERE id=?", sp.ID); err == nil || !strings.Contains(err.Error(), "never changed") {
		t.Fatalf("%v", err)
	}
}

func TestListingFiltersOrdersAndSearchFindsSprintWork(t *testing.T) {
	e := newClaimEnv(t)
	a := e.sprint("Alpha", "2027-01-18", "2027-01-31")
	b := e.sprint("Beta", "2027-02-01", "2027-02-14")
	c := e.sprint("Gamma", "2027-02-15", "2027-02-28")
	w1, w2, w3 := e.humanWork("W1", 1), e.humanWork("W2", 2), e.humanWork("W3", 3)
	e.mustAdd(a, w1, w2)
	e.mustAdd(b, w3)
	e.mustStart(a)
	names := func(state string) []string {
		l, err := e.s.ListSprints(bg, e.person, domain.SprintQuery{State: state})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range l {
			out = append(out, s.Name)
		}
		return out
	}
	if got := strings.Join(names(""), ","); got != "Gamma,Beta,Alpha" {
		t.Fatalf("newest first: %s", got)
	}
	if got := strings.Join(names("active"), ","); got != "Alpha" {
		t.Fatalf("%s", got)
	}
	if got := strings.Join(names("planned"), ","); got != "Gamma,Beta" {
		t.Fatalf("%s", got)
	}
	if _, err := e.s.ListSprints(bg, e.person, domain.SprintQuery{State: "done"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	l, _ := e.s.ListSprints(bg, e.person, domain.SprintQuery{State: "active"})
	if l[0].Totals.HumanPoints != 3 || l[0].Totals.Issues != 2 {
		t.Fatalf("%+v", l[0].Totals)
	}
	titles := func(q domain.Query) []string {
		r, err := e.s.Search(bg, e.person, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range r.Issues {
			out = append(out, i.Title)
		}
		return out
	}
	if got := titles(domain.Query{SprintID: a.ID, Limit: 10, Sort: "rank"}); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// Taken out of a sprint, an issue no longer matches it; one that finished with it still does.
	if _, err := e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: a.ID, IssueIDs: []string{w2.ID}}); err != nil {
		t.Fatal(err)
	}
	if got := titles(domain.Query{SprintID: a.ID, Limit: 10}); len(got) != 1 || got[0] != "W1" {
		t.Fatalf("%v", got)
	}
	e.setStatus(w1.ID, "done")
	if _, err := e.closeWith(a, domain.Carryover{}, ""); err != nil {
		t.Fatal(err)
	}
	if got := titles(domain.Query{SprintID: a.ID, Limit: 10}); len(got) != 1 || got[0] != "W1" {
		t.Fatalf("a closed sprint still finds what it finished: %v", got)
	}
	if got := titles(domain.Query{SprintID: "nope", Limit: 10}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	// History is newest first and says who did what.
	ev, err := e.s.SprintEvents(bg, e.person, a.ID)
	if err != nil || ev[0].Kind != "closed" || ev[len(ev)-1].Kind != "created" || ev[0].ActorID != e.person.Actor.ID {
		t.Fatalf("%+v %v", ev, err)
	}
	if _, err = e.s.SprintEvents(bg, e.person, "nope"); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	_ = c
}

func TestCarryingIntoAFullSprintIsRefusedAndNothingChanges(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	next := e.sprint("T", "2027-02-01", "2027-02-14")
	w := e.humanWork("Unfinished", 2)
	e.mustAdd(sp, w)
	e.mustStart(sp)
	var filler []domain.Issue
	for n := 0; n < domain.MaxSprintMembers; n++ {
		filler = append(filler, newIssue(t, e.s, e.person, "Filler item "+itoa(n)+" for the next sprint"))
	}
	if _, err := e.addTo(next, filler...); err != nil {
		t.Fatal(err)
	}
	if _, err := e.closeWith(sp, domain.Carryover{Default: "next", NextSprintID: next.ID}, ""); codeOf(t, err) != "limit_reached" {
		t.Fatalf("%v", err)
	}
	if e.sprintNow(sp).State != "active" || e.count("SELECT count(*) FROM sprint_member WHERE sprint_id=? AND removed_ms IS NULL", sp.ID) != 1 {
		t.Fatal("a refused close changed the sprint")
	}
	// One fewer in the next sprint, and it fits.
	if _, err := e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: next.ID, IssueIDs: []string{filler[0].ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.closeWith(sp, domain.Carryover{Default: "next", NextSprintID: next.ID}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestWorkAcceptedBeforeTheCloseAndThenReopenedIsNotReportedAsAcceptedAfter(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-01-18", "2027-01-31")
	_, sub, r, _ := e.submittedFor(sp)
	if _, err := e.accept(sub, "ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ReopenWork(bg, e.person, domain.ReopenWork{OperationID: op(), IssueID: r.Issue.ID, Reason: "regressed"}); err != nil {
		t.Fatal(err)
	}
	e.clock.advance(time.Hour)
	if _, err := e.closeWith(sp, domain.Carryover{Default: "backlog"}, ""); err != nil {
		t.Fatal(err)
	}
	// It is marked done later by some route that leaves no new review. Its last acceptance was before the close.
	e.setStatus(r.Issue.ID, "done")
	rep, err := e.s.SprintReport(bg, e.person, sp.ID)
	if err != nil || len(rep.AcceptedAfterClose) != 0 || rep.AcceptedUnknown != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestUnscheduledFindsWhatCanStillBePlanned(t *testing.T) {
	e := newClaimEnv(t)
	sp := e.sprint("S", "2027-03-01", "2027-03-14")
	in, free, carried := e.humanWork("In the sprint", 2), e.humanWork("Free", 1), e.humanWork("Was in a closed sprint", 3)
	e.mustAdd(sp, in)
	old := e.sprint("Old", "2027-01-18", "2027-01-31")
	e.mustAdd(old, carried)
	e.mustStart(old)
	if _, err := e.closeWith(old, domain.Carryover{Default: "backlog"}, ""); err != nil {
		t.Fatal(err)
	}
	r, err := e.s.Search(bg, e.person, domain.Query{Unscheduled: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, i := range r.Issues {
		got[i.ID] = true
	}
	if got[in.ID] || !got[free.ID] || !got[carried.ID] {
		t.Fatalf("in a sprint: %v, free: %v, returned from a closed sprint: %v", got[in.ID], got[free.ID], got[carried.ID])
	}
	// It combines with the other filters.
	r, _ = e.s.Search(bg, e.person, domain.Query{Unscheduled: true, Status: "ready", Limit: 50})
	if len(r.Issues) != 0 {
		t.Fatalf("%d", len(r.Issues))
	}
}
