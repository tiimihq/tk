package backup_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

type install struct {
	t      *testing.T
	dir    string
	db     *sql.DB
	svc    *app.Service
	person domain.Context
}

var ops int

func op() string { ops++; return fmt.Sprintf("backup-op-%07d", ops) }

func newDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tiimi-bk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// newInstall is a running installation: a database with a workspace and one person.
func newInstall(t *testing.T) *install {
	t.Helper()
	dir := newDir(t)
	db, err := sqlite.Open(filepath.Join(dir, backup.DBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := app.New(db)
	svc.SetDataDir(dir)
	svc.SetBuild("test-build")
	person, err := svc.Bootstrap()
	if err != nil {
		t.Fatal(err)
	}
	return &install{t: t, dir: dir, db: db, svc: svc, person: person}
}

func (in *install) stop() {
	in.t.Helper()
	if err := in.db.Close(); err != nil {
		in.t.Fatal(err)
	}
}

func (in *install) issue(title string) domain.Issue {
	in.t.Helper()
	i, err := in.svc.Create(context.Background(), in.person, domain.Create{OperationID: op(), Title: title, Description: "about " + title})
	if err != nil {
		in.t.Fatal(err)
	}
	return i
}

func (in *install) rename(i domain.Issue, title string) domain.Issue {
	in.t.Helper()
	out, err := in.svc.Update(context.Background(), in.person, domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, Title: &title})
	if err != nil {
		in.t.Fatal(err)
	}
	return out
}

func (in *install) count(table string) int {
	in.t.Helper()
	var n int
	if err := in.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		in.t.Fatal(err)
	}
	return n
}

func (in *install) manualBackup() backup.Entry {
	in.t.Helper()
	e, err := in.svc.CreateBackup(context.Background(), in.person)
	if err != nil {
		in.t.Fatal(err)
	}
	return e
}

func fileSHA(t *testing.T, path string) string {
	t.Helper()
	sum, _, err := backupHash(path)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func TestBackupIsVerifiedDescribedAndPrivate(t *testing.T) {
	in := newInstall(t)
	for _, title := range []string{"one", "two", "three"} {
		in.issue(title)
	}
	e := in.manualBackup()
	if !e.Verified || !e.ChecksumVerified || e.Kind != backup.KindManual || e.Counts["issue"] != 3 || e.SchemaVersion != sqlite.LatestVersion() || len(e.Epoch) != 32 || e.AppVersion != "test-build" || len(e.SHA256) != 64 {
		t.Fatalf("%+v", e)
	}
	if got := fileSHA(t, e.Path); got != e.SHA256 {
		t.Fatal("the manifest checksum does not match the file")
	}
	for _, p := range []struct {
		path string
		want os.FileMode
	}{{e.Path, 0o600}, {strings.TrimSuffix(e.Path, ".db") + ".json", 0o600}, {backup.Dir(in.dir), 0o700}} {
		if info, err := os.Stat(p.path); err != nil || info.Mode().Perm() != p.want {
			t.Fatalf("%s: %v %v", p.path, info, err)
		}
	}
	list, err := in.svc.ListBackups(context.Background(), in.person)
	if err != nil || len(list) != 1 || list[0].ID != e.ID || list[0].Counts["issue"] != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	// The copy is a real database holding the data, and the original was not changed by it.
	ro, _ := sqlite.ReadOnly(e.Path)
	defer ro.Close()
	var title string
	if err := ro.QueryRow("SELECT title FROM issue WHERE identifier='TI-2'").Scan(&title); err != nil || title != "two" {
		t.Fatalf("%q %v", title, err)
	}
	if got, err := in.svc.VerifyBackup(context.Background(), in.person, e.ID); err != nil || !got.Verified {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestOnlyAPersonCanBackUp(t *testing.T) {
	in := newInstall(t)
	if _, err := in.db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('agent-1',?,'agent')", in.person.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	agent := domain.Context{WorkspaceID: in.person.WorkspaceID, Actor: domain.Actor{ID: "agent-1", Kind: "agent"}}
	if _, err := in.svc.CreateBackup(context.Background(), agent); err == nil {
		t.Fatal("an agent created a backup")
	}
	if _, err := in.svc.Export(context.Background(), agent); err == nil {
		t.Fatal("an agent exported the workspace")
	}
}

// Backups taken while the service is busy writing must each be a consistent snapshot, never a
// torn mixture of before and after a change.
func TestBackupsTakenWhileWritingAreConsistent(t *testing.T) {
	in := newInstall(t)
	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			i, err := in.svc.Create(context.Background(), in.person, domain.Create{OperationID: op(), Title: fmt.Sprintf("busy %d", n)})
			if err != nil {
				return
			}
			title := fmt.Sprintf("busy %d (edited)", n)
			in.svc.Update(context.Background(), in.person, domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, Title: &title})
		}
	}()
	var entries []backup.Entry
	for n := 0; n < 12; n++ {
		e := in.manualBackup()
		entries = append(entries, e)
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	writer.Wait()
	for _, e := range entries {
		got, err := backup.Verify(e.Path)
		if err != nil || !got.Verified {
			t.Fatalf("%s: %+v %v", e.ID, got, err)
		}
		ro, _ := sqlite.ReadOnly(e.Path)
		// Every issue's revision equals the newest history row for it: no half-applied change.
		var torn int
		ro.QueryRow(`SELECT count(*) FROM issue i WHERE i.revision <> (SELECT max(revision) FROM history h WHERE h.issue_id=i.id)`).Scan(&torn)
		var orphans int
		ro.QueryRow(`SELECT count(*) FROM history h WHERE NOT EXISTS (SELECT 1 FROM issue i WHERE i.id=h.issue_id)`).Scan(&orphans)
		ro.Close()
		if torn != 0 || orphans != 0 {
			t.Fatalf("%s is not a consistent snapshot: %d issues disagree with their history, %d orphan history rows", e.ID, torn, orphans)
		}
	}
}

func TestDamagedAndTamperedBackupsAreDetected(t *testing.T) {
	in := newInstall(t)
	for _, title := range []string{"a", "b", "c", "d"} {
		in.issue(title)
	}
	good := in.manualBackup()
	data, _ := os.ReadFile(good.Path)

	cases := map[string]func(path string){
		"truncated":      func(p string) { os.WriteFile(p, data[:len(data)/2], 0o600) },
		"not a database": func(p string) { os.WriteFile(p, []byte("this is not sqlite at all, just text"), 0o600) },
		"empty":          func(p string) { os.WriteFile(p, nil, 0o600) },
		"edited ledger": func(p string) {
			os.WriteFile(p, data, 0o600)
			db, _ := sql.Open("sqlite", "file:"+p)
			db.Exec("UPDATE schema_migration SET checksum='deadbeef' WHERE version=2")
			db.Close()
		},
	}
	for name, damage := range cases {
		copyPath := filepath.Join(backup.Dir(in.dir), "workspace-manual-damaged-"+strings.ReplaceAll(name, " ", "-")+".db")
		damage(copyPath)
		got, err := backup.Verify(copyPath)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Verified || len(got.Problems) == 0 {
			t.Errorf("%s: a damaged backup was reported sound: %+v", name, got)
		}
		// A damaged backup can never be restored, and says why.
		p, err := backup.PreviewRestore(in.dir, copyPath)
		if err != nil || p.Restorable || p.Refusal == "" {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
	// Silent bit rot inside a page is invisible to SQLite's own checks, so Tiimi-made backups
	// carry a checksum. A managed backup whose byte flipped is caught by it...
	rotted := filepath.Join(backup.Dir(in.dir), "workspace-manual-rotted.db")
	flipped := append([]byte{}, data...)
	flipped[len(flipped)/2] ^= 0xFF
	os.WriteFile(rotted, flipped, 0o600)
	os.WriteFile(strings.TrimSuffix(rotted, ".db")+".json", mustRead(t, strings.TrimSuffix(good.Path, ".db")+".json"), 0o600)
	if got, _ := backup.Verify(rotted); got.Verified || got.ChecksumVerified || !strings.Contains(strings.Join(got.Problems, ";"), "manifest") {
		t.Fatalf("bit rot in a managed backup was not caught: %+v", got)
	}
	if p, _ := backup.PreviewRestore(in.dir, rotted); p.Restorable {
		t.Fatal("a backup that fails its checksum was offered for restore")
	}
	// ...while the same damage to a file with no manifest can only be reported honestly as
	// "structure sound, checksum unknown": it is never presented as checksum-verified.
	bare := filepath.Join(t.TempDir(), "bare.db")
	os.WriteFile(bare, flipped, 0o600)
	if got, _ := backup.Verify(bare); got.ChecksumVerified {
		t.Fatalf("a file with no manifest was claimed checksum-verified: %+v", got)
	}
	if p, _ := backup.PreviewRestore(in.dir, bare); p.Restorable && !strings.Contains(strings.Join(p.Warnings, ";"), "no manifest checksum") {
		t.Fatalf("restoring an unmanifested backup must warn: %+v", p.Warnings)
	}
	// Modifying a backup after the fact (same size, valid database) is caught by the manifest.
	tampered := filepath.Join(backup.Dir(in.dir), "workspace-manual-tampered.db")
	os.WriteFile(tampered, data, 0o600)
	os.WriteFile(strings.TrimSuffix(tampered, ".db")+".json", mustRead(t, strings.TrimSuffix(good.Path, ".db")+".json"), 0o600)
	db, _ := sql.Open("sqlite", "file:"+tampered)
	db.Exec("UPDATE issue SET title='quietly changed' WHERE identifier='TI-1'")
	db.Close()
	got, _ := backup.Verify(tampered)
	if got.Verified || !strings.Contains(strings.Join(got.Problems, ";"), "manifest") {
		t.Fatalf("a modified backup passed: %+v", got)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPruneOnlyTouchesScheduledBackups(t *testing.T) {
	in := newInstall(t)
	in.issue("x")
	ctx := context.Background()
	var autos []backup.Entry
	for n := 0; n < 9; n++ {
		e, err := backup.Create(ctx, in.dir, backup.KindAuto, "t")
		if err != nil {
			t.Fatal(err)
		}
		autos = append(autos, e)
	}
	manual1, manual2 := in.manualBackup(), in.manualBackup()
	preUpgrade := filepath.Join(backup.Dir(in.dir), "workspace-pre-v3-20260101T000000.000000000Z.db")
	os.WriteFile(preUpgrade, mustRead(t, manual1.Path), 0o600)

	removed, err := backup.Prune(in.dir, backup.KindAuto, 7)
	if err != nil || len(removed) != 2 {
		t.Fatalf("%v %v", removed, err)
	}
	// The two oldest scheduled backups go, with their manifests; the rest are untouched.
	for _, gone := range autos[:2] {
		for _, p := range []string{gone.Path, strings.TrimSuffix(gone.Path, ".db") + ".json"} {
			if _, err := os.Stat(p); err == nil {
				t.Fatalf("%s should have been pruned", p)
			}
		}
	}
	for _, kept := range append(autos[2:], manual1, manual2) {
		if _, err := os.Stat(kept.Path); err != nil {
			t.Fatalf("%s was removed: %v", kept.ID, err)
		}
	}
	if _, err := os.Stat(preUpgrade); err != nil {
		t.Fatal("a pre-upgrade backup was pruned")
	}
	if kinds := map[string]int{}; true {
		all, _ := backup.List(in.dir)
		for _, e := range all {
			kinds[e.Kind]++
		}
		if kinds[backup.KindAuto] != 7 || kinds[backup.KindManual] != 2 || kinds[backup.KindPreUpgrade] != 1 {
			t.Fatalf("%v", kinds)
		}
	}
}

func TestAutoBackupSchedule(t *testing.T) {
	in := newInstall(t)
	ctx := context.Background()
	if e, err := in.svc.AutoBackup(ctx); err != nil || e != nil {
		t.Fatalf("a fresh install has nothing to protect, yet a backup was made: %+v %v", e, err)
	}
	in.issue("first")
	e, err := in.svc.AutoBackup(ctx)
	if err != nil || e == nil || e.Kind != backup.KindAuto {
		t.Fatalf("%+v %v", e, err)
	}
	if again, err := in.svc.AutoBackup(ctx); err != nil || again != nil {
		t.Fatalf("a second backup within a day: %+v %v", again, err)
	}
	// Age the backup past the interval: still nothing to do while nothing changed.
	age := func(e *backup.Entry, by time.Duration) {
		sidecarPath := strings.TrimSuffix(e.Path, ".db") + ".json"
		var m map[string]any
		json.Unmarshal(mustRead(t, sidecarPath), &m)
		m["createdAt"] = time.Now().Add(-by).UTC().Format(time.RFC3339Nano)
		raw, _ := json.Marshal(m)
		os.WriteFile(sidecarPath, raw, 0o600)
	}
	age(e, 25*time.Hour)
	if again, err := in.svc.AutoBackup(ctx); err != nil || again != nil {
		t.Fatalf("a backup of unchanged data: %+v %v", again, err)
	}
	in.issue("second")
	next, err := in.svc.AutoBackup(ctx)
	if err != nil || next == nil || next.Counts["issue"] != 2 {
		t.Fatalf("%+v %v", next, err)
	}
	// Retention: age and change repeatedly; no more than seven scheduled backups remain.
	for n := 0; n < 9; n++ {
		in.issue(fmt.Sprintf("more %d", n))
		newest, _ := backup.NewestOfKind(in.dir, backup.KindAuto)
		age(newest, 25*time.Hour)
		if _, err := in.svc.AutoBackup(ctx); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := backup.List(in.dir)
	autos := 0
	for _, e := range all {
		if e.Kind == backup.KindAuto {
			autos++
		}
	}
	if autos != app.AutoBackupKeep {
		t.Fatalf("%d scheduled backups kept, want %d", autos, app.AutoBackupKeep)
	}
}

func TestResolveRefusesTraversal(t *testing.T) {
	in := newInstall(t)
	e := in.manualBackup()
	if p, err := backup.Resolve(in.dir, e.ID); err != nil || p != e.Path {
		t.Fatalf("%q %v", p, err)
	}
	for _, bad := range []string{"", "../workspace", "a/b", `..\x`, "no-such-backup"} {
		if _, err := backup.Resolve(in.dir, bad); err == nil {
			t.Errorf("%q resolved", bad)
		}
	}
}
