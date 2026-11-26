// Package tkstore reads and writes tk's existing on-disk state (~/.tk): the local
// JSON issue store, per-issue cost files and the advisory locks that let tk and tkd
// share them. It is extracted from package main so the Tiimi services (B008
// migration, B031 usage) can reuse the exact formats without importing the CLI.
// File formats, field names and locking behavior are unchanged.
package tkstore

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Home is the tk state directory: $TK_HOME, else ~/.tk.
func Home() string {
	if d := os.Getenv("TK_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tk")
}

var fileNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9#_-]+`)

// SafeFileName maps an arbitrary key to a file name component.
func SafeFileName(s string) string {
	s = fileNameUnsafe.ReplaceAllString(s, "_")
	if s == "" || strings.Trim(s, "_") == "" {
		s = "_empty"
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// WithFileLock runs fn holding an exclusive advisory lock on path. tk and tkd are
// separate processes, so shared state is only read-modified-written under one of
// these locks. flock locks belong to the open file, so never take the same lock
// twice in one call chain: it would block.
func WithFileLock(path string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	defer unlockFile(f)
	return fn()
}
