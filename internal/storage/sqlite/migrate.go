package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migration is one forward-only schema step. There are no down migrations; recovery
// from a bad upgrade is the pre-upgrade backup.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

func (m Migration) checksum() string {
	sum := sha256.Sum256([]byte(m.SQL))
	return hex.EncodeToString(sum[:])
}

var migrationName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

func embeddedMigrations() ([]Migration, error) {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration %q does not match NNNN_name.sql", e.Name())
		}
		body, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		v, _ := strconv.Atoi(m[1])
		out = append(out, Migration{Version: v, Name: m[2], SQL: string(body)})
	}
	return out, nil
}

// legacyP0Tables identifies a P0 preview database created before schema_migration
// existed. Its schema is byte-for-byte migration 0001, so it is adopted, not rewritten.
var legacyP0Tables = []string{"workspace", "actor", "issue", "history", "receipt", "issue_fts"}

func migrate(db *sql.DB, path string, migrations []Migration, skipUpgradeBackup bool) error {
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].Version < migrations[j].Version })
	for i, m := range migrations {
		if m.Version != i+1 {
			return fmt.Errorf("migrations must be contiguous from 1; found version %d at position %d", m.Version, i+1)
		}
	}
	latest := len(migrations)
	var current int
	if err := db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current > latest {
		return fmt.Errorf("schema_incompatible: database version %d is newer than supported version %d; preserve the file and use a newer binary", current, latest)
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migration(
 version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	applied, err := appliedMigrations(db)
	if err != nil {
		return err
	}
	if len(applied) == 0 && current == 1 {
		legacy, err := looksLikeLegacyP0(db)
		if err != nil {
			return err
		}
		if legacy {
			if err = recordMigration(db, migrations[0]); err != nil {
				return err
			}
			applied[1] = migrations[0].checksum()
		}
	}
	if len(applied) != current {
		return fmt.Errorf("schema_inconsistent: user_version is %d but %d migrations are recorded; preserve the file and do not edit it by hand", current, len(applied))
	}
	for v := 1; v <= current; v++ {
		if applied[v] != migrations[v-1].checksum() {
			return fmt.Errorf("schema_tampered: migration %d (%s) differs from the version that was applied; preserve the file and use the binary that created it", v, migrations[v-1].Name)
		}
	}
	if current == latest {
		return nil
	}
	if current > 0 && !skipUpgradeBackup {
		if err := backupBeforeUpgrade(db, path, current); err != nil {
			return fmt.Errorf("pre-upgrade backup failed, database left unchanged: %w", err)
		}
	}
	for _, m := range migrations[current:] {
		if err := apply(db, m); err != nil {
			return fmt.Errorf("migration %d (%s) failed and was rolled back: %w", m.Version, m.Name, err)
		}
	}
	return nil
}

func appliedMigrations(db *sql.DB) (map[int]string, error) {
	rows, err := db.Query("SELECT version, checksum FROM schema_migration")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var v int
		var sum string
		if err = rows.Scan(&v, &sum); err != nil {
			return nil, err
		}
		out[v] = sum
	}
	return out, rows.Err()
}

func looksLikeLegacyP0(db *sql.DB) (bool, error) {
	for _, name := range legacyP0Tables {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name=?", name).Scan(&n); err != nil {
			return false, err
		}
		if n == 0 {
			return false, nil
		}
	}
	return true, nil
}

func recordMigration(ex interface {
	Exec(string, ...any) (sql.Result, error)
}, m Migration) error {
	_, err := ex.Exec("INSERT INTO schema_migration(version,name,checksum,applied_at) VALUES(?,?,?,?)",
		m.Version, m.Name, m.checksum(), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// apply runs one migration, its ledger row and the version bump in a single transaction,
// so a failure leaves the previous schema intact. Foreign-key enforcement is switched off
// on a pinned connection for the duration (SQLite cannot change it inside a transaction)
// so a migration may rebuild a table; before committing, foreign_key_check must be clean,
// otherwise the whole migration rolls back.
func apply(db *sql.DB, m Migration) (err error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	defer func() {
		if _, e := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); e != nil && err == nil {
			err = e
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, m.SQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migration(version,name,checksum,applied_at) VALUES(?,?,?,?)",
		m.Version, m.Name, m.checksum(), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "PRAGMA user_version="+strconv.Itoa(m.Version)); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	violated := rows.Next()
	rows.Close()
	if violated {
		return errors.New("migration leaves foreign key violations")
	}
	return tx.Commit()
}

// backupBeforeUpgrade writes a consistent copy of the live database (VACUUM INTO is safe
// with WAL and concurrent readers). Backups stay beside the database, owner-only, and are
// never pruned automatically.
func backupBeforeUpgrade(db *sql.DB, path string, from int) error {
	dir := filepath.Join(filepath.Dir(path), "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	name := fmt.Sprintf("%s-pre-v%d-%s.db", strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), from, time.Now().UTC().Format("20060102T150405.000000000Z"))
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err == nil {
		return errors.New("backup target already exists")
	}
	if _, err := db.Exec("VACUUM INTO ?", target); err != nil {
		return err
	}
	return os.Chmod(target, 0600)
}
