package localapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestRulesOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Planner")
	tok := h.credential(agent, "").Secret

	var res domain.RuleResult
	if err := h.asPerson("rules.create", `{"operationId":"wire-rule-0001","name":"Agent work names a reviewer","when":{"executorKinds":["agent"]},"requires":["reviewerId"],"message":"Name who will review it."}`, &res); err != nil || res.Rule.Revision != 1 || res.Impact.ReadyIssues != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	// A rule is data: an unknown key (a script, a formula, a grant) is refused outright.
	for _, key := range []string{`"script":"x"`, `"formula":"a+b"`, `"grants":["claim"]`, `"transition":"done"`, `"ownerId":"x"`} {
		if err := h.asPerson("rules.create", `{"operationId":"wire-rule-bad","name":"Sneaky","requires":["context"],`+key+`}`, nil); err == nil {
			t.Errorf("a rule accepted %s", key)
		}
	}
	if err := h.asPerson("rules.create", `{"operationId":"wire-rule-bad2","name":"Sneaky","when":{"matches":"title ~ x"},"requires":["context"]}`, nil); err == nil {
		t.Error("a predicate accepted an unknown clause")
	}

	// The agent reads rules (list, get, history, templates) and finds them in the schema.
	var list []domain.Rule
	if err := h.asAgent(tok, "rules.list", `{}`, &list); err != nil || len(list) != 1 || list[0].ID != res.Rule.ID || list[0].Message != "Name who will review it." {
		t.Fatalf("%+v %v", list, err)
	}
	var got domain.RuleResult
	if err := h.asAgent(tok, "rules.get", `{"id":"`+res.Rule.ID+`"}`, &got); err != nil || got.Rule.Name != res.Rule.Name {
		t.Fatalf("%+v %v", got, err)
	}
	var ev []domain.RuleEvent
	if err := h.asAgent(tok, "rules.events", `{"id":"`+res.Rule.ID+`"}`, &ev); err != nil || len(ev) != 1 {
		t.Fatalf("%+v %v", ev, err)
	}
	var presets []domain.RulePreset
	if err := h.asAgent(tok, "rules.presets", `{}`, &presets); err != nil || len(presets) != len(domain.RulePresets) {
		t.Fatalf("%v %v", len(presets), err)
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil || len(sc.Rules) != 1 || sc.Rules[0].ID != res.Rule.ID || strings.Join(sc.Rules[0].When.ExecutorKinds, ",") != "agent" {
		t.Fatalf("%+v %v", sc.Rules, err)
	}
	for _, m := range sc.Methods {
		for _, banned := range []string{"rules.create", "rules.update", "rules.archive", "rules.restore", "rules.adopt"} {
			if m == banned {
				t.Errorf("the agent is told it may call %s", m)
			}
		}
	}

	// And changes none of it.
	for method, in := range map[string]string{
		"rules.create":  `{"operationId":"wire-rule-agt1","name":"Mine","requires":["context"]}`,
		"rules.update":  `{"operationId":"wire-rule-agt2","id":"` + res.Rule.ID + `","expectedRevision":"1","name":"Mine"}`,
		"rules.archive": `{"operationId":"wire-rule-agt3","id":"` + res.Rule.ID + `","expectedRevision":"1"}`,
		"rules.restore": `{"operationId":"wire-rule-agt4","id":"` + res.Rule.ID + `","expectedRevision":"1"}`,
		"rules.adopt":   `{"operationId":"wire-rule-agt5","presetId":"estimate-agent-work"}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}

	// A person adopts a template over the wire; the result carries where it came from.
	var adopted domain.RuleResult
	if err := h.asPerson("rules.adopt", `{"operationId":"wire-rule-0002","presetId":"bugs-say-how-to-reproduce"}`, &adopted); err != nil || adopted.Rule.AdoptedFrom == nil || adopted.Rule.AdoptedFrom.ID != "bugs-say-how-to-reproduce" {
		t.Fatalf("%+v %v", adopted, err)
	}

	// Readiness over the wire names the rule behind each requirement, for a person and an agent alike.
	var issue domain.Issue
	if err := h.asPerson("issues.create", `{"operationId":"wire-rule-iss1","title":"A bug"}`, &issue); err != nil {
		t.Fatal(err)
	}
	upd, _ := json.Marshal(map[string]any{"operationId": "wire-rule-iss2", "id": issue.ID, "expectedRevision": fmt.Sprint(issue.Revision), "type": "bug"})
	if err := h.asPerson("issues.update", string(upd), &issue); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"person", "agent"} {
		var rd domain.Readiness
		var err error
		if who == "person" {
			err = h.asPerson("issues.readiness", `{"id":"`+issue.ID+`"}`, &rd)
		} else {
			err = h.asAgent(tok, "issues.readiness", `{"id":"`+issue.ID+`"}`, &rd)
		}
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, m := range rd.Missing {
			if m.Rule == adopted.Rule.ID && m.Field == "context" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: readiness does not name the rule: %+v", who, rd.Missing)
		}
	}
}
