package domain

import (
	"fmt"
	"sort"
	"strings"
)

// This file is pure domain logic: no database, no clock, no transport. The same functions
// must give the same answers in the desktop app, the CLI, agent tools and, later, a hosted
// service (ADR 0002), so nothing here may depend on where the data is stored.

// Issue types. Any executable type can be assigned to a human or an agent; there is no
// separate "AI task" type.
const (
	TypeEpic  = "epic"
	TypeStory = "story"
	TypeTask  = "task"
	TypeBug   = "bug"
	TypeSpike = "spike"
)

var IssueTypes = []string{TypeEpic, TypeStory, TypeTask, TypeBug, TypeSpike}

// Priorities. Unprioritized means "not assessed", never "least valuable".
const (
	PriorityUrgent        = "urgent"
	PriorityHigh          = "high"
	PriorityMedium        = "medium"
	PriorityLow           = "low"
	PriorityUnprioritized = "unprioritized"
)

var Priorities = []string{PriorityUrgent, PriorityHigh, PriorityMedium, PriorityLow, PriorityUnprioritized}

// PriorityOrder sorts urgent first and unprioritized last.
func PriorityOrder(p string) int {
	for i, v := range Priorities {
		if v == p {
			return i
		}
	}
	return len(Priorities)
}

// Workflow status categories. Done and Canceled are terminal for scheduling purposes.
const (
	StatusDraft      = "draft"
	StatusTriage     = "triage"
	StatusReady      = "ready"
	StatusInProgress = "in_progress"
	StatusInReview   = "in_review"
	StatusDone       = "done"
	StatusCanceled   = "canceled"
)

func Terminal(status string) bool { return status == StatusDone || status == StatusCanceled }

const (
	WorkCoding = "coding"
	WorkOther  = "other"
)

// ExecutionPolicies are the execution policies this build supports. Success of an
// execution never means acceptance (a person reviews), so every supported policy is
// review-gated. Teammates/execution profiles (B023) extend this registry.
var ExecutionPolicies = map[string]string{
	"review-gated": "The agent works and submits evidence; a person accepts or returns the work",
}

func in(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func ValidType(v string) bool     { return in(IssueTypes, v) }
func ValidPriority(v string) bool { return in(Priorities, v) }

const (
	MinPoints       = 1
	MaxPoints       = 100
	MaxAcceptance   = 50
	MaxCriterionLen = 500
	MaxTextField    = 20000
	MaxRefField     = 500
)

// ---- hierarchy ----

// MaxAncestors bounds the initial hierarchy to Epic → work item → child (three levels).
const MaxAncestors = 2

// ValidateHierarchy checks placing an issue under a parent. parentAncestors is how many
// ancestors the parent has; subtreeHeight is how many levels sit below the moved issue
// (0 for a leaf). Cycles and cross-workspace parents are the caller's concern because they
// need identities; this function only knows shapes.
func ValidateHierarchy(childType, parentType string, parentAncestors, subtreeHeight int) error {
	if childType == TypeEpic {
		return Fail("validation_failed", "An epic is a top-level issue and cannot have a parent", "parentId")
	}
	if parentAncestors+1+subtreeHeight > MaxAncestors {
		return Fail("validation_failed", fmt.Sprintf("Hierarchy is limited to %d levels (epic → work item → child)", MaxAncestors+1), "parentId")
	}
	_ = parentType // any type may contain children; an epic is the usual parent
	return nil
}

// ---- readiness ----

// Requirement is one unmet condition, named by a stable field ID so a caller (a person's UI
// or an agent) can fix it without parsing prose.
type Requirement struct {
	Field   string `json:"field"`
	Code    string `json:"code"` // required | invalid | not_executable
	Message string `json:"message"`
	// Rule is the id of the workspace rule that asks for this, when one does (built-in requirements have none).
	Rule       string `json:"rule,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

// ReadinessFacts are the things readiness needs that are not on the issue itself.
type ReadinessFacts struct {
	ExecutorKind string   // "human", "agent" or "" when unassigned
	OwnerKind    string   // kind of the accountable owner, "" when unset
	HasChildren  bool     // a container is ready through its children, not executed itself
	OpenBlockers []string // identifiers of unresolved blocking issues
	// ExecutorPolicies are the execution policies the executor's profile supports. nil means the
	// executor has no profile, so no restriction beyond the global registry applies.
	ExecutorPolicies []string
	// CustomFields are the workspace's custom field definitions (B028); required ones are part of readiness.
	CustomFields []FieldDef
	// Rules are the workspace's active readiness rules (B028): extra requirements for executable work.
	Rules []Rule
}

type Readiness struct {
	// Ready is true when every requirement for entering Ready is met.
	Ready   bool          `json:"ready"`
	Missing []Requirement `json:"missing"`
	// Blocked is information, not a failure: blockers do not prevent Ready but exclude the
	// issue from automatic claiming (B012).
	Blocked   bool     `json:"blocked"`
	BlockedBy []string `json:"blockedBy"`
	// Executable is false for containers; they carry no executor requirements.
	Executable bool `json:"executable"`
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// EvaluateReady applies the conditional requirements for moving an issue into Ready (and,
// later, into sprint commitment). Estimation depends on the *executor*, never on the owner:
// a person accountable for agent work is not asked for story points.
func EvaluateReady(i Issue, f ReadinessFacts) Readiness {
	r := Readiness{Missing: []Requirement{}, BlockedBy: append([]string{}, f.OpenBlockers...)}
	sort.Strings(r.BlockedBy)
	r.Blocked = len(f.OpenBlockers) > 0
	need := func(field, msg, hint string) {
		r.Missing = append(r.Missing, Requirement{Field: field, Code: "required", Message: msg, Suggestion: hint})
	}
	container := i.Type == TypeEpic || f.HasChildren
	r.Executable = !container

	if blank(i.Description) {
		need("description", "Describe the outcome this work should achieve", "Set description to the problem and the intended result")
	}
	if i.Priority == "" || i.Priority == PriorityUnprioritized {
		need("priority", "Choose a priority; unprioritized work cannot be Ready", "Set priority to urgent, high, medium or low")
	}
	if i.OwnerID == nil {
		need("ownerId", "Name the person accountable for this work", "Set ownerId to a person (human actor)")
	} else if f.OwnerKind != "human" {
		r.Missing = append(r.Missing, Requirement{Field: "ownerId", Code: "invalid", Message: "The accountable owner must be a person", Suggestion: "Set ownerId to a human actor"})
	}
	if len(i.Acceptance) == 0 {
		need("acceptance", "List at least one acceptance criterion", "Set acceptance to a list of checkable statements")
	}
	r.Missing = append(r.Missing, CustomRequirements(f.CustomFields, i, f.ExecutorKind)...)
	if container {
		return finish(r)
	}

	switch {
	case i.ExecutorID == nil:
		need("executorId", "Choose who will execute this work, a person or an agent; the requirements depend on it", "Set executorId")
	case f.ExecutorKind == "human":
		if i.StoryPoints == nil {
			need("storyPoints", "A person will execute this work, so it needs a story point estimate", fmt.Sprintf("Set storyPoints to %d–%d", MinPoints, MaxPoints))
		}
	case f.ExecutorKind == "agent":
		if blank(i.Context) {
			need("context", "An agent needs a task-specific context package", "Set context to what the agent must know: links, constraints, prior decisions")
		}
		if blank(i.ValidationPlan) {
			need("validationPlan", "An agent needs a validation plan: checks to run or human verification steps", "Set validationPlan")
		}
		if i.ExecutionPolicy == "" {
			need("executionPolicy", "An agent needs a supported execution policy", "Set executionPolicy to one of: "+strings.Join(policyNames(), ", "))
		} else if _, ok := ExecutionPolicies[i.ExecutionPolicy]; !ok {
			r.Missing = append(r.Missing, Requirement{Field: "executionPolicy", Code: "invalid", Message: "Execution policy " + i.ExecutionPolicy + " is not supported", Suggestion: "Use one of: " + strings.Join(policyNames(), ", ")})
		} else if f.ExecutorPolicies != nil && !in(f.ExecutorPolicies, i.ExecutionPolicy) {
			r.Missing = append(r.Missing, Requirement{Field: "executionPolicy", Code: "invalid", Message: "The assigned agent's execution profile does not support the policy " + i.ExecutionPolicy,
				Suggestion: "Use one of: " + strings.Join(f.ExecutorPolicies, ", ") + ", or change the agent's profile"})
		}
		if i.WorkKind == WorkCoding {
			if blank(i.Repository) {
				need("repository", "Coding work needs the repository it changes", "Set repository")
			}
			if blank(i.BaseRef) {
				need("baseRef", "Coding work needs the base revision to start from", "Set baseRef to a branch, tag or commit")
			}
		}
	}
	// Workspace rules only ever add to what is above, and apply to executable work.
	r.Missing = append(r.Missing, RuleRequirements(f.Rules, f.CustomFields, i, f.ExecutorKind, r.Missing)...)
	return finish(r)
}

func finish(r Readiness) Readiness {
	r.Ready = len(r.Missing) == 0
	return r
}

func policyNames() []string {
	names := make([]string, 0, len(ExecutionPolicies))
	for k := range ExecutionPolicies {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// Summary is a one-line rendering of what is missing, for error messages and terminals.
func (r Readiness) Summary() string {
	parts := make([]string, 0, len(r.Missing))
	for _, m := range r.Missing {
		parts = append(parts, m.Field+": "+m.Message)
	}
	return strings.Join(parts, "; ")
}

// ---- transitions ----

// TransitionAllowed decides whether a status change can be requested through the generic
// transition command today. in_progress needs a claim (B012) and in_review/done need
// evidence and a review decision (B030); they are deliberately not reachable here, so a
// plain status change can never fake an execution or an acceptance.
func TransitionAllowed(from, to, actorKind string) error {
	if from == to {
		return Fail("validation_failed", "Issue is already "+to, "to")
	}
	switch to {
	case StatusInProgress:
		return Fail("capability_unavailable", "Work starts by claiming it; claims are not available yet", "to")
	case StatusInReview, StatusDone:
		return Fail("capability_unavailable", "Review and acceptance work through submitted evidence; that is not available yet", "to")
	case StatusDraft, StatusTriage, StatusReady, StatusCanceled:
	default:
		return Fail("validation_failed", "Unknown status "+to, "to")
	}
	if actorKind == "agent" {
		// Interim, until scoped agent permissions exist (B024): agents may triage and request
		// Ready (which still has to pass readiness) but may not cancel or reopen finished work.
		okFrom := from == StatusDraft || from == StatusTriage || from == StatusReady
		okTo := to == StatusDraft || to == StatusTriage || to == StatusReady
		if !okFrom || !okTo {
			return Fail("permission_denied", "An agent may move work between draft, triage and ready only", "to")
		}
	}
	return nil
}
