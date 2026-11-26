package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Attempts (B025). Pure rules and shapes.
//
// A claim is the right to execute; an attempt is one concrete execution under it. An attempt's
// lifecycle is independent of the issue's: a process stopping, failing or finishing never moves
// an issue, and a successful attempt is not an accepted one (review decides that, B030).

const (
	AttemptRunning     = "running"
	AttemptWaiting     = "waiting"     // asked a question; nothing runs until a person answers
	AttemptInterrupted = "interrupted" // stopped without a result (claim ended, process died, lease lapsed)
	AttemptSucceeded   = "succeeded"   // the process finished with a result; NOT accepted
	AttemptFailed      = "failed"
	AttemptCanceled    = "canceled"
)

// AttemptActive reports whether an attempt is still executing (or waiting to).
func AttemptActive(state string) bool { return state == AttemptRunning || state == AttemptWaiting }

const (
	EventStarted         = "started"
	EventProgress        = "progress"
	EventNote            = "note"
	EventQuestion        = "question"
	EventAnswer          = "answer"
	EventSessionAttached = "session_attached"
	EventChildAttached   = "child_attached"
	EventChildEnded      = "child_ended"
	EventBriefChanged    = "brief_changed"
	EventInterrupted     = "interrupted"
	EventFinished        = "finished"
	EventCanceled        = "canceled"

	MaxEventsPerAttempt = 5000
	MaxEventText        = 8000
	MaxSummary          = 4000
	MaxDedupeKey        = 128
	MaxExternalID       = 200
	MaxExternalURL      = 500
)

// ---- the frozen brief ----

// Brief is what an executor is told about the work when an attempt starts. It is frozen with a
// hash, so later edits are detectable and the attempt can always show exactly what it was given.
// Priority, estimate and the people involved are not part of it: they do not change the task.
type Brief struct {
	Identifier      string   `json:"identifier"`
	Title           string   `json:"title"`
	Type            string   `json:"type"`
	Description     string   `json:"description"`
	Acceptance      []string `json:"acceptance"`
	Context         string   `json:"context"`
	ValidationPlan  string   `json:"validationPlan"`
	ExecutionPolicy string   `json:"executionPolicy"`
	WorkKind        string   `json:"workKind"`
	Repository      string   `json:"repository"`
	BaseRef         string   `json:"baseRef"`
}

func BriefOf(i Issue) Brief {
	acceptance := i.Acceptance
	if acceptance == nil {
		acceptance = []string{}
	}
	return Brief{Identifier: i.Identifier, Title: i.Title, Type: i.Type, Description: i.Description, Acceptance: acceptance, Context: i.Context,
		ValidationPlan: i.ValidationPlan, ExecutionPolicy: i.ExecutionPolicy, WorkKind: i.WorkKind, Repository: i.Repository, BaseRef: i.BaseRef}
}

// Hash is stable: struct field order is fixed, so equal briefs hash equally.
func (b Brief) Hash() string {
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// DiffBrief names the fields that differ, by their JSON names, in a stable order.
func DiffBrief(old, now Brief) []string {
	var changed []string
	add := func(name string, a, b string) {
		if a != b {
			changed = append(changed, name)
		}
	}
	add("title", old.Title, now.Title)
	add("type", old.Type, now.Type)
	add("description", old.Description, now.Description)
	add("acceptance", strings.Join(old.Acceptance, "\x00"), strings.Join(now.Acceptance, "\x00"))
	add("context", old.Context, now.Context)
	add("validationPlan", old.ValidationPlan, now.ValidationPlan)
	add("executionPolicy", old.ExecutionPolicy, now.ExecutionPolicy)
	add("workKind", old.WorkKind, now.WorkKind)
	add("repository", old.Repository, now.Repository)
	add("baseRef", old.BaseRef, now.BaseRef)
	return changed
}

// ---- shapes ----

type Attempt struct {
	ID               string  `json:"id"`
	IssueID          string  `json:"issueId"`
	Number           int     `json:"number"`
	ActorID          string  `json:"actorId"`
	ClaimID          *string `json:"claimId"`
	State            string  `json:"state"`
	ResumesAttemptID *string `json:"resumesAttemptId"`
	IssueRevision    int64   `json:"issueRevision,string"`
	ProfileRevision  *int    `json:"profileRevision"`
	StartedAt        string  `json:"startedAt"`
	EndedAt          *string `json:"endedAt"`
	EndReason        string  `json:"endReason"`
	Summary          string  `json:"summary"`
	Sessions         int     `json:"sessions"`
	Events           int     `json:"events"`
	// BriefStale is true when the issue's brief has changed since this attempt froze it.
	BriefStale bool `json:"briefStale"`
}

type AttemptSession struct {
	ID          string  `json:"id"`
	AttemptID   string  `json:"attemptId"`
	ParentID    *string `json:"parentId"`
	Kind        string  `json:"kind"` // session | child
	Harness     string  `json:"harness"`
	ExternalID  string  `json:"externalId"`
	ExternalURL string  `json:"externalUrl"`
	Label       string  `json:"label"`
	AttachedAt  string  `json:"attachedAt"`
	EndedAt     *string `json:"endedAt"`
}

type AttemptEvent struct {
	ID        int64   `json:"id,string"`
	AttemptID string  `json:"attemptId"`
	ActorID   string  `json:"actorId"`
	At        string  `json:"at"`
	Kind      string  `json:"kind"`
	Late      bool    `json:"late"`
	DedupeKey *string `json:"dedupeKey"`
	SessionID *string `json:"sessionId"`
	Payload   any     `json:"payload"`
}

// AttemptDetail is an attempt with what it was frozen with and what happened during it.
type AttemptDetail struct {
	Attempt Attempt `json:"attempt"`
	// Brief and Profile are exactly what the attempt was given and ran as, frozen at its start.
	Brief   Brief    `json:"brief"`
	Profile *Profile `json:"profile"`
	// BriefChanged lists the brief fields that differ from the issue as it is now.
	BriefChanged  []string         `json:"briefChanged"`
	Sessions      []AttemptSession `json:"sessions"`
	Events        []AttemptEvent   `json:"events"`
	HasMoreEvents bool             `json:"hasMoreEvents"`
}

// AttemptContext is what a worker picking the issue up needs to continue it: where things stand,
// what happened before, and whether the work changed underneath. It carries context, not a
// promise that any provider conversation can be resumed.
type AttemptContext struct {
	Issue    Issue            `json:"issue"`
	Active   *Attempt         `json:"active"`
	Previous []AttemptSummary `json:"previous"`
	// LastHandoff is the most recent handoff sheet left on this issue: what was done, what is
	// next, what was tried and failed, and what is still unanswered.
	LastHandoff *Handoff `json:"lastHandoff"`
}

type AttemptSummary struct {
	Attempt      Attempt        `json:"attempt"`
	BriefChanged []string       `json:"briefChanged"`
	LastEvents   []AttemptEvent `json:"lastEvents"`
}

// ---- commands ----

type SessionInput struct {
	Kind            string `json:"kind,omitempty"` // session (default) | child
	Harness         string `json:"harness"`
	ExternalID      string `json:"externalId"`
	ExternalURL     string `json:"externalUrl,omitempty"`
	Label           string `json:"label,omitempty"`
	ParentSessionID string `json:"parentSessionId,omitempty"` // required for a child
}

type StartAttempt struct {
	OperationID string `json:"operationId"`
	IssueID     string `json:"issueId"`
	ClaimID     string `json:"claimId"`
	Generation  int64  `json:"generation,string"`
	// ResumeFrom links this attempt to an earlier, ended one on the same issue.
	ResumeFrom string         `json:"resumeFrom,omitempty"`
	Sessions   []SessionInput `json:"sessions,omitempty"`
}

type RecordEvent struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	Kind        string `json:"kind"` // progress | note | question
	Text        string `json:"text"`
	// DedupeKey makes an externally sourced observation attach once however often it arrives.
	DedupeKey string `json:"dedupeKey,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

type AttachSession struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	SessionInput
}

type EndSession struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	SessionID   string `json:"sessionId"`
}

// FinishAttempt ends the process's attempt. It records an outcome; it never moves the issue,
// releases the claim or accepts anything.
type FinishAttempt struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	Outcome     string `json:"outcome"` // succeeded | failed | interrupted
	Summary     string `json:"summary,omitempty"`
}

type CancelAttempt struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	Reason      string `json:"reason,omitempty"`
}

type AnswerQuestion struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	QuestionID  int64  `json:"questionId,string"`
	Text        string `json:"text"`
}

type AttemptQuery struct {
	ID           string `json:"id"`
	AfterEventID int64  `json:"afterEventId,string,omitempty"`
	Limit        int    `json:"limit,omitempty"` // events per page, default 100, max 500
}

// ---- validation ----

func cleanText(field, text string, max int, required bool) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" && required {
		return "", Fail("validation_failed", field+" is required", field)
	}
	if len(text) > max {
		return "", Fail("validation_failed", fmt.Sprintf("%s is at most %d bytes", field, max), field)
	}
	return text, nil
}

func ValidateEventText(text string) (string, error) {
	return cleanText("text", text, MaxEventText, true)
}
func ValidateSummary(text string) (string, error) {
	return cleanText("summary", text, MaxSummary, false)
}

func ValidateDedupeKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) > MaxDedupeKey || hasControl(key) {
		return "", Fail("validation_failed", fmt.Sprintf("dedupeKey is at most %d characters with no control characters", MaxDedupeKey), "dedupeKey")
	}
	return key, nil
}

// ValidateExternalURL accepts only links that are safe to show as clickable: https anywhere, or
// plain http to this machine. An agent supplies these, so javascript:, file:, data: and the rest
// are refused. A stored link is an unverified claim, never proof that the session exists.
func ValidateExternalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	bad := func(msg string) (string, error) { return "", Fail("validation_failed", msg, "externalUrl") }
	if len(raw) > MaxExternalURL || hasControl(raw) || strings.ContainsAny(raw, " \\") {
		return bad(fmt.Sprintf("externalUrl must be a plain URL of at most %d characters", MaxExternalURL))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return bad("externalUrl must be an absolute https URL without credentials")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
			return bad("plain http is only accepted for this machine; use https")
		}
	default:
		return bad("externalUrl must use https")
	}
	return raw, nil
}

// ValidateSession normalizes a session binding.
func ValidateSession(in SessionInput) (SessionInput, error) {
	in.Kind = strings.TrimSpace(in.Kind)
	if in.Kind == "" {
		in.Kind = "session"
	}
	if in.Kind != "session" && in.Kind != "child" {
		return in, Fail("validation_failed", "kind must be session or child", "kind")
	}
	if !contains(KnownHarnesses, strings.TrimSpace(in.Harness)) {
		return in, Fail("validation_failed", "harness must be one of: "+strings.Join(KnownHarnesses, ", "), "harness")
	}
	in.Harness = strings.TrimSpace(in.Harness)
	id, err := cleanText("externalId", in.ExternalID, MaxExternalID, true)
	if err != nil || hasControl(id) {
		return in, Fail("validation_failed", fmt.Sprintf("externalId is 1–%d characters with no control characters", MaxExternalID), "externalId")
	}
	in.ExternalID = id
	if in.ExternalURL, err = ValidateExternalURL(in.ExternalURL); err != nil {
		return in, err
	}
	if in.Label, err = cleanText("label", in.Label, MaxLabelLen, false); err != nil || hasControl(in.Label) {
		return in, Fail("validation_failed", fmt.Sprintf("label is at most %d characters", MaxLabelLen), "label")
	}
	if in.Kind == "child" && strings.TrimSpace(in.ParentSessionID) == "" {
		return in, Fail("validation_failed", "A child execution must name the session it belongs to", "parentSessionId")
	}
	if in.Kind == "session" && strings.TrimSpace(in.ParentSessionID) != "" {
		return in, Fail("validation_failed", "Only a child execution has a parent session", "parentSessionId")
	}
	in.ParentSessionID = strings.TrimSpace(in.ParentSessionID)
	return in, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// AgentEventKinds are the kinds an attempt's own actor may record.
var AgentEventKinds = []string{EventProgress, EventNote, EventQuestion}

func ValidateRecordKind(kind string, attemptState string) error {
	if !contains(AgentEventKinds, kind) {
		return Fail("validation_failed", "kind must be one of: "+strings.Join(AgentEventKinds, ", "), "kind")
	}
	// A question after the attempt ended has nobody to answer it; progress and notes are kept as late events.
	if !AttemptActive(attemptState) && kind == EventQuestion {
		return Fail("attempt_ended", "This attempt has ended; start a new attempt to ask a question", "kind")
	}
	return nil
}

// ValidateOutcome checks what an attempt may be finished as.
func ValidateOutcome(outcome string) error {
	outs := []string{AttemptSucceeded, AttemptFailed, AttemptInterrupted}
	if !contains(outs, outcome) {
		sort.Strings(outs)
		return Fail("validation_failed", "outcome must be one of: "+strings.Join(outs, ", "), "outcome")
	}
	return nil
}
