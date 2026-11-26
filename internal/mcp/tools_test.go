package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

func inList(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Every tool is backed by a method the service implements, and an agent could be allowed it. Otherwise the
// tool would be listed for nobody or fail on every call.
func TestEveryToolMapsToAServiceMethodAnAgentMayCall(t *testing.T) {
	seenName, seenMethod := map[string]bool{}, map[string]bool{}
	for _, tool := range Tools {
		if seenName[tool.Name] || seenMethod[tool.Method] {
			t.Errorf("%s: duplicate name or method", tool.Name)
		}
		seenName[tool.Name], seenMethod[tool.Method] = true, true
		if !inList(localapi.Capabilities, tool.Method) {
			t.Errorf("%s: the service has no method %q", tool.Name, tool.Method)
		}
		a, known := domain.AccessFor(tool.Method)
		if !known || a.HumanOnly {
			t.Errorf("%s: method %q is closed to agents; an MCP tool for it can never work", tool.Name, tool.Method)
		}
		if tool.Name != ToolNameFor(tool.Method) {
			t.Errorf("%s: name does not follow the method %q (want %s)", tool.Name, tool.Method, ToolNameFor(tool.Method))
		}
		if tool.Description == "" || tool.Title == "" {
			t.Errorf("%s: a tool the model cannot read about is a tool it misuses", tool.Name)
		}
	}
}

// Nothing a person alone may do is reachable, and the dangerous ones are named so a refactor cannot add them.
func TestNoToolReachesAPersonsMethod(t *testing.T) {
	for _, tool := range Tools {
		for _, banned := range []string{"secrets.", "fields.create", "fields.update", "fields.archive", "fields.restore", "reviews.accept", "reviews.return", "reviews.reopen",
			"teammates.issue_credential", "teammates.create_agent", "export.", "backup.", "connections.", "budgets.set", "pricing.", "service.", "legacy.", "attempts.answer", "attempts.cancel", "issues.create"} {
			if strings.HasPrefix(tool.Method, banned) {
				t.Errorf("%s exposes %s", tool.Name, tool.Method)
			}
		}
	}
}

func TestRequiredArgumentsExistInTheSchemaAndWriteToolsAreMarked(t *testing.T) {
	for _, tool := range Tools {
		props, _ := tool.InputSchema()["properties"].(map[string]any)
		for _, r := range tool.Required {
			if _, ok := props[r]; !ok {
				t.Errorf("%s requires %q, which is not an input of %s", tool.Name, r, tool.Method)
			}
		}
		if tool.Input == nil && len(tool.Required) > 0 {
			t.Errorf("%s requires arguments but takes none", tool.Name)
		}
		if tool.ReadOnly && tool.HasOperationID() {
			t.Errorf("%s is read-only but takes an operation ID", tool.Name)
		}
	}
	for _, name := range []string{"tiimi_issues_file", "tiimi_issues_update", "tiimi_issues_claim", "tiimi_reviews_submit"} {
		tool, _ := ToolByName(name)
		if tool.ReadOnly || !tool.HasOperationID() {
			t.Errorf("%s must be a change that takes an operation ID", name)
		}
	}
}

func TestSchemaMatchesTheServiceInputTypes(t *testing.T) {
	up, _ := ToolByName("tiimi_issues_update")
	s := up.InputSchema()
	props := s["properties"].(map[string]any)
	for _, want := range []string{"id", "expectedRevision", "title", "customFields", "operationId"} {
		if _, ok := props[want]; !ok {
			t.Errorf("issues.update schema lacks %q", want)
		}
	}
	if s["additionalProperties"] != false {
		t.Error("unknown properties must be refused, as the service refuses them")
	}
	rev := props["expectedRevision"].(map[string]any)
	if !reflect.DeepEqual(rev["type"], []string{"string", "integer"}) {
		t.Errorf("a revision is a string on the wire but agents send numbers: %v", rev["type"])
	}
	if d := props["operationId"].(map[string]any)["description"]; !strings.Contains(d.(string), "Optional") {
		t.Error("the operation ID must be described as optional, since the server supplies one")
	}
	if !reflect.DeepEqual(s["required"], []string{"id", "expectedRevision"}) {
		t.Errorf("required = %v", s["required"])
	}
	// The schema must survive JSON encoding: a client receives it as JSON.
	for _, tool := range Tools {
		if _, err := json.Marshal(tool.InputSchema()); err != nil {
			t.Errorf("%s: schema does not encode: %v", tool.Name, err)
		}
	}
	// Embedded structs are flattened as encoding/json does, so a session's own fields are inputs.
	att, _ := ToolByName("tiimi_attempts_attach_session")
	if p := att.InputSchema()["properties"].(map[string]any); p["harness"] == nil || p["externalId"] == nil || p["SessionInput"] != nil {
		t.Errorf("attach_session properties = %v", p)
	}
	none, _ := ToolByName("tiimi_schema_describe")
	if p := none.InputSchema()["properties"].(map[string]any); len(p) != 0 {
		t.Error("a tool without arguments takes no properties")
	}
}

func TestSchemaOfShapes(t *testing.T) {
	type inner struct {
		N int64 `json:"n,string"`
	}
	type sample struct {
		S    string            `json:"s"`
		B    bool              `json:"b"`
		F    float64           `json:"f"`
		L    []inner           `json:"l"`
		M    map[string]string `json:"m"`
		Raw  json.RawMessage   `json:"raw"`
		Skip string            `json:"-"`
		priv string
		Any  any `json:"any"`
	}
	_ = sample{}.priv
	s := SchemaOf(reflect.TypeOf(sample{}))
	props := s["properties"].(map[string]any)
	if _, has := props["Skip"]; has || len(props) != 7 {
		t.Errorf("properties = %v", props)
	}
	if props["s"].(map[string]any)["type"] != "string" || props["b"].(map[string]any)["type"] != "boolean" || props["f"].(map[string]any)["type"] != "number" {
		t.Error("scalar types wrong")
	}
	l := props["l"].(map[string]any)
	if l["type"] != "array" {
		t.Error("slice is an array")
	}
	item := l["items"].(map[string]any)["properties"].(map[string]any)["n"].(map[string]any)
	if !reflect.DeepEqual(item["type"], []string{"string", "integer"}) {
		t.Errorf("nested string int: %v", item)
	}
	if props["m"].(map[string]any)["type"] != "object" {
		t.Error("map is an object")
	}
	if len(props["raw"].(map[string]any)) != 0 {
		t.Error("raw JSON accepts anything")
	}
}

func TestFixStringInts(t *testing.T) {
	type inner struct {
		N int64 `json:"n,string"`
	}
	type in struct {
		Rev   int64            `json:"rev,string"`
		Plain int64            `json:"plain"`
		Name  string           `json:"name"`
		List  []inner          `json:"list"`
		Map   map[string]inner `json:"map"`
		One   *inner           `json:"one"`
	}
	v := map[string]any{
		"rev": float64(7), "plain": float64(3), "name": "x",
		"list": []any{map[string]any{"n": float64(1)}, map[string]any{"n": "2"}},
		"map":  map[string]any{"k": map[string]any{"n": float64(9)}},
		"one":  map[string]any{"n": float64(4)},
	}
	FixStringInts(reflect.TypeOf(in{}), v)
	if v["rev"] != "7" {
		t.Errorf("rev = %#v", v["rev"])
	}
	if v["plain"] != float64(3) {
		t.Errorf("a plain integer must stay a number: %#v", v["plain"])
	}
	if v["list"].([]any)[0].(map[string]any)["n"] != "1" || v["list"].([]any)[1].(map[string]any)["n"] != "2" {
		t.Errorf("list = %#v", v["list"])
	}
	if v["map"].(map[string]any)["k"].(map[string]any)["n"] != "9" || v["one"].(map[string]any)["n"] != "4" {
		t.Errorf("map/pointer = %#v %#v", v["map"], v["one"])
	}
	// A fractional number is not silently truncated: the service refuses it.
	f := map[string]any{"rev": 1.5}
	FixStringInts(reflect.TypeOf(in{}), f)
	if f["rev"] != 1.5 {
		t.Errorf("a fraction was changed: %#v", f["rev"])
	}
}

// A field the service's input type does not mark omitempty is one the service expects; if a tool does not
// list it as required, a model can omit it and only learn from a refusal. Listed here are tools whose
// untagged fields are optional anyway, with the reason.
func TestRequiredListCoversEveryNonOptionalInput(t *testing.T) {
	optional := map[string]string{
		"tiimi_issues_update.*":         "an update names only what it changes",
		"tiimi_issues_file.*":           "filing takes optional fields beyond the title",
		"tiimi_attempts_record.text":    "a note may be empty when the kind says it all",
		"tiimi_attempts_start.sessions": "optional",
	}
	for _, tool := range Tools {
		if tool.Input == nil || tool.Input.Kind() != reflect.Struct || strings.HasSuffix(tool.Input.Name(), "Query") || tool.Name == "tiimi_issues_search" {
			continue
		}
		if _, ok := optional[tool.Name+".*"]; ok {
			continue
		}
		for _, f := range fieldsOf(tool.Input) {
			if f.name == "operationId" {
				continue
			}
			if _, ok := optional[tool.Name+"."+f.name]; ok {
				continue
			}
			if strings.Contains(tagOf(tool.Input, f.name), "omitempty") {
				continue
			}
			if !inList(tool.Required, f.name) {
				t.Errorf("%s: input field %q has no omitempty but is not listed as required", tool.Name, f.name)
			}
		}
	}
}

// tagOf finds the json tag of a (possibly embedded) field by its JSON name.
func tagOf(t reflect.Type, name string) string {
	for n := 0; n < t.NumField(); n++ {
		f := t.Field(n)
		tag := f.Tag.Get("json")
		if f.Anonymous && tag == "" {
			if s := tagOf(f.Type, name); s != "" {
				return s
			}
			continue
		}
		if strings.Split(tag, ",")[0] == name {
			return tag
		}
	}
	return ""
}
