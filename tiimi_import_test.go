package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

type importService struct {
	calls   []string
	reqs    []map[string]any
	preview domain.ImportPreview
	failOn  string
}

func (s *importService) do(_ context.Context, method string, in map[string]any) (json.RawMessage, error) {
	s.calls = append(s.calls, method)
	s.reqs = append(s.reqs, in)
	if method == s.failOn {
		return nil, domain.Fail("validation_failed", "refused", "")
	}
	switch method {
	case "imports.preview":
		return json.Marshal(s.preview)
	case "imports.apply":
		return json.Marshal(domain.ImportRun{ID: "imp_1", Created: 2, Updated: 1, Unchanged: 3, Conflicts: 1, Skipped: 1, Warnings: []string{"a parent was not found"}})
	}
	return json.RawMessage(`{}`), nil
}

func tmpFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, []byte(body), 0o644)
	return p
}

func samplePreview() domain.ImportPreview {
	return domain.ImportPreview{Source: "github", Digest: "d1gest", Total: 5, Create: 2, Update: 1, Unchanged: 1, Conflict: 1, Skipped: 1,
		Statuses: []domain.ImportStatusRow{{State: "open", Count: 3, MapsTo: "triage", Rule: "default"}},
		People:   []domain.ImportPerson{{Name: "alice", Count: 2}}, Unmapped: map[string]int{"comments": 5},
		Skips: []domain.ImportSkip{{SourceID: "github:a/b#9", Reason: "it is a pull request"}}, Warnings: []string{"1 assignee is not mapped"},
		Samples: []domain.ImportDecision{{Action: "create", Ref: "a/b#1", ExternalStatus: "open", Status: "triage", Type: "bug", Priority: "high"}}}
}

func TestWithoutYesAnImportOnlyPreviewsAndSaysSo(t *testing.T) {
	svc := &importService{preview: samplePreview()}
	var out bytes.Buffer
	if err := runImport(context.Background(), svc.do, "github", tmpFile(t, "i.json", "[]"), "", false, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(svc.calls, ",") != "imports.preview" {
		t.Fatalf("%v", svc.calls)
	}
	text := out.String()
	for _, want := range []string{"5 records", "state \"open\"", "alice", "no home in Tiimi", "comments (5)", "SKIPPED github:a/b#9", "pull request", "note: 1 assignee is not mapped", "Nothing was written", "--yes"} {
		if !strings.Contains(text, want) {
			t.Errorf("the preview does not show %q:\n%s", want, text)
		}
	}
}

func TestWithYesItAppliesExactlyThePreviewItJustShowed(t *testing.T) {
	svc := &importService{preview: samplePreview()}
	var out bytes.Buffer
	opts := tmpFile(t, "o.json", `{"sourceRef":"acme/web","projectId":"proj-1","statuses":{"open":"draft"}}`)
	if err := runImport(context.Background(), svc.do, "github", tmpFile(t, "i.json", `[{"number":1}]`), opts, true, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(svc.calls, ",") != "imports.preview,imports.apply" {
		t.Fatalf("%v", svc.calls)
	}
	apply := svc.reqs[1]
	if apply["expectedDigest"] != "d1gest" || apply["sourceRef"] != "acme/web" || apply["source"] != "github" {
		t.Fatalf("%+v", apply)
	}
	m, _ := json.Marshal(apply["mapping"])
	if !strings.Contains(string(m), `"projectId":"proj-1"`) || !strings.Contains(string(m), `"open":"draft"`) {
		t.Fatalf("%s", m)
	}
	if !strings.Contains(out.String(), "2 created, 1 updated, 3 left alone, 1 kept as Tiimi's copy") || !strings.Contains(out.String(), "note: a parent was not found") {
		t.Fatalf("%s", out.String())
	}
}

func TestAnImportThatWasAlreadyAppliedIsNotAppliedAgain(t *testing.T) {
	pv := samplePreview()
	pv.AlreadyApplied = &domain.ImportRun{ID: "imp_old"}
	svc := &importService{preview: pv}
	var out bytes.Buffer
	if err := runImport(context.Background(), svc.do, "github", tmpFile(t, "i.json", "[]"), "", true, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Join(svc.calls, ",") != "imports.preview" || !strings.Contains(out.String(), "already applied (imp_old)") {
		t.Fatalf("%v %s", svc.calls, out.String())
	}
}

func TestBadInputsAreRefusedBeforeAnythingIsSent(t *testing.T) {
	svc := &importService{preview: samplePreview()}
	ctx := context.Background()
	if err := runImport(ctx, svc.do, "github", filepath.Join(t.TempDir(), "missing.json"), "", false, &bytes.Buffer{}); err == nil {
		t.Fatal("a missing file")
	}
	if err := runImport(ctx, svc.do, "github", tmpFile(t, "x.json", "not json"), "", false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("%v", err)
	}
	big := filepath.Join(t.TempDir(), "big.json")
	os.WriteFile(big, bytes.Repeat([]byte(" "), 17<<20), 0o644)
	if err := runImport(ctx, svc.do, "github", big, "", false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "split it") {
		t.Fatalf("%v", err)
	}
	for _, body := range []string{`{"surprise":1}`, `{"statuses":"open"}`, `not json`} {
		if err := runImport(ctx, svc.do, "github", tmpFile(t, "i.json", "[]"), tmpFile(t, "o.json", body), false, &bytes.Buffer{}); err == nil {
			t.Errorf("options %s were accepted", body)
		}
	}
	if len(svc.calls) != 0 {
		t.Fatalf("something was sent: %v", svc.calls)
	}
	svc.failOn = "imports.preview"
	if err := runImport(ctx, svc.do, "jira", tmpFile(t, "i.json", "[]"), "", true, &bytes.Buffer{}); err == nil {
		t.Fatal("a refusal from the service must be an error")
	}
	if strings.Join(svc.calls, ",") != "imports.preview" {
		t.Fatalf("a refused preview must stop the import: %v", svc.calls)
	}
	if err := cmdTiimiImport(ctx, []string{"/tmp/x"}, false); err == nil {
		t.Fatal("too few arguments")
	}
}
