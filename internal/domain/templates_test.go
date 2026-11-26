package domain

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// A template is the whole list of what it can prefill. This pins it: adding a field that could grant
// authority or commit resources (an owner, an executor, a reviewer, a status, points, a policy, a budget, a
// claim) means changing this test on purpose.
func TestATemplateCanOnlyHoldBriefMaterial(t *testing.T) {
	raw, _ := json.Marshal(Template{})
	var keys map[string]any
	_ = json.Unmarshal(raw, &keys)
	var got []string
	for k := range keys {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{"acceptance", "archived", "body", "context", "createdAt", "createdBy", "customFields", "description", "id", "name", "priority", "projectId", "revision", "titlePrefix", "type", "updatedAt", "validationPlan"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("a template now holds %v", got)
	}
	for _, in := range []any{CreateTemplate{}, UpdateTemplate{}} {
		rt := reflect.TypeOf(in)
		for n := 0; n < rt.NumField(); n++ {
			name := strings.Split(rt.Field(n).Tag.Get("json"), ",")[0]
			for _, bad := range []string{"ownerId", "executorId", "reviewerId", "status", "executionPolicy", "storyPoints", "forecast", "budget", "claim", "credential", "scope", "workKind", "repository", "parentId", "sprintId"} {
				if name == bad {
					t.Fatalf("%s can set %s", rt.Name(), bad)
				}
			}
		}
	}
}

func tpl() Template {
	proj := "proj1"
	return Template{ID: "tpl_1", Name: "Bug report", Type: TypeBug, TitlePrefix: "Bug:", Body: "Steps:\n1.", Priority: PriorityHigh, Acceptance: []string{"fixed"},
		Context: "see logs", ValidationPlan: "rerun", CustomFields: map[string]any{"cf_a": "x", "cf_b": "y"}, ProjectID: &proj, Revision: 3}
}

func TestApplyingATemplateFillsOnlyWhatWasLeftEmpty(t *testing.T) {
	got, problems := ApplyTemplate(tpl(), File{Title: "Login fails"})
	if len(problems) != 0 || got.Title != "Bug: Login fails" || got.Description != "Steps:\n1." || got.Type != TypeBug || got.Priority != PriorityHigh ||
		!reflect.DeepEqual(got.Acceptance, []string{"fixed"}) || got.Context != "see logs" || got.ValidationPlan != "rerun" || got.ProjectID != "proj1" || len(got.CustomFields) != 2 {
		t.Fatalf("%+v %v", got, problems)
	}
	// Everything the caller wrote wins.
	in := File{Title: "bug: already prefixed", Description: "mine", Priority: PriorityLow, Acceptance: []string{"mine"}, Context: "ctx", ValidationPlan: "plan", ProjectID: "other",
		CustomFields: map[string]any{"cf_a": "mine", "cf_b": nil, "cf_c": 1}}
	got, problems = ApplyTemplate(tpl(), in)
	if len(problems) != 0 || got.Title != "bug: already prefixed" || got.Description != "mine" || got.Priority != PriorityLow || !reflect.DeepEqual(got.Acceptance, []string{"mine"}) ||
		got.Context != "ctx" || got.ValidationPlan != "plan" || got.ProjectID != "other" {
		t.Fatalf("%+v %v", got, problems)
	}
	if got.CustomFields["cf_a"] != "mine" || got.CustomFields["cf_b"] != nil || got.CustomFields["cf_c"] != 1 {
		t.Fatalf("%+v", got.CustomFields)
	}
	if _, ok := got.CustomFields["cf_b"]; !ok {
		t.Fatal("an explicit null that clears the template's value was dropped")
	}
}

func TestApplyingATemplateDoesNotChangeTheTemplateOrTheRequest(t *testing.T) {
	tp, in := tpl(), File{Title: "x", CustomFields: map[string]any{"cf_a": "mine"}, Acceptance: nil}
	out, _ := ApplyTemplate(tp, in)
	out.Acceptance[0] = "changed"
	out.CustomFields["cf_b"] = "changed"
	if tp.Acceptance[0] != "fixed" || tp.CustomFields["cf_b"] != "y" || in.CustomFields["cf_b"] != nil {
		t.Fatalf("shared state: %+v %+v", tp, in)
	}
}

func TestATemplateRefusesAMismatchedTypeAndAnArchivedTemplate(t *testing.T) {
	_, problems := ApplyTemplate(tpl(), File{Title: "x", Type: TypeStory})
	if len(problems) != 1 || problems[0].Code != "template_type_mismatch" || problems[0].Field != "type" {
		t.Fatalf("%v", problems)
	}
	if _, problems = ApplyTemplate(tpl(), File{Title: "x", Type: TypeBug}); len(problems) != 0 {
		t.Fatalf("naming the template's own type is fine: %v", problems)
	}
	tp := tpl()
	tp.Archived = true
	if _, problems = ApplyTemplate(tp, File{Title: "x"}); len(problems) != 1 || problems[0].Code != "template_archived" || problems[0].Field != "templateId" {
		t.Fatalf("%v", problems)
	}
	// Both faults are reported together.
	if _, problems = ApplyTemplate(tp, File{Title: "x", Type: TypeStory}); len(problems) != 2 {
		t.Fatalf("%v", problems)
	}
}

func TestATitleKeepsItsPrefixOnlyOnce(t *testing.T) {
	for in, want := range map[string]string{"Login": "Bug: Login", "Bug: Login": "Bug: Login", "  bug: login  ": "  bug: login  ", "": ""} {
		if got, _ := ApplyTemplate(tpl(), File{Title: in}); got.Title != want {
			t.Errorf("%q -> %q, want %q", in, got.Title, want)
		}
	}
	tp := tpl()
	tp.TitlePrefix = ""
	if got, _ := ApplyTemplate(tp, File{Title: "Login"}); got.Title != "Login" {
		t.Fatal(got.Title)
	}
}

func TestTemplateTextIsValidatedWithTheLimitsOfAnIssue(t *testing.T) {
	long := strings.Repeat("x", MaxTextField+1)
	probs := ValidTemplateBrief("nonsense", "urgentish", long, long, []string{" ", strings.Repeat("y", MaxCriterionLen+1)})
	fields := map[string]bool{}
	for _, p := range probs {
		fields[p.Field] = true
	}
	for _, f := range []string{"type", "priority", "context", "validationPlan", "acceptance"} {
		if !fields[f] {
			t.Errorf("no problem reported for %s: %v", f, probs)
		}
	}
	if probs = ValidTemplateBrief(TypeTask, "", "", "", nil); len(probs) != 0 {
		t.Fatalf("an empty brief is fine: %v", probs)
	}
	many := make([]string, MaxAcceptance+1)
	for n := range many {
		many[n] = "ok"
	}
	if probs = ValidTemplateBrief(TypeTask, "", "", "", many); len(probs) != 1 {
		t.Fatalf("%v", probs)
	}
	if _, err := ValidTemplateName("   "); err == nil {
		t.Fatal("blank name")
	}
	if _, err := ValidTemplateName("two\nlines"); err == nil {
		t.Fatal("multi-line name")
	}
	if _, err := ValidTemplatePrefix(strings.Repeat("p", MaxTemplatePrefix+1)); err == nil {
		t.Fatal("long prefix")
	}
	if n, err := ValidTemplateName("  Bug report  "); err != nil || n != "Bug report" {
		t.Fatalf("%q %v", n, err)
	}
	if got := CleanAcceptance([]string{" a ", "b"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("%v", got)
	}
}
