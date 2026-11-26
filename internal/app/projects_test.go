package app

import (
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) project(name string) domain.Project {
	e.t.Helper()
	p, err := e.s.CreateProject(bg, e.person, domain.CreateProject{OperationID: op(), Name: name, Objective: "Ship it"})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *claimEnv) milestone(p domain.Project, name string) domain.Milestone {
	e.t.Helper()
	m, err := e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: name})
	if err != nil {
		e.t.Fatal(err)
	}
	return m
}

func (e *claimEnv) detail(p domain.Project) domain.ProjectDetail {
	e.t.Helper()
	d, err := e.s.GetProject(bg, e.person, p.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *claimEnv) link(i domain.Issue, project, milestone *string) (domain.Issue, error) {
	return patch(e.t, e.s, e.person, i, func(u *domain.Update) { u.ProjectID, u.MilestoneID = project, milestone })
}

func (e *claimEnv) setStatus(id, status string) {
	e.t.Helper()
	if _, err := e.db.Exec("UPDATE issue SET status=? WHERE id=?", status, id); err != nil {
		e.t.Fatal(err)
	}
}

func TestCreatingAProjectKeepsWhatWasSaid(t *testing.T) {
	e := newClaimEnv(t)
	in := domain.CreateProject{OperationID: op(), Name: "  Notebook v1 ", Objective: "A usable notebook\nfor two people", OwnerID: e.person.Actor.ID, TargetDate: "2027-06-30",
		Repositories: []string{"github.com/acme/app", "GITHUB.com/acme/APP"}, Cover: &domain.Cover{Sticker: "compass", Tone: "sage"}}
	p, err := e.s.CreateProject(bg, e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Notebook v1" || !strings.Contains(p.Objective, "\n") || p.OwnerID == nil || *p.OwnerID != e.person.Actor.ID || p.TargetDate == nil || *p.TargetDate != "2027-06-30" ||
		len(p.Repositories) != 1 || p.Cover != (domain.Cover{Sticker: "compass", Tone: "sage"}) || p.Revision != 1 || p.Health != "" || p.HealthAt != nil || p.ArchivedAt != nil {
		t.Fatalf("%+v", p)
	}
	// It persists and reads back the same.
	if d := e.detail(p); d.Name != p.Name || d.Cover != p.Cover || d.Progress.Issues != 0 || len(d.Milestones) != 0 {
		t.Fatalf("%+v", d)
	}
	// A retry is the same project; the same ID with different input is refused.
	again, err := e.s.CreateProject(bg, e.person, in)
	if err != nil || again.ID != p.ID || e.count("SELECT count(*) FROM project") != 1 {
		t.Fatalf("%v", err)
	}
	in.Objective = "different"
	if _, err = e.s.CreateProject(bg, e.person, in); codeOf(t, err) != "operation_conflict" {
		t.Fatalf("%v", err)
	}
	// Names are unique among open projects, ignoring case.
	if _, err = e.s.CreateProject(bg, e.person, domain.CreateProject{OperationID: op(), Name: "NOTEBOOK V1"}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	// Bad input names the field.
	for field, bad := range map[string]domain.CreateProject{
		"name": {Name: ""}, "targetDate": {Name: "x", TargetDate: "2027-02-30"}, "repositories": {Name: "x", Repositories: []string{"has space"}},
		"cover": {Name: "x", Cover: &domain.Cover{Sticker: "rocket"}}, "ownerId": {Name: "x", OwnerID: "no-such-actor"},
	} {
		bad.OperationID = op()
		_, err := e.s.CreateProject(bg, e.person, bad)
		var de *domain.Error
		if !asErr(err, &de) || de.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	// An agent as owner is refused: a project is owned by a person.
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	if _, err = e.s.CreateProject(bg, e.person, domain.CreateProject{OperationID: op(), Name: "Agent owned", OwnerID: ag.Actor.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
}

func asErr(err error, target **domain.Error) bool {
	de, ok := err.(*domain.Error)
	if ok {
		*target = de
	}
	return ok
}

func TestOnlyAPersonDefinesProjectsAndMilestones(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	p := e.project("Real one")
	m := e.milestone(p, "M1")
	for name, err := range map[string]error{
		"create": func() error {
			_, err := e.s.CreateProject(bg, ag, domain.CreateProject{OperationID: op(), Name: "x"})
			return err
		}(),
		"update": func() error {
			_, err := e.s.UpdateProject(bg, ag, domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: 1, Name: sptr("y")})
			return err
		}(),
		"archive": func() error {
			_, err := e.s.ArchiveProject(bg, ag, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 1})
			return err
		}(),
		"restore": func() error {
			_, err := e.s.RestoreProject(bg, ag, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 1})
			return err
		}(),
		"milestone": func() error {
			_, err := e.s.CreateMilestone(bg, ag, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: "x"})
			return err
		}(),
		"mupdate": func() error {
			_, err := e.s.UpdateMilestone(bg, ag, domain.UpdateMilestone{OperationID: op(), ID: m.ID, ExpectedRevision: 1, Name: sptr("x")})
			return err
		}(),
		"mstate": func() error {
			_, err := e.s.SetMilestoneState(bg, ag, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 1, State: "reached"})
			return err
		}(),
	} {
		if codeOf(t, err) != "permission_denied" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An agent reads them.
	if l, err := e.s.ListProjects(bg, ag, domain.ProjectQuery{}); err != nil || len(l) != 1 {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := e.s.GetProject(bg, ag, p.ID); err != nil {
		t.Fatal(err)
	}
	if ev, err := e.s.ProjectEvents(bg, ag, p.ID); err != nil || len(ev) == 0 {
		t.Fatalf("%v %v", ev, err)
	}
}

func TestUpdatingAProjectIsRevisionCheckedAndRecordsWhatChanged(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Alpha")
	upd := func(rev int64, f func(*domain.UpdateProject)) (domain.Project, error) {
		in := domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: rev}
		f(&in)
		return e.s.UpdateProject(bg, e.person, in)
	}
	p2, err := upd(1, func(u *domain.UpdateProject) {
		u.Name, u.TargetDate, u.OwnerID = sptr("Alpha two"), sptr("2027-09-01"), sptr(e.person.Actor.ID)
		u.Cover = &domain.Cover{Sticker: "flag", Tone: "sky"}
		u.Repositories = &[]string{"github.com/acme/a"}
	})
	if err != nil || p2.Revision != 2 || p2.Name != "Alpha two" || *p2.TargetDate != "2027-09-01" || p2.Cover.Sticker != "flag" {
		t.Fatalf("%+v %v", p2, err)
	}
	if _, err = upd(1, func(u *domain.UpdateProject) { u.Name = sptr("stale") }); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	// Clearing.
	p3, err := upd(2, func(u *domain.UpdateProject) { u.TargetDate, u.OwnerID = sptr(""), sptr("") })
	if err != nil || p3.TargetDate != nil || p3.OwnerID != nil || p3.Revision != 3 {
		t.Fatalf("%+v %v", p3, err)
	}
	// Nothing to change is not a new revision and writes no history.
	events := e.count("SELECT count(*) FROM project_event")
	p4, err := upd(3, func(u *domain.UpdateProject) { u.Name = sptr("Alpha two") })
	if err != nil || p4.Revision != 3 || e.count("SELECT count(*) FROM project_event") != events {
		t.Fatalf("%+v %v", p4, err)
	}
	// The history says what changed from and to, and who did it.
	ev, _ := e.s.ProjectEvents(bg, e.person, p.ID)
	var upds []domain.ProjectEvent
	for _, x := range ev {
		if x.Kind == "updated" {
			upds = append(upds, x)
		}
	}
	if len(upds) != 2 || ev[len(ev)-1].Kind != "created" || ev[0].ID < ev[len(ev)-1].ID {
		t.Fatalf("%+v", ev)
	}
	first := upds[1].Detail["changes"].(map[string]any)
	name := first["name"].(map[string]any)
	if name["from"] != "Alpha" || name["to"] != "Alpha two" || upds[1].ActorID != e.person.Actor.ID {
		t.Fatalf("%v", first)
	}
	// An agent cannot be made owner.
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	if _, err = upd(3, func(u *domain.UpdateProject) { u.OwnerID = sptr(ag.Actor.ID) }); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	// A rename that collides is refused.
	e.project("Beta")
	if _, err = upd(3, func(u *domain.UpdateProject) { u.Name = sptr("beta") }); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
}

func TestHealthIsSetByAPersonAndShowsWhoAndWhen(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Health")
	set := func(rev int64, h, note string) (domain.Project, error) {
		in := domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: rev, Health: &h}
		if note != "" {
			in.HealthNote = &note
		}
		return e.s.UpdateProject(bg, e.person, in)
	}
	p1, err := set(1, "at_risk", "waiting on the signing key")
	if err != nil || p1.Health != "at_risk" || p1.HealthNote != "waiting on the signing key" || p1.HealthBy == nil || *p1.HealthBy != e.person.Actor.ID || p1.HealthAt == nil || p1.Revision != 2 {
		t.Fatalf("%+v %v", p1, err)
	}
	first := *p1.HealthAt
	e.clock.advance(3_600_000_000_000)
	// Saying the same thing again is not news: the date it was first said stays.
	p2, err := set(2, "at_risk", "waiting on the signing key")
	if err != nil || p2.Revision != 2 || *p2.HealthAt != first {
		t.Fatalf("%+v %v", p2, err)
	}
	// A new note on the same health is a change.
	p3, err := set(2, "at_risk", "key arrived, testing")
	if err != nil || p3.Revision != 3 || *p3.HealthAt == first {
		t.Fatalf("%+v %v", p3, err)
	}
	p4, err := set(3, "none", "a note that has nothing to explain")
	if err != nil || p4.Health != "" || p4.HealthBy != nil || p4.HealthAt != nil || p4.HealthNote != "" {
		t.Fatalf("%+v %v", p4, err)
	}
	if _, err = set(4, "green", ""); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	note := "orphan note"
	if _, err = e.s.UpdateProject(bg, e.person, domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: 4, HealthNote: &note}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if n := e.count("SELECT count(*) FROM project_event WHERE kind='health_set'"); n != 3 {
		t.Fatalf("%d health events", n)
	}
	// Nothing derives a health: with no issues at all it stays unset after anything else happens.
	other := e.project("Quiet")
	if e.detail(other).Health != "" {
		t.Fatal("a health appeared by itself")
	}
}

func TestIssuesLinkToAProjectAndItsMilestoneAndTheDatabaseKeepsThemConsistent(t *testing.T) {
	e := newClaimEnv(t)
	a, b := e.project("A"), e.project("B")
	ma, mb := e.milestone(a, "A1"), e.milestone(b, "B1")
	i := newIssue(t, e.s, e.person, "Linked work")
	i, err := e.link(i, &a.ID, &ma.ID)
	if err != nil || i.ProjectID == nil || *i.ProjectID != a.ID || *i.MilestoneID != ma.ID {
		t.Fatalf("%+v %v", i, err)
	}
	if got, _ := e.s.Get(bg, e.person, i.ID); got.ProjectID == nil || *got.ProjectID != a.ID || got.Revision != i.Revision {
		t.Fatalf("not persisted: %+v", got)
	}
	// A milestone of another project is refused, naming the field.
	_, err = e.link(i, nil, &mb.ID)
	var de *domain.Error
	if !asErr(err, &de) || de.Field != "milestoneId" {
		t.Fatalf("%v", err)
	}
	// A milestone with no project is refused.
	free := newIssue(t, e.s, e.person, "Free work")
	if _, err = e.link(free, nil, &ma.ID); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	// Moving to another project drops the old milestone: it belonged to the old project.
	i, err = e.link(i, &b.ID, nil)
	if err != nil || *i.ProjectID != b.ID || i.MilestoneID != nil {
		t.Fatalf("%+v %v", i, err)
	}
	// ...unless a milestone of the new project is named in the same edit.
	i, err = e.link(i, &a.ID, &ma.ID)
	if err != nil || *i.MilestoneID != ma.ID {
		t.Fatalf("%+v %v", i, err)
	}
	i, err = e.link(i, &b.ID, &mb.ID)
	if err != nil || *i.ProjectID != b.ID || *i.MilestoneID != mb.ID {
		t.Fatalf("%+v %v", i, err)
	}
	// Clearing the project clears the milestone.
	empty := ""
	i, err = e.link(i, &empty, nil)
	if err != nil || i.ProjectID != nil || i.MilestoneID != nil {
		t.Fatalf("%+v %v", i, err)
	}
	// Unknown ids are refused with the field named.
	bogus := "no-such-project"
	if _, err = e.link(i, &bogus, nil); !asErr(err, &de) || de.Code != "not_found" || de.Field != "projectId" {
		t.Fatalf("%v", err)
	}
	// The database refuses a mismatch whatever wrote it.
	if _, err = e.db.Exec("UPDATE issue SET project_id=?, milestone_id=? WHERE id=?", a.ID, mb.ID, i.ID); err == nil {
		t.Fatal("the database accepted a milestone from another project")
	}
	if _, err = e.db.Exec("UPDATE issue SET project_id=NULL, milestone_id=? WHERE id=?", ma.ID, i.ID); err == nil {
		t.Fatal("the database accepted a milestone without a project")
	}
	// The change is a normal revision, visible in the feed and its history.
	feed, _ := e.s.Changes(bg, e.person, 0)
	if len(feed) == 0 || feed[len(feed)-1].IssueID != i.ID {
		t.Fatal("not in the change feed")
	}
	if n := e.count("SELECT count(*) FROM history WHERE issue_id=? AND snapshot LIKE '%\"projectId\":\"'||?||'\"%'", i.ID, a.ID); n == 0 {
		t.Fatal("the link is not in the issue's history")
	}
}

func TestAnAgentMayLinkWorkButNotDefineProjects(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	p := e.project("Planned")
	m := e.milestone(p, "First")
	f := e.mustFile(ag, domain.File{OperationID: op(), Title: "Found while working", ProjectID: p.ID, MilestoneID: m.ID})
	if f.Issue.ProjectID == nil || *f.Issue.ProjectID != p.ID || f.Issue.MilestoneID == nil || *f.Issue.MilestoneID != m.ID {
		t.Fatalf("%+v", f.Issue)
	}
	if _, err := e.file(ag, domain.File{OperationID: op(), Title: "Bad milestone", MilestoneID: m.ID}); err == nil {
		t.Fatal("a milestone with no project was accepted")
	}
	// The filing failed as a whole: nothing was created.
	if e.count("SELECT count(*) FROM issue WHERE title='Bad milestone'") != 0 {
		t.Fatal("a refused filing left an issue behind")
	}
	// An agent changing a link through an update works and is attributed.
	other := e.project("Other")
	got, err := patch(t, e.s, ag, f.Issue, func(u *domain.Update) { u.ProjectID = &other.ID })
	if err != nil || *got.ProjectID != other.ID || got.MilestoneID != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSearchFindsWorkByProjectAndMilestone(t *testing.T) {
	e := newClaimEnv(t)
	a, b := e.project("A"), e.project("B")
	ma := e.milestone(a, "A1")
	i1, i2, i3 := newIssue(t, e.s, e.person, "One"), newIssue(t, e.s, e.person, "Two"), newIssue(t, e.s, e.person, "Three")
	e.link(i1, &a.ID, &ma.ID)
	e.link(i2, &a.ID, nil)
	e.link(i3, &b.ID, nil)
	ids := func(q domain.Query) []string {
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
	if got := ids(domain.Query{ProjectID: a.ID, Limit: 10, Sort: "rank"}); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	if got := ids(domain.Query{MilestoneID: ma.ID, Limit: 10}); len(got) != 1 || got[0] != "One" {
		t.Fatalf("%v", got)
	}
	if got := ids(domain.Query{ProjectID: b.ID, MilestoneID: ma.ID, Limit: 10}); len(got) != 0 {
		t.Fatalf("filters combine: %v", got)
	}
	if got := ids(domain.Query{ProjectID: "nope", Limit: 10}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestProgressCountsEachLeafOnceAndNeverTheContainerAbovePlusTheChildren(t *testing.T) {
	e := newClaimEnv(t)
	a, b := e.project("A"), e.project("B")
	m1, m2 := e.milestone(a, "M1"), e.milestone(a, "M2")
	epic := newIssue(t, e.s, e.person, "Epic")
	k1, k2, k3 := newIssue(t, e.s, e.person, "Kid1"), newIssue(t, e.s, e.person, "Kid2"), newIssue(t, e.s, e.person, "KidElsewhere")
	solo := newIssue(t, e.s, e.person, "Solo")
	gone := newIssue(t, e.s, e.person, "Canceled")
	kids := []*domain.Issue{&k1, &k2, &k3}
	for _, c := range kids {
		*c = mustPatch(t, e.s, e.person, *c, func(u *domain.Update) { u.ParentID = &epic.ID })
	}
	// Points on the epic must not be added on top of its children's.
	epic = mustPatch(t, e.s, e.person, epic, func(u *domain.Update) { u.StoryPoints = iptr(13); u.ProjectID = &a.ID })
	k1 = mustPatch(t, e.s, e.person, k1, func(u *domain.Update) { u.StoryPoints = iptr(3); u.ProjectID = &a.ID; u.MilestoneID = &m1.ID })
	k2 = mustPatch(t, e.s, e.person, k2, func(u *domain.Update) { u.StoryPoints = iptr(5); u.ProjectID = &a.ID; u.MilestoneID = &m2.ID })
	k3 = mustPatch(t, e.s, e.person, k3, func(u *domain.Update) { u.StoryPoints = iptr(8); u.ProjectID = &b.ID }) // a child in another project
	solo = mustPatch(t, e.s, e.person, solo, func(u *domain.Update) { u.ProjectID = &a.ID })
	gone = mustPatch(t, e.s, e.person, gone, func(u *domain.Update) { u.StoryPoints = iptr(21); u.ProjectID = &a.ID; u.MilestoneID = &m1.ID })
	e.setStatus(k1.ID, domain.StatusDone)
	e.setStatus(gone.ID, domain.StatusCanceled)

	d := e.detail(a)
	pr := d.Progress
	if pr.Issues != 3 || pr.Done != 1 || pr.Containers != 1 || pr.Canceled != 1 {
		t.Fatalf("A: %+v", pr)
	}
	if pr.PointsTotal != 8 || pr.PointsDone != 3 || pr.PointedIssues != 2 || pr.Unpointed != 1 {
		t.Fatalf("A points: %+v", pr)
	}
	// Each counted issue is in exactly one of: a milestone's progress, or the unplanned group.
	sum := d.Unplanned.Issues
	for _, m := range d.Milestones {
		sum += m.Progress.Issues
	}
	if sum != pr.Issues {
		t.Fatalf("milestones + unplanned = %d, project = %d: something was counted twice or dropped", sum, pr.Issues)
	}
	if d.Unplanned.Issues != 1 { // solo
		t.Fatalf("%+v", d.Unplanned)
	}
	var got1 domain.MilestoneView
	for _, m := range d.Milestones {
		if m.ID == m1.ID {
			got1 = m
		}
	}
	if got1.Progress.Issues != 1 || got1.Progress.Done != 1 || got1.Progress.Canceled != 1 { // k1 counted, the canceled one shown not counted
		t.Fatalf("M1: %+v", got1.Progress)
	}
	// B counts its own child; the epic in A does not reach into B.
	if bp := e.detail(b).Progress; bp.Issues != 1 || bp.Containers != 0 || bp.PointsTotal != 8 {
		t.Fatalf("B: %+v", bp)
	}
	// The list's headline is the same number, not a second computation that could differ.
	l, _ := e.s.ListProjects(bg, e.person, domain.ProjectQuery{})
	for _, s := range l {
		if s.ID == a.ID && (s.Progress.Issues != pr.Issues || s.Milestones != 2 || s.OpenMilestones != 2) {
			t.Fatalf("%+v", s)
		}
	}
	_ = k2
}

func TestArchivingKeepsEverythingAndStopsNewLinks(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Old")
	m := e.milestone(p, "Only")
	i := newIssue(t, e.s, e.person, "Linked")
	i, _ = e.link(i, &p.ID, &m.ID)
	events := e.count("SELECT count(*) FROM project_event")
	arch, err := e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: p.Revision})
	if err != nil || arch.ArchivedAt == nil || arch.ArchivedBy == nil || arch.Revision != 2 {
		t.Fatalf("%+v %v", arch, err)
	}
	// Still found, still counted, links intact.
	if l, _ := e.s.ListProjects(bg, e.person, domain.ProjectQuery{}); len(l) != 0 {
		t.Fatal("an archived project is in the default list")
	}
	l, _ := e.s.ListProjects(bg, e.person, domain.ProjectQuery{IncludeArchived: true, Text: "old"})
	if len(l) != 1 || l[0].Progress.Issues != 1 {
		t.Fatalf("%+v", l)
	}
	if got, _ := e.s.Get(bg, e.person, i.ID); got.ProjectID == nil || *got.ProjectID != p.ID || got.MilestoneID == nil {
		t.Fatal("archiving unlinked work")
	}
	if r, _ := e.s.Search(bg, e.person, domain.Query{ProjectID: p.ID, Limit: 10}); len(r.Issues) != 1 {
		t.Fatal("work in an archived project is not found")
	}
	if e.count("SELECT count(*) FROM project_event") != events+1 {
		t.Fatal("archiving left no history")
	}
	// Nothing new joins it; the existing link can still be left.
	other := newIssue(t, e.s, e.person, "Newcomer")
	if _, err = e.link(other, &p.ID, nil); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: "Late"}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateProject(bg, e.person, domain.UpdateProject{OperationID: op(), ID: p.ID, ExpectedRevision: 2, Name: sptr("x")}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateMilestone(bg, e.person, domain.UpdateMilestone{OperationID: op(), ID: m.ID, ExpectedRevision: 1, Name: sptr("x")}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 1, State: "reached"}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 2}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.link(i, &empty, nil); err != nil {
		t.Fatalf("leaving an archived project must work: %v", err)
	}
	// The export carries it.
	if n := e.count("SELECT count(*) FROM project WHERE archived_ms IS NOT NULL"); n != 1 {
		t.Fatal("the row is gone")
	}
	// Restoring brings it back, and its name can no longer be taken meanwhile.
	e.project("Old") // the name is free while archived
	if _, err = e.s.RestoreProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 2}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	e.db.Exec("UPDATE project SET name='Old renamed' WHERE name='Old' AND archived_ms IS NULL")
	rest, err := e.s.RestoreProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 2})
	if err != nil || rest.ArchivedAt != nil || rest.Revision != 3 {
		t.Fatalf("%+v %v", rest, err)
	}
	if _, err = e.s.RestoreProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 3}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: 1}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
}

var empty = ""

func TestMilestonesHaveAnOutcomeAndHistoryIsNeverRewritten(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("P")
	m, err := e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: " Beta ", Description: "Two people use it daily", TargetDate: "2027-05-01"})
	if err != nil || m.Name != "Beta" || m.State != "open" || m.TargetDate == nil || m.Revision != 1 || m.StateAt != nil {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err = e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: "BETA"}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: "nope", Name: "x"}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	before, _ := e.s.ProjectEvents(bg, e.person, p.ID)
	// Rename and retarget: a new event; the earlier ones are untouched.
	m2, err := e.s.UpdateMilestone(bg, e.person, domain.UpdateMilestone{OperationID: op(), ID: m.ID, ExpectedRevision: 1, Name: sptr("Beta 1"), TargetDate: sptr("2027-06-01")})
	if err != nil || m2.Revision != 2 || m2.Name != "Beta 1" || *m2.TargetDate != "2027-06-01" {
		t.Fatalf("%+v %v", m2, err)
	}
	if _, err = e.s.UpdateMilestone(bg, e.person, domain.UpdateMilestone{OperationID: op(), ID: m.ID, ExpectedRevision: 1, Name: sptr("stale")}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	after, _ := e.s.ProjectEvents(bg, e.person, p.ID)
	if len(after) != len(before)+1 || after[0].Kind != "milestone_updated" || after[0].MilestoneID == nil {
		t.Fatalf("%+v", after)
	}
	for n := range before {
		if after[n+1].ID != before[n].ID || after[n+1].At != before[n].At {
			t.Fatal("an earlier event changed")
		}
	}
	ch := after[0].Detail["changes"].(map[string]any)["targetDate"].(map[string]any)
	if ch["from"] != "2027-05-01" || ch["to"] != "2027-06-01" {
		t.Fatalf("%v", ch)
	}
	// Outcomes.
	if _, err = e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 2, State: "dropped"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("dropping needs a reason: %v", err)
	}
	r, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 2, State: "reached", Note: "demo went well"})
	if err != nil || r.State != "reached" || r.StateBy == nil || r.StateAt == nil || r.StateNote != "demo went well" || r.Revision != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 3, State: "reached"}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	re, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 3, State: "open"})
	if err != nil || re.State != "open" || re.StateAt != nil || re.StateBy != nil {
		t.Fatalf("%+v %v", re, err)
	}
	ev, _ := e.s.ProjectEvents(bg, e.person, p.ID)
	if ev[0].Kind != "milestone_state" || ev[0].Detail["from"] != "reached" || ev[0].Detail["to"] != "open" || ev[1].Detail["note"] != "demo went well" {
		t.Fatalf("%+v", ev[:2])
	}
	// Nothing about a milestone or the project history can be deleted or edited.
	for q, why := range map[string]string{"DELETE FROM project_event": "append-only", "UPDATE project_event SET kind='created'": "append-only", "DELETE FROM milestone": "never deleted",
		"DELETE FROM project": "never deleted", "UPDATE milestone SET project_id=(SELECT id FROM project LIMIT 1), created_ms=1": "stays in its project"} {
		// The refusal must come from the rule itself, not from some unrelated constraint.
		if _, err := e.db.Exec(q); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v (want a refusal mentioning %q)", q, err, why)
		}
	}
}

func TestClosingAMilestoneKeepsItsWorkAndRefusesNewLinks(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("P")
	m := e.milestone(p, "Beta")
	i := newIssue(t, e.s, e.person, "Inside")
	i, _ = e.link(i, &p.ID, &m.ID)
	closed, err := e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: 1, State: "reached"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := e.s.Get(bg, e.person, i.ID); got.MilestoneID == nil || *got.MilestoneID != m.ID {
		t.Fatal("closing a milestone unlinked its work")
	}
	// Editing the issue without touching the link keeps it, even though the milestone is closed.
	i, err = patch(t, e.s, e.person, i, func(u *domain.Update) { u.Title = sptr("Inside, renamed") })
	if err != nil || i.MilestoneID == nil {
		t.Fatalf("%+v %v", i, err)
	}
	// Saying the same milestone again is not a new link.
	if i, err = e.link(i, &p.ID, &m.ID); err != nil {
		t.Fatalf("%v", err)
	}
	// New work cannot be added to it until it is reopened.
	other := newIssue(t, e.s, e.person, "Late")
	other, _ = e.link(other, &p.ID, nil)
	if _, err = e.link(other, nil, &m.ID); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: m.ID, ExpectedRevision: closed.Revision, State: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.link(other, nil, &m.ID); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestProjectListSearchesAndOrders(t *testing.T) {
	e := newClaimEnv(t)
	e.project("Zeta")
	e.project("alpha site")
	e.project("Mid")
	if _, err := e.s.CreateProject(bg, e.person, domain.CreateProject{OperationID: op(), Name: "100% done_ish", Objective: "Weird chars"}); err != nil {
		t.Fatal(err)
	}
	names := func(q domain.ProjectQuery) []string {
		l, err := e.s.ListProjects(bg, e.person, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range l {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(domain.ProjectQuery{}); strings.Join(got, "|") != "100% done_ish|alpha site|Mid|Zeta" {
		t.Fatalf("%v", got)
	}
	if got := names(domain.ProjectQuery{Text: "SITE"}); len(got) != 1 || got[0] != "alpha site" {
		t.Fatalf("%v", got)
	}
	if got := names(domain.ProjectQuery{Text: "weird"}); len(got) != 1 {
		t.Fatalf("objective search: %v", got)
	}
	// LIKE wildcards in the query are literal text.
	if got := names(domain.ProjectQuery{Text: "%"}); len(got) != 1 || got[0] != "100% done_ish" {
		t.Fatalf("%v", got)
	}
	if got := names(domain.ProjectQuery{Text: "_"}); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if got := names(domain.ProjectQuery{Text: "no such thing"}); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestSchemaListsOnlyOpenProjectsAndOpenMilestones(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	live, old := e.project("Live"), e.project("Old")
	e.milestone(live, "Open one")
	closed := e.milestone(live, "Closed one")
	e.milestone(old, "Hidden")
	e.s.SetMilestoneState(bg, e.person, domain.SetMilestoneState{OperationID: op(), ID: closed.ID, ExpectedRevision: 1, State: "reached"})
	e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: old.ID, ExpectedRevision: 1})
	sc, err := e.s.Schema(bg, ag)
	if err != nil || len(sc.Projects) != 1 || sc.Projects[0].Name != "Live" || len(sc.Projects[0].Milestones) != 1 || sc.Projects[0].Milestones[0].Name != "Open one" {
		t.Fatalf("%+v %v", sc.Projects, err)
	}
	fresh := newClaimEnv(t)
	if none, err := fresh.s.Schema(bg, fresh.person); err != nil || none.Projects == nil || len(none.Projects) != 0 {
		t.Fatalf("projects must be an empty list, not null: %#v %v", none.Projects, err)
	}
}

func TestAProjectHasAtMostFiftyMilestones(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Many")
	for n := 0; n < domain.MaxMilestones; n++ {
		if _, err := e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: "M" + itoa(n)}); err != nil {
			t.Fatalf("milestone %d: %v", n, err)
		}
	}
	if _, err := e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: p.ID, Name: "One too many"}); codeOf(t, err) != "limit_reached" {
		t.Fatalf("%v", err)
	}
	// Another project has its own allowance.
	if _, err := e.s.CreateMilestone(bg, e.person, domain.CreateMilestone{OperationID: op(), ProjectID: e.project("Other").ID, Name: "M0"}); err != nil {
		t.Fatal(err)
	}
}
