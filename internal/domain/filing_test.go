package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestTitleWords(t *testing.T) {
	got := TitleWords("The login   TIMEOUT: login fails, when the API is down (v2)")
	want := []string{"login", "timeout", "fails", "api", "down"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if len(TitleWords("it is a to do")) != 0 {
		t.Fatal("everyday and very short words carry no meaning")
	}
}

func TestSimilarWords(t *testing.T) {
	w := TitleWords
	cases := []struct {
		a, b string
		want bool
	}{
		{"Login timeout on slow networks", "Fix login timeout", true},
		{"Login timeout on slow networks", "Login page colours", false}, // one shared word is not enough
		{"Export crashes", "Export crashes on large workspaces", true},
		{"Export", "Export", true},                         // one-word titles: identical sets only
		{"Export", "Export crashes on large files", false}, // a lone shared word is not similarity
		{"Dark theme contrast", "Billing invoice rounding", false},
		{"", "anything here", false},
	}
	for _, c := range cases {
		if got := SimilarWords(w(c.a), w(c.b)) != nil; got != c.want {
			t.Errorf("%q vs %q: got %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestValidateFileFieldsReportsEveryProblemAtOnce(t *testing.T) {
	p := ValidateFileFields(File{Title: " ", Type: "saga", Priority: "asap", Acceptance: []string{"ok", " "}, DedupeKey: "a\nb", Context: strings.Repeat("x", MaxTextField+1)})
	fields := map[string]bool{}
	for _, x := range p {
		fields[x.Field] = true
	}
	for _, f := range []string{"title", "type", "priority", "acceptance", "dedupeKey", "context"} {
		if !fields[f] {
			t.Errorf("missing a problem for %s: %+v", f, p)
		}
	}
	err := ProblemsError(p)
	var d *Error
	if !errors.As(err, &d) || d.Code != "validation_failed" || !strings.Contains(d.Message, "problems") {
		t.Fatalf("%v", err)
	}
	if ProblemsError(nil) != nil || len(ValidateFileFields(File{Title: "ok"})) != 0 {
		t.Fatal("a valid request has no problems")
	}
}

func TestSchemaIsComputedFromTheRealRules(t *testing.T) {
	for _, kind := range []string{"human", "agent"} {
		sc := DescribeSchema(Actor{ID: "x", Kind: kind})
		// every transition entry agrees with the rule the service applies
		n := 0
		for _, r := range sc.Transitions {
			err := TransitionAllowed(r.From, r.To, kind)
			if r.Allowed != (err == nil) {
				t.Errorf("%s %s→%s: schema says %v, rule says %v", kind, r.From, r.To, r.Allowed, err)
			}
			if !r.Allowed && r.Why == "" {
				t.Errorf("a refusal must say why: %s→%s", r.From, r.To)
			}
			n++
		}
		if n != 7*6 {
			t.Errorf("expected every ordered pair of 7 statuses, got %d", n)
		}
	}
	agent := DescribeSchema(Actor{Kind: "agent"})
	human := DescribeSchema(Actor{Kind: "human"})
	find := func(sc Schema, from, to string) TransitionRule {
		for _, r := range sc.Transitions {
			if r.From == from && r.To == to {
				return r
			}
		}
		t.Fatalf("no rule %s→%s", from, to)
		return TransitionRule{}
	}
	if !find(agent, StatusTriage, StatusReady).Allowed || find(agent, StatusTriage, StatusCanceled).Allowed || !find(human, StatusTriage, StatusCanceled).Allowed {
		t.Fatal("the schema must show an agent may not cancel and a person may")
	}
	if find(human, StatusReady, StatusInProgress).Allowed {
		t.Fatal("starting work is a claim, not a transition")
	}
	// readiness rules come from the evaluation: the agent rule must name the agent-specific fields
	var agentRule, humanRule ReadinessRule
	for _, r := range human.Readiness {
		switch r.When {
		case "executed by an agent":
			agentRule = r
		case "executed by a person":
			humanRule = r
		}
	}
	has := func(r ReadinessRule, f string) bool {
		for _, x := range r.Requires {
			if x == f {
				return true
			}
		}
		return false
	}
	if !has(agentRule, "context") || !has(agentRule, "validationPlan") || has(agentRule, "storyPoints") || !has(humanRule, "storyPoints") || has(humanRule, "context") {
		t.Fatalf("readiness rules do not match the evaluation: %+v %+v", agentRule, humanRule)
	}
	if human.Limits.TitleBytes != 500 || human.Limits.HierarchyLevels != MaxAncestors+1 || human.Limits.SimilarSuggestionsMax != MaxSimilar {
		t.Fatalf("%+v", human.Limits)
	}
	if !reflect.DeepEqual(human.IssueTypes, IssueTypes) || !reflect.DeepEqual(human.Priorities, Priorities) {
		t.Fatal("enumerations differ from the domain's")
	}
}
