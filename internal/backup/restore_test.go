package backup_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

func sp(s string) *string { return &s }

// busyInstall has enough going on to notice what a restore does or loses: issues, a link, a
// Ready issue held by an agent's active claim.
func busyInstall(t *testing.T) (*install, domain.Issue) {
	t.Helper()
	in := newInstall(t)
	ctx := context.Background()
	if _, err := in.db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('agent-1',?,'agent')", in.person.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	agent := domain.Context{WorkspaceID: in.person.WorkspaceID, Actor: domain.Actor{ID: "agent-1", Kind: "agent"}}
	one, two := in.issue("Searchable needle"), in.issue("Second")
	if _, err := in.svc.Link(ctx, in.person, domain.Link{OperationID: op(), FromID: one.ID, ToID: two.ID, Kind: "blocks"}); err != nil {
		t.Fatal(err)
	}
	work := in.issue("Work in flight")
	work, err := in.svc.Update(ctx, in.person, domain.Update{OperationID: op(), ID: work.ID, ExpectedRevision: work.Revision,
		Description: sp("Outcome"), Priority: sp("high"), OwnerID: sp(in.person.Actor.ID), ExecutorID: sp("agent-1"), Acceptance: &[]string{"Done"},
		Context: sp("ctx"), ValidationPlan: sp("plan"), ExecutionPolicy: sp("review-gated")})
	if err != nil {
		t.Fatal(err)
	}
	if work, err = in.svc.Transition(ctx, in.person, domain.Transition{OperationID: op(), ID: work.ID, ExpectedRevision: work.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err = in.svc.Claim(ctx, agent, domain.ClaimRequest{OperationID: op(), ID: work.ID}); err != nil {
		t.Fatal(err)
	}
	return in, work
}

func reopen(t *testing.T, dir string) (*sql.DB, *app.Service, domain.Context) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(dir, backup.DBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := app.New(db)
	svc.SetDataDir(dir)
	person, err := svc.Bootstrap()
	if err != nil {
		t.Fatal(err)
	}
	return db, svc, person
}

func countIn(t *testing.T, db *sql.DB, q string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// The acceptance case: a backup from one installation restores into a brand-new one.
func TestRestoreIntoACleanInstall(t *testing.T) {
	ctx := context.Background()
	a, work := busyInstall(t)
	entry := a.manualBackup()
	workspaceA, personA, issuesA := a.person.WorkspaceID, a.person.Actor.ID, a.count("issue")
	a.stop()

	b := newInstall(t) // a different, empty installation with its own identity
	b.issue("a draft that only exists on the new machine")
	oldCursor, _ := b.svc.WaitChanges(ctx, b.person, 0, "", 0)
	oldEpochB := oldCursor.Epoch
	if b.person.WorkspaceID == workspaceA {
		t.Fatal("test setup: installs must differ")
	}
	b.stop()

	preview, err := backup.PreviewRestore(b.dir, entry.Path)
	if err != nil || !preview.Restorable || preview.SameWorkspace == nil || *preview.SameWorkspace || preview.IssuesOnlyInCurrent != 1 {
		t.Fatalf("%+v %v", preview, err)
	}
	res, err := backup.Restore(ctx, b.dir, entry.Path, "t", app.FinalizeRestore)
	if err != nil {
		t.Fatal(err)
	}
	if res.SafetyCopy == nil || res.SafetyCopy.Kind != backup.KindPreRestore || !res.SafetyCopy.Verified || res.SafetyCopy.Counts["issue"] != 1 {
		t.Fatalf("the replaced data must be saved first: %+v", res.SafetyCopy)
	}
	if info, err := os.Stat(filepath.Join(res.ReplacedDir, backup.DBName)); err != nil || info.Size() == 0 {
		t.Fatalf("the original files must be moved aside, not deleted: %v", err)
	}
	for _, leftover := range []string{"workspace.db.restoring", "workspace.db.restoring.tmp"} {
		if _, err := os.Stat(filepath.Join(b.dir, leftover)); err == nil {
			t.Fatalf("%s left behind", leftover)
		}
	}

	db, svc, person := reopen(t, b.dir)
	if person.WorkspaceID != workspaceA || person.Actor.ID != personA {
		t.Fatalf("the restored installation must take the backup's identity: %+v", person)
	}
	if got := countIn(t, db, "SELECT count(*) FROM issue"); got != issuesA {
		t.Fatalf("%d issues, want %d", got, issuesA)
	}
	// The data works, not merely exists: lookup, full-text search, relationships, history.
	if got, err := svc.Get(ctx, person, "TI-1"); err != nil || got.Title != "Searchable needle" {
		t.Fatalf("%+v %v", got, err)
	}
	if res, err := svc.Search(ctx, person, domain.Query{Text: "needle", Limit: 10}); err != nil || len(res.Issues) != 1 {
		t.Fatalf("full-text search after restore: %+v %v", res, err)
	}
	if r, err := svc.Readiness(ctx, person, "TI-2"); err != nil || !r.Blocked {
		t.Fatalf("the blocking link was lost: %+v %v", r, err)
	}
	if feed, _ := svc.Changes(ctx, person, 0); len(feed) == 0 {
		t.Fatal("change history was lost")
	}
	// A restore rewinds time. The epoch is new, so cursors from before are rejected...
	after, _ := svc.WaitChanges(ctx, person, 0, "", 0)
	if after.Epoch == entry.Epoch || after.Epoch == oldEpochB || len(after.Epoch) != 32 {
		t.Fatalf("the epoch must be rotated: backup %s, previous install %s, now %s", entry.Epoch, oldEpochB, after.Epoch)
	}
	for _, stale := range []string{entry.Epoch, oldEpochB} {
		if _, err := svc.WaitChanges(ctx, person, 0, stale, 0); err == nil {
			t.Fatalf("a cursor from epoch %s was accepted after the restore", stale)
		} else if de := new(domain.Error); !errors.As(err, &de) || de.Code != "cursor_reset" {
			t.Fatalf("%v", err)
		}
	}
	// ...and the agent's claim, which the restored data cannot vouch for, is ended.
	got, _ := svc.Get(ctx, person, work.ID)
	if got.Status != "ready" || countIn(t, db, "SELECT count(*) FROM claim WHERE state='active'") != 0 {
		t.Fatalf("restored claims must not stay active: %+v", got)
	}
	if countIn(t, db, "SELECT count(*) FROM claim WHERE end_reason LIKE '%restored%'") != 1 {
		t.Fatal("the ended claim should say why")
	}
	var v int
	db.QueryRow("PRAGMA user_version").Scan(&v)
	if v != sqlite.LatestVersion() {
		t.Fatalf("schema %d", v)
	}
	// The source backup is untouched by being restored (it can be used again).
	if again, _ := backup.Verify(entry.Path); !again.Verified || !again.ChecksumVerified {
		t.Fatalf("restoring modified the backup: %+v", again)
	}
}

func TestPreviewShowsWhatWouldBeLostAndChangesNothing(t *testing.T) {
	in, _ := busyInstall(t)
	entry := in.manualBackup()
	// Work done after the backup: new issues, and edits to existing ones.
	in.issue("created after the backup 1")
	in.issue("created after the backup 2")
	first, _ := in.svc.Get(context.Background(), in.person, "TI-1")
	in.rename(first, "edited after the backup")
	issuesNow := in.count("issue")
	backupsBefore, _ := backup.List(in.dir)

	p, err := backup.PreviewRestore(in.dir, entry.ID)
	if err != nil || !p.Restorable {
		t.Fatalf("%+v %v", p, err)
	}
	if p.IssuesOnlyInCurrent != 2 || p.IssuesEditedSince != 1 || p.SameWorkspace == nil || !*p.SameWorkspace {
		t.Fatalf("%+v", p)
	}
	if p.Current["issue"] != issuesNow || p.Backup["issue"] != issuesNow-2 {
		t.Fatalf("%v vs %v", p.Current, p.Backup)
	}
	if !strings.Contains(strings.Join(p.Warnings, ";"), "2 issue(s) created and 1 edited") {
		t.Fatalf("%v", p.Warnings)
	}
	after, _ := backup.List(in.dir)
	if in.count("issue") != issuesNow || len(after) != len(backupsBefore) {
		t.Fatal("a preview changed something")
	}
	if _, err := os.Stat(filepath.Join(backup.Dir(in.dir), "replaced")); err == nil {
		t.Fatal("a preview moved files")
	}
}

// Restoring is itself undoable: the safety copy taken first can be restored in turn.
func TestRestoreCanBeUndoneFromItsSafetyCopy(t *testing.T) {
	ctx := context.Background()
	in, _ := busyInstall(t)
	entry := in.manualBackup()
	in.issue("only in the newer state")
	newer := in.count("issue")
	in.stop()

	res, err := backup.Restore(ctx, in.dir, entry.ID, "t", app.FinalizeRestore)
	if err != nil || res.SafetyCopy == nil {
		t.Fatalf("%+v %v", res, err)
	}
	db, _, _ := reopen(t, in.dir)
	if got := countIn(t, db, "SELECT count(*) FROM issue"); got != newer-1 {
		t.Fatalf("restore: %d issues", got)
	}
	db.Close()
	if _, err = backup.Restore(ctx, in.dir, res.SafetyCopy.ID, "t", app.FinalizeRestore); err != nil {
		t.Fatal(err)
	}
	db2, svc2, p2 := reopen(t, in.dir)
	if got := countIn(t, db2, "SELECT count(*) FROM issue"); got != newer {
		t.Fatalf("undo: %d issues, want %d", got, newer)
	}
	if r, _ := svc2.Search(ctx, p2, domain.Query{Text: "newer", Limit: 5}); len(r.Issues) != 1 {
		t.Fatal("the work done after the backup did not come back")
	}
}

func TestBackupFromANewerTiimiIsRefusedWithGuidance(t *testing.T) {
	in, _ := busyInstall(t)
	entry := in.manualBackup()
	future := filepath.Join(t.TempDir(), "future.db")
	data := mustRead(t, entry.Path)
	os.WriteFile(future, data, 0o600)
	db, _ := sql.Open("sqlite", "file:"+future)
	db.Exec("PRAGMA user_version=99")
	db.Close()
	before := in.count("issue")

	p, err := backup.PreviewRestore(in.dir, future)
	if err != nil || p.Restorable || !strings.Contains(p.Refusal, "newer Tiimi") || !strings.Contains(p.Refusal, "schema 99") || !strings.Contains(p.Refusal, "has not been changed") {
		t.Fatalf("%+v %v", p, err)
	}
	_, err = backup.Restore(context.Background(), in.dir, future, "t", app.FinalizeRestore)
	var refused *backup.ErrNotRestorable
	if !errors.As(err, &refused) {
		t.Fatalf("%v", err)
	}
	if in.count("issue") != before {
		t.Fatal("a refused restore changed the data")
	}
	if all, _ := backup.List(in.dir); len(all) != 1 {
		t.Fatalf("a refused restore left %d backups behind (only the original should exist)", len(all))
	}
}

func TestOlderBackupsAreUpgradedOnRestore(t *testing.T) {
	ctx := context.Background()
	old := filepath.Join(t.TempDir(), "old.db")
	db, err := sqlite.OpenUpTo(old, 3) // how an earlier Tiimi wrote it
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspace(id,counter) VALUES('w-old',2)",
		"INSERT INTO actor(id,workspace_id,kind) VALUES('p-old','w-old','human')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('i1','TI-1','w-old','Written long ago','','triage','p-old',1,'2026-01-01','2026-01-01')",
		"INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES('i2','TI-2','w-old','Also old','','draft','p-old',1,'2026-02-01','2026-02-01')",
		"INSERT INTO history(issue_id,revision,actor_id,snapshot) VALUES('i1',1,'p-old','{}')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	sum := fileSHA(t, old)

	p, err := backup.PreviewRestore(newDir(t), old)
	if err != nil || !p.Restorable || !p.WillUpgrade {
		t.Fatalf("%+v %v", p, err)
	}
	b := newInstall(t)
	b.stop()
	if _, err = backup.Restore(ctx, b.dir, old, "t", app.FinalizeRestore); err != nil {
		t.Fatal(err)
	}
	if fileSHA(t, old) != sum {
		t.Fatal("restoring changed the backup it came from")
	}
	db2, svc, person := reopen(t, b.dir)
	var version int
	db2.QueryRow("PRAGMA user_version").Scan(&version)
	if version != sqlite.LatestVersion() || person.WorkspaceID != "w-old" {
		t.Fatalf("schema %d, workspace %s", version, person.WorkspaceID)
	}
	one, err := svc.Get(ctx, person, "TI-1")
	two, _ := svc.Get(ctx, person, "TI-2")
	if err != nil || one.Title != "Written long ago" || one.Type != "task" || one.Priority != "unprioritized" || one.Rank != 1024 || two.Rank != 2048 {
		t.Fatalf("%+v %+v %v", one, two, err)
	}
	if countIn(t, db2, "SELECT count(*) FROM actor WHERE kind='system'") != 1 {
		t.Fatal("the system actor was not created by the upgrade")
	}
}

func TestFailedRestoreLeavesTheLiveDataAlone(t *testing.T) {
	ctx := context.Background()
	in, _ := busyInstall(t)
	entry := in.manualBackup()
	in.issue("must survive a failed restore")
	titlesBefore := collectTitles(t, in)
	in.stop()

	boom := errors.New("simulated failure while finalizing")
	_, err := backup.Restore(ctx, in.dir, entry.ID, "t", func(context.Context, *sql.DB) error { return boom })
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("%v", err)
	}
	for _, leftover := range []string{"workspace.db.restoring", "workspace.db.restoring.tmp", "workspace.db.restoring.tmp-wal"} {
		if _, err := os.Stat(filepath.Join(in.dir, leftover)); err == nil {
			t.Fatalf("%s left behind", leftover)
		}
	}
	db, _, _ := reopen(t, in.dir)
	in2 := &install{t: t, db: db}
	if got := collectTitles(t, in2); strings.Join(got, "|") != strings.Join(titlesBefore, "|") {
		t.Fatalf("the live data changed:\n%v\n%v", titlesBefore, got)
	}
	if entries, _ := os.ReadDir(backup.Dir(in.dir)); true {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "replaced-") {
				t.Fatal("files were moved aside by a restore that failed before the swap")
			}
		}
	}
}

func collectTitles(t *testing.T, in *install) []string {
	t.Helper()
	rows, err := in.db.Query("SELECT identifier||':'||title||':'||revision FROM issue ORDER BY identifier")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

// A crash during a restore must never leave the user with an empty workspace.
func TestInterruptedRestoreIsFinishedOrCancelled(t *testing.T) {
	ctx := context.Background()
	in, _ := busyInstall(t)
	entry := in.manualBackup()
	originalWorkspace, originalIssues := in.person.WorkspaceID, in.count("issue")
	in.stop()
	candidate := mustRead(t, entry.Path) // any complete, valid database file

	// (a) The old files were moved aside and the machine died before the rename: no live
	// database, a complete candidate. It must be put in place, not replaced by a fresh empty one.
	dirA := newDir(t)
	os.WriteFile(filepath.Join(dirA, "workspace.db.restoring"), candidate, 0o600)
	note, err := backup.RecoverInterrupted(dirA)
	if err != nil || !strings.Contains(note, "completed") {
		t.Fatalf("%q %v", note, err)
	}
	db, _, person := reopen(t, dirA)
	if person.WorkspaceID != originalWorkspace || countIn(t, db, "SELECT count(*) FROM issue") != originalIssues {
		t.Fatalf("the interrupted restore was not completed: workspace %s, %d issues", person.WorkspaceID, countIn(t, db, "SELECT count(*) FROM issue"))
	}
	if _, err := os.Stat(filepath.Join(dirA, "workspace.db.restoring")); err == nil {
		t.Fatal("candidate left behind")
	}

	// (b) A complete candidate sits beside an intact live database: the swap never began.
	// The live data wins and the candidate is discarded.
	dirB := newDir(t)
	live, _ := sqlite.Open(filepath.Join(dirB, backup.DBName))
	svcB := app.New(live)
	pB, _ := svcB.Bootstrap()
	svcB.Create(ctx, pB, domain.Create{OperationID: op(), Title: "live data"})
	live.Close()
	os.WriteFile(filepath.Join(dirB, "workspace.db.restoring"), candidate, 0o600)
	note, err = backup.RecoverInterrupted(dirB)
	if err != nil || !strings.Contains(note, "discarded") {
		t.Fatalf("%q %v", note, err)
	}
	dbB, _, _ := reopen(t, dirB)
	if countIn(t, dbB, "SELECT count(*) FROM issue WHERE title='live data'") != 1 {
		t.Fatal("live data was replaced by an unapplied candidate")
	}

	// (c) A half-written candidate is never trusted.
	dirC := newDir(t)
	os.WriteFile(filepath.Join(dirC, "workspace.db.restoring.tmp"), candidate[:100], 0o600)
	if note, err = backup.RecoverInterrupted(dirC); err != nil || note != "" {
		t.Fatalf("%q %v", note, err)
	}
	if _, err := os.Stat(filepath.Join(dirC, "workspace.db.restoring.tmp")); err == nil {
		t.Fatal("a partial candidate was left in place")
	}
	// (d) Nothing to recover.
	if note, err = backup.RecoverInterrupted(newDir(t)); err != nil || note != "" {
		t.Fatalf("%q %v", note, err)
	}
}

// A backup is a picture of the past. If a credential was revoked after it was taken, restoring
// must not bring it back to life, so every credential is revoked and agents are issued new ones.
func TestRestoringABackupDoesNotResurrectCredentials(t *testing.T) {
	ctx := context.Background()
	in := newInstall(t)
	agent, err := in.svc.CreateAgent(ctx, in.person, domain.CreateAgent{OperationID: op(), Name: "Atlas", Profile: domain.ProfileInput{Harness: "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	leaked, err := in.svc.IssueCredential(ctx, in.person, domain.IssueCredential{ID: agent.ID, Label: "leaked one"})
	if err != nil {
		t.Fatal(err)
	}
	entry := in.manualBackup() // the credential is active in this backup
	if _, err = in.svc.RevokeCredential(ctx, in.person, domain.RevokeCredential{OperationID: op(), CredentialID: leaked.Credential.ID, Reason: "leaked"}); err != nil {
		t.Fatal(err)
	}
	if _, err = in.svc.Authenticate(ctx, leaked.Secret); err == nil {
		t.Fatal("setup: the credential should be revoked now")
	}
	in.stop()

	if _, err = backup.Restore(ctx, in.dir, entry.ID, "t", app.FinalizeRestore); err != nil {
		t.Fatal(err)
	}
	_, svc, person := reopen(t, in.dir)
	_, err = svc.Authenticate(ctx, leaked.Secret)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "credential_revoked" || !strings.Contains(de.Message, "restored") {
		t.Fatalf("restoring an older backup un-revoked a credential: %v", err)
	}
	// The agent is back (it was in the backup) and a person can issue it a fresh credential.
	fresh, err := svc.IssueCredential(ctx, person, domain.IssueCredential{ID: agent.ID, Label: "after restore"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Authenticate(ctx, fresh.Secret); err != nil {
		t.Fatal(err)
	}
}
