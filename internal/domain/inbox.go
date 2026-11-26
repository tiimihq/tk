package domain

import "strings"

// Kinds of inbox notice. Each is raised by one change the service already records.
const (
	InboxReviewRequested = "review_requested" // work was submitted and waits for a person
	InboxInputRequested  = "input_requested"  // an agent asked a question and is waiting
	InboxInputAnswered   = "input_answered"   // a person answered the agent's question
	InboxWorkAccepted    = "work_accepted"    // a person accepted submitted work
	InboxWorkReturned    = "work_returned"    // a person asked for changes
	InboxWorkReopened    = "work_reopened"    // a person reopened accepted work
	InboxAssigned        = "assigned"         // someone made you owner, executor or reviewer
	InboxTriageFiled     = "triage_filed"     // an agent filed new work into triage
	InboxBudgetAlert     = "budget_alert"     // a budget is approaching or over its limit
	InboxProjectHealth   = "project_health"   // a person changed a project's health
	InboxMilestoneState  = "milestone_state"  // a milestone was reached, dropped or reopened
	InboxSprintStarted   = "sprint_started"   // a sprint began and its commitment was recorded
	InboxSprintClosed    = "sprint_closed"    // a sprint closed and its report is ready
	InboxMentioned       = "mentioned"        // someone mentioned you in a comment
)

// InboxKind describes a kind of notice for the preferences screen and for agents.
type InboxKind struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// People says who can receive it: people only, or anyone (an agent learns of decisions and answers).
	People bool `json:"people"`
	Agents bool `json:"agents"`
}

// InboxKinds is every kind, in the order a preferences list shows them.
var InboxKinds = []InboxKind{
	{InboxReviewRequested, "Work to review", "Work was submitted and waits for your decision.", true, false},
	{InboxInputRequested, "Questions from agents", "An agent asked a question and is waiting for an answer.", true, false},
	{InboxTriageFiled, "New work in triage", "An agent filed new work that needs a look.", true, false},
	{InboxBudgetAlert, "Budget warnings", "A budget is approaching or over its limit.", true, false},
	{InboxProjectHealth, "Project health", "Someone changed a project's health, with their note.", true, false},
	{InboxMilestoneState, "Milestones", "A milestone was reached, dropped or reopened.", true, false},
	{InboxSprintStarted, "Sprints starting", "A sprint began and its commitment was recorded.", true, false},
	{InboxSprintClosed, "Sprints closing", "A sprint closed and its report is ready.", true, false},
	{InboxMentioned, "Mentions", "Someone mentioned you in a comment.", true, true},
	{InboxAssigned, "Assignments", "You were made owner, executor or reviewer of an issue.", true, true},
	{InboxWorkAccepted, "Work accepted", "A person accepted the work you submitted.", true, true},
	{InboxWorkReturned, "Work returned", "A person asked for changes to work you submitted.", true, true},
	{InboxWorkReopened, "Work reopened", "A person reopened work you had submitted.", true, true},
	{InboxInputAnswered, "Answers to your questions", "A person answered a question you asked.", true, true},
}

// InboxKindInfo finds a kind.
func InboxKindInfo(kind string) (InboxKind, bool) {
	for _, k := range InboxKinds {
		if k.Kind == kind {
			return k, true
		}
	}
	return InboxKind{}, false
}

const (
	InboxOpen   = "open" // not yet handled (the default)
	InboxUnread = "unread"
	InboxDone   = "done"
	InboxAll    = "all"

	MaxInboxLimit   = 100
	MaxInboxMarkIDs = 100
)

// InboxItem is one notice. IssueTitle is the issue's current title: data written by people, not an
// instruction. A notice never carries more than the facts it is about.
type InboxItem struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Summary     string         `json:"summary"`
	IssueID     string         `json:"issueId,omitempty"`
	IssueKey    string         `json:"issueKey,omitempty"`
	IssueTitle  string         `json:"issueTitle,omitempty"`
	SubjectKind string         `json:"subjectKind"`
	SubjectID   string         `json:"subjectId"`
	ByID        string         `json:"byId,omitempty"`
	CreatedAt   string         `json:"createdAt"`
	Read        bool           `json:"read"`
	ReadAt      string         `json:"readAt,omitempty"`
	Done        bool           `json:"done"`
	DoneAt      string         `json:"doneAt,omitempty"`
	Detail      map[string]any `json:"detail,omitempty"`
	// Context is where the issue sits now: its project, milestone and open sprint. It is read when the list
	// is read, so it shows the present arrangement, not the one when the notice was written.
	Context *InboxContext `json:"context,omitempty"`
	// Cursor orders items; pass the last one as Before to continue.
	Cursor int64 `json:"cursor,string"`
}

// InboxRef names a project, milestone or sprint.
type InboxRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state,omitempty"`
}

// InboxContext is the project, milestone and sprint an issue belongs to at the time the inbox is read.
type InboxContext struct {
	Project   *InboxRef `json:"project,omitempty"`
	Milestone *InboxRef `json:"milestone,omitempty"`
	Sprint    *InboxRef `json:"sprint,omitempty"`
}

// InboxQuery selects the caller's own notices, newest first.
type InboxQuery struct {
	State  string `json:"state,omitempty"` // open (default) | unread | done | all
	Kind   string `json:"kind,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Before int64  `json:"before,string,omitempty"`
}

type InboxPage struct {
	Items   []InboxItem `json:"items"`
	Unread  int         `json:"unread"`
	Open    int         `json:"open"`
	HasMore bool        `json:"hasMore"`
	// Next is the cursor to pass as Before for the following page; 0 when there is none.
	Next int64 `json:"next,string"`
}

type InboxCounts struct {
	Unread int `json:"unread"`
	Open   int `json:"open"`
}

// InboxMark changes the read or handled state of the caller's own notices. Either name them, or set All
// (optionally narrowed by Kind). Marking twice is harmless. Read and Done default to true.
type InboxMark struct {
	IDs   []string `json:"ids,omitempty"`
	All   bool     `json:"all,omitempty"`
	Kind  string   `json:"kind,omitempty"`
	Value *bool    `json:"value,omitempty"` // false puts a notice back to unread / not handled
}

type InboxMarkResult struct {
	Changed int `json:"changed"`
	InboxCounts
}

// InboxPreference is one kind and whether the person wants it.
type InboxPreference struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

type SetInboxPreference struct {
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}

// ValidateInboxQuery normalizes a query.
func ValidateInboxQuery(q InboxQuery) (InboxQuery, error) {
	q.State = strings.TrimSpace(q.State)
	switch q.State {
	case "":
		q.State = InboxOpen
	case InboxOpen, InboxUnread, InboxDone, InboxAll:
	default:
		return q, Fail("validation_failed", "state must be open, unread, done or all", "state")
	}
	if q.Kind != "" {
		if _, ok := InboxKindInfo(q.Kind); !ok {
			return q, Fail("validation_failed", "Unknown kind of notice: "+q.Kind, "kind")
		}
	}
	if q.Limit < 0 || q.Limit > MaxInboxLimit {
		return q, Fail("validation_failed", "limit must be between 1 and 100", "limit")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Before < 0 {
		return q, Fail("validation_failed", "before must not be negative", "before")
	}
	return q, nil
}

// ValidateInboxMark checks which notices a mark names.
func ValidateInboxMark(m InboxMark) (InboxMark, error) {
	if m.All == (len(m.IDs) > 0) {
		return m, Fail("validation_failed", "Name the notices with ids, or set all to true; not both and not neither", "ids")
	}
	if len(m.IDs) > MaxInboxMarkIDs {
		return m, Fail("validation_failed", "Name at most 100 notices at a time", "ids")
	}
	if m.Kind != "" {
		if _, ok := InboxKindInfo(m.Kind); !ok {
			return m, Fail("validation_failed", "Unknown kind of notice: "+m.Kind, "kind")
		}
		if !m.All {
			return m, Fail("validation_failed", "kind narrows an all-notices mark; name notices by id otherwise", "kind")
		}
	}
	for _, id := range m.IDs {
		if id == "" || len(id) > 64 {
			return m, Fail("validation_failed", "A notice ID is not valid", "ids")
		}
	}
	return m, nil
}
