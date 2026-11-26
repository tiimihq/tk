// Package domain defines transport-neutral Tiimi contracts. Legacy tracker types stay separate.
package domain

import "fmt"

const Protocol = 1

type Issue struct {
	ID          string  `json:"id"`
	Identifier  string  `json:"identifier"`
	WorkspaceID string  `json:"workspaceId"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
	CreatorID   string  `json:"creatorId"`
	OwnerID     *string `json:"ownerId"`
	ExecutorID  *string `json:"executorId"`
	ReviewerID  *string `json:"reviewerId"`
	Revision    int64   `json:"revision,string"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`

	// B010: classification, hierarchy and order.
	Type     string  `json:"type"`
	Priority string  `json:"priority"`
	ParentID *string `json:"parentId"`
	// Rank orders issues within one priority group (lower first); gaps are intentional.
	Rank int64 `json:"rank,string"`

	// B011: fields whose requirements depend on the executor (see EvaluateReady).
	StoryPoints     *int     `json:"storyPoints"`
	Acceptance      []string `json:"acceptance"`
	Context         string   `json:"context"`
	ValidationPlan  string   `json:"validationPlan"`
	ExecutionPolicy string   `json:"executionPolicy"`
	WorkKind        string   `json:"workKind"`
	Repository      string   `json:"repository"`
	BaseRef         string   `json:"baseRef"`

	// B028: values of typed custom fields, keyed by stable field ID. A field with no value is absent.
	CustomFields map[string]any `json:"customFields"`

	// B021: the project this work serves and, within it, the milestone it counts toward. Either may be absent.
	ProjectID   *string `json:"projectId"`
	MilestoneID *string `json:"milestoneId"`
	// DeferredUntil is the local date a deferred Triage issue returns to the triage queue (F09); nil when not deferred.
	DeferredUntil *string `json:"deferredUntil"`
	// DeferredTimezone is the IANA zone DeferredUntil is a day in; the deferral ends at the start of that day there.
	// Nil for a deferral made before zones were kept: it was this Mac's calendar.
	DeferredTimezone *string `json:"deferredTimezone"`
}

type Actor struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// Context is supplied by the trusted transport, never decoded from command data.
type Context struct {
	WorkspaceID string
	Actor       Actor
}
type Create struct {
	OperationID string `json:"operationId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Type        string `json:"type,omitempty"`     // default task
	Priority    string `json:"priority,omitempty"` // default unprioritized
}
type Update struct {
	OperationID      string  `json:"operationId"`
	ID               string  `json:"id"`
	ExpectedRevision int64   `json:"expectedRevision,string"`
	Title            *string `json:"title,omitempty"`
	Description      *string `json:"description,omitempty"`

	// Omitted means unchanged. For the pointer-to-ID fields an empty string clears the value;
	// for StoryPoints 0 clears it. Status is never changed here (see Transition).
	Type            *string   `json:"type,omitempty"`
	Priority        *string   `json:"priority,omitempty"`
	ParentID        *string   `json:"parentId,omitempty"`
	OwnerID         *string   `json:"ownerId,omitempty"`
	ExecutorID      *string   `json:"executorId,omitempty"`
	ReviewerID      *string   `json:"reviewerId,omitempty"`
	StoryPoints     *int      `json:"storyPoints,omitempty"`
	Acceptance      *[]string `json:"acceptance,omitempty"`
	Context         *string   `json:"context,omitempty"`
	ValidationPlan  *string   `json:"validationPlan,omitempty"`
	ExecutionPolicy *string   `json:"executionPolicy,omitempty"`
	WorkKind        *string   `json:"workKind,omitempty"`
	Repository      *string   `json:"repository,omitempty"`
	BaseRef         *string   `json:"baseRef,omitempty"`
	// CustomFields sets or clears values by stable field ID; null clears. Unnamed fields are unchanged.
	CustomFields map[string]any `json:"customFields,omitempty"`
	// ProjectID and MilestoneID link the issue to a project and one of its milestones; an empty string clears.
	// Changing the project clears the milestone unless a milestone of the new project is named too.
	ProjectID   *string `json:"projectId,omitempty"`
	MilestoneID *string `json:"milestoneId,omitempty"`
}

type Transition struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	To               string `json:"to"`
}

// Link kinds: "blocks" (From blocks To), "duplicates" (From is a duplicate of To) and
// "relates" (symmetric).
type Link struct {
	OperationID string `json:"operationId"`
	FromID      string `json:"fromId"`
	ToID        string `json:"toId"`
	Kind        string `json:"kind"`
}

// Reorder moves an issue within its priority group, relative to a named neighbor. Exactly
// one of AfterID, BeforeID, Top, Bottom is given.
type Reorder struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	AfterID          string `json:"afterId,omitempty"`
	BeforeID         string `json:"beforeId,omitempty"`
	Top              bool   `json:"top,omitempty"`
	Bottom           bool   `json:"bottom,omitempty"`
}

// Query v1 deliberately supports only implemented filters. Unknown fields fail closed.
// Text is literal token/phrase input, never executable SQL or raw FTS syntax.
type Query struct {
	Text      string `json:"text"`
	Status    string `json:"status,omitempty"`
	CreatorID string `json:"creatorId,omitempty"`
	Type      string `json:"type,omitempty"`
	Priority  string `json:"priority,omitempty"`
	ParentID  string `json:"parentId,omitempty"` // an issue ID or identifier
	// ProjectID and MilestoneID match issues linked to that project or milestone (archived projects included).
	ProjectID   string `json:"projectId,omitempty"`
	MilestoneID string `json:"milestoneId,omitempty"`
	// SprintID matches issues that are in that sprint now, or were in it when it closed (not those taken out of it).
	SprintID string `json:"sprintId,omitempty"`
	// Unscheduled matches issues that are in no planned or active sprint: what a planner can still commit.
	Unscheduled bool `json:"unscheduled,omitempty"`
	// FieldID and FieldValue match issues whose custom field holds exactly that value (B028): option ID for
	// select, one chosen option ID for multi_select, "true"/"false" for boolean, a decimal for number.
	FieldID    string `json:"fieldId,omitempty"`
	FieldValue string `json:"fieldValue,omitempty"`
	// OwnerID, ExecutorID and ReviewerID match that teammate; "me" means whoever runs the search, so a saved view of
	// "my work" works for everyone. ExecutorKind is "human", "agent" or "none" (no executor yet). Open leaves out done
	// and canceled work. All filters combine with AND.
	OwnerID      string `json:"ownerId,omitempty"`
	ExecutorID   string `json:"executorId,omitempty"`
	ReviewerID   string `json:"reviewerId,omitempty"`
	ExecutorKind string `json:"executorKind,omitempty"`
	Open         bool   `json:"open,omitempty"`
	// Deferred is "hide" (leave out Triage issues deferred to a later date: the triage queue), "only" (just those), or
	// empty (no filter).
	Deferred string `json:"deferred,omitempty"`
	// Sort is "created" (newest first, the default) or "rank" (priority, then manual rank).
	// Ranked text search ignores Sort: relevance wins.
	Sort   string `json:"sort,omitempty"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}
type Results struct {
	Issues   []Issue `json:"issues"`
	HasMore  bool    `json:"hasMore"`
	Coverage string  `json:"coverage"`
	// Total is how many issues match, counted up to MaxCounted; TotalCapped says the real number is larger.
	Total       int  `json:"total"`
	TotalCapped bool `json:"totalCapped"`
	// Matches say why each issue on this page matched, in the same order as Issues.
	Matches []Match `json:"matches"`
}
type Change struct {
	Cursor   int64  `json:"cursor,string"`
	IssueID  string `json:"issueId"`
	Revision int64  `json:"revision,string"`
	ActorID  string `json:"actorId"`
}

// ChangeBatch is a page of the durable change history. Cursors are valid only within
// Epoch; Head is the newest cursor in the workspace when the page was read.
type ChangeBatch struct {
	Epoch   string   `json:"epoch"`
	Head    int64    `json:"head,string"`
	Changes []Change `json:"changes"`
	HasMore bool     `json:"hasMore"`
}
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	// Details carries structured data for callers that act on the failure (for example the
	// unmet readiness requirements). Prose is for people; Details is for agents.
	Details any `json:"details,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }
func Fail(code, message, field string) error {
	return &Error{Code: code, Message: message, Field: field}
}

// FailWith is Fail with structured details.
func FailWith(code, message, field string, details any) error {
	return &Error{Code: code, Message: message, Field: field, Details: details}
}
