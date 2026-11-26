package tkstore

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A store.json exactly as the pre-extraction tk wrote it. Field names are a
// compatibility contract with files already on users' disks.
const legacyStore = `{
  "prefix": "ACME",
  "counter": 2,
  "agent": {"id": "agent-1", "name": "local agent"},
  "issues": [
    {"id": "u1", "identifier": "ACME-1", "title": "First", "description": "d", "status": "todo", "priority": "high",
     "assigneeAgentId": "agent-1", "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-02T00:00:00Z",
     "comments": [{"id": "c1", "body": "Done: ok", "authorAgentId": "agent-1", "createdAt": "2026-01-02T00:00:00Z"},
                  {"id": "c2", "body": "hi", "author": "you", "createdAt": "2026-01-03T00:00:00Z"}],
     "costEvents": [{"idempotencyKey": "k1", "costCents": "12.5"}, {"idempotencyKey": "k2", "costStatus": "unpriced"}]}
  ]
}`

func TestLegacyStoreReadsAndFinds(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte(legacyStore), 0o600); err != nil {
		t.Fatal(err)
	}
	err := WithStoreIn(dir, false, func(st *Store) error {
		if st.Prefix != "ACME" || st.Counter != 2 || st.Agent.ID != "agent-1" || len(st.Issues) != 1 {
			t.Fatalf("%+v", st)
		}
		li, err := st.Find("acme-1")
		if err != nil || li.ID != "u1" || len(li.Comments) != 2 || li.Comments[1].Author != "you" {
			t.Fatalf("%+v %v", li, err)
		}
		if byID, _ := st.Find("u1"); byID != li {
			t.Fatal("lookup by ID and identifier must agree")
		}
		if _, err := st.Find("ACME-9"); err == nil {
			t.Fatal("missing issue found")
		}
		if got := SumCostEvents(li.CostEvents); got.Events != 2 || got.Unpriced != 1 || got.Cents != 12.5 {
			t.Fatalf("%+v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyDoesNotRewrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "store.json")
	os.WriteFile(p, []byte(legacyStore), 0o600)
	if err := WithStoreIn(dir, false, func(*Store) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != legacyStore {
		t.Fatal("read-only access modified the file")
	}
}

func TestWriteKeepsFormatAndMode(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "store.json"), []byte(legacyStore), 0o600)
	if err := WithStoreIn(dir, true, func(st *Store) error { st.Counter++; return nil }); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "store.json"))
	for _, want := range []string{`"counter": 3`, `"assigneeAgentId": "agent-1"`, `"costEvents"`, `"authorAgentId"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("rewritten store lost %s:\n%s", want, raw)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, "store.json")); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, "store.json.tmp")); err == nil {
		t.Fatal("temporary file left behind")
	}
}

func TestCorruptStoreIsReportedNotReplaced(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "store.json")
	os.WriteFile(p, []byte("{not json"), 0o600)
	err := WithStoreIn(dir, true, func(*Store) error { t.Fatal("callback ran on corrupt data"); return nil })
	if err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "{not json" {
		t.Fatal("corrupt file was overwritten")
	}
}

func TestDefaultsForEmptyStore(t *testing.T) {
	err := WithStoreIn(t.TempDir(), false, func(st *Store) error {
		if st.Prefix != "LOC" || st.Agent.ID != "local-agent" {
			t.Fatalf("%+v", st)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Writers contend through the file lock: no increment may be lost.
func TestConcurrentWritersLoseNothing(t *testing.T) {
	dir := t.TempDir()
	const n = 25
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- WithStoreIn(dir, true, func(st *Store) error { st.Counter++; return nil })
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	WithStoreIn(dir, false, func(st *Store) error {
		if st.Counter != n {
			t.Fatalf("counter=%d, want %d (lost updates)", st.Counter, n)
		}
		return nil
	})
}

func TestCostAddDedupesAndTotals(t *testing.T) {
	t.Setenv("TK_HOME", t.TempDir())
	for _, ev := range []map[string]any{
		{"idempotencyKey": "a", "costCents": "100"},
		{"idempotencyKey": "a", "costCents": "100"}, // retry: must not double count
		{"idempotencyKey": "b", "costStatus": "unpriced"},
	} {
		if err := CostAdd("acme-1", ev); err != nil {
			t.Fatal(err)
		}
	}
	got, err := CostStoreTotals("ACME-1") // key is case-insensitive
	if err != nil {
		t.Fatal(err)
	}
	if got.Events != 2 || got.Unpriced != 1 || got.Cents != 100 {
		t.Fatalf("%+v", got)
	}
	if want := "~$1.00 API-equivalent + 1 unpriced events (2 events)"; got.String() != want {
		t.Fatalf("%q", got.String())
	}
	if (CostTotals{}).String() != "no cost recorded" {
		t.Fatal("empty must not read as zero dollars")
	}
	if all := (CostTotals{Events: 2, Unpriced: 2}).String(); !strings.Contains(all, "not priced") {
		t.Fatalf("unpriced-only totals must say unknown, got %q", all)
	}
}

func TestHomeAndSafeFileName(t *testing.T) {
	t.Setenv("TK_HOME", "/x/y")
	if Home() != "/x/y" || LocalDir() != "/x/y/local" {
		t.Fatal(Home(), LocalDir())
	}
	for in, want := range map[string]string{"ACME-1": "ACME-1", "../../etc/passwd": "_etc_passwd", "": "_empty", "///": "_empty"} {
		if got := SafeFileName(in); got != want {
			t.Errorf("SafeFileName(%q)=%q want %q", in, got, want)
		}
	}
	if len(SafeFileName(strings.Repeat("a", 500))) != 120 {
		t.Fatal("length not bounded")
	}
}

func TestMigrationMarkerBlocksOnlyWrites(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "store.json"), []byte(legacyStore), 0o600)
	if m, err := ReadMigrationMarker(dir); m != nil || err != nil {
		t.Fatalf("unfrozen store reported frozen: %v %v", m, err)
	}
	if _, err := WriteMigrationMarker(dir, MigrationMarker{WorkspaceID: "w1", RunID: "r1", At: "2026-11-18T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	err := WithStoreIn(dir, true, func(*Store) error { t.Fatal("writer ran"); return nil })
	var migrated *MigratedError
	if e, ok := err.(*MigratedError); !ok || e.Marker.WorkspaceID != "w1" || !strings.Contains(e.Error(), MigrationMarkerName) {
		t.Fatalf("%v", err)
	} else {
		migrated = e
	}
	_ = migrated
	if err := WithStoreIn(dir, false, func(*Store) error { return nil }); err != nil {
		t.Fatalf("reads must still work: %v", err)
	}
	// A damaged marker still means frozen.
	os.WriteFile(filepath.Join(dir, MigrationMarkerName), []byte("garbage"), 0o600)
	if err := WithStoreIn(dir, true, func(*Store) error { return nil }); err == nil {
		t.Fatal("unreadable marker must fail closed")
	}
	os.Remove(filepath.Join(dir, MigrationMarkerName))
	if err := WithStoreIn(dir, true, func(*Store) error { return nil }); err != nil {
		t.Fatalf("removing the marker must lift the guard: %v", err)
	}
}
