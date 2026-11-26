// Package backup creates, verifies, lists and restores consistent copies of a workspace
// database. It works on files and knows nothing about issues beyond counting them, so it can
// be used by the service, the CLI and (later) the desktop shell alike.
//
// A backup is a `VACUUM INTO` copy taken through a separate read-only connection, so it is a
// transactionally consistent snapshot even while the service is writing, and the service's
// own connection is never blocked. Every backup is verified immediately and described by a
// sidecar manifest; a backup that fails verification is deleted, never left looking valid.
package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/storage/sqlite"
)

const (
	DBName = "workspace.db"

	KindAuto       = "auto"        // scheduled; the only kind that is pruned automatically
	KindManual     = "manual"      // requested by a person; never pruned automatically
	KindPreUpgrade = "pre-upgrade" // taken before a schema upgrade
	KindPreRestore = "pre-restore" // the state that a restore replaced
	KindUnknown    = "unknown"

	ManifestFormat  = "tiimi-backup"
	ManifestVersion = 1
)

// Dir is where backups live, beside the database, owner-only.
func Dir(dataDir string) string { return filepath.Join(dataDir, "backups") }

type Entry struct {
	ID            string         `json:"id"` // file name without extension
	Kind          string         `json:"kind"`
	Path          string         `json:"path"`
	CreatedAt     string         `json:"createdAt"`
	Bytes         int64          `json:"bytes"`
	SHA256        string         `json:"sha256,omitempty"`
	SchemaVersion int            `json:"schemaVersion,omitempty"`
	Epoch         string         `json:"epoch,omitempty"`
	Counts        map[string]int `json:"counts,omitempty"`
	AppVersion    string         `json:"appVersion,omitempty"`
	// Verified is true only when the file was inspected and, if a manifest exists, matches it.
	Verified bool `json:"verified"`
	// ChecksumVerified is true only when a manifest exists and the file matches its recorded
	// SHA-256. Without it a file is checked structurally (SQLite cannot detect a changed data
	// byte inside a page by itself), so treat an unmanifested backup as less trustworthy.
	ChecksumVerified bool     `json:"checksumVerified"`
	Problems         []string `json:"problems,omitempty"`
}

type manifest struct {
	Format        string         `json:"format"`
	Version       int            `json:"version"`
	Kind          string         `json:"kind"`
	CreatedAt     string         `json:"createdAt"`
	Bytes         int64          `json:"bytes"`
	SHA256        string         `json:"sha256"`
	SchemaVersion int            `json:"schemaVersion"`
	Epoch         string         `json:"epoch"`
	Counts        map[string]int `json:"counts"`
	AppVersion    string         `json:"appVersion"`
}

const stampLayout = "20060102T150405.000000000Z"

func kindFromName(name string) string {
	switch {
	case strings.Contains(name, "-pre-restore-"):
		return KindPreRestore
	case strings.Contains(name, "-pre-v"):
		return KindPreUpgrade
	case strings.Contains(name, "-manual-"):
		return KindManual
	case strings.Contains(name, "-auto-"):
		return KindAuto
	}
	return KindUnknown
}

func sidecar(path string) string { return strings.TrimSuffix(path, ".db") + ".json" }

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// liveReader opens the running database read-only. It must not be immutable: a live WAL
// database's newest commits are in the WAL file, which an immutable open would ignore.
func liveReader(dbPath string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Create takes a verified backup of the database at dbPath. kind should be KindAuto or
// KindManual (or KindPreRestore, used by restore itself).
func Create(ctx context.Context, dataDir, kind, appVersion string) (Entry, error) {
	dbPath := filepath.Join(dataDir, DBName)
	if err := os.MkdirAll(Dir(dataDir), 0o700); err != nil {
		return Entry{}, err
	}
	name := fmt.Sprintf("workspace-%s-%s", kind, time.Now().UTC().Format(stampLayout))
	target := filepath.Join(Dir(dataDir), name+".db")
	if _, err := os.Stat(target); err == nil {
		return Entry{}, errors.New("backup target already exists")
	}
	src, err := liveReader(dbPath)
	if err != nil {
		return Entry{}, err
	}
	defer src.Close()
	if _, err = src.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		os.Remove(target)
		return Entry{}, fmt.Errorf("could not copy the database: %w", err)
	}
	fail := func(err error) (Entry, error) {
		os.Remove(target)
		os.Remove(sidecar(target))
		return Entry{}, err
	}
	if err = os.Chmod(target, 0o600); err != nil {
		return fail(err)
	}
	report, err := sqlite.Inspect(target)
	if err != nil {
		return fail(err)
	}
	if len(report.Problems) > 0 {
		return fail(fmt.Errorf("the new backup failed verification and was discarded: %s", strings.Join(report.Problems, "; ")))
	}
	sum, size, err := hashFile(target)
	if err != nil {
		return fail(err)
	}
	m := manifest{Format: ManifestFormat, Version: ManifestVersion, Kind: kind, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Bytes: size, SHA256: sum, SchemaVersion: report.SchemaVersion, Epoch: report.Epoch, Counts: report.Counts, AppVersion: appVersion}
	raw, _ := json.MarshalIndent(m, "", "  ")
	tmp := sidecar(target) + ".tmp"
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return fail(err)
	}
	if err = os.Rename(tmp, sidecar(target)); err != nil {
		return fail(err)
	}
	e := entryFrom(target, &m, report.Problems, true)
	e.ChecksumVerified = true // computed from the file a moment ago
	return e, nil
}

func entryFrom(path string, m *manifest, problems []string, verified bool) Entry {
	e := Entry{ID: strings.TrimSuffix(filepath.Base(path), ".db"), Kind: kindFromName(filepath.Base(path)), Path: path, Verified: verified, Problems: problems}
	if info, err := os.Stat(path); err == nil {
		e.Bytes = info.Size()
		e.CreatedAt = info.ModTime().UTC().Format(time.RFC3339Nano)
	}
	if m != nil {
		e.Kind, e.CreatedAt, e.Bytes, e.SHA256 = m.Kind, m.CreatedAt, m.Bytes, m.SHA256
		e.SchemaVersion, e.Epoch, e.Counts, e.AppVersion = m.SchemaVersion, m.Epoch, m.Counts, m.AppVersion
	}
	return e
}

func readManifest(path string) (*manifest, error) {
	raw, err := os.ReadFile(sidecar(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m manifest
	if err = json.Unmarshal(raw, &m); err != nil || m.Format != ManifestFormat {
		return nil, fmt.Errorf("%s is not a Tiimi backup manifest", filepath.Base(sidecar(path)))
	}
	return &m, nil
}

// List returns the backups in the directory, newest first. It does not inspect each file
// (that can be slow); use Verify for a full check. A file without a manifest is listed as
// unverified, with its kind taken from its name.
func List(dataDir string) ([]Entry, error) {
	files, err := filepath.Glob(filepath.Join(Dir(dataDir), "*.db"))
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, f := range files {
		m, merr := readManifest(f)
		e := entryFrom(f, m, nil, false)
		if merr != nil {
			e.Problems = []string{merr.Error()}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Resolve turns a backup ID (as listed) or an absolute path into a file path. An ID can
// only name a file inside the backup directory.
func Resolve(dataDir, idOrPath string) (string, error) {
	if idOrPath == "" {
		return "", errors.New("name a backup (an ID from the list, or an absolute path)")
	}
	if filepath.IsAbs(idOrPath) {
		if info, err := os.Lstat(idOrPath); err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", idOrPath)
		}
		return idOrPath, nil
	}
	if strings.ContainsAny(idOrPath, `/\`) || strings.Contains(idOrPath, "..") {
		return "", errors.New("a backup ID is a plain name from the list")
	}
	p := filepath.Join(Dir(dataDir), strings.TrimSuffix(idOrPath, ".db")+".db")
	if info, err := os.Lstat(p); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("no backup named %q (see the list)", idOrPath)
	}
	return p, nil
}

// Verify inspects a backup file end to end: structure, foreign keys, migration ledger, and,
// when a manifest exists, that the file still matches its recorded checksum and size.
func Verify(path string) (Entry, error) {
	m, merr := readManifest(path)
	report, err := sqlite.Inspect(path)
	if err != nil {
		return Entry{}, err
	}
	problems := append([]string{}, report.Problems...)
	if merr != nil {
		problems = append(problems, merr.Error())
	}
	checksumOK := false
	if m != nil {
		sum, size, err := hashFile(path)
		if err != nil {
			return Entry{}, err
		}
		if sum != m.SHA256 || size != m.Bytes {
			problems = append(problems, "the file does not match its manifest: it was modified or damaged after the backup was taken")
		} else {
			checksumOK = true
		}
	}
	e := entryFrom(path, m, problems, len(problems) == 0)
	e.ChecksumVerified = checksumOK
	if m == nil && len(problems) == 0 {
		e.Verified = true // sound, but there is no manifest to compare with
		e.SchemaVersion, e.Epoch, e.Counts = report.SchemaVersion, report.Epoch, report.Counts
	}
	return e, nil
}

// Prune keeps the newest `keep` backups of one kind and removes the rest, with their
// manifests. It only ever touches the kind it is given.
func Prune(dataDir, kind string, keep int) ([]string, error) {
	all, err := List(dataDir)
	if err != nil {
		return nil, err
	}
	var removed []string
	n := 0
	for _, e := range all {
		if e.Kind != kind {
			continue
		}
		if n++; n <= keep {
			continue
		}
		if err := os.Remove(e.Path); err != nil {
			return removed, err
		}
		os.Remove(sidecar(e.Path))
		removed = append(removed, e.ID)
	}
	return removed, nil
}

// NewestOfKind returns the most recent backup of a kind, if any.
func NewestOfKind(dataDir, kind string) (*Entry, error) {
	all, err := List(dataDir)
	if err != nil {
		return nil, err
	}
	for _, e := range all {
		if e.Kind == kind {
			return &e, nil
		}
	}
	return nil, nil
}
