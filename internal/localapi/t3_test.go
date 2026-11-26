package localapi

import (
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestT3LinkOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Triager")
	tok := h.credential(agent, "").Secret

	// A person sees "not linked", and can read the (empty) history.
	var st domain.T3Status
	if err := h.asPerson("t3.status", `{}`, &st); err != nil || st.Linked || st.Link != nil {
		t.Fatalf("%+v %v", st, err)
	}
	var ev []domain.T3Event
	if err := h.asPerson("t3.events", `{}`, &ev); err != nil || len(ev) != 0 {
		t.Fatalf("%+v %v", ev, err)
	}
	// Checking a link that does not exist is a plain refusal, not a network call.
	if err := h.asPerson("t3.check", `{"operationId":"wire-t3-0001"}`, nil); err == nil {
		t.Fatal("checked a link that does not exist")
	}
	// A connect that names a credential that does not exist is refused before any network.
	if err := h.asPerson("t3.connect", `{"operationId":"wire-t3-0002","address":"http://127.0.0.1:1","secretId":"nope"}`, nil); err == nil {
		t.Fatal("connected with a credential that does not exist")
	}
	// An unknown field is refused, so no one can smuggle a token in.
	if err := h.asPerson("t3.connect", `{"operationId":"wire-t3-0003","address":"http://127.0.0.1:1","secretId":"x","token":"t3tok_leak"}`, nil); err == nil {
		t.Fatal("a token field was accepted")
	}

	// An agent can do none of it, whatever its scopes, and the method is not even offered to it.
	for method, in := range map[string]string{
		"t3.status":     `{}`,
		"t3.events":     `{}`,
		"t3.connect":    `{"operationId":"wire-t3-agt1","address":"http://127.0.0.1:1","secretId":"x"}`,
		"t3.check":      `{"operationId":"wire-t3-agt2"}`,
		"t3.disconnect": `{"operationId":"wire-t3-agt3"}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	for _, m := range sc.Methods {
		if len(m) > 3 && m[:3] == "t3." {
			t.Errorf("the agent is told it may call %s", m)
		}
	}
}

func TestRunMethodsOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Runner")
	tok := h.credential(agent, "").Secret

	var runs []domain.Run
	if err := h.asPerson("dispatch.list", `{}`, &runs); err != nil || len(runs) != 0 {
		t.Fatalf("%+v %v", runs, err)
	}
	// Without a link nothing can be asked of T3 or started in it.
	for method, in := range map[string]string{
		"t3.options":      `{}`,
		"t3.set_launch":   `{"operationId":"wire-run-0001","enabled":true}`,
		"dispatch.launch": `{"operationId":"wire-run-0002","issueId":"nope","t3ProjectId":"p","instance":"i","model":"m","runtimeMode":"r"}`,
	} {
		if err := h.asPerson(method, in, nil); err == nil {
			t.Errorf("%s worked with no T3 link", method)
		}
	}
	// A launch must name where, which model and how much it may do: there are no defaults.
	for name, in := range map[string]string{
		"no place":   `{"operationId":"wire-run-0003","issueId":"x","instance":"i","model":"m","runtimeMode":"r"}`,
		"no mode":    `{"operationId":"wire-run-0004","issueId":"x","t3ProjectId":"p","instance":"i","model":"m"}`,
		"no model":   `{"operationId":"wire-run-0005","issueId":"x","t3ProjectId":"p","instance":"i","runtimeMode":"r"}`,
		"both":       `{"operationId":"wire-run-0006","issueId":"x","t3ProjectId":"p","scratch":true,"instance":"i","model":"m","runtimeMode":"r"}`,
		"a surprise": `{"operationId":"wire-run-0007","issueId":"x","t3ProjectId":"p","instance":"i","model":"m","runtimeMode":"r","autoApprove":true}`,
	} {
		if err := h.asPerson("dispatch.launch", in, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := h.asPerson("dispatch.get", `{"id":"run_nope"}`, nil); err == nil {
		t.Fatal("a run that does not exist")
	}

	// No agent can start, stop, list or read a run, whatever its scopes.
	for method, in := range map[string]string{
		"t3.options":         `{}`,
		"t3.set_launch":      `{"operationId":"wire-run-agt1","enabled":true}`,
		"dispatch.launch":    `{"operationId":"wire-run-agt2","issueId":"x","t3ProjectId":"p","instance":"i","model":"m","runtimeMode":"r"}`,
		"dispatch.cancel":    `{"operationId":"wire-run-agt3","id":"run_x"}`,
		"dispatch.list":      `{}`,
		"dispatch.get":       `{"id":"run_x"}`,
		"dispatch.events":    `{"id":"run_x"}`,
		"dispatch.reconcile": `{}`,
	} {
		if err := h.asAgent(tok, method, in, nil); err == nil {
			t.Errorf("an agent called %s", method)
		}
	}
	var sc domain.Schema
	if err := h.asAgent(tok, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	for _, m := range sc.Methods {
		if strings.HasPrefix(m, "dispatch.") || m == "t3.options" || m == "t3.set_launch" {
			t.Errorf("the agent is told it may call %s", m)
		}
	}
}
