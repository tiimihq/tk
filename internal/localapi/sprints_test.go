package localapi

import (
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestSprintsOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Planner")
	tok := h.credential(agent, "").Secret
	var hi Hello
	if err := h.asPerson("hello", `{}`, &hi); err != nil {
		t.Fatal(err)
	}
	me := hi.Actor.ID

	var sp domain.Sprint
	if err := h.asPerson("sprints.create", `{"operationId":"wire-spr-0001","name":"Sprint 1","goal":"Ship it","startDay":"2099-01-04","endDay":"2099-01-17","timezone":"Europe/London","capacity":{"humanPoints":20}}`, &sp); err != nil || sp.State != "planned" || sp.Revision != 1 || *sp.Capacity.HumanPoints != 20 {
		t.Fatalf("%+v %v", sp, err)
	}
	if err := h.asPerson("sprints.create", `{"operationId":"wire-spr-0002","name":"x","startDay":"2099-02-01","endDay":"2099-02-07","timezone":"UTC","velocity":9}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}
	var issue domain.Issue
	if err := h.asPerson("issues.create", `{"operationId":"wire-spr-iss01","title":"Wire the sprint work"}`, &issue); err != nil {
		t.Fatal(err)
	}
	if err := h.asPerson("issues.update", `{"operationId":"wire-spr-upd01","id":"`+issue.ID+`","expectedRevision":"1","executorId":"`+me+`","storyPoints":3}`, &issue); err != nil {
		t.Fatal(err)
	}
	var det domain.SprintDetail
	if err := h.asPerson("sprints.add_issues", `{"operationId":"wire-spr-add01","sprintId":"`+sp.ID+`","issueIds":["`+issue.ID+`"]}`, &det); err != nil || det.Totals.HumanPoints != 3 || len(det.Members) != 1 {
		t.Fatalf("%+v %v", det, err)
	}

	// An agent can read sprints and cannot touch one.
	for method, in := range map[string]string{
		"sprints.create":        `{"operationId":"wire-spr-agnt1","name":"Mine","startDay":"2099-05-01","endDay":"2099-05-07","timezone":"UTC"}`,
		"sprints.update":        `{"operationId":"wire-spr-agnt2","id":"` + sp.ID + `","expectedRevision":"1","name":"x"}`,
		"sprints.add_issues":    `{"operationId":"wire-spr-agnt3","sprintId":"` + sp.ID + `","issueIds":["` + issue.ID + `"]}`,
		"sprints.remove_issues": `{"operationId":"wire-spr-agnt4","sprintId":"` + sp.ID + `","issueIds":["` + issue.ID + `"]}`,
		"sprints.start":         `{"operationId":"wire-spr-agnt5","id":"` + sp.ID + `","expectedRevision":"2"}`,
		"sprints.close":         `{"operationId":"wire-spr-agnt6","id":"` + sp.ID + `","expectedRevision":"2"}`,
		"sprints.cancel":        `{"operationId":"wire-spr-agnt7","id":"` + sp.ID + `","expectedRevision":"2","reason":"x"}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var list []domain.SprintSummary
	if err := h.asAgent(tok, "sprints.list", `{}`, &list); err != nil || len(list) != 1 || list[0].Totals.HumanPoints != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	if err := h.asAgent(tok, "sprints.get", `{"id":"`+sp.ID+`"}`, &det); err != nil || len(det.Members) != 1 {
		t.Fatalf("%+v %v", det, err)
	}
	var res domain.Results
	if err := h.asAgent(tok, "issues.search", `{"sprintId":"`+sp.ID+`","limit":10}`, &res); err != nil || len(res.Issues) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := h.asAgent(tok, "sprints.report", `{"id":"`+sp.ID+`"}`, nil); err == nil {
		t.Fatal("a planned sprint has no report")
	}
	// Starting needs the window not to have passed; this sprint is far in the future, so it can start early.
	if err := h.asPerson("sprints.start", `{"operationId":"wire-spr-start1","id":"`+sp.ID+`","expectedRevision":"1"}`, &det); err != nil || det.State != "active" || det.Committed == nil || det.Committed.Totals.HumanPoints != 3 {
		t.Fatalf("%+v %v", det, err)
	}
	var rep domain.SprintReport
	if err := h.asPerson("sprints.close", `{"operationId":"wire-spr-clos01","id":"`+sp.ID+`","expectedRevision":"2","carryover":{"default":"backlog"},"note":"ok"}`, &rep); err != nil || rep.State != "closed" || rep.Closing.Returned != 1 || !rep.Closing.Early {
		t.Fatalf("%+v %v", rep, err)
	}
	var ev []domain.SprintEvent
	if err := h.asAgent(tok, "sprints.events", `{"id":"`+sp.ID+`"}`, &ev); err != nil || len(ev) < 4 {
		t.Fatalf("%+v %v", ev, err)
	}
	if err := h.asAgent(tok, "sprints.report", `{"id":"`+sp.ID+`"}`, &rep); err != nil || rep.Closing.Note != "ok" {
		t.Fatalf("%+v %v", rep, err)
	}
}
