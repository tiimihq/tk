package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) rule(name string, when domain.RuleWhen, requires ...string) domain.RuleResult {
	e.t.Helper()
	r, err := e.s.CreateRule(context.Background(), e.person, domain.CreateRule{OperationID: op(), Name: name, When: when, Requires: requires})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *claimEnv) needs(i domain.Issue) domain.Readiness {
	e.t.Helper()
	r, err := e.s.Readiness(context.Background(), e.person, i.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func ruleFields(r domain.Readiness) []string {
	var out []string
	for _, m := range r.Missing {
		if m.Rule != "" {
			out = append(out, m.Field)
		}
	}
	return out
}

func TestARuleIsCreatedListedReadAndItsHistoryIsKept(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	res := e.rule("Agent work names a reviewer", domain.RuleWhen{ExecutorKinds: []string{"agent"}}, "reviewerId")
	r := res.Rule
	if r.Revision != 1 || r.Archived || r.AdoptedFrom != nil || r.CreatedBy != e.person.Actor.ID || !strings.HasPrefix(r.ID, "rule_") || len(r.Stale) != 0 {
		t.Fatalf("%+v", r)
	}
	if strings.Join(r.When.ExecutorKinds, ",") != "agent" || r.When.IssueTypes == nil || r.When.ProjectIDs == nil {
		t.Fatalf("a predicate is stored whole and normalised: %+v", r.When)
	}
	list, err := e.s.ListRules(ctx, e.person, domain.RuleQuery{})
	if err != nil || len(list) != 1 || list[0].ID != r.ID {
		t.Fatalf("%v %+v", err, list)
	}
	got, err := e.s.GetRule(ctx, e.person, r.ID)
	if err != nil || got.Rule.Name != r.Name {
		t.Fatalf("%v %+v", err, got)
	}
	ev, err := e.s.RuleEvents(ctx, e.person, r.ID)
	if err != nil || len(ev) != 1 || ev[0].Kind != "created" || ev[0].Revision != 1 || ev[0].ActorID != e.person.Actor.ID {
		t.Fatalf("%v %+v", err, ev)
	}
	if _, err = e.s.GetRule(ctx, e.person, "rule_nope"); !isCode(err, "not_found") {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.RuleEvents(ctx, e.person, "rule_nope"); !isCode(err, "not_found") {
		t.Fatalf("%v", err)
	}
	// History cannot be edited, and a rule cannot be deleted.
	if _, err = e.db.Exec("UPDATE readiness_rule_event SET kind='archived'"); err == nil {
		t.Fatal("history was edited")
	}
	if _, err = e.db.Exec("DELETE FROM readiness_rule_event"); err == nil {
		t.Fatal("history was deleted")
	}
	if _, err = e.db.Exec("DELETE FROM readiness_rule"); err == nil {
		t.Fatal("a rule was deleted")
	}
}

func TestUpdateIsCheckedByRevisionAndANoChangeIsNotAnEdit(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	r := e.rule("Bugs", domain.RuleWhen{IssueTypes: []string{"bug"}}, "context").Rule
	msg := "Say how to reproduce it."
	up, err := e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 1, Message: &msg})
	if err != nil || up.Rule.Revision != 2 || up.Rule.Message != msg {
		t.Fatalf("%v %+v", err, up)
	}
	if _, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 1, Message: &msg}); !isCode(err, "revision_conflict") {
		t.Fatalf("a stale edit must be refused: %v", err)
	}
	same, err := e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 2, Message: &msg})
	if err != nil || same.Rule.Revision != 2 {
		t.Fatalf("saving what is already there changes nothing: %v %+v", err, same)
	}
	ev, _ := e.s.RuleEvents(ctx, e.person, r.ID)
	if len(ev) != 2 || ev[0].Kind != "updated" {
		t.Fatalf("%+v", ev)
	}
	if d, _ := ev[0].Detail.(map[string]any); fmt.Sprint(d["changed"]) != "[message]" {
		t.Fatalf("%+v", ev[0].Detail)
	}
	when := domain.RuleWhen{IssueTypes: []string{"bug", "task"}}
	reqs := []string{"context", "acceptance"}
	up, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 2, When: &when, Requires: &reqs})
	if err != nil || up.Rule.Revision != 3 || len(up.Rule.When.IssueTypes) != 2 || len(up.Rule.Requires) != 2 {
		t.Fatalf("%v %+v", err, up)
	}
	empty := []string{}
	if _, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 3, Requires: &empty}); err == nil {
		t.Fatal("a rule that requires nothing was saved")
	}
}

func TestNamesAreUniqueAmongActiveRulesAndArchivedOnesFreeTheirName(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	a := e.rule("Needs project", domain.RuleWhen{}, "projectId").Rule
	if _, err := e.s.CreateRule(ctx, e.person, domain.CreateRule{OperationID: op(), Name: "needs PROJECT", Requires: []string{"milestoneId"}}); !isCode(err, "already_exists") {
		t.Fatalf("names are unique without regard to case: %v", err)
	}
	arch, err := e.s.ArchiveRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: a.ID, ExpectedRevision: 1})
	if err != nil || !arch.Rule.Archived || arch.Rule.Revision != 2 {
		t.Fatalf("%v %+v", err, arch)
	}
	b := e.rule("Needs project", domain.RuleWhen{}, "milestoneId").Rule
	if _, err = e.s.RestoreRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: a.ID, ExpectedRevision: 2}); !isCode(err, "already_exists") {
		t.Fatalf("restoring into a taken name must be refused: %v", err)
	}
	if _, err = e.s.ArchiveRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: a.ID, ExpectedRevision: 2}); !isCode(err, "invalid_state") {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ArchiveRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: b.ID, ExpectedRevision: 9}); !isCode(err, "revision_conflict") {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: a.ID, ExpectedRevision: 2}); !isCode(err, "invalid_state") {
		t.Fatalf("an archived rule cannot be edited: %v", err)
	}
	if list, _ := e.s.ListRules(ctx, e.person, domain.RuleQuery{}); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("%+v", list)
	}
	if list, _ := e.s.ListRules(ctx, e.person, domain.RuleQuery{IncludeArchived: true}); len(list) != 2 || list[0].Archived {
		t.Fatalf("active first: %+v", list)
	}
	if _, err = e.s.RestoreRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: b.ID, ExpectedRevision: 1}); !isCode(err, "invalid_state") {
		t.Fatalf("%v", err)
	}
}

func TestARuleThatCannotBeSavedSaysEveryReason(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	archived := e.field(domain.CreateField{Label: "Old", Type: "text"})
	if _, err := e.s.ArchiveField(ctx, e.person, domain.FieldRef{OperationID: op(), ID: archived.ID, ExpectedRevision: archived.Revision}); err != nil {
		t.Fatal(err)
	}
	live := e.field(domain.CreateField{Label: "Risk", Type: "text"})
	_, err := e.s.CreateRule(ctx, e.person, domain.CreateRule{OperationID: op(), Name: "", When: domain.RuleWhen{IssueTypes: []string{"saga"}, ProjectIDs: []string{"proj-nope"}},
		Requires: []string{"priority", "customFields." + archived.ID, "customFields.fld_missing"}})
	if err == nil {
		t.Fatal("accepted")
	}
	msg := err.Error()
	for _, want := range []string{"name is required", "saga", "proj-nope", "priority", "archived", "fld_missing"} {
		if !strings.Contains(msg+fmt.Sprint(err.(*domain.Error).Details), want) {
			t.Errorf("the refusal does not mention %q: %s %v", want, msg, err.(*domain.Error).Details)
		}
	}
	// A valid one over a live custom field and a real project is fine.
	p, err := e.s.CreateProject(ctx, e.person, domain.CreateProject{OperationID: op(), Name: "Platform"})
	if err != nil {
		t.Fatal(err)
	}
	ok := e.rule("Risk for platform", domain.RuleWhen{ProjectIDs: []string{p.ID}}, "customFields."+live.ID)
	if len(ok.Rule.Stale) != 0 {
		t.Fatalf("%+v", ok.Rule)
	}
}

func TestARuleChangesWhatReadinessSaysForEveryoneAndANewIssueCannotEnterReadyWithoutIt(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	res := e.rule("Agent work names a reviewer", domain.RuleWhen{ExecutorKinds: []string{"agent"}}, "reviewerId")
	i := newIssue(t, e.s, e.person, "Needs a reviewer")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description, u.Priority, u.OwnerID = sptr("Outcome"), sptr("high"), sptr(e.person.Actor.ID)
		u.Acceptance, u.ExecutorID, u.Context = &[]string{"It works"}, sptr(e.a1.Actor.ID), sptr("ctx")
		u.ValidationPlan, u.ExecutionPolicy = sptr("run tests"), sptr("review-gated")
	})
	rd := e.needs(i)
	if rd.Ready || strings.Join(ruleFields(rd), ",") != "reviewerId" {
		t.Fatalf("%+v", rd)
	}
	var m domain.Requirement
	for _, x := range rd.Missing {
		if x.Field == "reviewerId" {
			m = x
		}
	}
	if m.Rule != res.Rule.ID || m.Code != "required" || !strings.Contains(m.Message, "Agent work names a reviewer") || m.Suggestion != "Set reviewerId" {
		t.Fatalf("%+v", m)
	}
	// The same answer for an agent reading the same issue.
	agentView, err := e.s.Readiness(ctx, e.a1, i.ID)
	if err != nil || strings.Join(ruleFields(agentView), ",") != "reviewerId" {
		t.Fatalf("every client must see the same result: %v %+v", err, agentView)
	}
	// Entering Ready is refused with the same structured reason, for a person...
	_, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	if !isCode(err, "readiness_failed") && !isCode(err, "validation_failed") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(fmt.Sprint(err.(*domain.Error).Details), "reviewerId") && !strings.Contains(err.Error(), "reviewerId") {
		t.Fatalf("the refusal must name the field: %v", err)
	}
	// ...and it passes once the reviewer is named.
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.ReviewerID = sptr(e.person.Actor.ID) })
	if rd = e.needs(i); !rd.Ready {
		t.Fatalf("%+v", rd)
	}
	if _, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
}

func TestARuleDoesNotApplyToWorkItIsNotAbout(t *testing.T) {
	e := newClaimEnv(t)
	e.rule("Bugs say how", domain.RuleWhen{IssueTypes: []string{"bug"}}, "context")
	task := newIssue(t, e.s, e.person, "A task")
	task = mustPatch(t, e.s, e.person, task, func(u *domain.Update) {
		u.Description, u.Priority, u.OwnerID = sptr("d"), sptr("high"), sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"x"}
	})
	if got := ruleFields(e.needs(task)); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	bug := newIssue(t, e.s, e.person, "A bug")
	bug = mustPatch(t, e.s, e.person, bug, func(u *domain.Update) {
		u.Type = sptr("bug")
		u.Description, u.Priority, u.OwnerID = sptr("d"), sptr("high"), sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"x"}
	})
	if got := ruleFields(e.needs(bug)); strings.Join(got, ",") != "context" {
		t.Fatalf("%v", got)
	}
	// An epic is ready through its children, whatever a rule says.
	e.rule("All need a project", domain.RuleWhen{}, "projectId")
	epic := newIssue(t, e.s, e.person, "An epic")
	epic = mustPatch(t, e.s, e.person, epic, func(u *domain.Update) {
		u.Type = sptr("epic")
		u.Description, u.Priority, u.OwnerID = sptr("d"), sptr("high"), sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"x"}
	})
	for _, x := range e.needs(epic).Missing {
		if x.Rule != "" {
			t.Fatalf("a rule was applied to an epic: %+v", x)
		}
	}
}

func TestSavingARuleReportsWhichReadyIssuesItWouldStopPassingAndStopsNone(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	a := e.ready("First", "high", e.a1)
	b := e.ready("Second", "high", e.a1)
	e.ready("Third", "high", e.a2)
	res := e.rule("Agent work names a reviewer", domain.RuleWhen{ExecutorKinds: []string{"agent"}}, "reviewerId")
	if res.Impact.ReadyIssues != 3 || len(res.Impact.Examples) != 3 || res.Impact.Examples[0] != "TI-1" {
		t.Fatalf("%+v", res.Impact)
	}
	// Nothing was demoted: they are still Ready.
	for _, i := range []domain.Issue{a, b} {
		got, _ := e.s.Get(ctx, e.person, i.ID)
		if got.Status != domain.StatusReady {
			t.Fatalf("a new rule must not demote Ready work: %s", got.Status)
		}
	}
	// But a claim is refused for each until it passes: that is where a rule has teeth.
	if _, err := e.claim(e.a1, a, 0); !isCode(err, "readiness_failed") {
		t.Fatalf("%v", err)
	}
	mustPatch(t, e.s, e.person, a, func(u *domain.Update) { u.ReviewerID = sptr(e.person.Actor.ID) })
	if _, err := e.claim(e.a1, a, 0); err != nil {
		t.Fatalf("once it passes it can be claimed: %v", err)
	}
	// Narrowing the rule changes the reported impact; the examples are capped.
	when := domain.RuleWhen{ExecutorKinds: []string{"human"}}
	up, err := e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: res.Rule.ID, ExpectedRevision: 1, When: &when})
	if err != nil || up.Impact.ReadyIssues != 0 {
		t.Fatalf("%v %+v", err, up.Impact)
	}
	for i := 0; i < 7; i++ {
		e.ready(fmt.Sprintf("More %d", i), "high", e.a2)
	}
	wide := domain.RuleWhen{ExecutorKinds: []string{"agent"}}
	up, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: res.Rule.ID, ExpectedRevision: 2, When: &wide})
	if err != nil || up.Impact.ReadyIssues < 8 || len(up.Impact.Examples) != domain.MaxImpactExamples {
		t.Fatalf("%v %+v", err, up.Impact)
	}
	// An archived rule has no effect and says so.
	arch, _ := e.s.ArchiveRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: res.Rule.ID, ExpectedRevision: 3})
	if arch.Impact.ReadyIssues != 0 {
		t.Fatalf("%+v", arch.Impact)
	}
	if got := ruleFields(e.needs(b)); len(got) != 0 {
		t.Fatalf("an archived rule must stop asking: %v", got)
	}
	if _, err = e.claim(e.a1, b, 0); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestAdoptingARuleTemplateMakesAnIndependentRule(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	res, err := e.s.AdoptRule(ctx, e.person, domain.AdoptRule{OperationID: op(), PresetID: "agent-work-has-reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Rule
	if r.Name != "Agent work names a reviewer" || r.AdoptedFrom == nil || r.AdoptedFrom.ID != "agent-work-has-reviewer" || r.AdoptedFrom.Version != 1 || strings.Join(r.Requires, ",") != "reviewerId" {
		t.Fatalf("%+v", r)
	}
	if ev, _ := e.s.RuleEvents(ctx, e.person, r.ID); ev[0].Kind != "adopted" {
		t.Fatalf("%+v", ev)
	}
	// It is an ordinary rule now: edit it, and the preset is untouched.
	msg := "Please name one."
	if _, err = e.s.UpdateRule(ctx, e.person, domain.UpdateRule{OperationID: op(), ID: r.ID, ExpectedRevision: 1, Message: &msg}); err != nil {
		t.Fatal(err)
	}
	if p, _ := domain.PresetByID("agent-work-has-reviewer"); p.Message != "" {
		t.Fatal("editing an adopted rule changed the template")
	}
	// A later change to the template (a new version) never reaches a rule already adopted.
	saved := domain.RulePresets[1]
	domain.RulePresets[1].Requires = []string{"projectId"}
	domain.RulePresets[1].Version = 2
	got, _ := e.s.GetRule(ctx, e.person, r.ID)
	domain.RulePresets[1] = saved
	if strings.Join(got.Rule.Requires, ",") != "reviewerId" || got.Rule.AdoptedFrom.Version != 1 {
		t.Fatalf("%+v", got.Rule)
	}
	// Adopting again clashes on the name, and a different name works.
	if _, err = e.s.AdoptRule(ctx, e.person, domain.AdoptRule{OperationID: op(), PresetID: "agent-work-has-reviewer"}); !isCode(err, "already_exists") {
		t.Fatalf("%v", err)
	}
	second, err := e.s.AdoptRule(ctx, e.person, domain.AdoptRule{OperationID: op(), PresetID: "agent-work-has-reviewer", Name: "Reviewer for agents (strict)"})
	if err != nil || second.Rule.Name != "Reviewer for agents (strict)" {
		t.Fatalf("%v %+v", err, second)
	}
	if _, err = e.s.AdoptRule(ctx, e.person, domain.AdoptRule{OperationID: op(), PresetID: "no-such-template"}); !isCode(err, "not_found") {
		t.Fatalf("%v", err)
	}
	if presets, err := e.s.RulePresets(ctx, e.person); err != nil || len(presets) != len(domain.RulePresets) || presets[0].Why == "" {
		t.Fatalf("%v %+v", err, presets)
	}
	// Every preset can be adopted in a workspace with nothing set up.
	fresh := newClaimEnv(t)
	for _, p := range domain.RulePresets {
		if _, err := fresh.s.AdoptRule(ctx, fresh.person, domain.AdoptRule{OperationID: op(), PresetID: p.ID}); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
	}
}

func TestARuleOverAFieldThatWasArchivedKeepsWorkingForTheRestAndSaysItIsStale(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	f := e.field(domain.CreateField{Label: "Risk", Type: "text"})
	r := e.rule("Risk and project", domain.RuleWhen{}, "customFields."+f.ID, "projectId").Rule
	i := newIssue(t, e.s, e.person, "Stale")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description, u.Priority, u.OwnerID = sptr("d"), sptr("high"), sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"x"}
	})
	if got := strings.Join(ruleFields(e.needs(i)), ","); !strings.Contains(got, "customFields."+f.ID) || !strings.Contains(got, "projectId") {
		t.Fatalf("%v", got)
	}
	if _, err := e.s.ArchiveField(ctx, e.person, domain.FieldRef{OperationID: op(), ID: f.ID, ExpectedRevision: f.Revision}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.s.GetRule(ctx, e.person, r.ID)
	if len(got.Rule.Stale) != 1 || got.Rule.Stale[0] != "customFields."+f.ID {
		t.Fatalf("%+v", got.Rule.Stale)
	}
	if fields := ruleFields(e.needs(i)); strings.Join(fields, ",") != "projectId" {
		t.Fatalf("the archived field must stop being asked for, and the rest still is: %v", fields)
	}
	list, _ := e.s.ListRules(ctx, e.person, domain.RuleQuery{})
	if len(list[0].Stale) != 1 {
		t.Fatalf("%+v", list[0])
	}
}

func TestAgentsReadRulesAndLearnThemFromTheSchemaButCannotChangeThem(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	active := e.rule("Active rule", domain.RuleWhen{}, "projectId").Rule
	old := e.rule("Old rule", domain.RuleWhen{}, "milestoneId").Rule
	e.s.ArchiveRule(ctx, e.person, domain.RuleRef{OperationID: op(), ID: old.ID, ExpectedRevision: 1})
	if _, err := e.s.CreateRule(ctx, e.a1, domain.CreateRule{OperationID: op(), Name: "Agent rule", Requires: []string{"context"}}); err == nil {
		t.Fatal("an agent created a rule")
	}
	if _, err := e.s.UpdateRule(ctx, e.a1, domain.UpdateRule{OperationID: op(), ID: active.ID, ExpectedRevision: 1}); err == nil {
		t.Fatal("an agent edited a rule")
	}
	if _, err := e.s.ArchiveRule(ctx, e.a1, domain.RuleRef{OperationID: op(), ID: active.ID, ExpectedRevision: 1}); err == nil {
		t.Fatal("an agent archived a rule")
	}
	if _, err := e.s.RestoreRule(ctx, e.a1, domain.RuleRef{OperationID: op(), ID: old.ID, ExpectedRevision: 2}); err == nil {
		t.Fatal("an agent restored a rule")
	}
	if _, err := e.s.AdoptRule(ctx, e.a1, domain.AdoptRule{OperationID: op(), PresetID: "estimate-agent-work"}); err == nil {
		t.Fatal("an agent adopted a rule template")
	}
	for _, m := range []string{"rules.create", "rules.update", "rules.archive", "rules.restore", "rules.adopt"} {
		if a, known := domain.AccessFor(m); !known || !a.HumanOnly {
			t.Errorf("%s must be person-only", m)
		}
	}
	for _, m := range []string{"rules.list", "rules.get", "rules.events", "rules.presets"} {
		if a, known := domain.AccessFor(m); !known || a.HumanOnly || a.Scope != domain.ScopeIssuesRead {
			t.Errorf("%s must be readable with issues:read: %+v", m, a)
		}
	}
	list, err := e.s.ListRules(ctx, e.a1, domain.RuleQuery{})
	if err != nil || len(list) != 1 || list[0].ID != active.ID {
		t.Fatalf("%v %+v", err, list)
	}
	sc, err := e.s.Schema(ctx, e.a1)
	if err != nil || len(sc.Rules) != 1 || sc.Rules[0].ID != active.ID || strings.Join(sc.Rules[0].Requires, ",") != "projectId" {
		t.Fatalf("an agent learns the active rules from the schema, and only those: %v %+v", err, sc.Rules)
	}
}

func TestThereIsALimitOnHowManyRulesAWorkspaceHolds(t *testing.T) {
	e := newClaimEnv(t)
	for i := 0; i < domain.MaxRules; i++ {
		e.rule(fmt.Sprintf("Rule %03d", i), domain.RuleWhen{}, "projectId")
	}
	if _, err := e.s.CreateRule(context.Background(), e.person, domain.CreateRule{OperationID: op(), Name: "One too many", Requires: []string{"projectId"}}); !isCode(err, "limit_reached") {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.AdoptRule(context.Background(), e.person, domain.AdoptRule{OperationID: op(), PresetID: "estimate-agent-work"}); !isCode(err, "limit_reached") {
		t.Fatalf("%v", err)
	}
}

func TestACreateIsRetrySafeAndTheExportCarriesRulesAndTheirHistory(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	in := domain.CreateRule{OperationID: "rule-retry-0001", Name: "Retry safe", Requires: []string{"projectId"}}
	a, err := e.s.CreateRule(ctx, e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.s.CreateRule(ctx, e.person, in)
	if err != nil || a.Rule.ID != b.Rule.ID {
		t.Fatalf("%v", err)
	}
	if list, _ := e.s.ListRules(ctx, e.person, domain.RuleQuery{}); len(list) != 1 {
		t.Fatalf("%d", len(list))
	}
	in.Name = "Different"
	if _, err = e.s.CreateRule(ctx, e.person, in); err == nil {
		t.Fatal("the same operation id with different input must be refused")
	}
	e.s.SetDataDir(t.TempDir())
	res, err := e.s.Export(ctx, e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	var doc map[string]json.RawMessage
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc["readinessRules"]), "Retry safe") || !strings.Contains(string(doc["readinessRuleEvents"]), "created") {
		t.Fatalf("%s", raw[:200])
	}
}
