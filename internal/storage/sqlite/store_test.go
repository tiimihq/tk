package sqlite

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scalar[T any](t *testing.T, db *sql.DB, q string, args ...any) T {
	t.Helper()
	var v T
	if err := db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func backups(t *testing.T, dbPath string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", "*.db"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func seedWorkspace(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w')",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('a','w','human')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('i','TI-1','w','Persisted','body','draft','a',NULL,NULL,NULL,1,'t','t')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestFreshInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	latest := latestVersion(t)
	if v := scalar[int](t, db, "PRAGMA user_version"); v != latest {
		t.Fatalf("user_version=%d, want %d", v, latest)
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM schema_migration WHERE length(checksum)=64"); n != latest {
		t.Fatalf("ledger rows=%d", n)
	}
	if fk := scalar[int](t, db, "PRAGMA foreign_keys"); fk != 1 {
		t.Fatal("foreign keys disabled")
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("fresh install must not create a backup: %v", got)
	}
	seedWorkspace(t, db)
	if id := scalar[string](t, db, "SELECT id FROM issue_fts WHERE issue_fts MATCH 'persisted'"); id != "i" {
		t.Fatalf("FTS id=%q", id)
	}
}

func TestReopenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	for i := 0; i < 3; i++ {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if n := scalar[int](t, db, "SELECT count(*) FROM schema_migration"); n != latestVersion(t) {
			t.Fatalf("open %d: ledger rows=%d", i, n)
		}
		db.Close()
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("reopen at current version made backups: %v", got)
	}
}

func TestForeignKeysAndConstraintsEnforced(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedWorkspace(t, db)
	bad := map[string]string{
		"unknown creator":    "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('j','TI-2','w','t','','draft','missing',NULL,NULL,NULL,1,'t','t')",
		"unknown workspace":  "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('j','TI-2','nope','t','','draft','a',NULL,NULL,NULL,1,'t','t')",
		"unknown status":     "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('j','TI-2','w','t','','bogus','a',NULL,NULL,NULL,1,'t','t')",
		"zero revision":      "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('j','TI-2','w','t','','draft','a',NULL,NULL,NULL,0,'t','t')",
		"duplicate display":  "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,executor_id,reviewer_id,revision,created_at,updated_at) VALUES('j','TI-1','w','t','','draft','a',NULL,NULL,NULL,1,'t','t')",
		"unknown actor kind": "INSERT INTO actor(id,workspace_id,kind) VALUES('b','w','robot')",
		"orphan history":     "INSERT INTO history(issue_id,revision,actor_id,snapshot) VALUES('ghost',1,'a','{}')",
	}
	for name, q := range bad {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM issue"); n != 1 {
		t.Fatalf("rejected inserts left %d issues", n)
	}
}

func TestNewerSchemaRefusedUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("PRAGMA user_version=99")
	db.Close()
	if db, err = Open(path); err == nil {
		db.Close()
		t.Fatal("newer schema accepted")
	} else if !strings.Contains(err.Error(), "schema_incompatible") {
		t.Fatal(err)
	}
	raw, _ := sql.Open("sqlite", "file:"+path)
	defer raw.Close()
	if v := scalar[int](t, raw, "PRAGMA user_version"); v != 99 {
		t.Fatalf("refused database was modified: user_version=%d", v)
	}
	if got := backups(t, path); len(got) != 0 {
		t.Fatalf("refusal must not back up or modify: %v", got)
	}
}

// A database created by the P0 preview has user_version=1 and no ledger table.
func TestLegacyP0DatabaseAdopted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	migrations, _ := embeddedMigrations()
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	if _, err = raw.Exec(migrations[0].SQL + "\nPRAGMA user_version=1;"); err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, raw)
	raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n := scalar[int](t, db, "SELECT count(*) FROM issue WHERE title='Persisted'"); n != 1 {
		t.Fatal("legacy data lost")
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM schema_migration WHERE version=1"); n != 1 {
		t.Fatal("legacy database not adopted into the ledger")
	}
	// Adoption itself changes nothing, but the adopted v1 database is then upgraded to the
	// latest schema, so it must have been backed up in its original v1 form first.
	got := backups(t, path)
	if len(got) != 1 {
		t.Fatalf("want one pre-upgrade backup, got %v", got)
	}
	bak, _ := sql.Open("sqlite", "file:"+got[0]+"?mode=ro")
	defer bak.Close()
	if v := scalar[int](t, bak, "PRAGMA user_version"); v != 1 {
		t.Fatalf("backup user_version=%d", v)
	}
	if n := scalar[int](t, bak, "SELECT count(*) FROM issue WHERE title='Persisted'"); n != 1 {
		t.Fatal("backup lost the legacy data")
	}
}

func TestVersionOneWithoutRecognisableSchemaIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	raw, _ := sql.Open("sqlite", "file:"+path)
	raw.Exec("CREATE TABLE unrelated(x); PRAGMA user_version=1;")
	raw.Close()
	db, err := Open(path)
	if err == nil {
		db.Close()
		t.Fatal("foreign database accepted")
	}
	if !strings.Contains(err.Error(), "schema_inconsistent") {
		t.Fatal(err)
	}
}

func twoMigrations() []Migration {
	return []Migration{
		{1, "first", "CREATE TABLE a(id INTEGER PRIMARY KEY, v TEXT);"},
		{2, "second", "ALTER TABLE a ADD COLUMN w TEXT; CREATE TABLE b(id INTEGER PRIMARY KEY);"},
	}
}

func TestUpgradeBacksUpFirstAndAppliesInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := openWith(path, twoMigrations()[:1])
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("INSERT INTO a(v) VALUES('keep')")
	db.Close()

	db, err = openWith(path, twoMigrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v := scalar[int](t, db, "PRAGMA user_version"); v != 2 {
		t.Fatalf("user_version=%d", v)
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM schema_migration"); n != 2 {
		t.Fatalf("ledger=%d", n)
	}
	got := backups(t, path)
	if len(got) != 1 {
		t.Fatalf("want one backup, got %v", got)
	}
	if info, _ := os.Stat(got[0]); info.Mode().Perm() != 0600 {
		t.Fatalf("backup mode %v", info.Mode().Perm())
	}
	bak, _ := sql.Open("sqlite", "file:"+got[0]+"?mode=ro")
	defer bak.Close()
	if v := scalar[int](t, bak, "PRAGMA user_version"); v != 1 {
		t.Fatalf("backup should hold the pre-upgrade schema, user_version=%d", v)
	}
	if s := scalar[string](t, bak, "SELECT v FROM a"); s != "keep" {
		t.Fatalf("backup lost data: %q", s)
	}
}

func TestFailedMigrationRollsBackCompletely(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := openWith(path, twoMigrations()[:1])
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("INSERT INTO a(v) VALUES('keep')")
	db.Close()

	broken := append(twoMigrations()[:1], Migration{2, "broken", "CREATE TABLE half(x); INSERT INTO missing_table VALUES(1);"})
	if db, err = openWith(path, broken); err == nil {
		db.Close()
		t.Fatal("broken migration accepted")
	} else if !strings.Contains(err.Error(), "rolled back") {
		t.Fatal(err)
	}
	raw, _ := sql.Open("sqlite", "file:"+path)
	defer raw.Close()
	if v := scalar[int](t, raw, "PRAGMA user_version"); v != 1 {
		t.Fatalf("user_version advanced to %d", v)
	}
	if n := scalar[int](t, raw, "SELECT count(*) FROM sqlite_master WHERE name='half'"); n != 0 {
		t.Fatal("partial DDL survived")
	}
	if n := scalar[int](t, raw, "SELECT count(*) FROM schema_migration"); n != 1 {
		t.Fatalf("ledger=%d", n)
	}
	if len(backups(t, path)) != 1 {
		t.Fatal("expected the pre-upgrade backup to exist for the failed attempt")
	}
	// A corrected migration set upgrades the same file.
	if db, err = openWith(path, twoMigrations()); err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func TestEditedAppliedMigrationDetected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db, err := openWith(path, twoMigrations())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	edited := twoMigrations()
	edited[0].SQL += " -- quietly edited"
	if db, err = openWith(path, edited); err == nil {
		db.Close()
		t.Fatal("edited migration accepted")
	} else if !strings.Contains(err.Error(), "schema_tampered") {
		t.Fatal(err)
	}
}

func TestMigrationOrderingValidated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	gap := []Migration{{1, "a", "CREATE TABLE a(x);"}, {3, "c", "CREATE TABLE c(x);"}}
	if db, err := openWith(path, gap); err == nil {
		db.Close()
		t.Fatal("non-contiguous migrations accepted")
	}
}

func TestEmbeddedMigrationsWellFormed(t *testing.T) {
	m, err := embeddedMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(m) == 0 || m[0].Version != 1 {
		t.Fatalf("%+v", m)
	}
	for _, x := range m {
		if strings.Contains(strings.ToLower(x.SQL), "user_version") {
			t.Errorf("migration %d sets user_version itself; the runner owns it", x.Version)
		}
	}
}

// Migration 0002 rebuilds the issue table; existing issues, history, receipts and FTS
// must survive and foreign keys must still hold.
func TestMigration0002PreservesExistingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	db, err := openWith(path, all[:1])
	if err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, db)
	for _, q := range []string{
		"INSERT INTO history(issue_id,revision,actor_id,snapshot) VALUES('i',1,'a','{}')",
		"INSERT INTO receipt VALUES('w','a','op-00000001','h','{}')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v := scalar[int](t, db, "PRAGMA user_version"); v != len(all) {
		t.Fatalf("user_version=%d", v)
	}
	if got := scalar[string](t, db, "SELECT title||'/'||origin FROM issue WHERE id='i'"); got != "Persisted/native" {
		t.Fatalf("issue not preserved: %q", got)
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM history WHERE issue_id='i'") + scalar[int](t, db, "SELECT count(*) FROM receipt"); n != 2 {
		t.Fatal("history or receipt lost")
	}
	if rows, err := db.Query("PRAGMA foreign_key_check"); err != nil {
		t.Fatal(err)
	} else {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations after rebuild")
		}
	}
	if id := scalar[string](t, db, "SELECT id FROM issue_fts WHERE issue_fts MATCH 'persisted'"); id != "i" {
		t.Fatal("FTS content lost")
	}
	// Triggers were recreated: an edit must re-index.
	db.Exec("UPDATE issue SET title='Renamed uniquetoken' WHERE id='i'")
	if id := scalar[string](t, db, "SELECT id FROM issue_fts WHERE issue_fts MATCH 'uniquetoken'"); id != "i" {
		t.Fatal("update trigger missing after rebuild")
	}
	// Widened status set is enforced; unknown values still rejected.
	if _, err := db.Exec("UPDATE issue SET status='in_progress' WHERE id='i'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE issue SET status='whatever' WHERE id='i'"); err == nil {
		t.Fatal("unknown status accepted")
	}
	if len(backups(t, path)) != 1 {
		t.Fatal("upgrade of an existing database must back it up first")
	}
}

func latestVersion(t *testing.T) int {
	t.Helper()
	m, err := embeddedMigrations()
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// A migration that leaves a dangling reference must fail and roll back, even though
// enforcement is off while it runs.
func TestMigrationLeavingForeignKeyViolationRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	base := []Migration{{1, "parent_child", "CREATE TABLE p(id TEXT PRIMARY KEY); CREATE TABLE c(pid TEXT REFERENCES p(id)); INSERT INTO p VALUES('x'); INSERT INTO c VALUES('x');"}}
	db, err := openWith(path, base)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	bad := append(base[:1:1], Migration{2, "orphan", "DELETE FROM p;"})
	if db, err = openWith(path, bad); err == nil {
		db.Close()
		t.Fatal("migration that orphans rows was accepted")
	} else if !strings.Contains(err.Error(), "foreign key") {
		t.Fatal(err)
	}
	raw, _ := sql.Open("sqlite", "file:"+path)
	defer raw.Close()
	if n := scalar[int](t, raw, "SELECT count(*) FROM p"); n != 1 {
		t.Fatalf("rolled-back migration deleted rows: %d", n)
	}
	// Enforcement is back on for ordinary use after a failed migration attempt.
	db, err = openWith(path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if scalar[int](t, db, "PRAGMA foreign_keys") != 1 {
		t.Fatal("foreign keys left disabled")
	}
}

// Migration 0004 must leave every existing issue valid and ordered by creation time, within
// each priority group, with gaps; nothing is estimated, assigned or promoted on its behalf.
func TestMigration0004BackfillsDefaultsAndRanks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 4 {
		t.Skip("migration 0004 not present")
	}
	db, err := openWith(path, all[:3])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w'),('x')",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('a','w','human'),('b','x','human')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ins := "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES(?,?,?,?,'','triage',?,1,?,?)"
	for _, r := range [][]any{
		{"i3", "TI-3", "w", "third", "a", "2026-03-01", "2026-03-01"},
		{"i1", "TI-1", "w", "first", "a", "2026-01-01", "2026-01-01"},
		{"i2", "TI-2", "w", "second", "a", "2026-02-01", "2026-02-01"},
		{"j1", "TI-4", "x", "other workspace", "b", "2026-05-01", "2026-05-01"},
	} {
		if _, err := db.Exec(ins, r...); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want := map[string]int{"i1": 1024, "i2": 2048, "i3": 3072, "j1": 1024} // per workspace, creation order
	for id, rank := range want {
		if got := scalar[int](t, db, "SELECT rank FROM issue WHERE id=?", id); got != rank {
			t.Errorf("%s rank %d, want %d", id, got, rank)
		}
	}
	if got := scalar[string](t, db, "SELECT type||'/'||priority||'/'||acceptance||'/'||work_kind||'/'||coalesce(story_points,'none')||'/'||coalesce(parent_id,'root') FROM issue WHERE id='i1'"); got != "task/unprioritized/[]/other/none/root" {
		t.Fatalf("defaults: %q", got)
	}
	if got := scalar[string](t, db, "SELECT status FROM issue WHERE id='i1'"); got != "triage" {
		t.Fatalf("migration changed a status: %s", got)
	}
	// The new constraints are live.
	for name, q := range map[string]string{
		"points zero":      "UPDATE issue SET story_points=0 WHERE id='i1'",
		"points too large": "UPDATE issue SET story_points=101 WHERE id='i1'",
		"bad type":         "UPDATE issue SET type='subtask' WHERE id='i1'",
		"bad priority":     "UPDATE issue SET priority='none' WHERE id='i1'",
		"missing parent":   "UPDATE issue SET parent_id='ghost' WHERE id='i1'",
		"self link":        "INSERT INTO issue_link VALUES('w','i1','i1','blocks','a','t')",
		"unordered relate": "INSERT INTO issue_link VALUES('w','i2','i1','relates','a','t')",
		"unknown kind":     "INSERT INTO issue_link VALUES('w','i1','i2','friends','a','t')",
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := db.Exec("INSERT INTO issue_link VALUES('w','i1','i2','relates','a','t')"); err != nil {
		t.Fatalf("a canonical symmetric link must be accepted: %v", err)
	}
	if rows, _ := db.Query("PRAGMA foreign_key_check"); rows != nil {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations after migration")
		}
	}
}

// Migration 0005 rebuilds actor (referenced by many tables) and must lose nothing.
func TestMigration0005RebuildsActorAndAddsClaims(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 5 {
		t.Skip("migration 0005 not present")
	}
	db, err := openWith(path, all[:4])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w'),('x')",
		"INSERT INTO actor(id,workspace_id,kind,display_name,origin) VALUES('a','w','human','Pat','native'),('g','w','agent','local agent','import'),('b','x','human',NULL,'native')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,executor_id,revision,created_at,updated_at) VALUES('i','TI-1','w','t','','triage','a','g',1,'t','t')",
		"INSERT INTO history(issue_id,revision,actor_id,snapshot) VALUES('i',1,'g','{}')",
		"INSERT INTO receipt(workspace_id,actor_id,operation_id,input_hash,result) VALUES('w','a','op-00000001','h','{}')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := scalar[string](t, db, "SELECT kind||'/'||display_name||'/'||origin FROM actor WHERE id='g'"); got != "agent/local agent/import" {
		t.Fatalf("actor data lost: %q", got)
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM actor WHERE kind='system'"); n != 2 {
		t.Fatalf("each workspace needs exactly one system actor, got %d", n)
	}
	if n := scalar[int](t, db, "SELECT count(DISTINCT workspace_id) FROM actor WHERE kind='system'"); n != 2 {
		t.Fatal("system actors not one per workspace")
	}
	if _, err := db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('s2','w','system')"); err == nil {
		t.Fatal("a second system actor in one workspace was accepted")
	}
	if _, err := db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('r','w','robot')"); err == nil {
		t.Fatal("unknown actor kind accepted")
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM history WHERE actor_id='g'") + scalar[int](t, db, "SELECT count(*) FROM receipt WHERE actor_id='a'") + scalar[int](t, db, "SELECT count(*) FROM issue WHERE executor_id='g' AND creator_id='a'"); n != 3 {
		t.Fatal("rows referencing actors were lost in the rebuild")
	}
	if rows, _ := db.Query("PRAGMA foreign_key_check"); rows != nil {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations after rebuild")
		}
	}

	// The database refuses a second active claim, whoever asks; ended claims do not count.
	ins := "INSERT INTO claim(id,workspace_id,issue_id,holder_id,generation,lease_seconds,acquired_ms,heartbeat_ms,expires_ms,state) VALUES(?,?,?,?,?,900,1,1,2,?)"
	if _, err := db.Exec(ins, "c1", "w", "i", "g", 1, "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ins, "c2", "w", "i", "a", 2, "active"); err == nil {
		t.Fatal("two active claims on one issue were accepted")
	}
	if _, err := db.Exec("UPDATE claim SET state='released' WHERE id='c1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ins, "c2", "w", "i", "a", 2, "active"); err != nil {
		t.Fatalf("a new claim after the old one ended: %v", err)
	}
	if _, err := db.Exec(ins, "c3", "w", "i", "a", 2, "released"); err == nil {
		t.Fatal("a generation was reused for one issue")
	}
	if _, err := db.Exec("UPDATE claim SET lease_seconds=5 WHERE id='c2'"); err == nil {
		t.Fatal("a lease shorter than 30 s was accepted")
	}
}

func TestInspectClassifiesFilesWithoutModifyingThem(t *testing.T) {
	dir := t.TempDir()
	all, _ := embeddedMigrations()

	// A current database is sound and reports its epoch and counts.
	good := filepath.Join(dir, "good.db")
	db, err := Open(good)
	if err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, db)
	db.Close()
	before := sha(t, good)
	r, err := Inspect(good)
	if err != nil || len(r.Problems) != 0 || r.SchemaVersion != len(all) || len(r.Epoch) != 32 || r.Counts["issue"] != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if sha(t, good) != before {
		t.Fatal("inspection modified the file")
	}
	if _, err := os.Stat(good + "-wal"); err == nil {
		t.Fatal("inspection created a WAL sidecar")
	}

	// A P0-preview database has version 1 and no ledger: sound, and adopted when opened.
	legacy := filepath.Join(dir, "legacy.db")
	raw, _ := sql.Open("sqlite", "file:"+legacy)
	raw.SetMaxOpenConns(1)
	raw.Exec(all[0].SQL + "\nPRAGMA user_version=1;")
	raw.Close()
	if r, err = Inspect(legacy); err != nil || len(r.Problems) != 0 || r.SchemaVersion != 1 {
		t.Fatalf("a ledger-less v1 file is a valid restore source: %+v %v", r, err)
	}

	// Files that are not trustworthy say why, and never error out.
	garbage := filepath.Join(dir, "garbage.db")
	os.WriteFile(garbage, []byte("definitely not sqlite, but long enough to not look empty ........................"), 0o600)
	empty := filepath.Join(dir, "empty.db")
	os.WriteFile(empty, nil, 0o600)
	future := filepath.Join(dir, "future.db")
	fdb, _ := Open(future)
	fdb.Exec("PRAGMA user_version=99")
	fdb.Close()
	for name, path := range map[string]string{"garbage": garbage, "empty": empty, "future": future} {
		r, err := Inspect(path)
		if err != nil || len(r.Problems) == 0 {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		if name == "future" && !r.Newer {
			t.Error("a newer schema must be flagged Newer")
		}
	}
}

func sha(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum)
}

// Migration 0006 must leave every existing actor active, keep authorship intact and add no
// uniqueness rule that existing data could violate (two imported agents may share a name).
func TestMigration0006AddsTeammatesWithoutBreakingExistingActors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 6 {
		t.Skip("migration 0006 not present")
	}
	db, err := openWith(path, all[:5])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w')",
		"INSERT INTO actor(id,workspace_id,kind,display_name,origin) VALUES('p','w','human',NULL,'native'),('a1','w','agent','local agent','import'),('a2','w','agent','local agent','import')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,executor_id,revision,created_at,updated_at) VALUES('i','TI-1','w','t','','triage','a1','a2',1,'t','t')",
		"INSERT INTO claim(id,workspace_id,issue_id,holder_id,generation,lease_seconds,acquired_ms,heartbeat_ms,expires_ms,state) VALUES('c','w','i','a2',1,900,1,1,2,'expired')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatalf("two agents sharing a name must not block the upgrade: %v", err)
	}
	defer db.Close()
	if n := scalar[int](t, db, "SELECT count(*) FROM actor WHERE active=1 AND deactivated_at IS NULL AND role='' AND steward_id IS NULL"); n < 3 {
		t.Fatalf("existing actors must stay active with no steward: %d", n)
	}
	if got := scalar[string](t, db, "SELECT display_name FROM actor WHERE id='p'"); got != "You" {
		t.Fatalf("the unnamed person is named %q", got)
	}
	if got := scalar[string](t, db, "SELECT display_name FROM actor WHERE id='a1'"); got != "local agent" {
		t.Fatalf("an existing name was changed: %q", got)
	}
	if n := scalar[int](t, db, "SELECT count(*) FROM issue WHERE creator_id='a1' AND executor_id='a2'"); n != 1 {
		t.Fatal("authorship lost")
	}
	if got := scalar[string](t, db, "SELECT coalesce(profile_revision,'none') FROM claim WHERE id='c'"); got != "none" {
		t.Fatalf("an old claim must not be given a profile it never had: %q", got)
	}
	for name, q := range map[string]string{
		"active out of range":     "UPDATE actor SET active=2 WHERE id='a1'",
		"zero concurrency":        "INSERT INTO execution_profile(agent_id,revision,harness,max_concurrent,created_at,created_by) VALUES('a1',1,'codex',0,'t','p')",
		"too much concurrency":    "INSERT INTO execution_profile(agent_id,revision,harness,max_concurrent,created_at,created_by) VALUES('a1',1,'codex',21,'t','p')",
		"revision zero":           "INSERT INTO execution_profile(agent_id,revision,harness,created_at,created_by) VALUES('a1',0,'codex','t','p')",
		"profile for no one":      "INSERT INTO execution_profile(agent_id,revision,harness,created_at,created_by) VALUES('ghost',1,'codex','t','p')",
		"unknown event kind":      "INSERT INTO actor_event(actor_id,at,by_id,kind) VALUES('a1','t','p','promoted')",
		"steward is not an actor": "UPDATE actor SET steward_id='ghost' WHERE id='a1'",
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Revisions are append-only by key: the same revision cannot be written twice.
	ok := "INSERT INTO execution_profile(agent_id,revision,harness,created_at,created_by) VALUES('a1',1,'codex','t','p')"
	if _, err := db.Exec(ok); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ok); err == nil {
		t.Fatal("a profile revision was written twice")
	}
	if rows, _ := db.Query("PRAGMA foreign_key_check"); rows != nil {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations after migration")
		}
	}
}

func TestMigration0008AddsAttemptsWithTheirGuarantees(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 8 {
		t.Skip("migration 0008 not present")
	}
	db, err := openWith(path, all[:7])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w')",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('a','w','agent')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('i','TI-1','w','t','','triage','a',1,'t','t')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('j','TI-2','w','t','','triage','a',1,'t','t')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	attempt := func(id, issue string, n int, state string) error {
		_, err := db.Exec("INSERT INTO attempt(id,workspace_id,issue_id,number,actor_id,state,issue_revision,brief,brief_sha256,started_ms) VALUES(?,'w',?,?,'a',?,1,'{}','h',1)", id, issue, n, state)
		return err
	}
	if err := attempt("a1", "i", 1, "running"); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"a second executing attempt on one issue": attempt("a2", "i", 2, "waiting"),
		"a reused attempt number":                 attempt("a3", "i", 1, "failed"),
		"an unknown state":                        attempt("a4", "j", 1, "accepted"),
		"an attempt on no issue":                  attempt("a5", "ghost", 1, "failed"),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Ended attempts do not block the next one, and numbers keep counting.
	if _, err := db.Exec("UPDATE attempt SET state='interrupted',ended_ms=2 WHERE id='a1'"); err != nil {
		t.Fatal(err)
	}
	if err := attempt("a6", "i", 2, "running"); err != nil {
		t.Fatalf("%v", err)
	}
	sess := "INSERT INTO attempt_session(id,workspace_id,attempt_id,kind,harness,external_id,attached_ms) VALUES(?,'w',?,?,?,?,1)"
	if _, err := db.Exec(sess, "s1", "a1", "session", "claude-code", "x"); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]any{
		"the same external session on another attempt": {"s2", "a6", "session", "claude-code", "x"},
		"an unknown session kind":                      {"s3", "a6", "thread", "claude-code", "y"},
	} {
		if _, err := db.Exec(sess, args...); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := db.Exec(sess, "s4", "a6", "session", "codex", "x"); err != nil {
		t.Fatalf("the same external id under another harness is a different session: %v", err)
	}
	ev := "INSERT INTO attempt_event(workspace_id,attempt_id,issue_id,actor_id,at_ms,kind,dedupe_key) VALUES('w',?,?,'a',1,?,?)"
	if _, err := db.Exec(ev, "a1", "i", "progress", "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ev, "a1", "i", "progress", "k1"); err == nil {
		t.Error("a repeated dedupe key on one attempt was accepted")
	}
	if _, err := db.Exec(ev, "a6", "i", "progress", "k1"); err != nil {
		t.Errorf("a dedupe key is per attempt: %v", err)
	}
	if _, err := db.Exec(ev, "a1", "i", "progress", nil); err != nil {
		t.Errorf("unkeyed events can repeat: %v", err)
	}
	if _, err := db.Exec(ev, "a1", "i", "approved", nil); err == nil {
		t.Error("an unknown event kind was accepted")
	}
	if rows, _ := db.Query("PRAGMA foreign_key_check"); rows != nil {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations")
		}
	}
}

func TestMigration0009AddsReviewsWithTheirGuarantees(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 9 {
		t.Skip("migration 0009 not present")
	}
	db, err := openWith(path, all[:8])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w')",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('a','w','agent')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('i','TI-1','w','t','','in_progress','a',1,'t','t')",
		"INSERT INTO attempt(id,workspace_id,issue_id,number,actor_id,state,issue_revision,brief,brief_sha256,started_ms) VALUES('at','w','i',1,'a','succeeded',1,'{}','h',1)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sub := func(id string, n int, state string) error {
		_, err := db.Exec("INSERT INTO submission(id,workspace_id,issue_id,number,attempt_id,submitted_by,state,brief,brief_sha256,issue_revision,review_token,submitted_ms) VALUES(?,'w','i',?,'at','a',?,'{}','h',1,'tok',1)", id, n, state)
		return err
	}
	if err := sub("s1", 1, "pending"); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"a second pending submission on one issue": sub("s2", 2, "pending"),
		"a reused submission number":               sub("s3", 1, "returned"),
		"an unknown state":                         sub("s4", 4, "approved"),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := db.Exec("UPDATE submission SET state='returned' WHERE id='s1'"); err != nil {
		t.Fatal(err)
	}
	if err := sub("s5", 2, "pending"); err != nil {
		t.Fatalf("a new submission after the old one was decided: %v", err)
	}
	ev := "INSERT INTO evidence(id,submission_id,position,kind,label,detail) VALUES(?,?,?,?,?,'{}')"
	if _, err := db.Exec(ev, "e1", "s1", 0, "check", "tests"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ev, "e2", "s1", 0, "check", "dup position"); err == nil {
		t.Error("two pieces of evidence at one position were accepted")
	}
	if _, err := db.Exec(ev, "e3", "s1", 1, "screenshot", "x"); err == nil {
		t.Error("an unknown evidence kind was accepted")
	}
	// Submitted evidence cannot be edited or removed, even by direct SQL.
	if _, err := db.Exec("UPDATE evidence SET label='x' WHERE id='e1'"); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Errorf("evidence was edited: %v", err)
	}
	if _, err := db.Exec("DELETE FROM evidence WHERE id='e1'"); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Errorf("evidence was deleted: %v", err)
	}
	if _, err := db.Exec("INSERT INTO handoff(id,workspace_id,issue_id,attempt_id,actor_id,kind,created_ms) VALUES('h','w','i','at','a','invented',1)"); err == nil {
		t.Error("an unknown handoff kind was accepted")
	}
	if _, err := db.Exec("INSERT INTO review_event(workspace_id,submission_id,issue_id,at_ms,actor_id,kind) VALUES('w','s1','i',1,'a','approved')"); err == nil {
		t.Error("an unknown review event kind was accepted")
	}
	if rows, _ := db.Query("PRAGMA foreign_key_check"); rows != nil {
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign key violations")
		}
	}
}

// Migration 0021 rebuilds inbox_item to allow the project and sprint kinds. Every notice that already
// exists must come through unchanged, in order, with its sequence number (clients hold cursors), and the
// rebuilt table must still refuse deletes and edits to anything but the read and handled marks.
func TestInboxRebuildKeepsExistingNoticesAndTheirRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, err := embeddedMigrations()
	if err != nil {
		t.Fatal(err)
	}
	var before []Migration
	for _, m := range all {
		if m.Version <= 20 {
			before = append(before, m)
		}
	}
	db, err := openWith(path, before)
	if err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, db)
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,detail,by_id,created_ms,read_ms) VALUES('n1','w','a','assigned','i','issue','i','assigned:1','first','{\"role\":\"owner\"}',NULL,100,150),('n2','w','a','budget_alert',NULL,'budget_alert','7','budget_alert:7','second','{}',NULL,200,NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('bad','w','a','sprint_closed','sprint','s','x','x',1)"); err == nil {
		t.Fatal("the old table should not know the sprint kinds")
	}
	db.Close()
	db, err = openWith(path, all)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n := scalar[int](t, db, "SELECT count(*) FROM inbox_item"); n != 2 {
		t.Fatalf("%d notices survived", n)
	}
	if s := scalar[string](t, db, "SELECT group_concat(id||':'||seq||':'||kind||':'||summary||':'||detail||':'||coalesce(read_ms,'-')||':'||created_ms,'|') FROM (SELECT * FROM inbox_item ORDER BY seq)"); s != `n1:1:assigned:first:{"role":"owner"}:150:100|n2:2:budget_alert:second:{}:-:200` {
		t.Fatalf("notices changed: %s", s)
	}
	for _, kind := range [][2]string{{"project_health", "project"}, {"milestone_state", "milestone"}, {"sprint_started", "sprint"}, {"sprint_closed", "sprint"}} {
		if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES(?,?,?,?,?,?,?,?,?)", "x-"+kind[0], "w", "a", kind[0], kind[1], "s", kind[0]+":1", "s", 300); err != nil {
			t.Fatalf("%s: %v", kind[0], err)
		}
	}
	if s := scalar[int](t, db, "SELECT seq FROM inbox_item WHERE id='x-project_health'"); s != 3 {
		t.Fatalf("sequence did not continue: %d", s)
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('z','w','a','nonsense','sprint','s','z','s',1)"); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('z','w','a','assigned','nonsense','s','z','s',1)"); err == nil {
		t.Fatal("an unknown subject was accepted")
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('dup','w','a','assigned','issue','i','assigned:1','again',1)"); err == nil {
		t.Fatal("the per-recipient dedupe key stopped being unique")
	}
	if _, err = db.Exec("DELETE FROM inbox_item WHERE id='n1'"); err == nil {
		t.Fatal("a notice was deleted")
	}
	if _, err = db.Exec("UPDATE inbox_item SET summary='edited' WHERE id='n1'"); err == nil {
		t.Fatal("a notice was edited")
	}
	if _, err = db.Exec("UPDATE inbox_item SET done_ms=500 WHERE id='n1'"); err != nil {
		t.Fatalf("marking handled must still work: %v", err)
	}
	if scalar[int](t, db, "SELECT count(*) FROM sqlite_master WHERE type='index' AND name='inbox_item_open'") != 1 {
		t.Fatal("the inbox index was lost")
	}
}

func TestMigration0033GivesOldDeferralsTheirMoment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, _ := embeddedMigrations()
	if len(all) < 33 {
		t.Skip("migration 0033 not present")
	}
	db, err := openWith(path, all[:32])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id) VALUES('w')",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('a','w','human')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at,deferred_until) VALUES('i1','TI-1','w','later','','triage','a',1,'2027-01-01','2027-01-01','2027-03-01')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('i2','TI-2','w','now','','triage','a',1,'2027-01-01','2027-01-01')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A deferral made before zones were kept was a day on this Mac's calendar: it ends at the start of that day here.
	day, _ := time.ParseInLocation("2006-01-02", "2027-03-01", time.Local)
	if got := scalar[int64](t, db, "SELECT deferred_until_ms FROM issue WHERE id='i1'"); got != day.UnixMilli() {
		t.Fatalf("deferred_until_ms %d, want %d", got, day.UnixMilli())
	}
	if got := scalar[int](t, db, "SELECT count(*) FROM issue WHERE id='i2' AND deferred_until_ms IS NULL AND deferred_timezone IS NULL"); got != 1 {
		t.Fatal("an issue that was not deferred became deferred")
	}
	if _, err := db.Exec("UPDATE issue SET deferred_timezone=? WHERE id='i1'", strings.Repeat("x", 65)); err == nil {
		t.Fatal("an over-long zone name was stored")
	}
}

func TestMigration0034AddsMentionsAndKeepsTheInbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	all, err := embeddedMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 34 {
		t.Skip("migration 0034 not present")
	}
	db, err := openWith(path, all[:33])
	if err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, db)
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,detail,by_id,created_ms,read_ms) VALUES('n1','w','a','assigned','i','issue','i','assigned:1','first','{\"role\":\"owner\"}',NULL,100,150),('n2','w','a','sprint_closed',NULL,'sprint','s','sprint_closed:s','second','{}',NULL,200,NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('bad','w','a','mentioned','issue','i','x','x',1)"); err == nil {
		t.Fatal("the old table should not know mentions")
	}
	db.Close()
	db, err = openWith(path, all[:34])
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Every notice survives unchanged, with its sequence number, so a client's cursor stays valid.
	if s := scalar[string](t, db, "SELECT group_concat(id||':'||seq||':'||kind||':'||summary||':'||detail||':'||coalesce(read_ms,'-')||':'||created_ms,'|') FROM (SELECT * FROM inbox_item ORDER BY seq)"); s != `n1:1:assigned:first:{"role":"owner"}:150:100|n2:2:sprint_closed:second:{}:-:200` {
		t.Fatalf("notices changed: %s", s)
	}
	if _, err = db.Exec("INSERT INTO inbox_item(id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,created_ms) VALUES('m1','w','a','mentioned','i','issue','i','mentioned:c1','x mentioned you',300)"); err != nil {
		t.Fatal(err)
	}
	if s := scalar[int](t, db, "SELECT seq FROM inbox_item WHERE id='m1'"); s != 3 {
		t.Fatalf("sequence restarted: %d", s)
	}
	// The rebuilt table keeps its rules: never deleted, and only read/handled may change.
	if _, err = db.Exec("DELETE FROM inbox_item WHERE id='m1'"); err == nil {
		t.Fatal("a notice was deleted")
	}
	if _, err = db.Exec("UPDATE inbox_item SET summary='edited' WHERE id='m1'"); err == nil {
		t.Fatal("a notice was rewritten")
	}
	if _, err = db.Exec("INSERT INTO comment(id,workspace_id,issue_id,author_id,body,created_at) VALUES('c1','w','i','a','hi','2027-01-01')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO comment_mention(comment_id,actor_id) VALUES('c1','a')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO comment_mention(comment_id,actor_id) VALUES('c1','nobody')"); err == nil {
		t.Fatal("a mention of nobody was stored")
	}
}
