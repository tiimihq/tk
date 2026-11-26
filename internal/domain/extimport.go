package domain

import "encoding/json"

// External imports (B049). The rules of parsing, mapping and deciding live in internal/extimport, which is pure;
// these are the request and result shapes the service and its clients share.

const (
	MaxImportRequestSize = 16<<20 + 256<<10 // a payload of extimport.MaxPayloadBytes, with its envelope
	MaxImportSamples     = 100
	MaxImportSkipsStored = 200
	ImportChunk          = 200
)

// ImportMapping is a person's choices. Every part is optional; see extimport.Mapping.
type ImportMapping struct {
	ProjectID  string            `json:"projectId,omitempty"`
	Statuses   map[string]string `json:"statuses,omitempty"`
	Identities map[string]string `json:"identities,omitempty"`
	Types      map[string]string `json:"types,omitempty"`
	Priorities map[string]string `json:"priorities,omitempty"`
}

// ImportRequest asks to preview or apply an import. Payload is the file the person saved, as the source's own
// JSON; it is read, never fetched.
type ImportRequest struct {
	OperationID string          `json:"operationId,omitempty"`
	Source      string          `json:"source"`
	Payload     json.RawMessage `json:"payload"`
	// SourceRef names the repository ("owner/name") for GitHub records that do not say.
	SourceRef string        `json:"sourceRef,omitempty"`
	Mapping   ImportMapping `json:"mapping"`
	// ExpectedDigest, on apply, is the digest of the preview the person looked at. An apply that does not match
	// is refused, so what is written is what was shown.
	ExpectedDigest string `json:"expectedDigest,omitempty"`
}

type ImportDecision struct {
	SourceID string `json:"sourceId"`
	Ref      string `json:"ref"`
	Title    string `json:"title"`
	Action   string `json:"action"`
	Reason   string `json:"reason,omitempty"`
	// ExternalStatus is the source's state; Status is where it lands in Tiimi.
	ExternalStatus string `json:"externalStatus"`
	Status         string `json:"status"`
	Type           string `json:"type"`
	Priority       string `json:"priority"`
	IssueID        string `json:"issueId,omitempty"`
}

// ImportStatusRow says how many records have one external state and where that state lands.
type ImportStatusRow struct {
	State string `json:"state"`
	Count int    `json:"count"`
	// MapsTo is where it lands; Rule is "default" or "your mapping".
	MapsTo string `json:"mapsTo"`
	Rule   string `json:"rule"`
}

// ImportPerson is an assignee found in the file, and whether it was mapped to a person.
type ImportPerson struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Mapped bool   `json:"mapped"`
}

type ImportPreview struct {
	Source string `json:"source"`
	// Digest identifies this exact file, source and mapping. Apply it back to apply exactly this preview.
	Digest    string `json:"digest"`
	Total     int    `json:"total"`
	Create    int    `json:"create"`
	Update    int    `json:"update"`
	Unchanged int    `json:"unchanged"`
	Conflict  int    `json:"conflict"`
	Skipped   int    `json:"skipped"`
	// Samples are the first decisions, newest information first; Records is not the whole list.
	Samples  []ImportDecision  `json:"samples"`
	Skips    []ImportSkip      `json:"skips"`
	Statuses []ImportStatusRow `json:"statuses"`
	People   []ImportPerson    `json:"people"`
	// Unmapped counts each source field that has no home in Tiimi; the verbatim record keeps them all.
	Unmapped map[string]int `json:"unmapped"`
	Warnings []string       `json:"warnings"`
	// AlreadyApplied is set when this exact preview was applied before.
	AlreadyApplied *ImportRun `json:"alreadyApplied"`
}

type ImportSkip struct {
	SourceID string `json:"sourceId"`
	Reason   string `json:"reason"`
}

type ImportRun struct {
	ID        string        `json:"id"`
	Source    string        `json:"source"`
	SourceRef string        `json:"sourceRef"`
	Digest    string        `json:"digest"`
	State     string        `json:"state"`
	Total     int           `json:"total"`
	Created   int           `json:"created"`
	Updated   int           `json:"updated"`
	Unchanged int           `json:"unchanged"`
	Conflicts int           `json:"conflicts"`
	Skipped   int           `json:"skipped"`
	Done      int           `json:"done"`
	Mapping   ImportMapping `json:"mapping"`
	Warnings  []string      `json:"warnings"`
	Skips     []ImportSkip  `json:"skips"`
	Error     string        `json:"error"`
	StartedAt string        `json:"startedAt"`
	StartedBy string        `json:"startedBy"`
	Finished  *string       `json:"finishedAt"`
}

// ExternalOrigin is where an imported issue came from. It is a record of the source, not a link: Tiimi's copy
// is its own, and the source is never written to.
type ExternalOrigin struct {
	Source         string   `json:"source"`
	SourceID       string   `json:"sourceId"`
	Ref            string   `json:"ref"`
	URL            string   `json:"url"`
	ExternalStatus string   `json:"externalStatus"`
	StartedAtSrc   bool     `json:"startedAtSource"`
	Labels         []string `json:"labels"`
	Assignees      []string `json:"assignees"`
	Creator        string   `json:"creator"`
	Unmapped       []string `json:"unmapped"`
	RunID          string   `json:"runId"`
	ImportedAt     string   `json:"importedAt"`
	UpdatedAt      string   `json:"updatedAt"`
	// Diverged is true when the source changed after Tiimi's copy was edited: the newer source version is kept
	// in the record and Tiimi's copy was left alone.
	Diverged bool `json:"diverged"`
}
