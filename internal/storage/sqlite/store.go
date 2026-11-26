package sqlite

import (
	"database/sql"
	"net/url"
	"os"

	_ "modernc.org/sqlite"
)

// Open is called only by the workspace authority, after acquiring its process lock.
// It applies pending schema migrations, taking a consistent backup first when an
// existing database is about to be upgraded.
func Open(path string) (*sql.DB, error) {
	migrations, err := embeddedMigrations()
	if err != nil {
		return nil, err
	}
	return openWith(path, migrations)
}

func openWith(path string, migrations []Migration) (*sql.DB, error) {
	return openOpts(path, migrations, false)
}

// OpenForRestore is Open for a file that is itself a backup being restored: it migrates the
// file but takes no pre-upgrade copy, because the original backup is kept untouched.
func OpenForRestore(path string) (*sql.DB, error) {
	migrations, err := embeddedMigrations()
	if err != nil {
		return nil, err
	}
	return openOpts(path, migrations, true)
}

func openOpts(path string, migrations []Migration, skipUpgradeBackup bool) (*sql.DB, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrate(db, path, migrations, skipUpgradeBackup); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
