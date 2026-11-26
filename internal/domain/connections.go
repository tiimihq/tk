package domain

import (
	"strings"
)

// Connections (B024) and the usage collectors they enable (B026).

// ConnectionKinds are the supported kinds, with the harness whose usage each reports.
var ConnectionKinds = map[string]string{"claude-code-logs": "claude-code", "codex-logs": "codex"}

// ScanSummary says what one collection pass did. Counts only: no names, no content.
type ScanSummary struct {
	// Sessions bound to attempts for this tool, and how many of them had a log that could be found.
	Sessions     int `json:"sessions"`
	Found        int `json:"found"`
	Lines        int `json:"lines"`
	Observations int `json:"observations"`
	Created      int `json:"created"`
	Deduplicated int `json:"deduplicated"`
	Duplicate    int `json:"duplicate"`
	// Rejected observations were read but refused by the ledger's rules (for example an implausible time).
	Rejected     int `json:"rejected"`
	Unattributed int `json:"unattributed"`
	// Skipped lines were too long to read.
	Skipped  int      `json:"skipped"`
	Problems []string `json:"problems"`
	// Caught up is false when the pass stopped before reading everything it found.
	CaughtUp bool `json:"caughtUp"`
}

type Connection struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Harness string `json:"harness"`
	Label   string `json:"label"`
	Root    string `json:"root"`
	Enabled bool   `json:"enabled"`
	// Status is what the last check found; only "available" means usage records were really read.
	Status     string      `json:"status"`
	Detail     string      `json:"detail"`
	CheckedAt  *string     `json:"checkedAt"`
	LastScanAt *string     `json:"lastScanAt"`
	LastScan   ScanSummary `json:"lastScan"`
	// Tracked is how many bound sessions have been read at least once.
	Tracked   int    `json:"tracked"`
	CreatedAt string `json:"createdAt"`
}

type AddConnection struct {
	OperationID string `json:"operationId"`
	Kind        string `json:"kind"`
	// Root is the folder the tool writes its logs to. Empty means the tool's default on this machine.
	Root  string `json:"root,omitempty"`
	Label string `json:"label,omitempty"`
}

type ConnectionRef struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
}

type ScanRequest struct {
	OperationID string `json:"operationId"`
	// ID limits the scan to one connection; empty scans every enabled one.
	ID string `json:"id,omitempty"`
}

type ScanResult struct {
	Scans []ConnectionScan `json:"scans"`
}
type ConnectionScan struct {
	ConnectionID string      `json:"connectionId"`
	Kind         string      `json:"kind"`
	Summary      ScanSummary `json:"summary"`
}

type ConnectionEvent struct {
	ID           int64  `json:"id,string"`
	ConnectionID string `json:"connectionId"`
	At           string `json:"at"`
	ActorID      string `json:"actorId"`
	Kind         string `json:"kind"`
	Detail       any    `json:"detail"`
}

// ValidateRoot checks a folder path before it is stored: absolute, plain, bounded.
func ValidateRoot(root string) error {
	r := strings.TrimSpace(root)
	switch {
	case r == "":
		return nil // the default
	case len(r) > 1024 || hasControl(r):
		return Fail("validation_failed", "root must be a folder path of at most 1024 characters", "root")
	case !strings.HasPrefix(r, "/") && !(len(r) > 2 && r[1] == ':'):
		return Fail("validation_failed", "root must be an absolute path", "root")
	case strings.Contains(r, ".."):
		return Fail("validation_failed", "root must not contain ..", "root")
	}
	return nil
}
