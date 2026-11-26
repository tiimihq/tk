package app

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestEveryTableHasAnExportDecision(t *testing.T) {
	_, _, db := setup(t)
	missing, err := ClassifyTables(context.Background(), db)
	if err != nil || len(missing) != 0 {
		t.Fatalf("tables with no export decision (add them to exportTables, as included or excluded with a reason): %v %v", missing, err)
	}
	// And no included table is a ghost: each rule that exports a table names one that exists.
	for _, tbl := range exportTables {
		var n int
		db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", tbl.Table).Scan(&n)
		if n == 0 && tbl.Table != "sqlite_sequence" {
			t.Errorf("exportTables lists %s, which is not in the schema", tbl.Table)
		}
		if tbl.Rule.Include == "" && tbl.Rule.Why == "" {
			t.Errorf("%s is excluded without a reason", tbl.Table)
		}
	}
}

// A table nobody classified (say, a future credentials table) must stop the export, not leak.
func TestExportRefusesATableNobodyClassified(t *testing.T) {
	s, c, db, _ := importSetup(t)
	if _, err := db.Exec("CREATE TABLE api_token(id TEXT PRIMARY KEY, secret TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO api_token VALUES('t1','SECRET-TOKEN-VALUE')"); err != nil {
		t.Fatal(err)
	}
	missing, _ := ClassifyTables(context.Background(), db)
	if len(missing) != 1 || missing[0] != "api_token" {
		t.Fatalf("%v", missing)
	}
	_, err := s.Export(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "api_token") {
		t.Fatalf("%v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(s.dataDir, "exports"))
	for _, e := range entries {
		t.Fatalf("a refused export left %s behind", e.Name())
	}
}

func readExport(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the export is not valid JSON: %v", err)
	}
	return doc
}

func TestExportIsCompleteAndLeavesOutInternals(t *testing.T) {
	s, c, db, _ := importSetup(t)
	ctx := context.Background()
	f := newFixture(t)
	if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	native := newIssue(t, s, c, "A native issue")
	mustPatch(t, s, c, native, func(u *domain.Update) { u.StoryPoints = iptr(5); u.Acceptance = &[]string{"works"} })
	// Things that must never appear: operational receipts and the database generation id.
	const sentinel = "SENTINEL-must-not-be-exported-7f3a"
	if _, err := db.Exec("INSERT INTO receipt(workspace_id,actor_id,operation_id,input_hash,result) VALUES(?,?,'sentinel-op-1','h',?)", c.WorkspaceID, c.Actor.ID, `{"secret":"`+sentinel+`"}`); err != nil {
		t.Fatal(err)
	}
	var epoch string
	db.QueryRow("SELECT value FROM meta WHERE key='epoch'").Scan(&epoch)

	res, err := s.Export(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{res.Path, res.CSVPath} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", p, info, err)
		}
	}
	if info, _ := os.Stat(filepath.Dir(res.Path)); info.Mode().Perm() != 0o700 {
		t.Fatalf("exports directory mode %v", info.Mode().Perm())
	}
	for _, p := range []string{res.Path, res.CSVPath} {
		raw, _ := os.ReadFile(p)
		if strings.Contains(string(raw), sentinel) || strings.Contains(string(raw), epoch) {
			t.Fatalf("%s contains data that must be excluded", p)
		}
	}
	doc := readExport(t, res.Path)
	var format string
	json.Unmarshal(doc["format"], &format)
	if format != "tiimi-export" {
		t.Fatalf("%s", format)
	}
	for _, key := range []string{"workspaces", "actors", "issues", "comments", "links", "aliases", "claims", "history", "legacyUsageEvents", "legacyImports", "legacyRecords"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("section %q missing", key)
		}
	}
	for _, key := range []string{"receipts", "receipt", "meta", "schema_migration", "issue_fts"} {
		if _, ok := doc[key]; ok {
			t.Errorf("section %q must be excluded", key)
		}
	}
	// Every included section holds exactly what the database holds.
	want := map[string]string{"issues": "issue", "comments": "comment", "actors": "actor", "aliases": "issue_alias", "history": "history", "legacyUsageEvents": "raw_usage_event", "legacyRecords": "import_map", "legacyImports": "import_run"}
	for key, table := range want {
		var rows []json.RawMessage
		json.Unmarshal(doc[key], &rows)
		if n := count(t, db, "SELECT count(*) FROM "+table); len(rows) != n || res.Counts[key] != n {
			t.Errorf("%s: %d exported, %d in the database (reported %d)", key, len(rows), n, res.Counts[key])
		}
	}
	// Rows keep their real column names and types, including fields added by later migrations.
	var issues []map[string]any
	json.Unmarshal(doc["issues"], &issues)
	var found map[string]any
	for _, i := range issues {
		if i["title"] == "A native issue" {
			found = i
		}
	}
	if found == nil || found["story_points"] != float64(5) || found["origin"] != "native" || found["acceptance"] == nil || found["claim_generation"] == nil {
		t.Fatalf("%v", found)
	}
	// JSON columns are embedded as JSON, not as escaped strings.
	var history []map[string]any
	json.Unmarshal(doc["history"], &history)
	if _, ok := history[0]["snapshot"].(map[string]any); !ok {
		t.Fatalf("a history snapshot should be an object: %T", history[0]["snapshot"])
	}
	// Machine-specific paths are left out; the legacy originals are kept verbatim.
	var imports []map[string]any
	json.Unmarshal(doc["legacyImports"], &imports)
	if _, ok := imports[0]["source_path"]; ok {
		t.Fatal("a local file path was exported")
	}
	if _, ok := imports[0]["backup_dir"]; ok {
		t.Fatal("a local file path was exported")
	}
	if !strings.Contains(string(doc["legacyRecords"]), "customField") {
		t.Fatal("the original legacy record was not preserved")
	}
	// The excluded tables are listed with reasons so nobody wonders where they went.
	joined := strings.Join(res.Excluded, "\n")
	for _, name := range []string{"receipt", "meta", "schema_migration"} {
		if !strings.Contains(joined, name) {
			t.Errorf("exclusion of %s not reported", name)
		}
	}
	// The CSV has a header and one row per issue.
	fh, _ := os.Open(res.CSVPath)
	defer fh.Close()
	records, err := csv.NewReader(fh).ReadAll()
	if err != nil || len(records) != len(issues)+1 || records[0][0] != "identifier" {
		t.Fatalf("%d records, %v", len(records), err)
	}
}

func TestExportIsStableAcrossRuns(t *testing.T) {
	s, c, _ := setup(t)
	s.SetDataDir(t.TempDir())
	for _, title := range []string{"b", "a", "c"} {
		newIssue(t, s, c, title)
	}
	a, err := s.Export(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Export(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	strip := func(path string) string {
		doc := readExport(t, path)
		delete(doc, "exportedAt")
		raw, _ := json.Marshal(doc)
		return string(raw)
	}
	if strip(a.Path) != strip(b.Path) {
		t.Fatal("two exports of unchanged data differ")
	}
}

// Titles and descriptions come from other people and from agents. A spreadsheet would run a
// cell that starts with = + - or @, so the CSV neutralises them; the JSON stays lossless.
func TestCSVNeutralisesFormulaInjectionButJSONStaysLossless(t *testing.T) {
	s, c, _ := setup(t)
	s.SetDataDir(t.TempDir())
	hostile := []string{`=HYPERLINK("http://evil.example","click")`, `+cmd|' /C calc'!A0`, `-2+3`, `@SUM(1+1)`}
	for _, title := range hostile {
		i, err := s.Create(context.Background(), c, domain.Create{OperationID: op(), Title: title, Description: title})
		if err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	res, err := s.Export(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	fh, _ := os.Open(res.CSVPath)
	defer fh.Close()
	records, _ := csv.NewReader(fh).ReadAll()
	for _, rec := range records[1:] {
		for _, cell := range []string{rec[1], rec[14]} {
			if strings.ContainsAny(cell[:1], "=+-@") {
				t.Errorf("a spreadsheet would execute %q", cell)
			}
		}
	}
	var issues []map[string]any
	json.Unmarshal(readExport(t, res.Path)["issues"], &issues)
	got := map[string]bool{}
	for _, i := range issues {
		got[i["title"].(string)] = true
	}
	for _, title := range hostile {
		if !got[title] {
			t.Errorf("the JSON export altered %q", title)
		}
	}
}
