package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

// The binary strips --flags out of the argument list before dispatch (splitFlags), so a
// restore test must go through the same path or it can pass while `--apply` does nothing.
func TestRestoreApplyFlagReachesTheCommand(t *testing.T) {
	dir, err := os.MkdirTemp("", "tiimi-cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()

	db, err := sqlite.Open(filepath.Join(dir, backup.DBName))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.New(db)
	svc.SetDataDir(dir)
	person, err := svc.Bootstrap()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Create(ctx, person, domain.Create{OperationID: "cli-restore-0001", Title: "in the backup"}); err != nil {
		t.Fatal(err)
	}
	entry, err := svc.CreateBackup(ctx, person)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Create(ctx, person, domain.Create{OperationID: "cli-restore-0002", Title: "after the backup"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	issues := func() int {
		d, err := sqlite.Open(filepath.Join(dir, backup.DBName))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var n int
		d.QueryRow("SELECT count(*) FROM issue").Scan(&n)
		return n
	}
	run := func(argv ...string) error {
		args, flags := splitFlags(argv)
		return cmdTiimi(args[1:], flags) // exactly what main does
	}
	if issues() != 2 {
		t.Fatal("setup")
	}
	// Without --apply it only previews.
	if err = run("tiimi", "restore", dir, entry.ID); err != nil {
		t.Fatal(err)
	}
	if issues() != 2 {
		t.Fatal("a preview changed the data")
	}
	// With --apply, as typed on the command line, it restores.
	if err = run("tiimi", "restore", dir, entry.ID, "--apply"); err != nil {
		t.Fatal(err)
	}
	if got := issues(); got != 1 {
		t.Fatalf("--apply did not reach the command: %d issues, want 1", got)
	}
	if all, _ := backup.List(dir); func() bool {
		for _, e := range all {
			if e.Kind == backup.KindPreRestore {
				return true
			}
		}
		return false
	}() == false {
		t.Fatal("no safety copy was taken before restoring")
	}
	if err = run("tiimi", "restore", dir); err == nil {
		t.Fatal("restore without a backup name was accepted")
	}
}
