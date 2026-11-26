package tkstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store is ~/.tk/local/store.json: one JSON file guarded by an exclusive file lock
// and replaced atomically, so tk and tkd can't overwrite each other. Field names
// follow Paperclip's so a later `tk login` can upload issues as they are.
type Store struct {
	Prefix  string  `json:"prefix"`
	Counter int     `json:"counter"`
	Agent   Agent   `json:"agent"`
	Issues  []Issue `json:"issues"`
}

type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Issue struct {
	ID              string           `json:"id"`
	Identifier      string           `json:"identifier"`
	Title           string           `json:"title"`
	Description     string           `json:"description"`
	Status          string           `json:"status"`
	Priority        string           `json:"priority"`
	AssigneeAgentID string           `json:"assigneeAgentId,omitempty"`
	CreatedAt       string           `json:"createdAt"`
	UpdatedAt       string           `json:"updatedAt"`
	Comments        []Comment        `json:"comments,omitempty"`
	CostEvents      []map[string]any `json:"costEvents,omitempty"`
}

type Comment struct {
	ID            string `json:"id"`
	Body          string `json:"body"`
	AuthorAgentID string `json:"authorAgentId,omitempty"`
	Author        string `json:"author,omitempty"` // "you" for the developer's own comments
	CreatedAt     string `json:"createdAt"`
}

// LocalDir is the directory holding store.json and store.lock.
func LocalDir() string { return filepath.Join(Home(), "local") }

// WithStore runs fn on the store under an exclusive lock; when write is true the
// store is saved afterwards (atomically, via a temporary file and rename).
func WithStore(write bool, fn func(*Store) error) error {
	return WithStoreIn(LocalDir(), write, fn)
}

// WithStoreIn is WithStore for an explicit directory (used by migration and tests).
func WithStoreIn(dir string, write bool, fn func(*Store) error) error {
	return WithFileLock(filepath.Join(dir, "store.lock"), func() error { return withStoreLocked(dir, write, fn) })
}

func withStoreLocked(dir string, write bool, fn func(*Store) error) error {
	if write {
		if m, err := ReadMigrationMarker(dir); err != nil {
			return err
		} else if m != nil {
			return &MigratedError{Marker: *m}
		}
	}
	path := filepath.Join(dir, "store.json")
	st := &Store{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, st); err != nil {
			return fmt.Errorf("corrupt %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if st.Prefix == "" {
		st.Prefix = "LOC"
	}
	if st.Agent.ID == "" {
		st.Agent = Agent{ID: "local-agent", Name: "local agent"}
	}
	if err := fn(st); err != nil {
		return err
	}
	if !write {
		return nil
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Find matches an issue by identifier (case-insensitive) or ID.
func (st *Store) Find(key string) (*Issue, error) {
	for i := range st.Issues {
		if strings.EqualFold(st.Issues[i].Identifier, key) || st.Issues[i].ID == key {
			return &st.Issues[i], nil
		}
	}
	return nil, fmt.Errorf("issue %s not found (tk new \"<title>\" creates one)", key)
}

// MigrationMarkerName is written beside store.json once the store has been explicitly
// frozen after a verified import into a Tiimi workspace. Legacy writers then refuse to
// write, so the two stores cannot silently diverge. Reads are unaffected. Deleting the
// file lifts the guard.
const MigrationMarkerName = "MIGRATED_TO_TIIMI.json"

type MigrationMarker struct {
	WorkspaceID string `json:"workspaceId"`
	RunID       string `json:"runId"`
	At          string `json:"at"`
}

type MigratedError struct{ Marker MigrationMarker }

func (e *MigratedError) Error() string {
	return fmt.Sprintf("this local tk store was migrated to Tiimi workspace %s on %s and is now read-only; "+
		"use Tiimi, or delete %s in the local store directory to resume legacy writes", e.Marker.WorkspaceID, e.Marker.At, MigrationMarkerName)
}

// ReadMigrationMarker returns nil when the store is not frozen.
func ReadMigrationMarker(dir string) (*MigrationMarker, error) {
	raw, err := os.ReadFile(filepath.Join(dir, MigrationMarkerName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m MigrationMarker
	if err := json.Unmarshal(raw, &m); err != nil {
		// An unreadable marker still means "frozen": fail closed.
		return &MigrationMarker{WorkspaceID: "(unreadable marker)", At: "unknown"}, nil
	}
	return &m, nil
}

// WriteMigrationMarker freezes the store directory dir.
func WriteMigrationMarker(dir string, m MigrationMarker) (string, error) {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, MigrationMarkerName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}
