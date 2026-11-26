package domain

// Legacy import (B008) contracts. The source is an existing tk home (~/.tk).

type LegacyImportRequest struct {
	// SourceHome is the absolute path of a tk home directory. It is only ever read.
	SourceHome string `json:"sourceHome"`
}

// LegacyPreflight counts legacy work that is still in flight. Nonzero values do not block
// an import (it is a copy) but block freezing the legacy store.
type LegacyPreflight struct {
	OpenSessions         int `json:"openSessions"`
	PendingOutbox        int `json:"pendingOutbox"`
	FailedOutbox         int `json:"failedOutbox"`
	PendingLedgerBatches int `json:"pendingLedgerBatches"`
}

type LegacyImportReport struct {
	DryRun     bool   `json:"dryRun"`
	RunID      string `json:"runId,omitempty"`
	SourceHome string `json:"sourceHome"`
	// BackupDir holds byte-for-byte copies of the imported source files and a checksum manifest.
	BackupDir string `json:"backupDir,omitempty"`

	IssuesCreated         int `json:"issuesCreated"`
	IssuesUnchanged       int `json:"issuesUnchanged"`
	IssuesChangedAtSource int `json:"issuesChangedAtSource"`
	CommentsCreated       int `json:"commentsCreated"`
	CommentsExisting      int `json:"commentsExisting"`
	UsageEventsCreated    int `json:"usageEventsCreated"`
	UsageEventsDuplicate  int `json:"usageEventsDuplicate"`

	// UnmappedStatuses lists legacy statuses with no direct Tiimi category (imported as triage).
	UnmappedStatuses map[string]int  `json:"unmappedStatuses,omitempty"`
	Warnings         []string        `json:"warnings,omitempty"`
	Preflight        LegacyPreflight `json:"preflight"`
}

const FreezeConfirmation = "freeze-legacy-store"

type LegacyFinalizeRequest struct {
	SourceHome string `json:"sourceHome"`
	Confirm    string `json:"confirm"`
}

type LegacyFinalizeResult struct {
	RunID      string `json:"runId"`
	MarkerPath string `json:"markerPath"`
}
