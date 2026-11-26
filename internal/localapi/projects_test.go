package localapi

import (
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestProjectsOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Planner")
	tok := h.credential(agent, "").Secret

	var p domain.Project
	if err := h.asPerson("projects.create", `{"operationId":"wire-prj-0001","name":"Notebook","objective":"Ship v1","targetDate":"2027-06-30","cover":{"sticker":"leaf","tone":"sage"}}`, &p); err != nil || p.Revision != 1 || p.Cover.Sticker != "leaf" {
		t.Fatalf("%+v %v", p, err)
	}
	var m domain.Milestone
	if err := h.asPerson("milestones.create", `{"operationId":"wire-mst-0001","projectId":"`+p.ID+`","name":"Beta"}`, &m); err != nil || m.State != "open" {
		t.Fatalf("%+v %v", m, err)
	}
	// An unknown field is refused, as everywhere else.
	if err := h.asPerson("projects.create", `{"operationId":"wire-prj-0002","name":"X","colour":"red"}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}

	// The agent can read and link work, and cannot define anything.
	for method, in := range map[string]string{
		"projects.create":      `{"operationId":"wire-prj-agent","name":"Mine"}`,
		"projects.update":      `{"operationId":"wire-prj-agnt2","id":"` + p.ID + `","expectedRevision":"1","name":"Mine"}`,
		"projects.archive":     `{"operationId":"wire-prj-agnt3","id":"` + p.ID + `","expectedRevision":"1"}`,
		"projects.restore":     `{"operationId":"wire-prj-agnt4","id":"` + p.ID + `","expectedRevision":"1"}`,
		"milestones.create":    `{"operationId":"wire-mst-agent","projectId":"` + p.ID + `","name":"x"}`,
		"milestones.update":    `{"operationId":"wire-mst-agnt2","id":"` + m.ID + `","expectedRevision":"1","name":"x"}`,
		"milestones.set_state": `{"operationId":"wire-mst-agnt3","id":"` + m.ID + `","expectedRevision":"1","state":"reached"}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var list []domain.ProjectSummary
	if err := h.asAgent(tok, "projects.list", `{}`, &list); err != nil || len(list) != 1 || list[0].Milestones != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	var d domain.ProjectDetail
	if err := h.asAgent(tok, "projects.get", `{"id":"`+p.ID+`"}`, &d); err != nil || len(d.Milestones) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil || len(sc.Projects) != 1 || sc.Projects[0].Milestones[0].ID != m.ID {
		t.Fatalf("%+v %v", sc.Projects, err)
	}
	var filed domain.Filed
	if err := h.asAgent(tok, "issues.file", `{"operationId":"wire-prj-file1","title":"Found a gap","projectId":"`+p.ID+`","milestoneId":"`+m.ID+`"}`, &filed); err != nil || filed.Issue.ProjectID == nil || *filed.Issue.ProjectID != p.ID {
		t.Fatalf("%+v %v", filed, err)
	}
	var res domain.Results
	if err := h.asAgent(tok, "issues.search", `{"projectId":"`+p.ID+`","limit":10}`, &res); err != nil || len(res.Issues) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := h.asPerson("projects.get", `{"id":"`+p.ID+`"}`, &d); err != nil || d.Progress.Issues != 1 || d.Milestones[0].Progress.Issues != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	var ev []domain.ProjectEvent
	if err := h.asPerson("projects.events", `{"id":"`+p.ID+`"}`, &ev); err != nil || len(ev) != 2 {
		t.Fatalf("%+v %v", ev, err)
	}
}
