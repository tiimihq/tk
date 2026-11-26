package localapi

import (
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestTemplatesOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Triager")
	tok := h.credential(agent, "").Secret

	var tp domain.Template
	if err := h.asPerson("templates.create", `{"operationId":"wire-tpl-0001","name":"Bug report","type":"bug","titlePrefix":"Bug:","body":"Steps:","priority":"high","acceptance":["Fixed"]}`, &tp); err != nil || tp.Revision != 1 || tp.Type != "bug" {
		t.Fatalf("%+v %v", tp, err)
	}
	// A template has no owner, executor, reviewer, status, policy or points to give: an unknown key is refused.
	for _, key := range []string{`"ownerId":"x"`, `"executorId":"x"`, `"reviewerId":"x"`, `"status":"ready"`, `"executionPolicy":"auto"`, `"storyPoints":3`, `"budget":1`} {
		if err := h.asPerson("templates.create", `{"operationId":"wire-tpl-bad","name":"Sneaky",`+key+`}`, nil); err == nil {
			t.Errorf("a template accepted %s", key)
		}
	}

	// An agent reads templates, finds them in the schema, and cannot define or change any.
	for method, in := range map[string]string{
		"templates.create":  `{"operationId":"wire-tpl-agt1","name":"Mine"}`,
		"templates.update":  `{"operationId":"wire-tpl-agt2","id":"` + tp.ID + `","expectedRevision":"1","name":"Mine"}`,
		"templates.archive": `{"operationId":"wire-tpl-agt3","id":"` + tp.ID + `","expectedRevision":"1"}`,
		"templates.restore": `{"operationId":"wire-tpl-agt4","id":"` + tp.ID + `","expectedRevision":"1"}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var list []domain.Template
	if err := h.asAgent(tok, "templates.list", `{}`, &list); err != nil || len(list) != 1 || list[0].ID != tp.ID {
		t.Fatalf("%+v %v", list, err)
	}
	var got domain.Template
	if err := h.asAgent(tok, "templates.get", `{"id":"`+tp.ID+`"}`, &got); err != nil || got.Body != "Steps:" {
		t.Fatalf("%+v %v", got, err)
	}
	var ev []domain.TemplateEvent
	if err := h.asAgent(tok, "templates.events", `{"id":"`+tp.ID+`"}`, &ev); err != nil || len(ev) != 1 {
		t.Fatalf("%+v %v", ev, err)
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil || len(sc.Templates) != 1 || sc.Templates[0].ID != tp.ID {
		t.Fatalf("%+v %v", sc.Templates, err)
	}
	for _, m := range sc.Methods {
		if m == "templates.create" || m == "templates.update" || m == "templates.archive" || m == "templates.restore" {
			t.Errorf("the agent is told it may call %s", m)
		}
	}

	// The agent files from the template: the result is in Triage, filed by the agent, with nothing granted.
	var filed domain.Filed
	if err := h.asAgent(tok, "issues.file", `{"operationId":"wire-tpl-file1","title":"Crash on save","templateId":"`+tp.ID+`"}`, &filed); err != nil {
		t.Fatal(err)
	}
	i := filed.Issue
	if i.Status != "triage" || i.Title != "Bug: Crash on save" || i.Type != "bug" || i.Priority != "high" || i.Description != "Steps:" || i.OwnerID != nil || i.ExecutorID != nil || i.ReviewerID != nil {
		t.Fatalf("%+v", i)
	}
	var prov domain.Provenance
	if err := h.asAgent(tok, "issues.provenance", `{"id":"`+i.ID+`"}`, &prov); err != nil || prov.Template == nil || prov.Template.TemplateID != tp.ID {
		t.Fatalf("%+v %v", prov, err)
	}
	if err := h.asAgent(tok, "issues.file", `{"operationId":"wire-tpl-file2","title":"x","templateId":"tpl_missing"}`, nil); err == nil {
		t.Fatal("a missing template was accepted")
	}
}
