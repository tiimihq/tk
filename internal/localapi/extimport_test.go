package localapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func ghPayload(n int, pad int) string {
	var recs []string
	for i := 1; i <= n; i++ {
		recs = append(recs, fmt.Sprintf(`{"number":%d,"repository_url":"https://api.github.com/repos/acme/web","title":"Issue %d","body":%q,"state":"open","comments":1}`, i, i, strings.Repeat("x", pad)))
	}
	return "[" + strings.Join(recs, ",") + "]"
}

func TestImportsOverTheWireAndOnlyAFileMayBeLarge(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Importer")
	tok := h.credential(agent, "").Secret

	var src []map[string]any
	if err := h.asPerson("imports.sources", `{}`, &src); err != nil || len(src) != 4 {
		t.Fatalf("%v %v", src, err)
	}
	// A file well over the ordinary 128 KiB request limit previews and applies, because it is a file.
	big := ghPayload(60, 4000)
	if len(big) < 200*1024 {
		t.Fatalf("the fixture is too small to prove anything: %d", len(big))
	}
	req := `{"source":"github","payload":` + big + `}`
	var pv domain.ImportPreview
	if err := h.asPerson("imports.preview", req, &pv); err != nil || pv.Create != 60 || pv.Total != 60 {
		t.Fatalf("%+v %v", pv, err)
	}
	// Applying needs the digest of what was previewed.
	if err := h.asPerson("imports.apply", `{"operationId":"wire-imp-0001","source":"github","payload":`+big+`}`, nil); err == nil {
		t.Fatal("an apply with no preview digest was accepted")
	}
	var run domain.ImportRun
	if err := h.asPerson("imports.apply", `{"operationId":"wire-imp-0002","source":"github","expectedDigest":"`+pv.Digest+`","payload":`+big+`}`, &run); err != nil || run.Created != 60 || run.State != "completed" {
		t.Fatalf("%+v %v", run, err)
	}
	var runs []domain.ImportRun
	if err := h.asPerson("imports.runs", `{}`, &runs); err != nil || len(runs) != 1 {
		t.Fatalf("%+v %v", runs, err)
	}
	// An imported issue shows where it came from.
	var found domain.Issue
	var res struct {
		Issues []domain.Issue `json:"issues"`
	}
	if err := h.asPerson("issues.search", `{"text":"Issue 7"}`, &res); err != nil || len(res.Issues) == 0 {
		t.Fatalf("%v %v", res, err)
	}
	found = res.Issues[0]
	var prov domain.Provenance
	if err := h.asPerson("issues.provenance", `{"id":"`+found.ID+`"}`, &prov); err != nil || prov.External == nil || prov.External.Source != "github" || !strings.HasPrefix(prov.External.Ref, "acme/web#") {
		t.Fatalf("%+v %v", prov.External, err)
	}
	// No other request may be large: a 200 KiB request to anything else is refused.
	pad, _ := json.Marshal(map[string]any{"operationId": "wire-imp-0003", "id": "x", "pad": strings.Repeat("x", 200*1024)})
	if err := h.asPerson("themes.remove", string(pad), nil); err == nil {
		t.Fatal("a large request to a method that carries no file was accepted")
	}
	// The file may not exceed its own limit.
	huge := `{"source":"github","payload":"` + strings.Repeat("A", 17<<20) + `"}`
	if err := h.asPerson("imports.preview", huge, nil); err == nil {
		t.Fatal("an oversize import was accepted")
	}
	// Unknown fields are refused, so nothing rides along; a tracker Tiimi cannot import says why.
	if err := h.asPerson("imports.preview", `{"source":"github","payload":[],"script":"x"}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}
	err := h.asPerson("imports.preview", `{"source":"jira","payload":[]}`, nil)
	if err == nil || !strings.Contains(err.Error(), "cannot be imported into Tiimi yet") {
		t.Fatalf("%v", err)
	}

	// No agent can see or run an import.
	for method, in := range map[string]string{
		"imports.sources": `{}`, "imports.runs": `{}`,
		"imports.preview": `{"source":"github","payload":[]}`,
		"imports.apply":   `{"operationId":"wire-imp-agt1","source":"github","payload":[],"expectedDigest":"x"}`,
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
		if strings.HasPrefix(m, "imports.") {
			t.Errorf("the agent is told it may call %s", m)
		}
	}
}
