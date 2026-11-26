package domain

import (
	"sort"
	"time"
)

// Sprints (B036): optional time boxes over the same issues.
//
// Rules:
//   - A sprint has a goal, a calendar range in one time zone, scope, and declared capacity. Only a person
//     plans, starts, changes, closes or cancels one, and only a person adds or removes scope: an agent that
//     creates an issue never commits it to a sprint.
//   - Starting a sprint freezes a commitment snapshot. Later changes are recorded as events, never as edits to it.
//   - Only leaf issues are scope (a container's children are), and human-executed scope needs points, so a
//     points total never double counts and never silently omits.
//   - Closing writes a summary that is never rewritten. Unfinished work is carried to the next planned sprint
//     or back to the backlog, by an explicit choice; the closed sprint keeps what it was.

const (
	SprintPlanned  = "planned"
	SprintActive   = "active"
	SprintClosed   = "closed"
	SprintCanceled = "canceled"

	MaxSprintName    = 80
	MaxSprintGoal    = 1000
	MaxSprintNote    = 1000
	MaxSprintDays    = 60
	MaxSprintMembers = 200
	MaxSprintsListed = 200
)

// Why a member left a sprint.
const (
	OutcomeRemoved        = "removed"
	OutcomeDone           = "done"
	OutcomeCanceled       = "canceled"
	OutcomeCarriedOver    = "carried_over"
	OutcomeBacklog        = "returned_to_backlog"
	OutcomeSprintCanceled = "sprint_canceled"
)

const (
	CarryBacklog = "backlog"
	CarryNext    = "next"
)

type Capacity struct {
	HumanPoints *int `json:"humanPoints"`
	AgentRuns   *int `json:"agentRuns"`
	Reviews     *int `json:"reviews"`
}

type Sprint struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Goal     string `json:"goal"`
	StartDay string `json:"startDay"`
	EndDay   string `json:"endDay"`
	Timezone string `json:"timezone"`
	// StartsAt and EndsAt are the window as instants: the first moment of the start day and the first moment
	// after the end day, both in the sprint's zone. Half open.
	StartsAt     string   `json:"startsAt"`
	EndsAt       string   `json:"endsAt"`
	State        string   `json:"state"`
	Capacity     Capacity `json:"capacity"`
	Revision     int64    `json:"revision,string"`
	CreatedAt    string   `json:"createdAt"`
	UpdatedAt    string   `json:"updatedAt"`
	StartedAt    *string  `json:"startedAt"`
	ClosedAt     *string  `json:"closedAt"`
	CanceledAt   *string  `json:"canceledAt"`
	CloseNote    string   `json:"closeNote"`
	CancelReason string   `json:"cancelReason"`
	// Overdue is true for an active sprint whose end has passed. It is information, not an action.
	Overdue bool `json:"overdue"`
}

// SprintBounds turns a calendar range in a zone into the half-open window it covers. Both days are inclusive.
func SprintBounds(startDay, endDay, zone string) (start, end time.Time, err error) {
	loc, lerr := time.LoadLocation(zone)
	if lerr != nil || zone == "" || len(zone) > 64 {
		return start, end, Fail("validation_failed", "timezone must be an IANA name such as Europe/London", "timezone")
	}
	s, err := ValidDay("startDay", startDay)
	if err != nil {
		return start, end, err
	}
	e, err := ValidDay("endDay", endDay)
	if err != nil {
		return start, end, err
	}
	if s == "" || e == "" {
		return start, end, Fail("validation_failed", "A sprint needs a start day and an end day", "startDay")
	}
	sd, _ := time.ParseInLocation("2006-01-02", s, loc)
	ed, _ := time.ParseInLocation("2006-01-02", e, loc)
	if ed.Before(sd) {
		return start, end, Fail("validation_failed", "The end day cannot be before the start day", "endDay")
	}
	days := int(ed.Sub(sd).Hours()/24+0.5) + 1
	if days > MaxSprintDays {
		return start, end, Fail("validation_failed", "A sprint is at most 60 days long", "endDay")
	}
	// Midnight in the zone, built from the calendar date so a daylight-saving change cannot shift a day.
	start = time.Date(sd.Year(), sd.Month(), sd.Day(), 0, 0, 0, 0, loc)
	end = time.Date(ed.Year(), ed.Month(), ed.Day()+1, 0, 0, 0, 0, loc)
	return start, end, nil
}

// InWindow says whether an instant falls inside [start, end).
func InWindow(t, start, end time.Time) bool { return !t.Before(start) && t.Before(end) }

func ValidSprintName(s string) (string, error) { return cleanLine("name", s, MaxSprintName, true) }
func ValidSprintGoal(s string) (string, error) { return cleanBlock("goal", s, MaxSprintGoal) }
func ValidSprintNote(field, s string) (string, error) {
	return cleanBlock(field, s, MaxSprintNote)
}

// ValidCapacity checks a declared capacity: whole numbers within bounds, any of them optional.
func ValidCapacity(c Capacity) error {
	for _, x := range []struct {
		v     *int
		field string
		max   int
	}{{c.HumanPoints, "capacity.humanPoints", 10000}, {c.AgentRuns, "capacity.agentRuns", 1000}, {c.Reviews, "capacity.reviews", 1000}} {
		if x.v != nil && (*x.v < 0 || *x.v > x.max) {
			return Fail("validation_failed", x.field+" must be between 0 and "+itoa(x.max), x.field)
		}
	}
	return nil
}

// SprintItem is what a sprint needs to know about one issue at one moment.
type SprintItem struct {
	IssueID      string  `json:"issueId"`
	Identifier   string  `json:"identifier"`
	Status       string  `json:"status"`
	Priority     string  `json:"priority"`
	Points       *int    `json:"points"`
	ExecutorID   *string `json:"executorId"`
	ExecutorKind string  `json:"executorKind"` // human | agent | "" when unassigned
	HasChildren  bool    `json:"hasChildren"`
	Blocked      bool    `json:"blocked"`
	ProjectID    *string `json:"projectId"`
}

// CommitProblems lists what stops an issue being committed to a sprint. A blocked issue is not one of them:
// it can be planned and still be held back from execution.
func CommitProblems(it SprintItem) []Problem {
	var out []Problem
	switch {
	case it.HasChildren:
		out = append(out, Problem{Field: "issueId", Code: "container", Message: it.Identifier + " has children; add its children instead, so work is not counted twice"})
	case it.Status == StatusDone || it.Status == StatusCanceled:
		out = append(out, Problem{Field: "issueId", Code: "finished", Message: it.Identifier + " is already " + it.Status + " and has nothing to plan"})
	case it.ExecutorKind == "human" && (it.Points == nil || *it.Points <= 0):
		out = append(out, Problem{Field: "storyPoints", Code: "required", Message: it.Identifier + " will be done by a person, so it needs a story point estimate before it is committed"})
	}
	return out
}

// SprintTotals counts scope. Containers are shown but never counted, so nothing is counted twice. Points are
// the points of human-executed leaf work only: an agent's work has no points, and usage is a separate measure.
type SprintTotals struct {
	Issues         int `json:"issues"`
	HumanIssues    int `json:"humanIssues"`
	HumanPoints    int `json:"humanPoints"`
	HumanUnpointed int `json:"humanUnpointed"`
	AgentIssues    int `json:"agentIssues"`
	Unassigned     int `json:"unassigned"`
	Blocked        int `json:"blocked"`
	Containers     int `json:"containers"`
}

func CountSprint(items []SprintItem) SprintTotals {
	var t SprintTotals
	for _, it := range items {
		if it.HasChildren {
			t.Containers++
			continue
		}
		t.Issues++
		if it.Blocked {
			t.Blocked++
		}
		switch it.ExecutorKind {
		case "human":
			t.HumanIssues++
			if it.Points != nil && *it.Points > 0 {
				t.HumanPoints += *it.Points
			} else {
				t.HumanUnpointed++
			}
		case "agent":
			t.AgentIssues++
		default:
			t.Unassigned++
		}
	}
	return t
}

// Snapshot is the commitment: what was in scope, as it stood, when the sprint started.
type SprintSnapshot struct {
	At     string       `json:"at"`
	ByID   string       `json:"byId"`
	Items  []SprintItem `json:"items"`
	Totals SprintTotals `json:"totals"`
}

// ScopeChange is one scope or estimate or executor change recorded after the sprint started.
type ScopeChange struct {
	At         string  `json:"at"`
	ActorID    string  `json:"actorId"`
	Kind       string  `json:"kind"`
	IssueID    string  `json:"issueId"`
	Identifier string  `json:"identifier"`
	Points     *int    `json:"points,omitempty"`
	From       *string `json:"from,omitempty"`
	To         *string `json:"to,omitempty"`
	FromKind   string  `json:"fromKind,omitempty"`
	ToKind     string  `json:"toKind,omitempty"`
	FromPoints *int    `json:"fromPoints,omitempty"`
	ToPoints   *int    `json:"toPoints,omitempty"`
	Reason     string  `json:"reason,omitempty"`
}

// ClosedItem is how one issue ended its time in the sprint.
type ClosedItem struct {
	SprintItem
	Outcome         string  `json:"outcome"`
	CarriedTo       *string `json:"carriedTo"`
	AddedAfterStart bool    `json:"addedAfterStart"`
	// Reassigned marks an executor change during the sprint. The issue is counted once, under who held it at close.
	Reassigned bool `json:"reassigned"`
}

// SprintClose is the closing summary, written once.
type SprintClose struct {
	At    string `json:"at"`
	ByID  string `json:"byId"`
	Note  string `json:"note"`
	Early bool   `json:"early"`
	Late  bool   `json:"late"`
	// Items are the sprint's members at close; Removed lists work taken out during the sprint.
	Items     []ClosedItem  `json:"items"`
	Added     []ScopeChange `json:"added"`
	Removed   []ScopeChange `json:"removed"`
	Estimates []ScopeChange `json:"estimateChanges"`
	// Reassigned lists mid-sprint executor changes.
	Reassigned []ScopeChange `json:"reassigned"`
	Committed  SprintTotals  `json:"committed"`
	// Completed counts members that were done at close.
	Completed SprintTotals `json:"completed"`
	Carried   int          `json:"carried"`
	Returned  int          `json:"returned"`
	Canceled  int          `json:"canceled"`
}

// Carryover says what happens to unfinished work at close. Every unfinished issue goes to the backlog or to
// the next sprint; Overrides picks per issue; Default is required whenever any issue is unfinished.
type Carryover struct {
	Default      string            `json:"default,omitempty"`
	NextSprintID string            `json:"nextSprintId,omitempty"`
	Overrides    map[string]string `json:"overrides,omitempty"`
}

// PlanCarryover decides each unfinished issue's destination, refusing an incomplete or contradictory plan.
func PlanCarryover(c Carryover, unfinished []string) (map[string]string, error) {
	out := map[string]string{}
	for id := range c.Overrides {
		found := false
		for _, u := range unfinished {
			found = found || u == id
		}
		if !found {
			return nil, Fail("validation_failed", "carryover names an issue that is not unfinished in this sprint", "carryover.overrides")
		}
	}
	usesNext := false
	for _, id := range unfinished {
		dest := c.Default
		if o, ok := c.Overrides[id]; ok {
			dest = o
		}
		switch dest {
		case CarryBacklog:
		case CarryNext:
			usesNext = true
		case "":
			return nil, Fail("validation_failed", "Say what happens to unfinished work: carryover.default must be backlog or next", "carryover.default")
		default:
			return nil, Fail("validation_failed", "carryover must be backlog or next", "carryover")
		}
		out[id] = dest
	}
	if usesNext && c.NextSprintID == "" {
		return nil, Fail("validation_failed", "Name the planned sprint to carry work into", "carryover.nextSprintId")
	}
	if !usesNext && c.NextSprintID != "" {
		return nil, Fail("validation_failed", "nextSprintId was given but no work is carried to it", "carryover.nextSprintId")
	}
	return out, nil
}

// SortedIDs returns map keys in order, for stable output.
func SortedIDs(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- requests ----

type CreateSprint struct {
	OperationID string   `json:"operationId"`
	Name        string   `json:"name"`
	Goal        string   `json:"goal,omitempty"`
	StartDay    string   `json:"startDay"`
	EndDay      string   `json:"endDay"`
	Timezone    string   `json:"timezone,omitempty"` // empty means this machine's
	Capacity    Capacity `json:"capacity,omitempty"`
}

// UpdateSprint changes a planned sprint's name, goal, dates, zone and capacity; an active sprint's name, goal and
// capacity (its dates and commitment are fixed). A closed or canceled sprint cannot be changed. ClearCapacity names
// capacity measures to clear: humanPoints, agentRuns, reviews.
type UpdateSprint struct {
	OperationID      string   `json:"operationId"`
	ID               string   `json:"id"`
	ExpectedRevision int64    `json:"expectedRevision,string"`
	Name             *string  `json:"name,omitempty"`
	Goal             *string  `json:"goal,omitempty"`
	StartDay         *string  `json:"startDay,omitempty"`
	EndDay           *string  `json:"endDay,omitempty"`
	Timezone         *string  `json:"timezone,omitempty"`
	Capacity         Capacity `json:"capacity,omitempty"`
	ClearCapacity    []string `json:"clearCapacity,omitempty"`
}

type SprintRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	Reason           string `json:"reason,omitempty"`
}

type SprintScope struct {
	OperationID string   `json:"operationId"`
	SprintID    string   `json:"sprintId"`
	IssueIDs    []string `json:"issueIds"`
	Reason      string   `json:"reason,omitempty"`
}

type CloseSprint struct {
	OperationID      string    `json:"operationId"`
	ID               string    `json:"id"`
	ExpectedRevision int64     `json:"expectedRevision,string"`
	Note             string    `json:"note,omitempty"`
	Carryover        Carryover `json:"carryover,omitempty"`
}

type SprintQuery struct {
	State string `json:"state,omitempty"`
}

// SprintMember is a member as it stands now.
type SprintMember struct {
	SprintItem
	Title           string   `json:"title"`
	AddedAt         string   `json:"addedAt"`
	AddedAfterStart bool     `json:"addedAfterStart"`
	StatusAtAdd     string   `json:"statusAtAdd"`
	PointsAtAdd     *int     `json:"pointsAtAdd"`
	BlockedBy       []string `json:"blockedBy"`
	// Problems are what stop this issue being committed (human work without points, a container).
	Problems []Problem `json:"problems"`
}

type SprintSummary struct {
	Sprint
	Totals SprintTotals `json:"totals"`
}

type SprintDetail struct {
	Sprint
	Members   []SprintMember  `json:"members"`
	Totals    SprintTotals    `json:"totals"`
	Committed *SprintSnapshot `json:"committed"`
	// Changes since the sprint started: scope added or removed, estimates and executors changed.
	Changes []ScopeChange `json:"changes"`
}

type SprintEvent struct {
	ID      int64          `json:"id,string"`
	IssueID *string        `json:"issueId"`
	At      string         `json:"at"`
	ActorID string         `json:"actorId"`
	Kind    string         `json:"kind"`
	Detail  map[string]any `json:"detail"`
}

// AcceptedLater is work that was not done at close but was accepted afterwards.
type AcceptedLater struct {
	IssueID    string  `json:"issueId"`
	Identifier string  `json:"identifier"`
	AcceptedAt *string `json:"acceptedAt"`
}

type SprintReport struct {
	Sprint
	Committed *SprintSnapshot `json:"committed"`
	Closing   SprintClose     `json:"closing"`
	// AcceptedAfterClose is read live: it is the only part of a report that can grow after the close, and it
	// never changes what the close recorded. Unknown counts accepted work with no recorded review time.
	AcceptedAfterClose []AcceptedLater `json:"acceptedAfterClose"`
	AcceptedUnknown    int             `json:"acceptedUnknown"`
}
