package localapi

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestAnAgentFilesWorkThroughTheServiceAndLearnsTheRulesFromTheSchema(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Filer")
	tok := h.credential(agent, "").Secret

	// discovery: the schema is for this caller, lists only what it may call, and says what it may not do
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	if sc.Actor.Kind != "agent" || sc.Actor.ID != agent.ID {
		t.Fatalf("%+v", sc.Actor)
	}
	has := func(m string) bool {
		for _, x := range sc.Methods {
			if x == m {
				return true
			}
		}
		return false
	}
	if !has("issues.file") || !has("schema.describe") || !has("issues.merge_duplicate") || has("secrets.add") || has("connections.add") || has("teammates.create_agent") {
		t.Fatalf("methods: %v", sc.Methods)
	}
	for _, r := range sc.Transitions {
		if r.From == "triage" && r.To == "canceled" && r.Allowed {
			t.Fatal("the schema says an agent may cancel")
		}
	}

	// file, with provenance fields the agent has no right to: every problem comes back at once, over the wire
	err := h.asAgent(tok, "issues.file", `{"operationId":"wire-file-0001","title":"","type":"saga","sourceAttemptId":"nope"}`, nil)
	var de *domain.Error
	if e, ok := err.(*domain.Error); ok {
		de = e
	}
	if de == nil || de.Code != "validation_failed" {
		t.Fatalf("%v", err)
	}
	raw, _ := json.Marshal(de.Details)
	if !strings.Contains(string(raw), `"field":"title"`) || !strings.Contains(string(raw), `"field":"type"`) {
		t.Fatalf("problems did not survive the wire: %s", raw)
	}

	var filed domain.Filed
	if err = h.asAgent(tok, "issues.file", `{"operationId":"wire-file-0002","title":"Login timeout on slow networks","dedupeKey":"k1","acceptance":["a user can log in on 2G"]}`, &filed); err != nil {
		t.Fatal(err)
	}
	if filed.Outcome != "created" || filed.Issue.Status != "triage" || filed.Issue.CreatorID != agent.ID {
		t.Fatalf("%+v", filed)
	}
	var again domain.Filed
	if err = h.asAgent(tok, "issues.file", `{"operationId":"wire-file-0003","title":"Login timeout (again)","dedupeKey":"k1"}`, &again); err != nil || again.Outcome != "existing" || again.Issue.ID != filed.Issue.ID {
		t.Fatalf("%+v %v", again, err)
	}
	var second domain.Filed
	if err = h.asAgent(tok, "issues.file", `{"operationId":"wire-file-0004","title":"Fix login timeout"}`, &second); err != nil || len(second.Similar) != 1 || second.Similar[0].ID != filed.Issue.ID {
		t.Fatalf("%+v %v", second, err)
	}

	// the agent folds its own duplicate in; a person reads the provenance of both ends
	var merged domain.Merged
	in := `{"operationId":"wire-merge-001","id":"` + second.Issue.ID + `","intoId":"` + filed.Issue.ID + `","expectedRevision":"` + strconv.FormatInt(second.Issue.Revision, 10) + `","reason":"filed it twice"}`
	if err = h.asAgent(tok, "issues.merge_duplicate", in, &merged); err != nil || merged.Duplicate.Status != "canceled" {
		t.Fatalf("%+v %v", merged, err)
	}
	var pv domain.Provenance
	if err = h.asPerson("issues.provenance", `{"id":"`+second.Issue.ID+`"}`, &pv); err != nil || pv.MergedInto == nil || pv.MergedInto.IntoID != filed.Issue.ID || *pv.FiledVia != "agent" {
		t.Fatalf("%+v %v", pv, err)
	}

	// a credential without the create scope cannot file, and cannot see the filing methods
	reader := h.credential(h.newAgent("Reader"), `,"scopes":["issues:read"]`).Secret
	if err = h.asAgent(reader, "issues.file", `{"operationId":"wire-file-0005","title":"Nope"}`, nil); err == nil || errCode(err) != "scope_denied" {
		t.Fatalf("%v", err)
	}
	var rsc domain.Schema
	if err = h.asAgent(reader, "schema.describe", `{}`, &rsc); err != nil {
		t.Fatal(err)
	}
	for _, m := range rsc.Methods {
		if m == "issues.file" || m == "issues.merge_duplicate" {
			t.Fatalf("a read-only credential is shown %s", m)
		}
	}
}
