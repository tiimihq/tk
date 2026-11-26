package sqlite

import (
	"database/sql"
	"fmt"
	"net/url"
	"strings"
)

// LatestVersion is the schema version this build writes.
func LatestVersion() int {
	m, err := embeddedMigrations()
	if err != nil {
		return 0
	}
	return len(m)
}

// FileReport is what a read-only inspection of a database file found. Nothing is modified:
// the file is opened immutable, so even a WAL-mode file gains no sidecars.
type FileReport struct {
	SchemaVersion int
	Epoch         string
	Counts        map[string]int
	// Problems lists reasons the file must not be trusted or restored. Empty means sound.
	Problems []string
	// Newer is true when the file was written by a newer Tiimi than this build understands.
	Newer bool
}

// ReadOnly opens path immutably (no locks, no sidecar files, no writes).
func ReadOnly(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

var countedTables = []string{"issue", "comment", "issue_link", "claim", "history", "actor", "raw_usage_event"}

// Inspect checks a database file without modifying it: structural integrity, foreign keys,
// the migration ledger against the checksums this build knows, and whether the schema is one
// this build can open. It never returns an error for a damaged file; damage is a Problem.
func Inspect(path string) (FileReport, error) {
	r := FileReport{Counts: map[string]int{}}
	db, err := ReadOnly(path)
	if err != nil {
		return r, err
	}
	defer db.Close()
	problem := func(format string, a ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, a...)) }

	var header string
	if err = db.QueryRow("PRAGMA schema_version").Scan(&header); err != nil {
		problem("not a readable SQLite database: %v", err)
		return r, nil
	}
	rows, err := db.Query("PRAGMA integrity_check")
	if err != nil {
		problem("integrity check could not run: %v", err)
		return r, nil
	}
	var integrity []string
	for rows.Next() {
		var line string
		rows.Scan(&line)
		integrity = append(integrity, line)
	}
	rows.Close()
	if len(integrity) != 1 || integrity[0] != "ok" {
		problem("integrity check failed: %s", strings.Join(integrity, "; "))
		return r, nil // nothing further can be trusted
	}
	if err = db.QueryRow("PRAGMA user_version").Scan(&r.SchemaVersion); err != nil {
		return r, err
	}
	latest := LatestVersion()
	if r.SchemaVersion > latest {
		r.Newer = true
		problem("written by a newer Tiimi (schema %d; this build understands up to %d)", r.SchemaVersion, latest)
		return r, nil
	}
	if r.SchemaVersion == 0 {
		problem("contains no Tiimi data (schema version 0)")
		return r, nil
	}
	if fk, err := db.Query("PRAGMA foreign_key_check"); err == nil {
		if fk.Next() {
			problem("foreign key violations: rows reference records that do not exist")
		}
		fk.Close()
	}
	// The ledger must match what this build would have applied, or the file was edited.
	migrations, err := embeddedMigrations()
	if err != nil {
		return r, err
	}
	applied, err := appliedMigrations(db)
	if err != nil {
		// Version 1 files from the P0 preview have no ledger; they are adopted on open.
		if r.SchemaVersion != 1 {
			problem("migration ledger unreadable: %v", err)
		}
	} else if len(applied) != 0 || r.SchemaVersion > 1 {
		if len(applied) != r.SchemaVersion {
			problem("migration ledger lists %d steps but the schema is version %d", len(applied), r.SchemaVersion)
		}
		for v := 1; v <= r.SchemaVersion && v <= len(migrations); v++ {
			if applied[v] != migrations[v-1].checksum() {
				problem("migration %d (%s) does not match the version that was applied", v, migrations[v-1].Name)
			}
		}
	}
	for _, t := range countedTables {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + t).Scan(&n); err == nil {
			r.Counts[t] = n
		}
	}
	if r.SchemaVersion >= 3 {
		db.QueryRow("SELECT value FROM meta WHERE key='epoch'").Scan(&r.Epoch)
	}
	return r, nil
}

// OpenUpTo opens (creating if needed) a database migrated only as far as `version`. It exists
// so tests and tooling can produce a file the way an older Tiimi would have written it, to
// prove that restoring it upgrades cleanly. Production code uses Open.
func OpenUpTo(path string, version int) (*sql.DB, error) {
	all, err := embeddedMigrations()
	if err != nil {
		return nil, err
	}
	if version < 1 || version > len(all) {
		return nil, fmt.Errorf("version %d is outside 1–%d", version, len(all))
	}
	return openWith(path, all[:version])
}
