package app

import (
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) ofKind(who domain.Context, kind string) []domain.InboxItem {
	e.t.Helper()
	return e.inbox(who, domain.InboxQuery{State: "all", Kind: kind, Limit: 100}).Items
}

func (e *claimEnv) setHealth(p domain.Project, rev int64, h, note string) domain.Project {
	e.t.Helper()
	in := domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: rev, Health: &h}
	if note != "" {
		in.HealthNote = &note
	}
	out, err := e.s.UpdateProject(bg, e.person, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestAProjectsHealthChangeReachesTheOtherPeopleWithTheNoteAndNeverTheOneWhoMadeIt(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	p := e.project("Launch")
	p1 := e.setHealth(p, 1, "at_risk", "waiting on the signing key")
	got := e.ofKind(other, domain.InboxProjectHealth)
	if len(got) != 1 {
		t.Fatalf("%d notices", len(got))
	}
	it := got[0]
	if it.SubjectKind != "project" || it.SubjectID != p.ID || it.IssueID != "" || it.ByID != e.person.Actor.ID || it.Context != nil ||
		!strings.Contains(it.Summary, "set the health of Launch to at risk") || it.Detail["note"] != "waiting on the signing key" || it.Detail["to"] != "at_risk" || it.Detail["projectName"] != "Launch" {
		t.Fatalf("%+v", it)
	}
	if n := len(e.ofKind(e.person, domain.InboxProjectHealth)); n != 0 {
		t.Fatalf("the person who made the change was told: %d", n)
	}
	// Saying the same thing again is not news.
	e.setHealth(p1, 2, "at_risk", "waiting on the signing key")
	if n := len(e.ofKind(other, domain.InboxProjectHealth)); n != 1 {
		t.Fatalf("a repeat made a notice: %d", n)
	}
	// A new note, a new value and a clearing are each news.
	p2 := e.setHealth(p1, 2, "at_risk", "key arrived, testing")
	p3 := e.setHealth(p2, 3, "off_track", "")
	e.setHealth(p3, 4, "none", "")
	got = e.ofKind(other, domain.InboxProjectHealth)
	if len(got) != 4 || !strings.Contains(got[0].Summary, "cleared the health of Launch (it was off track)") || got[0].Detail["to"] != "" || got[0].Detail["from"] != "off_track" {
		t.Fatalf("%d %+v", len(got), got[0])
	}
}

func TestProjectNoticesGoToTheOwnerAlone_AndToEveryoneWhenTheOwnerIsTheActorOrThereIsNone(t *testing.T) {
	e := newClaimEnv(t)
	robin, sam := e.anotherPerson("Robin"), e.anotherPerson("Sam")
	p := e.project("Owned")
	owned, err := e.s.UpdateProject(bg, e.person, domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: 1, OwnerID: sptr(robin.Actor.ID)})
	if err != nil {
		t.Fatal(err)
	}
	e.setHealth(owned, 2, "at_risk", "")
	if len(e.ofKind(robin, domain.InboxProjectHealth)) != 1 || len(e.ofKind(sam, domain.InboxProjectHealth)) != 0 {
		t.Fatal("only the owner should hear")
	}
	// The owner changes it: nobody is told of their own action, and the owner is not "everyone else" either,
	// so the rest of the people hear.
	h := "on_track"
	if _, err = e.s.UpdateProject(bg, robin, domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: 3, Health: &h}); err != nil {
		t.Fatal(err)
	}
	if len(e.ofKind(robin, domain.InboxProjectHealth)) != 1 || len(e.ofKind(sam, domain.InboxProjectHealth)) != 1 || len(e.ofKind(e.person, domain.InboxProjectHealth)) != 1 {
		t.Fatalf("robin %d sam %d first %d", len(e.ofKind(robin, domain.InboxProjectHealth)), len(e.ofKind(sam, domain.InboxProjectHealth)), len(e.ofKind(e.person, domain.InboxProjectHealth)))
	}
	// A deactivated owner is not notified; the others are.
	if _, err = e.db.Exec("UPDATE actor SET active=0 WHERE id=?", robin.Actor.ID); err != nil {
		t.Fatal(err)
	}
	e.setHealth(p, 4, "off_track", "")
	// (A deactivated person cannot read the inbox, so count their notices directly: none were added.)
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='project_health' AND recipient_id='" + robin.Actor.ID + "'"); n != 1 || len(e.ofKind(sam, domain.InboxProjectHealth)) != 2 {
		t.Fatalf("robin %d sam %d", n, len(e.ofKind(sam, domain.InboxProjectHealth)))
	}
}

func TestAPersonCanTurnProjectAndSprintNoticesOffAndNothingElseChanges(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	for _, k := range []string{domain.InboxProjectHealth, domain.InboxMilestoneState, domain.InboxSprintStarted, domain.InboxSprintClosed} {
		if _, err := e.s.SetInboxPreference(bg, other, domain.SetInboxPreference{Kind: k, Enabled: false}); err != nil {
			t.Fatal(err)
		}
	}
	p := e.project("Quiet")
	p = e.setHealth(p, 1, "at_risk", "")
	m := e.milestone(p, "Beta")
	if _, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 1, State: "reached"}); err != nil {
		t.Fatal(err)
	}
	sp := e.sprint("S1", "2027-01-15", "2027-01-29")
	e.mustAdd(sp, e.humanWork("Do", 2))
	e.mustStart(sp)
	if n := len(e.inbox(other, domain.InboxQuery{State: "all", Limit: 100}).Items); n != 0 {
		t.Fatalf("%d notices arrived after they were turned off", n)
	}
	if d := e.detail(p); d.Health != "at_risk" || d.Milestones[0].State != "reached" {
		t.Fatalf("turning a notice off changed the work: %+v", d)
	}
}

func TestMilestoneOutcomesAreNoticedOnceEach(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	p := e.project("Release")
	m := e.milestone(p, "Beta")
	set := func(rev int64, state, note string) {
		t.Helper()
		if _, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: rev, State: state, Note: note}); err != nil {
			t.Fatal(err)
		}
	}
	set(1, "reached", "")
	set(2, "open", "")
	set(3, "dropped", "cut from scope")
	got := e.ofKind(other, domain.InboxMilestoneState)
	if len(got) != 3 || got[0].SubjectKind != "milestone" || got[0].SubjectID != m.ID || got[0].IssueID != "" ||
		!strings.Contains(got[0].Summary, "dropped the milestone Beta in Release") || got[0].Detail["note"] != "cut from scope" || got[0].Detail["projectId"] != p.ID ||
		!strings.Contains(got[1].Summary, "reopened the milestone Beta") || !strings.Contains(got[2].Summary, "marked the milestone Beta reached") {
		t.Fatalf("%+v", got)
	}
	if len(e.ofKind(e.person, domain.InboxMilestoneState)) != 0 {
		t.Fatal("the person who closed it was told")
	}
	// A refused change leaves no notice.
	if _, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 4, State: "dropped"}); err == nil {
		t.Fatal("already dropped")
	}
	if n := len(e.ofKind(other, domain.InboxMilestoneState)); n != 3 {
		t.Fatalf("%d", n)
	}
}

func TestStartingAndClosingASprintTellsTheOtherPeopleNotAgentsNotTheActor(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	sp := e.sprint("Sprint 1", "2027-01-15", "2027-01-29")
	e.mustAdd(sp, e.humanWork("One", 3), e.humanWork("Two", 2), e.agentWork("Three", e.a1))
	e.mustStart(sp)
	got := e.ofKind(other, domain.InboxSprintStarted)
	if len(got) != 1 || got[0].SubjectKind != "sprint" || got[0].SubjectID != sp.ID || got[0].IssueID != "" || got[0].ByID != e.person.Actor.ID ||
		!strings.Contains(got[0].Summary, "started the sprint Sprint 1 with 3 issues") || got[0].Detail["humanPoints"] != float64(5) || got[0].Detail["agentIssues"] != float64(1) {
		t.Fatalf("%+v", got)
	}
	if len(e.ofKind(e.person, domain.InboxSprintStarted)) != 0 || len(e.inbox(e.a1, domain.InboxQuery{State: "all", Limit: 100}).Items) != 1 { // the agent's only notice is its assignment
		t.Fatalf("agent kinds: %v", e.kinds(e.a1))
	}
	e.setStatus(e.detailOf(sp).Members[0].IssueID, "done")
	rep, err := e.closeWith(sp, domain.Carryover{Default: "backlog"}, "wrapped up")
	if err != nil {
		t.Fatal(err)
	}
	closed := e.ofKind(other, domain.InboxSprintClosed)
	if len(closed) != 1 || !strings.Contains(closed[0].Summary, "closed the sprint Sprint 1: 1 of 3 issues done, 2 unfinished") || closed[0].Detail["done"] != float64(1) || closed[0].Detail["returned"] != float64(2) || closed[0].SubjectID != rep.Sprint.ID {
		t.Fatalf("%+v", closed)
	}
	for _, k := range e.kinds(e.a1) {
		if k == domain.InboxSprintStarted || k == domain.InboxSprintClosed {
			t.Fatalf("an agent was sent %s", k)
		}
	}
	// A sprint that cannot start leaves no notice.
	empty := e.sprint("Empty", "2027-02-01", "2027-02-14")
	if _, err = e.start(empty); err == nil {
		t.Fatal("an empty sprint started")
	}
	if n := len(e.ofKind(other, domain.InboxSprintStarted)); n != 1 {
		t.Fatalf("%d", n)
	}
}

func TestANoticeAboutAnIssueShowsWhereTheIssueSitsNow(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	p := e.project("Launch")
	m := e.milestone(p, "Beta")
	i := e.humanWork("Pointed work", 3)
	i, err := e.link(i, &p.ID, &m.ID)
	if err != nil {
		t.Fatal(err)
	}
	loose := newIssue(t, e.s, e.person, "No home")
	// Assign both to Robin: each leaves one assignment notice.
	for _, x := range []domain.Issue{i, loose} {
		mustPatch(t, e.s, e.person, x, func(u *domain.Update) { u.OwnerID = sptr(other.Actor.ID) })
	}
	items := e.ofKind(other, domain.InboxAssigned)
	if len(items) != 2 {
		t.Fatalf("%d", len(items))
	}
	byKey := map[string]domain.InboxItem{}
	for _, it := range items {
		byKey[it.IssueKey] = it
	}
	if c := byKey[i.Identifier].Context; c == nil || c.Project == nil || c.Project.Name != "Launch" || c.Milestone == nil || c.Milestone.Name != "Beta" || c.Milestone.State != "open" || c.Sprint != nil {
		t.Fatalf("%+v", byKey[i.Identifier].Context)
	}
	if byKey[loose.Identifier].Context != nil {
		t.Fatalf("an issue in nothing has a context: %+v", byKey[loose.Identifier].Context)
	}
	// Planning puts it in a sprint; starting it keeps it there. A sprint that is closed no longer counts.
	sp := e.sprint("Sprint 1", "2027-01-15", "2027-01-29")
	e.mustAdd(sp, i)
	c := e.ofKind(other, domain.InboxAssigned)
	for _, it := range c {
		if it.IssueKey == i.Identifier && (it.Context == nil || it.Context.Sprint == nil || it.Context.Sprint.Name != "Sprint 1" || it.Context.Sprint.State != "planned") {
			t.Fatalf("%+v", it.Context)
		}
	}
	// Taking it back out of a sprint that has not started removes the sprint from what is shown.
	if _, err = e.s.RemoveFromSprint(bg, e.person, domain.SprintScope{OperationID: op(), SprintID: sp.ID, IssueIDs: []string{i.ID}}); err != nil {
		t.Fatal(err)
	}
	for _, it := range e.ofKind(other, domain.InboxAssigned) {
		if it.IssueKey == i.Identifier && it.Context.Sprint != nil {
			t.Fatalf("a removed issue still shows the sprint: %+v", it.Context.Sprint)
		}
	}
	e.mustAdd(sp, i)
	e.mustStart(sp)
	for _, it := range e.ofKind(other, domain.InboxAssigned) {
		if it.IssueKey == i.Identifier && it.Context.Sprint.State != "active" {
			t.Fatalf("%+v", it.Context.Sprint)
		}
	}
	if _, err = e.closeWith(sp, domain.Carryover{Default: "backlog"}, ""); err != nil {
		t.Fatal(err)
	}
	for _, it := range e.ofKind(other, domain.InboxAssigned) {
		if it.IssueKey == i.Identifier && it.Context.Sprint != nil {
			t.Fatalf("a closed sprint is still shown: %+v", it.Context.Sprint)
		}
	}
	// Reclassifying the milestone and archiving the project are shown as they are now.
	if _, err = e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 1, State: "reached"}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: e.detail(p).Revision}); err != nil {
		t.Fatal(err)
	}
	for _, it := range e.ofKind(other, domain.InboxAssigned) {
		if it.IssueKey == i.Identifier && (it.Context.Milestone.State != "reached" || it.Context.Project.State != "archived") {
			t.Fatalf("%+v %+v", it.Context.Project, it.Context.Milestone)
		}
	}
}

func TestContextIsOnlyReadOnByTheRecipientsOwnList(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	p := e.project("Private plan")
	i, err := e.link(e.humanWork("Work", 1), &p.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.OwnerID = sptr(other.Actor.ID) })
	if n := len(e.inbox(e.person, domain.InboxQuery{State: "all", Limit: 100}).Items); n != 0 {
		t.Fatalf("the actor's inbox holds %d", n)
	}
	items := e.ofKind(other, domain.InboxAssigned)
	if len(items) != 1 || items[0].Context == nil || items[0].Context.Project.Name != "Private plan" {
		t.Fatalf("%+v", items)
	}
}

func TestRetryingAChangeNeverNotifiesTwice(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	p := e.project("Retry")
	h, id := "off_track", op()
	for n := 0; n < 3; n++ {
		if _, err := e.s.UpdateProject(bg, e.person, domain.UpdateProject{OperationID: id, ID: p.ID, ExpectedRevision: 1, Health: &h}); err != nil {
			t.Fatal(err)
		}
	}
	m := e.milestone(p, "Beta")
	mop := op()
	for n := 0; n < 3; n++ {
		if _, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: mop, ID: m.ID, ExpectedRevision: 1, State: "reached"}); err != nil {
			t.Fatal(err)
		}
	}
	sp := e.sprint("S", "2027-01-15", "2027-01-29")
	e.mustAdd(sp, e.humanWork("Do", 1))
	rev := e.sprintNow(sp).Revision
	sop := op()
	for n := 0; n < 3; n++ {
		if _, err := e.s.StartSprint(bg, e.person, domain.SprintRef{OperationID: sop, ID: sp.ID, ExpectedRevision: rev}); err != nil {
			t.Fatal(err)
		}
	}
	rev = e.sprintNow(sp).Revision
	cop := op()
	for n := 0; n < 3; n++ {
		if _, err := e.s.CloseSprint(bg, e.person, domain.CloseSprint{OperationID: cop, ID: sp.ID, ExpectedRevision: rev, Carryover: domain.Carryover{Default: "backlog"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{domain.InboxProjectHealth, domain.InboxMilestoneState, domain.InboxSprintStarted, domain.InboxSprintClosed} {
		if n := len(e.ofKind(other, k)); n != 1 {
			t.Fatalf("%s: %d notices after retries", k, n)
		}
	}
}
