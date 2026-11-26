package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/tkstore"
)

// A store.json as tk writes it, plus a field tk's current code does not know ("customField")
// that an import must keep. LOC-4 has a status Tiimi has no category for.
const fixtureStore = `{
  "prefix": "LOC", "counter": 4,
  "agent": {"id": "local-agent", "name": "local agent"},
  "issues": [
    {"id": "legacy-1", "identifier": "LOC-1", "title": "Fix login expiry", "description": "Sessions drop after an hour", "status": "todo", "priority": "high",
     "assigneeAgentId": "local-agent", "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z",
     "customField": {"nested": [1, 2, 3]},
     "comments": [
       {"id": "c1", "body": "Handoff: needs review", "authorAgentId": "local-agent", "createdAt": "2026-01-02T00:00:00Z"},
       {"id": "c2", "body": "Looks fine to me", "author": "you", "createdAt": "2026-01-03T00:00:00Z"},
       {"id": "c3", "body": "From another agent", "authorAgentId": "other-agent", "createdAt": "2026-01-03T01:00:00Z"}],
     "costEvents": [{"idempotencyKey": "k1", "costCents": "12.5", "model": "m"}, {"idempotencyKey": "k1", "costCents": "12.5", "model": "m"}, {"costStatus": "unpriced", "model": "unknown"}]},
    {"id": "legacy-2", "identifier": "LOC-2", "title": "Ship it", "description": "", "status": "done", "priority": "medium", "createdAt": "2026-01-04T00:00:00Z", "updatedAt": "2026-01-05T00:00:00Z"},
    {"id": "legacy-3", "identifier": "LOC-3", "title": "Working now", "description": "", "status": "in_progress", "priority": "low", "assigneeAgentId": "local-agent", "createdAt": "2026-01-06T00:00:00Z", "updatedAt": "2026-01-06T00:00:00Z"},
    {"id": "legacy-4", "identifier": "LOC-4", "title": "Odd status", "description": "", "status": "wat", "priority": "none", "createdAt": "2026-01-07T00:00:00Z", "updatedAt": "2026-01-07T00:00:00Z"}
  ]
}`

const fixtureCostFile = `[{"idempotencyKey": "lin-1", "costCents": "40"}, {"idempotencyKey": "lin-1", "costCents": "40"}, {"idempotencyKey": "lin-2", "costStatus": "unpriced"}]`

type fixture struct {
	t    *testing.T
	home string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t, filepath.Join(t.TempDir(), "tkhome")}
	f.write("local/store.json", fixtureStore)
	f.write("costs/ENG-9.json", fixtureCostFile)
	return f
}

func (f *fixture) write(rel, body string) {
	f.t.Helper()
	p := filepath.Join(f.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(f.home, rel))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func importSetup(t *testing.T) (*Service, domain.Context, *sql.DB, string) {
	t.Helper()
	s, c, db := setup(t)
	data := filepath.Join(t.TempDir(), "data")
	s.SetDataDir(data)
	return s, c, db, data
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func dbCounts(t *testing.T, db *sql.DB) [5]int {
	return [5]int{
		count(t, db, "SELECT count(*) FROM issue"), count(t, db, "SELECT count(*) FROM comment"),
		count(t, db, "SELECT count(*) FROM raw_usage_event"), count(t, db, "SELECT count(*) FROM import_map"),
		count(t, db, "SELECT count(*) FROM actor"),
	}
}

func TestImportIsLosslessAndAttributed(t *testing.T) {
	s, c, db, data := importSetup(t)
	f := newFixture(t)
	beforeStore, beforeCost := f.read("local/store.json"), f.read("costs/ENG-9.json")
	ctx := context.Background()

	rep, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	if rep.IssuesCreated != 4 || rep.CommentsCreated != 3 || rep.UsageEventsCreated != 4 || rep.UsageEventsDuplicate != 2 {
		t.Fatalf("%+v", rep)
	}
	if rep.UnmappedStatuses["wat"] != 1 {
		t.Fatalf("unmapped statuses not reported: %+v", rep.UnmappedStatuses)
	}
	// Source is only read.
	if f.read("local/store.json") != beforeStore || f.read("costs/ENG-9.json") != beforeCost {
		t.Fatal("import modified the legacy source")
	}
	// Byte-for-byte backup with manifest.
	if got, _ := os.ReadFile(filepath.Join(rep.BackupDir, "original", "local", "store.json")); string(got) != beforeStore {
		t.Fatal("backup differs from source")
	}
	var m manifest
	raw, _ := os.ReadFile(filepath.Join(rep.BackupDir, "MANIFEST.json"))
	if err := json.Unmarshal(raw, &m); err != nil || len(m.Files) != 2 {
		t.Fatalf("manifest: %v %+v", err, m)
	}
	for _, e := range m.Files {
		if e.Path == "local/store.json" && e.SHA256 != sum(beforeStore) {
			t.Fatal("manifest checksum wrong")
		}
	}
	if info, _ := os.Stat(rep.BackupDir); info.Mode().Perm() != 0o700 || !strings.HasPrefix(rep.BackupDir, data) {
		t.Fatalf("backup dir mode/location: %v %s", info.Mode().Perm(), rep.BackupDir)
	}

	// Old identifiers keep resolving; new identifiers are Tiimi's.
	got, err := s.Get(ctx, c, "loc-1")
	if err != nil || got.Title != "Fix login expiry" || !strings.HasPrefix(got.Identifier, "TI-") {
		t.Fatalf("%+v %v", got, err)
	}
	if got.Status != "triage" || got.CreatorID != c.Actor.ID || got.ExecutorID == nil || got.OwnerID != nil {
		t.Fatalf("status/attribution: %+v", got)
	}
	if got.CreatedAt != "2026-01-01T00:00:00Z" || got.UpdatedAt != "2026-01-02T00:00:00Z" {
		t.Fatalf("timestamps not preserved: %+v", got)
	}
	for alias, want := range map[string]string{"LOC-2": "done", "LOC-3": "in_progress", "LOC-4": "triage"} {
		if i, err := s.Get(ctx, c, alias); err != nil || i.Status != want {
			t.Fatalf("%s: %+v %v", alias, i, err)
		}
	}
	if res, err := s.Search(ctx, c, domain.Query{Text: "LOC-2", Limit: 10}); err != nil || len(res.Issues) != 1 || res.Issues[0].Status != "done" {
		t.Fatalf("alias search: %+v %v", res, err)
	}
	if res, err := s.Search(ctx, c, domain.Query{Text: "expiry", Limit: 10}); err != nil || len(res.Issues) != 1 {
		t.Fatalf("full-text over imported issue: %+v %v", res, err)
	}
	if res, err := s.Search(ctx, c, domain.Query{Status: "done", Limit: 10}); err != nil || len(res.Issues) != 1 {
		t.Fatalf("status filter over imported issue: %+v %v", res, err)
	}
	if ch, err := s.Changes(ctx, c, 0); err != nil || len(ch) != 4 {
		t.Fatalf("change feed must announce imported issues: %d %v", len(ch), err)
	}
	if n := count(t, db, "SELECT count(*) FROM issue WHERE origin='import'"); n != 4 {
		t.Fatalf("origin flag: %d", n)
	}

	// Fields Tiimi does not model are preserved verbatim.
	var payload string
	if err := db.QueryRow("SELECT payload FROM import_map WHERE source_id='legacy-1' AND entity_kind='issue'").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"customField": {"nested": [1, 2, 3]}`, `"priority": "high"`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("import record lost %s:\n%s", want, payload)
		}
	}

	// Comments keep their authors: the person, the store's agent, another agent.
	rows, _ := db.Query("SELECT c.body, a.kind, coalesce(a.display_name,''), a.origin FROM comment c JOIN actor a ON a.id=c.author_id ORDER BY c.created_at")
	defer rows.Close()
	var seen []string
	for rows.Next() {
		var body, kind, name, origin string
		rows.Scan(&body, &kind, &name, &origin)
		seen = append(seen, body+"|"+kind+"|"+name+"|"+origin)
	}
	want := []string{"Handoff: needs review|agent|local agent|import", "Looks fine to me|human|You|native", "From another agent|agent|other-agent|import"}
	if strings.Join(seen, ";") != strings.Join(want, ";") {
		t.Fatalf("comment authors:\n%v\nwant\n%v", seen, want)
	}

	// Raw usage events are kept exactly as recorded, with unpriced left unpriced.
	var ev string
	if err := db.QueryRow("SELECT payload FROM raw_usage_event WHERE issue_key='ENG-9' AND dedupe_key='key:lin-2'").Scan(&ev); err != nil || ev != `{"idempotencyKey": "lin-2", "costStatus": "unpriced"}` {
		t.Fatalf("raw event not verbatim: %q %v", ev, err)
	}
	if n := count(t, db, "SELECT count(*) FROM raw_usage_event WHERE issue_id IS NOT NULL AND issue_key='LOC-1'"); n != 2 {
		t.Fatalf("events for the imported issue: %d", n)
	}
	if n := count(t, db, "SELECT count(*) FROM raw_usage_event WHERE issue_key='ENG-9' AND issue_id IS NULL"); n != 2 {
		t.Fatalf("events for external issue keys must stay unlinked, not invented: %d", n)
	}
	if n := count(t, db, "SELECT count(*) FROM import_run WHERE finalized_at IS NULL"); n != 1 {
		t.Fatal("run not recorded")
	}
}

func TestPreviewReportsExactlyWhatImportDoesAndWritesNothing(t *testing.T) {
	s, c, db, data := importSetup(t)
	f := newFixture(t)
	ctx := context.Background()
	before := dbCounts(t, db)
	prev, err := s.PreviewLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	if !prev.DryRun || prev.RunID != "" || prev.BackupDir != "" {
		t.Fatalf("%+v", prev)
	}
	if dbCounts(t, db) != before {
		t.Fatal("preview changed the database")
	}
	if _, err := os.Stat(filepath.Join(data, "imports")); err == nil {
		t.Fatal("preview wrote a backup")
	}
	if n := count(t, db, "SELECT counter FROM workspace"); n != 0 {
		t.Fatalf("preview consumed identifiers: counter=%d", n)
	}
	real, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	prev.DryRun, real.DryRun, real.RunID, real.BackupDir = false, false, "", ""
	pj, _ := json.Marshal(prev)
	rj, _ := json.Marshal(real)
	if string(pj) != string(rj) {
		t.Fatalf("preview disagreed with import:\n%s\n%s", pj, rj)
	}
}

func TestReimportIsIdempotent(t *testing.T) {
	s, c, db, _ := importSetup(t)
	f := newFixture(t)
	ctx := context.Background()
	if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	first := dbCounts(t, db)
	counter := count(t, db, "SELECT counter FROM workspace")
	rep, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	if rep.IssuesCreated != 0 || rep.IssuesUnchanged != 4 || rep.CommentsCreated != 0 || rep.CommentsExisting != 3 || rep.UsageEventsCreated != 0 {
		t.Fatalf("%+v", rep)
	}
	if got := dbCounts(t, db); got != [5]int{first[0], first[1], first[2], first[3], first[4]} {
		t.Fatalf("duplicates created: before %v after %v", first, got)
	}
	if count(t, db, "SELECT counter FROM workspace") != counter {
		t.Fatal("re-import consumed identifiers")
	}
}

func TestReimportPicksUpNewSourceDataWithoutOverwritingTiimiEdits(t *testing.T) {
	s, c, db, _ := importSetup(t)
	f := newFixture(t)
	ctx := context.Background()
	if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	issue, _ := s.Get(ctx, c, "LOC-1")
	edited := "Edited inside Tiimi"
	if _, err := s.Update(ctx, c, domain.Update{OperationID: "edit-0000001", ID: issue.ID, ExpectedRevision: issue.Revision, Title: &edited}); err != nil {
		t.Fatal(err)
	}
	// The legacy tool keeps working: new comment, new usage event, renamed title.
	changed := strings.Replace(fixtureStore, `"title": "Fix login expiry"`, `"title": "Renamed in legacy"`, 1)
	changed = strings.Replace(changed, `"costEvents": [`, `"costEvents": [{"idempotencyKey": "k2", "costCents": "3"}, `, 1)
	changed = strings.Replace(changed, `"comments": [`, `"comments": [{"id": "c9", "body": "late note", "author": "you", "createdAt": "2026-02-01T00:00:00Z"}, `, 1)
	f.write("local/store.json", changed)

	rep, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	if rep.CommentsCreated != 1 || rep.UsageEventsCreated != 1 || rep.IssuesChangedAtSource != 1 || rep.IssuesCreated != 0 {
		t.Fatalf("%+v", rep)
	}
	if got, _ := s.Get(ctx, c, "LOC-1"); got.Title != edited || got.Revision != 2 {
		t.Fatalf("Tiimi's edit was overwritten: %+v", got)
	}
	if len(rep.Warnings) == 0 || !strings.Contains(rep.Warnings[0], "left as is") {
		t.Fatalf("source change not surfaced: %v", rep.Warnings)
	}
	if n := count(t, db, "SELECT count(*) FROM comment WHERE body='late note'"); n != 1 {
		t.Fatal("new legacy comment missing")
	}
}

func TestFailedImportLeavesNothingBehind(t *testing.T) {
	s, c, db, data := importSetup(t)
	ctx := context.Background()
	before := dbCounts(t, db)

	// A record that cannot be imported after earlier ones already could.
	f := newFixture(t)
	bad := strings.Replace(fixtureStore, `{"id": "legacy-4", "identifier": "LOC-4",`, `{"id": "", "identifier": "",`, 1)
	f.write("local/store.json", bad)
	if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err == nil {
		t.Fatal("invalid record imported")
	}
	// An identifier that already means something else in Tiimi.
	g := newFixture(t)
	first, _ := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: g.home})
	_ = first
	h := newFixture(t)
	h.write("local/store.json", strings.ReplaceAll(fixtureStore, "legacy-", "other-")) // same LOC-n, different source ids
	mid := dbCounts(t, db)
	_, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: h.home})
	code(t, err, "alias_conflict")
	if dbCounts(t, db) != mid {
		t.Fatalf("failed import changed data: %v -> %v", mid, dbCounts(t, db))
	}
	if before == mid {
		t.Fatal("test setup: first import should have added data")
	}
	runs, _ := os.ReadDir(filepath.Join(data, "imports"))
	if len(runs) != 1 {
		t.Fatalf("a failed import left its backup directory behind: %d dirs", len(runs))
	}
}

func TestOnlyAPersonCanImport(t *testing.T) {
	s, c, db, _ := importSetup(t)
	f := newFixture(t)
	if _, err := db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('agent-x',?,'agent')", c.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	agent := domain.Context{WorkspaceID: c.WorkspaceID, Actor: domain.Actor{ID: "agent-x", Kind: "agent"}}
	for _, fn := range []func() error{
		func() error {
			_, e := s.PreviewLegacy(context.Background(), agent, domain.LegacyImportRequest{SourceHome: f.home})
			return e
		},
		func() error {
			_, e := s.ImportLegacy(context.Background(), agent, domain.LegacyImportRequest{SourceHome: f.home})
			return e
		},
		func() error {
			_, e := s.FinalizeLegacy(context.Background(), agent, domain.LegacyFinalizeRequest{SourceHome: f.home, Confirm: domain.FreezeConfirmation})
			return e
		},
	} {
		code(t, fn(), "permission_denied")
	}
}

func TestSourceValidation(t *testing.T) {
	s, c, _, data := importSetup(t)
	ctx := context.Background()
	empty := t.TempDir()
	corrupt := newFixture(t)
	corrupt.write("local/store.json", "{nope")
	badCost := newFixture(t)
	badCost.write("costs/ENG-9.json", `{"not":"a list"}`)
	cases := map[string]string{
		"relative path":      "tkhome",
		"missing directory":  filepath.Join(t.TempDir(), "absent"),
		"nothing to import":  empty,
		"corrupt store":      corrupt.home,
		"corrupt cost file":  badCost.home,
		"own data directory": data,
	}
	os.MkdirAll(data, 0o700)
	for name, path := range cases {
		if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: path}); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "{nope") {
			t.Errorf("%s: error echoes source content: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(data, "imports")); err == nil {
		t.Fatal("rejected sources left backups")
	}
	var unconfigured Service
	unconfigured.db = s.db
	code(t, func() error {
		_, e := unconfigured.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: corrupt.home})
		return e
	}(), "capability_unavailable")
}

func TestOversizedFieldsAreShortenedLoudlyAndPreserved(t *testing.T) {
	s, c, db, _ := importSetup(t)
	f := newFixture(t)
	long := strings.Repeat("é", 400) // 800 bytes, multibyte so a naive cut would split a rune
	f.write("local/store.json", `{"issues":[{"id":"x1","identifier":"LOC-1","title":"`+long+`","description":"","status":"todo","createdAt":"","updatedAt":""},{"id":"x2","identifier":"LOC-2","title":"  ","status":"todo"}]}`)
	rep, err := s.ImportLegacy(context.Background(), c, domain.LegacyImportRequest{SourceHome: f.home})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Warnings) != 2 {
		t.Fatalf("warnings: %v", rep.Warnings)
	}
	one, _ := s.Get(context.Background(), c, "LOC-1")
	if len(one.Title) > 500 || !strings.HasPrefix(long, one.Title) || one.CreatedAt == "" {
		t.Fatalf("%d %q", len(one.Title), one.CreatedAt)
	}
	var payload string
	db.QueryRow("SELECT payload FROM import_map WHERE source_id='x1' AND entity_kind='issue'").Scan(&payload)
	if !strings.Contains(payload, long) {
		t.Fatal("original title not preserved in the import record")
	}
	if two, _ := s.Get(context.Background(), c, "LOC-2"); two.Title != "(untitled legacy issue)" {
		t.Fatalf("%+v", two)
	}
}

func TestFreezeGuardsLegacyWriter(t *testing.T) {
	s, c, _, _ := importSetup(t)
	f := newFixture(t)
	ctx := context.Background()
	freeze := domain.LegacyFinalizeRequest{SourceHome: f.home, Confirm: domain.FreezeConfirmation}

	_, err := s.FinalizeLegacy(ctx, c, freeze)
	code(t, err, "import_required")
	if _, err = s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	_, err = s.FinalizeLegacy(ctx, c, domain.LegacyFinalizeRequest{SourceHome: f.home})
	code(t, err, "validation_failed")

	// Work in flight blocks the freeze: never silently drop queued writes.
	f.write("outbox/00001.json", "{}")
	_, err = s.FinalizeLegacy(ctx, c, freeze)
	code(t, err, "legacy_work_pending")
	os.Remove(filepath.Join(f.home, "outbox", "00001.json"))
	f.write("ledger/run1.json", `{"posted":{},"pending":{"b1":{"replies":["r"],"event":{}}}}`)
	_, err = s.FinalizeLegacy(ctx, c, freeze)
	code(t, err, "legacy_work_pending")
	os.Remove(filepath.Join(f.home, "ledger", "run1.json"))

	// The source moved on after the import: re-import first.
	f.write("costs/ENG-9.json", fixtureCostFile+" ")
	_, err = s.FinalizeLegacy(ctx, c, freeze)
	code(t, err, "source_changed")
	f.write("costs/ENG-9.json", fixtureCostFile)

	// Before the freeze the legacy writer works as always.
	dir := filepath.Join(f.home, "local")
	if err = tkstore.WithStoreIn(dir, true, func(st *tkstore.Store) error { st.Counter++; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	beforeFreeze := f.read("local/store.json")
	res, err := s.FinalizeLegacy(ctx, c, freeze)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(res.MarkerPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("marker: %v %v", info, err)
	}
	var migrated *tkstore.MigratedError
	err = tkstore.WithStoreIn(dir, true, func(*tkstore.Store) error { t.Fatal("legacy writer ran after freeze"); return nil })
	if !asMigrated(err, &migrated) || migrated.Marker.WorkspaceID != c.WorkspaceID {
		t.Fatalf("legacy write not refused: %v", err)
	}
	if err = tkstore.WithStoreIn(dir, false, func(st *tkstore.Store) error { return nil }); err != nil {
		t.Fatalf("reads must still work: %v", err)
	}
	// Nothing legacy was deleted or rewritten by freezing.
	if f.read("local/store.json") != beforeFreeze {
		t.Fatal("freezing changed the store content")
	}
	// Lifting the guard is a deliberate manual step.
	os.Remove(res.MarkerPath)
	if err = tkstore.WithStoreIn(dir, true, func(*tkstore.Store) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func asMigrated(err error, target **tkstore.MigratedError) bool {
	m, ok := err.(*tkstore.MigratedError)
	if ok {
		*target = m
	}
	return ok
}
