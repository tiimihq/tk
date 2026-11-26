package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func def(t string, opts ...string) FieldDef {
	d := FieldDef{ID: "cf_1", Label: "Risk", Type: t, AgentEditable: true}
	for n, o := range opts {
		d.Options = append(d.Options, FieldOption{ID: "o_" + string(rune('a'+n)), Label: o})
	}
	return d
}

func TestNormalizeValueByType(t *testing.T) {
	ok := []struct {
		d    FieldDef
		in   any
		want any
	}{
		{def(FieldText), "hello", "hello"},
		{def(FieldNumber), 12.5, 12.5},
		{def(FieldNumber), 3, 3.0},
		{def(FieldBoolean), false, false}, // false is a real answer, not "empty"
		{def(FieldDate), "2027-02-28", "2027-02-28"},
		{def(FieldURL), "https://example.com/a?b=1", "https://example.com/a?b=1"},
		{def(FieldSelect, "Low", "High"), "o_b", "o_b"},
		{def(FieldMultiSelect, "A", "B", "C"), []any{"o_c", "o_a", "o_a"}, []string{"o_a", "o_c"}},
	}
	for _, c := range ok {
		got, err := NormalizeValue(c.d, c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v: got %v %v, want %v", c.d.Type, c.in, got, err, c.want)
		}
	}
	bad := []struct {
		d  FieldDef
		in any
	}{
		{def(FieldText), 5.0}, {def(FieldText), strings.Repeat("x", MaxTextValue+1)}, {def(FieldText), "a\x00b"},
		{def(FieldNumber), "12"}, {def(FieldNumber), 1e13},
		{def(FieldBoolean), "true"},
		{def(FieldDate), "2027-02-30"}, {def(FieldDate), "27-1-1"}, {def(FieldDate), "2027-2-3"},
		{def(FieldURL), "javascript:alert(1)"}, {def(FieldURL), "https://exa mple.com"}, {def(FieldURL), "example.com"}, {def(FieldURL), "ftp://example.com"},
		{def(FieldSelect, "Low"), "Low"}, {def(FieldSelect, "Low"), "o_zz"},
		{def(FieldMultiSelect, "A"), []any{"o_a", "nope"}}, {def(FieldMultiSelect, "A"), "o_a"}, {def(FieldMultiSelect, "A"), []any{1.0}},
	}
	for _, c := range bad {
		_, err := NormalizeValue(c.d, c.in)
		var e *Error
		if !errors.As(err, &e) || e.Code != "validation_failed" || e.Field != "customFields.cf_1" {
			t.Errorf("%s %v accepted or mislabeled: %v", c.d.Type, c.in, err)
		}
	}
}

func TestEmptyMeansCleared(t *testing.T) {
	for _, typ := range FieldTypes {
		for _, v := range []any{nil, "", "  ", []any{}, []string{}} {
			got, err := NormalizeValue(def(typ, "A"), v)
			if got != nil || err != nil {
				t.Errorf("%s %#v: %v %v", typ, v, got, err)
			}
		}
	}
	if IsEmptyValue(false) || IsEmptyValue(0.0) {
		t.Fatal("false and zero are real answers")
	}
}

func TestArchivedOptionsCannotBeChosenAnymore(t *testing.T) {
	d := def(FieldSelect, "Low", "High")
	d.Options[0].Archived = true
	if _, err := NormalizeValue(d, "o_a"); err == nil {
		t.Fatal("an archived option was accepted")
	}
	if _, err := NormalizeValue(d, "o_b"); err != nil {
		t.Fatal(err)
	}
	m := def(FieldMultiSelect, "A", "B")
	m.Options[1].Archived = true
	if _, err := NormalizeValue(m, []any{"o_a", "o_b"}); err == nil {
		t.Fatal("an archived option was accepted in a multi-select")
	}
	if !strings.Contains(func() string { _, e := NormalizeValue(d, "o_a"); return e.Error() }(), "o_b") || strings.Contains(func() string { _, e := NormalizeValue(d, "o_a"); return e.Error() }(), "o_a,") {
		t.Fatal("the refusal should list only the available options")
	}
}

func TestDefinitionValidation(t *testing.T) {
	if ValidateFieldText("", "") == nil || ValidateFieldText(strings.Repeat("x", MaxFieldLabel+1), "") == nil || ValidateFieldText("ok", strings.Repeat("x", MaxFieldDescription+1)) == nil || ValidateFieldText("a\nb", "") == nil {
		t.Fatal("bad label or description accepted")
	}
	if ValidateFieldText("  Risk  ", "why") != nil {
		t.Fatal("a good label was refused")
	}
	if ValidateRequired(nil) != nil || ValidateRequired(&RequiredWhen{OnReady: true}) != nil || ValidateRequired(&RequiredWhen{OnReady: true, ExecutorKind: "agent"}) != nil {
		t.Fatal("valid rules refused")
	}
	if ValidateRequired(&RequiredWhen{}) == nil || ValidateRequired(&RequiredWhen{OnReady: true, ExecutorKind: "robot"}) == nil {
		t.Fatal("invalid rules accepted")
	}
	types, err := ValidateFieldIssueTypes([]string{"task", "bug", "task"})
	if err != nil || !reflect.DeepEqual(types, []string{"bug", "task"}) {
		t.Fatalf("%v %v", types, err)
	}
	if _, err = ValidateFieldIssueTypes([]string{"saga"}); err == nil {
		t.Fatal("unknown issue type accepted")
	}
	if (FieldDef{}).AppliesTo("bug") != true || (FieldDef{IssueTypes: []string{"bug"}}).AppliesTo("task") {
		t.Fatal("AppliesTo")
	}
}

func TestCustomRequirementsAreReadiness(t *testing.T) {
	risk := def(FieldSelect, "Low", "High")
	risk.Required = &RequiredWhen{OnReady: true}
	agentOnly := FieldDef{ID: "cf_2", Label: "Sandbox", Type: FieldBoolean, Required: &RequiredWhen{OnReady: true, ExecutorKind: "agent"}}
	bugsOnly := FieldDef{ID: "cf_3", Label: "Severity", Type: FieldText, IssueTypes: []string{"bug"}, Required: &RequiredWhen{OnReady: true}}
	archived := FieldDef{ID: "cf_4", Label: "Old", Type: FieldText, Archived: true, Required: &RequiredWhen{OnReady: true}}
	optional := FieldDef{ID: "cf_5", Label: "Note", Type: FieldText}
	defs := []FieldDef{risk, agentOnly, bugsOnly, archived, optional}
	names := func(r []Requirement) []string {
		var out []string
		for _, x := range r {
			out = append(out, x.Field)
		}
		return out
	}
	task := Issue{Type: TypeTask}
	if got := names(CustomRequirements(defs, task, "")); !reflect.DeepEqual(got, []string{"customFields.cf_1"}) {
		t.Fatalf("no executor: %v", got)
	}
	if got := names(CustomRequirements(defs, task, "agent")); !reflect.DeepEqual(got, []string{"customFields.cf_1", "customFields.cf_2"}) {
		t.Fatalf("agent: %v", got)
	}
	bug := Issue{Type: TypeBug}
	if got := names(CustomRequirements(defs, bug, "human")); !reflect.DeepEqual(got, []string{"customFields.cf_1", "customFields.cf_3"}) {
		t.Fatalf("bug/human: %v", got)
	}
	filled := Issue{Type: TypeTask, CustomFields: map[string]any{"cf_1": "o_a", "cf_2": false}}
	if got := CustomRequirements(defs, filled, "agent"); len(got) != 0 {
		t.Fatalf("filled (false counts): %v", got)
	}
	r := CustomRequirements(defs, task, "agent")[1]
	if r.Code != "required" || !strings.Contains(r.Message, "an agent") || !strings.Contains(r.Suggestion, "customFields.cf_2") {
		t.Fatalf("%+v", r)
	}
	// and it is part of the real readiness evaluation, for a person's work and for a container
	ready := EvaluateReady(Issue{Type: TypeTask, Description: "d", Priority: PriorityHigh, Acceptance: []string{"a"}}, ReadinessFacts{CustomFields: defs})
	found := false
	for _, m := range ready.Missing {
		found = found || m.Field == "customFields.cf_1"
	}
	if !found || ready.Ready {
		t.Fatalf("%+v", ready)
	}
	epic := EvaluateReady(Issue{Type: TypeEpic, Description: "d", Priority: PriorityHigh, Acceptance: []string{"a"}}, ReadinessFacts{CustomFields: defs})
	hasRisk := false
	for _, m := range epic.Missing {
		hasRisk = hasRisk || m.Field == "customFields.cf_1"
	}
	if !hasRisk {
		t.Fatal("a field that applies to every type is required of an epic too")
	}
}
