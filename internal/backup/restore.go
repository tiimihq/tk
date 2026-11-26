package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/storage/sqlite"
)

// Restore is deliberately offline: the caller must hold the service's exclusive lock, so the
// single-writer rule holds and nothing writes to the database being replaced.
//
// The live database is not touched until a fully prepared replacement exists:
//
//  1. The backup is inspected (integrity, foreign keys, migration ledger, manifest checksum).
//     A backup from a newer Tiimi is refused with guidance; the current data stays as it is.
//  2. A verified safety copy of the current data is taken.
//  3. The backup is copied, migrated to this build's schema, finalized (the caller rotates the
//     change-feed epoch and ends claims, which a rewound database cannot honour), checked
//     again, and published as workspace.db.restoring.
//  4. The old files are moved aside (never deleted) and the new file is renamed into place.
//
// A crash anywhere leaves either the old database or a complete candidate that
// RecoverInterrupted finishes on the next start.

const (
	restoringName = DBName + ".restoring"
	restoringTemp = restoringName + ".tmp"
)

// ErrNotRestorable carries the reason a backup was refused.
type ErrNotRestorable struct{ Reason string }

func (e *ErrNotRestorable) Error() string { return "cannot restore this backup: " + e.Reason }

type Preview struct {
	Source      Entry          `json:"source"`
	Restorable  bool           `json:"restorable"`
	Refusal     string         `json:"refusal,omitempty"`
	WillUpgrade bool           `json:"willUpgrade"`
	Backup      map[string]int `json:"backup"`
	Current     map[string]int `json:"current,omitempty"`
	// What would be lost: work that exists now but not in the backup.
	IssuesOnlyInCurrent int      `json:"issuesOnlyInCurrent"`
	IssuesEditedSince   int      `json:"issuesEditedSince"`
	SameWorkspace       *bool    `json:"sameWorkspace,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
}

type Result struct {
	Preview      Preview `json:"preview"`
	SafetyCopy   *Entry  `json:"safetyCopy,omitempty"`
	ReplacedDir  string  `json:"replacedDir,omitempty"`
	NewEpochNote string  `json:"note"`
}

func newerGuidance(version int) string {
	return fmt.Sprintf("this backup was written by a newer Tiimi (schema %d; this build understands up to %d). "+
		"Install a Tiimi version that supports schema %d, then restore it there. Your current data has not been changed", version, sqlite.LatestVersion(), version)
}

// PreviewRestore reports what restoring src would do, without changing anything.
func PreviewRestore(dataDir, src string) (Preview, error) {
	path, err := Resolve(dataDir, src)
	if err != nil {
		return Preview{}, err
	}
	entry, err := Verify(path)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{Source: entry, Backup: entry.Counts, Restorable: true}
	report, err := sqlite.Inspect(path)
	if err != nil {
		return p, err
	}
	switch {
	case report.Newer:
		p.Restorable, p.Refusal = false, newerGuidance(report.SchemaVersion)
	case len(entry.Problems) > 0:
		p.Restorable, p.Refusal = false, "the backup failed verification: "+strings.Join(entry.Problems, "; ")
	}
	if p.Restorable && !entry.ChecksumVerified {
		p.Warnings = append(p.Warnings, "this backup has no manifest checksum, so only its structure was verified; use a backup made by Tiimi if you can")
	}
	p.WillUpgrade = report.SchemaVersion < sqlite.LatestVersion() && report.SchemaVersion > 0
	if p.WillUpgrade {
		p.Warnings = append(p.Warnings, fmt.Sprintf("this backup is schema %d and will be upgraded to %d after it is restored", report.SchemaVersion, sqlite.LatestVersion()))
	}
	p.Warnings = append(p.Warnings, "claims that were active in the backup will be ended and their issues returned to Ready or Triage; workers must claim again",
		"change-feed cursors from before the restore become invalid; connected clients will reload")
	if !p.Restorable {
		return p, nil
	}
	diffCurrent(&p, dataDir, path)
	return p, nil
}

// diffCurrent compares the live database with the backup. It is best effort: when there is no
// current database (a clean install) or it cannot be read, the comparison is simply omitted.
func diffCurrent(p *Preview, dataDir, backupPath string) {
	live := filepath.Join(dataDir, DBName)
	if info, err := os.Stat(live); err != nil || info.Size() == 0 {
		p.Warnings = append(p.Warnings, "there is no current data to replace")
		return
	}
	db, err := liveReader(live)
	if err != nil {
		return
	}
	defer db.Close()
	ctx := context.Background()
	if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS bk", backupPath); err != nil {
		p.Warnings = append(p.Warnings, "the current data could not be compared with the backup")
		return
	}
	p.Current = map[string]int{}
	for _, t := range []string{"issue", "comment", "issue_link", "claim", "history", "actor", "raw_usage_event"} {
		var n int
		if db.QueryRowContext(ctx, "SELECT count(*) FROM main."+t).Scan(&n) == nil {
			p.Current[t] = n
		}
	}
	db.QueryRowContext(ctx, "SELECT count(*) FROM main.issue WHERE id NOT IN (SELECT id FROM bk.issue)").Scan(&p.IssuesOnlyInCurrent)
	db.QueryRowContext(ctx, "SELECT count(*) FROM main.issue m JOIN bk.issue b ON b.id=m.id WHERE m.revision > b.revision").Scan(&p.IssuesEditedSince)
	var same sql.NullBool
	if db.QueryRowContext(ctx, "SELECT (SELECT id FROM main.workspace LIMIT 1) = (SELECT id FROM bk.workspace LIMIT 1)").Scan(&same) == nil && same.Valid {
		v := same.Bool
		p.SameWorkspace = &v
		if !v {
			p.Warnings = append(p.Warnings, "this backup belongs to a different workspace; its identity replaces this installation's")
		}
	}
	if p.IssuesOnlyInCurrent+p.IssuesEditedSince > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d issue(s) created and %d edited since this backup will not be in the restored data; a safety copy of the current data is saved first",
			p.IssuesOnlyInCurrent, p.IssuesEditedSince))
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err = out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// checkpoint folds the write-ahead log into the main file so the file alone is complete.
func checkpoint(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// Restore replaces the workspace database with the named backup. finalize runs on the
// migrated candidate before it is published; it must rotate the epoch and end active claims.
func Restore(ctx context.Context, dataDir, src, appVersion string, finalize func(context.Context, *sql.DB) error) (Result, error) {
	p, err := PreviewRestore(dataDir, src)
	if err != nil {
		return Result{}, err
	}
	res := Result{Preview: p, NewEpochNote: "the change-feed epoch was rotated; clients must reload"}
	if !p.Restorable {
		return res, &ErrNotRestorable{Reason: p.Refusal}
	}
	path := p.Source.Path
	live := filepath.Join(dataDir, DBName)

	// 1. A verified copy of what is about to be replaced.
	if info, err := os.Stat(live); err == nil && info.Size() > 0 {
		if cerr := checkpoint(live); cerr != nil {
			res.Preview.Warnings = append(res.Preview.Warnings, "the current database could not be checkpointed: "+cerr.Error())
		}
		if safety, cerr := Create(ctx, dataDir, KindPreRestore, appVersion); cerr == nil {
			res.SafetyCopy = &safety
		} else {
			// A damaged current database cannot be copied. It is still preserved below, whole.
			res.Preview.Warnings = append(res.Preview.Warnings, "no safety copy could be taken ("+cerr.Error()+"); the original files are moved aside instead of deleted")
		}
	}

	// 2. Build and validate the replacement away from the live files.
	tmp, ready := filepath.Join(dataDir, restoringTemp), filepath.Join(dataDir, restoringName)
	for _, stale := range []string{tmp, tmp + "-wal", tmp + "-shm"} {
		os.Remove(stale)
	}
	if err = copyFile(path, tmp); err != nil {
		return res, fmt.Errorf("could not prepare the restore: %w", err)
	}
	abort := func(err error) (Result, error) {
		for _, f := range []string{tmp, tmp + "-wal", tmp + "-shm"} {
			os.Remove(f)
		}
		return res, err
	}
	db, err := sqlite.OpenForRestore(tmp)
	if err != nil {
		return abort(fmt.Errorf("the backup could not be opened and upgraded: %w", err))
	}
	if finalize != nil {
		if err = finalize(ctx, db); err != nil {
			db.Close()
			return abort(fmt.Errorf("could not finalize the restored data: %w", err))
		}
	}
	db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	db.Close()
	os.Remove(tmp + "-wal")
	os.Remove(tmp + "-shm")
	report, err := sqlite.Inspect(tmp)
	if err != nil {
		return abort(err)
	}
	if len(report.Problems) > 0 {
		return abort(fmt.Errorf("the prepared replacement failed verification: %s", strings.Join(report.Problems, "; ")))
	}
	if err = os.Rename(tmp, ready); err != nil { // from here a complete candidate exists
		return abort(err)
	}
	syncDir(dataDir)

	// 3. Swap. Old files are moved aside, never deleted.
	replaced := filepath.Join(Dir(dataDir), "replaced-"+time.Now().UTC().Format(stampLayout))
	if err = os.MkdirAll(replaced, 0o700); err != nil {
		return res, err
	}
	moved := false
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from := live + suffix
		if _, statErr := os.Stat(from); statErr != nil {
			continue
		}
		if err = os.Rename(from, filepath.Join(replaced, DBName+suffix)); err != nil {
			return res, fmt.Errorf("could not move the current database aside (nothing was replaced): %w", err)
		}
		moved = true
	}
	if err = os.Rename(ready, live); err != nil {
		return res, fmt.Errorf("could not put the restored database in place; it is saved as %s and will be finished on the next start: %w", ready, err)
	}
	syncDir(dataDir)
	if moved {
		res.ReplacedDir = replaced
	} else {
		os.Remove(replaced)
	}
	return res, nil
}

// RecoverInterrupted finishes or cancels a restore that was cut short. It must run before the
// database is opened. A complete candidate with no live database is put in place (otherwise a
// fresh empty database would be created and the data would look lost); a candidate beside a
// live database means the swap never began, so it is discarded and the restore can be re-run.
func RecoverInterrupted(dataDir string) (string, error) {
	live, ready := filepath.Join(dataDir, DBName), filepath.Join(dataDir, restoringName)
	for _, f := range []string{filepath.Join(dataDir, restoringTemp), filepath.Join(dataDir, restoringTemp+"-wal"), filepath.Join(dataDir, restoringTemp+"-shm")} {
		os.Remove(f) // an unfinished candidate is never trusted
	}
	if _, err := os.Stat(ready); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if info, err := os.Stat(live); err == nil && info.Size() > 0 {
		if err = os.Remove(ready); err != nil {
			return "", err
		}
		return "discarded an unapplied restore candidate; the existing data was kept", nil
	}
	os.Remove(live + "-wal")
	os.Remove(live + "-shm")
	if err := os.Rename(ready, live); err != nil {
		return "", err
	}
	syncDir(dataDir)
	return "completed an interrupted restore", nil
}
