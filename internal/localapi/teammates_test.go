package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestTeammatesOverTheSocket(t *testing.T) {
	dir := shortDir(t)
	defer startService(t, dir)()
	client := NewClient(dir)
	var h Hello
	rawCall(t, client, "", "hello", "", &h)
	call := func(method, input string, out any) error {
		return rawCall(t, client, h.WorkspaceID, method, input, out)
	}

	var roster []domain.Teammate
	if err := call("teammates.list", `{}`, &roster); err != nil || len(roster) != 1 || roster[0].Kind != "human" || roster[0].Name != "You" || roster[0].ID != h.Actor.ID {
		t.Fatalf("%+v %v", roster, err)
	}
	var atlas domain.Teammate
	in := `{"operationId":"sock-agent-001","name":"Atlas","role":"Backend","profile":{"harness":"claude-code","provider":"anthropic","model":"claude-sonnet","maxConcurrent":2}}`
	if err := call("teammates.create_agent", in, &atlas); err != nil {
		t.Fatal(err)
	}
	if atlas.Kind != "agent" || *atlas.StewardID != h.Actor.ID || atlas.Profile.Revision != 1 || atlas.Profile.Verified || atlas.Profile.MaxConcurrent != 2 {
		t.Fatalf("%+v", atlas)
	}
	// A retry is the same agent. The body can never name who is acting or who the steward's steward is.
	var again domain.Teammate
	if err := call("teammates.create_agent", in, &again); err != nil || again.ID != atlas.ID {
		t.Fatalf("%+v %v", again, err)
	}
	if err := call("teammates.create_agent", `{"operationId":"sock-agent-002","name":"X","profile":{"harness":"codex"},"creatorId":"someone-else"}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}

	var revised domain.Teammate
	if err := call("teammates.set_profile", `{"operationId":"sock-prof-0001","id":"`+atlas.ID+`","profile":{"harness":"claude-code","provider":"anthropic","model":"claude-opus","maxConcurrent":2}}`, &revised); err != nil || revised.Profile.Revision != 2 {
		t.Fatalf("%+v %v", revised, err)
	}
	// Revisions travel as numbers; the history is complete and newest first.
	var revs []domain.Profile
	if err := call("teammates.profiles", `{"id":"`+atlas.ID+`"}`, &revs); err != nil || len(revs) != 2 || revs[1].Model != "claude-sonnet" {
		t.Fatalf("%+v %v", revs, err)
	}
	var events []map[string]any
	raw, _ := client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: "teammates.events", Input: json.RawMessage(`{"id":"` + atlas.ID + `"}`)})
	json.Unmarshal(raw, &events)
	if len(events) != 2 || events[0]["kind"] != "profile_revised" || events[0]["id"] == nil {
		t.Fatalf("%v", events)
	}

	var res domain.DeactivationResult
	if err := call("teammates.deactivate", `{"operationId":"sock-deact-001","id":"`+atlas.ID+`","reason":"testing"}`, &res); err != nil || res.Teammate.Active || res.ReleasedClaims != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := call("teammates.list", `{"kind":"agent"}`, &roster); err != nil || len(roster) != 0 {
		t.Fatalf("%+v %v", roster, err)
	}
	if err := call("teammates.list", `{"kind":"agent","includeInactive":true}`, &roster); err != nil || len(roster) != 1 || roster[0].Active {
		t.Fatalf("%+v %v", roster, err)
	}
	// Structured errors carry codes a client can act on.
	err := call("teammates.deactivate", `{"operationId":"sock-deact-002","id":"`+h.Actor.ID+`"}`, nil)
	if de := new(domain.Error); !errors.As(err, &de) || de.Code != "validation_failed" {
		t.Fatalf("%v", err)
	}
	var back domain.Teammate
	if err := call("teammates.reactivate", `{"operationId":"sock-react-001","id":"`+atlas.ID+`"}`, &back); err != nil || !back.Active {
		t.Fatalf("%+v %v", back, err)
	}
	if err := call("teammates.get", `{"id":"`+atlas.ID+`"}`, &back); err != nil || back.Profile == nil || back.Profile.Revision != 2 {
		t.Fatalf("%+v %v", back, err)
	}
}
