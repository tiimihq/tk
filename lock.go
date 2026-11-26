package main

import (
	"path/filepath"

	"github.com/tiimihq/tk/internal/tkstore"
)

// withFileLock is tkstore.WithFileLock; see there for the locking rules.
func withFileLock(path string, fn func() error) error { return tkstore.WithFileLock(path, fn) }

// withSessionLock guards opening, finishing and closing the session. Lock order:
// session lock, then a ledger lock; never the reverse.
func withSessionLock(fn func() error) error {
	return withFileLock(filepath.Join(tkHome(), "session.lock"), fn)
}
