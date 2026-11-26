package localapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

// No test in this package may touch a real keychain.
func init() { SecretStore = func() secrets.Store { return secrets.NewMemory() } }

const apiSecret = "lin_api_ABCDEF0123456789abcdef"

func TestSecretsOverTheWireNeverReturnTheSecret(t *testing.T) {
	h := newHarness(t)
	var rec domain.ServiceSecret
	if err := h.asPerson("secrets.add", `{"operationId":"sec-add-0001","service":"linear","label":"team","declaredScopes":["read"],"secret":"`+apiSecret+`"}`, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Status != "stored" {
		t.Fatalf("%+v", rec)
	}
	responses := []string{}
	grab := func(method, input string) {
		var raw json.RawMessage
		if err := h.asPerson(method, input, &raw); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		responses = append(responses, string(raw))
	}
	grab("secrets.list", ``)
	grab("secrets.events", `{"id":"`+rec.ID+`"}`)
	grab("secrets.replace", `{"operationId":"sec-rep-0001","id":"`+rec.ID+`","secret":"`+apiSecret+`-v2"}`)
	grab("secrets.list", ``)
	grab("hello", ``)
	grab("export.create", `{}`)
	for i, r := range responses {
		if strings.Contains(r, apiSecret) {
			t.Fatalf("response %d carries the secret: %s", i, r)
		}
	}
	// a field the request does not define is refused, not ignored
	if err := h.asPerson("secrets.add", `{"operationId":"sec-add-0002","service":"linear","label":"x","secret":"`+apiSecret+`","reveal":true}`, nil); err == nil {
		t.Fatal("unknown field accepted")
	}
	// and a refused request does not echo the secret in its error
	err := h.asPerson("secrets.add", `{"operationId":"sec-add-0003","service":"nope","label":"x","secret":"`+apiSecret+`"}`, nil)
	if err == nil || strings.Contains(err.Error(), apiSecret) {
		t.Fatalf("%v", err)
	}
	if err := h.asPerson("secrets.remove", `{"operationId":"sec-rm-0001","id":"`+rec.ID+`"}`, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAnAgentCannotTouchCredentialsAtAll(t *testing.T) {
	h := newHarness(t)
	var rec domain.ServiceSecret
	if err := h.asPerson("secrets.add", `{"operationId":"sec-add-0101","service":"github","label":"main","secret":"`+apiSecret+`"}`, &rec); err != nil {
		t.Fatal(err)
	}
	agent := h.newAgent("worker")
	tok := h.credential(agent, "").Secret
	calls := map[string]string{
		"secrets.list":    ``,
		"secrets.events":  `{"id":"` + rec.ID + `"}`,
		"secrets.add":     `{"operationId":"sec-agent-add1","service":"github","label":"mine","secret":"` + apiSecret + `-agent"}`,
		"secrets.replace": `{"operationId":"sec-agent-rep1","id":"` + rec.ID + `","secret":"` + apiSecret + `-agent"}`,
		"secrets.remove":  `{"operationId":"sec-agent-rm01","id":"` + rec.ID + `"}`,
	}
	for m, in := range calls {
		if err := h.asAgent(tok, m, in, nil); err == nil {
			t.Errorf("an agent was allowed %s", m)
		}
	}
	var list []domain.ServiceSecret
	if err := h.asPerson("secrets.list", ``, &list); err != nil || len(list) != 1 || list[0].Status != "stored" {
		t.Fatalf("the agent changed something: %+v %v", list, err)
	}
	// an agent is not even told these methods exist
	var hello Hello
	h.asAgent(tok, "hello", ``, &hello)
	for _, m := range hello.Capabilities {
		if strings.HasPrefix(m, "secrets.") {
			t.Errorf("an agent is shown %s", m)
		}
	}
}
