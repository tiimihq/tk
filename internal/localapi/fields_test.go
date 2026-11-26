package localapi

import (
	"strconv"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestAnAgentDiscoversAndFillsCustomFieldsThroughTheService(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Filler")
	tok := h.credential(agent, "").Secret

	// only a person defines fields
	if err := h.asAgent(tok, "fields.create", `{"operationId":"wire-fld-agent","label":"Mine","type":"text"}`, nil); err == nil {
		t.Fatal("an agent defined a field")
	}
	var risk domain.FieldDef
	if err := h.asPerson("fields.create", `{"operationId":"wire-fld-0001","label":"Risk","type":"select","options":[{"label":"Low"},{"label":"High"}],"required":{"onReady":true}}`, &risk); err != nil {
		t.Fatal(err)
	}
	var locked domain.FieldDef
	if err := h.asPerson("fields.create", `{"operationId":"wire-fld-0002","label":"Budget code","type":"text","agentEditable":false}`, &locked); err != nil {
		t.Fatal(err)
	}

	// discovery: the agent learns the field, its options, that it is required for Ready, and what it may not touch
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	if len(sc.CustomFields) != 2 || sc.SchemaRevision != 2 {
		t.Fatalf("%+v", sc.CustomFields)
	}
	var seen domain.FieldDef
	for _, f := range sc.CustomFields {
		if f.ID == risk.ID {
			seen = f
		}
	}
	if seen.Required == nil || !seen.Required.OnReady || len(seen.Options) != 2 || seen.Type != "select" {
		t.Fatalf("%+v", seen)
	}
	var list domain.FieldList
	if err := h.asAgent(tok, "fields.list", `{}`, &list); err != nil || len(list.Fields) != 2 {
		t.Fatalf("%+v %v", list, err)
	}

	// it files with a value by ID; the locked field is refused with the field named
	var filed domain.Filed
	in := `{"operationId":"wire-fld-file1","title":"Fill fields","customFields":{"` + risk.ID + `":"` + seen.Options[1].ID + `"}}`
	if err := h.asAgent(tok, "issues.file", in, &filed); err != nil || filed.Issue.CustomFields[risk.ID] != seen.Options[1].ID {
		t.Fatalf("%+v %v", filed, err)
	}
	err := h.asAgent(tok, "issues.update", `{"operationId":"wire-fld-upd01","id":"`+filed.Issue.ID+`","expectedRevision":"1","customFields":{"`+locked.ID+`":"X"}}`, nil)
	if de, ok := err.(*domain.Error); !ok || de.Code != "permission_denied" || de.Field != "customFields."+locked.ID {
		t.Fatalf("%v", err)
	}

	// a rename does not disturb the agent's next call; it sees the new revision
	var renamed domain.FieldDef
	if err = h.asPerson("fields.update", `{"operationId":"wire-fld-ren01","id":"`+risk.ID+`","expectedRevision":"`+strconv.FormatInt(risk.Revision, 10)+`","label":"Delivery risk"}`, &renamed); err != nil {
		t.Fatal(err)
	}
	var sc2 domain.Schema
	h.asAgent(tok, "schema.describe", `{}`, &sc2)
	if sc2.SchemaRevision != 3 {
		t.Fatalf("revision %d", sc2.SchemaRevision)
	}
	var again domain.Issue
	if err = h.asAgent(tok, "issues.update", `{"operationId":"wire-fld-upd02","id":"`+filed.Issue.ID+`","expectedRevision":"1","customFields":{"`+risk.ID+`":"`+seen.Options[0].ID+`"}}`, &again); err != nil || again.CustomFields[risk.ID] != seen.Options[0].ID {
		t.Fatalf("%+v %v", again, err)
	}

	// readiness names the field the same way for everyone
	var ready domain.Readiness
	if err = h.asAgent(tok, "issues.readiness", `{"id":"`+filed.Issue.ID+`"}`, &ready); err != nil {
		t.Fatal(err)
	}
	for _, m := range ready.Missing {
		if m.Field == "customFields."+risk.ID {
			t.Fatal("the risk field was filled in")
		}
	}
	// search by the field over the wire
	var res domain.Results
	if err = h.asAgent(tok, "issues.search", `{"fieldId":"`+risk.ID+`","fieldValue":"`+seen.Options[0].ID+`","limit":10}`, &res); err != nil || len(res.Issues) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}
