package domain

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func ruleIssue(mut func(i *Issue)) Issue {
	i := Issue{ID: "i1", Type: TypeTask, Priority: PriorityHigh, Description: "d", Acceptance: []string{"a"}, WorkKind: WorkOther}
	if mut != nil {
		mut(&i)
	}
	return i
}

func rule(name string, when RuleWhen, requires ...string) Rule {
	return Rule{ID: "rule_" + strings.ReplaceAll(strings.ToLower(name), " ", ""), Name: name, When: when.Normalized(), Requires: requires}
}

func reqFields(rs []Requirement) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Field)
	}
	return strings.Join(out, ",")
}

func TestAPredicateIsAndAcrossClausesAndOrWithinOne(t *testing.T) {
	p := "proj-1"
	cases := []struct {
		name string
		when RuleWhen
		i    Issue
		kind string
		want bool
	}{
		{"empty matches anything", RuleWhen{}, ruleIssue(nil), "", true},
		{"type in set", RuleWhen{IssueTypes: []string{TypeBug, TypeTask}}, ruleIssue(nil), "human", true},
		{"type not in set", RuleWhen{IssueTypes: []string{TypeBug}}, ruleIssue(nil), "human", false},
		{"executor kind matches", RuleWhen{ExecutorKinds: []string{"agent"}}, ruleIssue(nil), "agent", true},
		{"executor kind differs", RuleWhen{ExecutorKinds: []string{"agent"}}, ruleIssue(nil), "human", false},
		{"no executor yet: a kind-limited rule does not apply", RuleWhen{ExecutorKinds: []string{"agent"}}, ruleIssue(nil), "", false},
		{"no executor yet: an unlimited rule does", RuleWhen{}, ruleIssue(nil), "", true},
		{"work kind", RuleWhen{WorkKinds: []string{WorkCoding}}, ruleIssue(func(i *Issue) { i.WorkKind = WorkCoding }), "agent", true},
		{"work kind differs", RuleWhen{WorkKinds: []string{WorkCoding}}, ruleIssue(nil), "agent", false},
		{"an unset work kind counts as other", RuleWhen{WorkKinds: []string{WorkOther}}, ruleIssue(func(i *Issue) { i.WorkKind = "" }), "agent", true},
		{"priority", RuleWhen{Priorities: []string{PriorityUrgent}}, ruleIssue(func(i *Issue) { i.Priority = PriorityUrgent }), "human", true},
		{"priority differs", RuleWhen{Priorities: []string{PriorityUrgent}}, ruleIssue(nil), "human", false},
		{"project", RuleWhen{ProjectIDs: []string{"proj-1", "proj-2"}}, ruleIssue(func(i *Issue) { i.ProjectID = &p }), "human", true},
		{"project absent", RuleWhen{ProjectIDs: []string{"proj-1"}}, ruleIssue(nil), "human", false},
		{"all clauses must hold", RuleWhen{IssueTypes: []string{TypeBug}, ExecutorKinds: []string{"agent"}, Priorities: []string{PriorityHigh}}, ruleIssue(func(i *Issue) { i.Type = TypeBug }), "agent", true},
		{"one failing clause fails the rule", RuleWhen{IssueTypes: []string{TypeBug}, ExecutorKinds: []string{"agent"}, Priorities: []string{PriorityUrgent}}, ruleIssue(func(i *Issue) { i.Type = TypeBug }), "agent", false},
	}
	for _, c := range cases {
		if got := c.when.Matches(c.i, c.kind); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestARuleOnlyAddsAndNeverRepeatsABuiltInRequirement(t *testing.T) {
	// An agent's coding work with no repository: the built-in rule already asks for it.
	i := ruleIssue(func(i *Issue) {
		i.WorkKind, i.ExecutorID, i.Context, i.ValidationPlan, i.ExecutionPolicy = WorkCoding, ptr("ag"), "c", "v", "review-gated"
		o := "p"
		i.OwnerID = &o
	})
	f := ReadinessFacts{ExecutorKind: "agent", OwnerKind: "human", Rules: []Rule{rule("Needs repo and reviewer", RuleWhen{}, "repository", "reviewerId")}}
	got := EvaluateReady(i, f)
	var repo, reviewer []Requirement
	for _, m := range got.Missing {
		switch m.Field {
		case "repository":
			repo = append(repo, m)
		case "reviewerId":
			reviewer = append(reviewer, m)
		}
	}
	if len(repo) != 1 || repo[0].Rule != "" {
		t.Fatalf("the built-in requirement stands alone: %+v", repo)
	}
	if len(reviewer) != 1 || reviewer[0].Rule != "rule_needsrepoandreviewer" || !strings.Contains(reviewer[0].Message, `Rule "Needs repo and reviewer" requires Reviewer`) || reviewer[0].Code != "required" {
		t.Fatalf("%+v", reviewer)
	}
	// Remove every rule and the built-in result is exactly what it was: a rule never removes or relaxes.
	f.Rules = nil
	without := EvaluateReady(i, f)
	for _, m := range without.Missing {
		found := false
		for _, g := range got.Missing {
			found = found || (g.Field == m.Field && g.Code == m.Code)
		}
		if !found {
			t.Fatalf("adding a rule dropped the built-in requirement %s", m.Field)
		}
	}
}

func ptr(s string) *string { return &s }

func TestTwoRulesAskingForTheSameThingReportItOnceFromTheFirstByName(t *testing.T) {
	i := ruleIssue(nil)
	// The ids sort the opposite way to the names, so only ordering by name gives this answer.
	zed, alpha := rule("Zed", RuleWhen{}, "projectId"), rule("alpha", RuleWhen{}, "projectId", "milestoneId")
	zed.ID, alpha.ID = "rule_a", "rule_z"
	got := RuleRequirements([]Rule{zed, alpha}, nil, i, "human", nil)
	if reqFields(got) != "projectId,milestoneId" || got[0].Rule != "rule_z" || got[1].Rule != "rule_z" {
		t.Fatalf("%+v", got)
	}
	// The order does not depend on the order rules arrive in.
	again := RuleRequirements([]Rule{alpha, zed}, nil, i, "human", nil)
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("%+v vs %+v", got, again)
	}
}

func TestArchivedRulesFilledTargetsAndStaleCustomFieldsAskForNothing(t *testing.T) {
	proj := "p"
	i := ruleIssue(func(i *Issue) { i.ProjectID = &proj; i.CustomFields = map[string]any{"fld_risk": "high"} })
	archived := rule("Old", RuleWhen{}, "reviewerId")
	archived.Archived = true
	defs := []FieldDef{{ID: "fld_risk", Label: "Risk", Type: FieldText}, {ID: "fld_gone", Label: "Gone", Type: FieldText, Archived: true}}
	got := RuleRequirements([]Rule{archived, rule("Filled", RuleWhen{}, "projectId", "customFields.fld_risk"), rule("Stale", RuleWhen{}, "customFields.fld_gone", "customFields.fld_never")}, defs, i, "human", nil)
	if len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	// An unfilled, active custom target is asked for by its label.
	got = RuleRequirements([]Rule{rule("Risk", RuleWhen{}, "customFields.fld_other")}, append(defs, FieldDef{ID: "fld_other", Label: "Other thing", Type: FieldText}), i, "human", nil)
	if len(got) != 1 || got[0].Field != "customFields.fld_other" || !strings.Contains(got[0].Message, "requires Other thing") {
		t.Fatalf("%+v", got)
	}
}

func TestARuleCarriesItsOwnMessageAndNothingGetsPastReadinessOnTheStrengthOfOne(t *testing.T) {
	r := rule("Bugs", RuleWhen{IssueTypes: []string{TypeBug}}, "context")
	r.Message = "Say how to reproduce it."
	i := ruleIssue(func(i *Issue) { i.Type = TypeBug })
	got := RuleRequirements([]Rule{r}, nil, i, "human", nil)
	if len(got) != 1 || got[0].Message != `Rule "Bugs" requires Context: Say how to reproduce it.` || got[0].Suggestion != "Set context" {
		t.Fatalf("%+v", got)
	}
	// Rules apply to executable work: an epic is ready through its children, whatever a rule says.
	epic := ruleIssue(func(i *Issue) { i.Type = TypeEpic; i.OwnerID = ptr("p") })
	res := EvaluateReady(epic, ReadinessFacts{OwnerKind: "human", Rules: []Rule{rule("All", RuleWhen{}, "projectId")}})
	for _, m := range res.Missing {
		if m.Rule != "" {
			t.Fatalf("a rule was applied to a container: %+v", m)
		}
	}
	withKids := EvaluateReady(ruleIssue(func(i *Issue) { i.OwnerID = ptr("p") }), ReadinessFacts{OwnerKind: "human", HasChildren: true, Rules: []Rule{rule("All", RuleWhen{}, "projectId")}})
	for _, m := range withKids.Missing {
		if m.Rule != "" {
			t.Fatalf("a rule was applied to an issue that has children: %+v", m)
		}
	}
}

func TestValidatingAPredicate(t *testing.T) {
	w, problems := ValidateWhen(RuleWhen{IssueTypes: []string{TypeBug, TypeBug, " task "}, Priorities: []string{PriorityUrgent}})
	if len(problems) != 0 || strings.Join(w.IssueTypes, ",") != "bug,task" || w.ExecutorKinds == nil || w.ProjectIDs == nil {
		t.Fatalf("%+v %+v", w, problems)
	}
	for name, bad := range map[string]RuleWhen{
		"a type that does not exist":    {IssueTypes: []string{"saga"}},
		"an executor kind that is not":  {ExecutorKinds: []string{"robot"}},
		"a work kind that is not":       {WorkKinds: []string{"art"}},
		"unprioritized is not a choice": {Priorities: []string{PriorityUnprioritized}},
		"too many projects":             {ProjectIDs: manyStrings(MaxRuleProjects + 1)},
		"a project id with a control":   {ProjectIDs: []string{"a\x00b"}},
	} {
		if _, p := ValidateWhen(bad); len(p) == 0 {
			t.Errorf("%s was accepted", name)
		}
	}
}

func manyStrings(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("p%d", i)
	}
	return out
}

func TestValidatingWhatARuleRequires(t *testing.T) {
	got, p := ValidateRequires([]string{" context ", "context", "customFields.fld_x", "repository"})
	if len(p) != 0 || strings.Join(got, ",") != "context,customFields.fld_x,repository" {
		t.Fatalf("%v %+v", got, p)
	}
	for name, bad := range map[string][]string{
		"nothing":               nil,
		"only blanks":           {"", "  "},
		"priority is built in":  {"priority"},
		"the title":             {"title"},
		"a status":              {"status"},
		"an executor":           {"executorId"},
		"a bare custom prefix":  {"customFields."},
		"something with markup": {"context<script>"},
		"too many":              {"description", "acceptance", "context", "validationPlan", "repository", "baseRef", "storyPoints", "projectId", "milestoneId", "reviewerId", "customFields.a"},
	} {
		if _, p := ValidateRequires(bad); len(p) == 0 {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, id := range []string{"description", "acceptance", "context", "validationPlan", "repository", "baseRef", "storyPoints", "projectId", "milestoneId", "reviewerId"} {
		if _, ok := coreTarget(id); !ok {
			t.Errorf("%s is not a target", id)
		}
	}
	for _, id := range []string{"priority", "ownerId", "executorId", "title", "status", "executionPolicy"} {
		if _, ok := coreTarget(id); ok {
			t.Errorf("%s must not be a target: the built-in rules already require it or it is not a requirement", id)
		}
	}
}

func TestNamesAndTextAreBounded(t *testing.T) {
	if _, err := ValidRuleName("  "); err == nil {
		t.Fatal("a blank name")
	}
	if n, err := ValidRuleName("  Bugs  "); err != nil || n != "Bugs" {
		t.Fatalf("%q %v", n, err)
	}
	if _, err := ValidRuleName(strings.Repeat("n", MaxRuleName+1)); err == nil {
		t.Fatal("a long name")
	}
	if _, err := ValidRuleName("bad\x07name"); err == nil {
		t.Fatal("a control character")
	}
	if _, err := ValidRuleMessage(strings.Repeat("m", MaxRuleMessage+1)); err == nil {
		t.Fatal("a long message")
	}
	if _, err := ValidRuleDesc(strings.Repeat("d", MaxRuleDesc+1)); err == nil {
		t.Fatal("a long description")
	}
}

func TestEveryPresetIsAValidRuleBuiltOnBuiltInFieldsOnly(t *testing.T) {
	ids := map[string]bool{}
	names := map[string]bool{}
	var list []string
	for _, p := range RulePresets {
		list = append(list, p.ID)
		if ids[p.ID] || names[strings.ToLower(p.Name)] || p.Version < 1 || p.Why == "" || p.Description == "" {
			t.Errorf("%s is malformed or duplicated", p.ID)
		}
		ids[p.ID], names[strings.ToLower(p.Name)] = true, true
		if _, err := ValidRuleName(p.Name); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
		if _, err := ValidRuleMessage(p.Message); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
		if _, problems := ValidateWhen(p.When); len(problems) != 0 {
			t.Errorf("%s: %+v", p.ID, problems)
		}
		req, problems := ValidateRequires(p.Requires)
		if len(problems) != 0 || len(req) != len(p.Requires) {
			t.Errorf("%s: %+v", p.ID, problems)
		}
		for _, r := range p.Requires {
			if _, ok := coreTarget(r); !ok {
				t.Errorf("%s requires %q, which is not a built-in field: a preset must work in any workspace", p.ID, r)
			}
		}
	}
	// The list is pinned so adding or changing a template is a deliberate act (a changed one needs a new version).
	want := []string{"estimate-agent-work", "agent-work-has-reviewer", "bugs-say-how-to-reproduce", "work-belongs-to-a-project", "human-coding-names-its-repository", "urgent-work-has-a-plan"}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("%v", list)
	}
	if _, ok := PresetByID("nope"); ok {
		t.Fatal("an unknown preset was found")
	}
}

func TestEachPresetDoesWhatItSays(t *testing.T) {
	agent := func(i *Issue) { i.ExecutorID = ptr("a") }
	cases := map[string]struct {
		i    Issue
		kind string
		want string
	}{
		"estimate-agent-work":               {ruleIssue(agent), "agent", "storyPoints"},
		"agent-work-has-reviewer":           {ruleIssue(agent), "agent", "reviewerId"},
		"bugs-say-how-to-reproduce":         {ruleIssue(func(i *Issue) { i.Type = TypeBug }), "human", "context"},
		"work-belongs-to-a-project":         {ruleIssue(nil), "human", "projectId"},
		"human-coding-names-its-repository": {ruleIssue(func(i *Issue) { i.WorkKind = WorkCoding }), "human", "repository,baseRef"},
		"urgent-work-has-a-plan":            {ruleIssue(func(i *Issue) { i.Priority = PriorityUrgent }), "human", "context,validationPlan"},
	}
	for id, c := range cases {
		p, _ := PresetByID(id)
		r := Rule{ID: "r", Name: p.Name, When: p.When.Normalized(), Requires: p.Requires, Message: p.Message}
		if got := reqFields(RuleRequirements([]Rule{r}, nil, c.i, c.kind, nil)); got != c.want {
			t.Errorf("%s: asks for %q, want %q", id, got, c.want)
		}
	}
	// And each leaves alone the work it is not about.
	p, _ := PresetByID("bugs-say-how-to-reproduce")
	r := Rule{ID: "r", Name: p.Name, When: p.When.Normalized(), Requires: p.Requires}
	if got := RuleRequirements([]Rule{r}, nil, ruleIssue(nil), "human", nil); len(got) != 0 {
		t.Fatalf("a task is not a bug: %+v", got)
	}
}

func TestARuleHasExactlyTheFieldsItShouldAndNoWayToGrantAnything(t *testing.T) {
	raw, _ := json.Marshal(Rule{})
	var m map[string]any
	json.Unmarshal(raw, &m)
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	want := "adoptedFrom archived createdAt createdBy description id message name requires revision stale updatedAt when"
	sortStrings(keys)
	if strings.Join(keys, " ") != want {
		t.Fatalf("a rule's fields are pinned so adding one is deliberate: %s", strings.Join(keys, " "))
	}
}

func sortStrings(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

func TestDescribingAPredicateInWords(t *testing.T) {
	if got := (RuleWhen{}).Describe(); got != "work" {
		t.Fatal(got)
	}
	if got := (RuleWhen{ExecutorKinds: []string{"agent"}, WorkKinds: []string{WorkCoding}, IssueTypes: []string{TypeTask}}).Describe(); got != "agent-executed coding task" {
		t.Fatal(got)
	}
	if got := (RuleWhen{ExecutorKinds: []string{"human"}, Priorities: []string{PriorityUrgent}}).Describe(); got != "urgent-priority person-executed work" {
		t.Fatal(got)
	}
	if got := (RuleWhen{ProjectIDs: []string{"a", "b"}}).Describe(); got != "work in 2 chosen project(s)" {
		t.Fatal(got)
	}
}

// The screen offers the same built-in fields, with the same labels, in the same order as the service accepts.
func TestTheScreensFieldListIsTheServicesExactly(t *testing.T) {
	src, err := os.ReadFile("../../packages/ui/rules.ts")
	if err != nil {
		t.Skip("front end source not found from here")
	}
	block := regexp.MustCompile(`(?s)RULE_TARGETS:readonly[^=]*=\[(.*?)\];`).FindStringSubmatch(string(src))
	if block == nil {
		t.Fatal("RULE_TARGETS not found")
	}
	var got []RuleTarget
	for _, m := range regexp.MustCompile(`\{id:'([A-Za-z]+)',label:'([^']+)'\}`).FindAllStringSubmatch(block[1], -1) {
		got = append(got, RuleTarget{m[1], m[2]})
	}
	if !reflect.DeepEqual(got, RuleCoreTargets) {
		t.Fatalf("screen %v\nservice %v", got, RuleCoreTargets)
	}
}
