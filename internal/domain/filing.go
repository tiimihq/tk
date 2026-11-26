package domain

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Filing work (B027): how an agent, or a person, adds an issue with provenance, and how a duplicate is
// folded into the issue it repeats. Pure rules; the service applies them.

const (
	MaxMergeReason = 500
	MaxSimilar     = 5
)

// File adds an issue and records where it came from. It is the agent-facing counterpart of Create.
type File struct {
	OperationID string `json:"operationId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Type        string `json:"type,omitempty"`
	Priority    string `json:"priority,omitempty"`
	// ParentID files the issue as a child. An agent may do this only under work it holds a claim on or created.
	ParentID       string   `json:"parentId,omitempty"`
	Acceptance     []string `json:"acceptance,omitempty"`
	Context        string   `json:"context,omitempty"`
	ValidationPlan string   `json:"validationPlan,omitempty"`
	// CustomFields sets custom field values by stable field ID, under the same rules as issues.update.
	CustomFields map[string]any `json:"customFields,omitempty"`
	// ProjectID and MilestoneID link the new issue to a project (and one of its open milestones).
	ProjectID   string `json:"projectId,omitempty"`
	MilestoneID string `json:"milestoneId,omitempty"`
	// SourceAttemptID names the run the filer was in when it found this work. It must be the filer's own.
	SourceAttemptID string `json:"sourceAttemptId,omitempty"`
	// TemplateID starts the issue from a template: whatever you leave empty is filled from it, and whatever
	// you write wins. The issue is independent of the template afterwards.
	TemplateID string `json:"templateId,omitempty"`
	// DedupeKey is the filer's own stable key for this finding. The same filer sending the same key
	// again gets the issue it already filed, even with a different operation ID.
	DedupeKey string `json:"dedupeKey,omitempty"`
}

// SimilarIssue is an existing issue that shares words with a title. It is a suggestion to look at, never a
// verdict: nothing is merged or refused because of it.
type SimilarIssue struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Type       string `json:"type"`
	// SharedWords are the meaningful title words both titles contain: the whole reason for the suggestion.
	SharedWords []string `json:"sharedWords"`
}

// Filed says what filing did. Outcome is "created" or "existing" (the dedupe key matched).
type Filed struct {
	Issue   Issue          `json:"issue"`
	Outcome string         `json:"outcome"`
	Similar []SimilarIssue `json:"similar"`
}

type MergeDuplicate struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"` // the duplicate
	IntoID           string `json:"intoId"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	Reason           string `json:"reason"`
}

type Merged struct {
	Duplicate Issue `json:"duplicate"`
	Into      Issue `json:"into"`
}

type MergeRecord struct {
	IntoID         string `json:"intoId"`
	IntoIdentifier string `json:"intoIdentifier"`
	ByID           string `json:"byId"`
	At             string `json:"at"`
	Reason         string `json:"reason"`
}

// Provenance says where an issue came from. FiledVia is empty for an issue made with the plain create command.
type Provenance struct {
	IssueID         string  `json:"issueId"`
	CreatorID       string  `json:"creatorId"`
	CreatorKind     string  `json:"creatorKind"`
	FiledVia        *string `json:"filedVia"`
	SourceAttemptID *string `json:"sourceAttemptId"`
	SourceIssueID   *string `json:"sourceIssueId"`
	SourceIssue     *string `json:"sourceIssue"` // identifier
	DedupeKey       *string `json:"dedupeKey"`
	// MergedInto is set when this issue was folded into another as a duplicate.
	MergedInto *MergeRecord `json:"mergedInto"`
	// Duplicates lists identifiers of issues that were merged into this one.
	Duplicates []string `json:"duplicates"`
	// Template is the template the issue was started from, when it was.
	Template *TemplateUse `json:"template"`
	// External is where an imported issue came from (B049): the source's record, never a live link.
	External *ExternalOrigin `json:"external"`
	// Decisions are the triage decisions on the issue (F09), oldest first: declined with a reason, deferred, brought back.
	Decisions []TriageDecision `json:"decisions"`
}

// Triage decisions (F09). Declining and deferring are a person's calls about incoming work; each is kept as a record.
const (
	DecisionDeclined   = "declined"
	DecisionDeferred   = "deferred"
	DecisionUndeferred = "undeferred"
	// MaxDecisionReason bounds the reason given for a decision.
	MaxDecisionReason = 2000
	// MaxDeferDays is how far ahead an issue can be deferred.
	MaxDeferDays = 366
)

type TriageDecision struct {
	Kind   string  `json:"kind"`
	Reason string  `json:"reason"`
	Until  *string `json:"until"` // the date a deferral ends (deferred only)
	// Timezone is the IANA zone Until is a day in (deferred only).
	Timezone *string `json:"timezone"`
	ByID     string  `json:"byId"`
	At       string  `json:"at"`
}

// Decline rejects a Triage or Draft issue with a reason: it is canceled, and the reason stays on record.
type Decline struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	Reason           string `json:"reason"`
}

// Defer takes a Triage issue out of the triage queue until a day (YYYY-MM-DD, after today and at most MaxDeferDays
// ahead) in a time zone (an IANA name; empty means this machine's). It returns to the queue at the start of that day
// there, the same moment for everyone. An empty Until brings a deferred issue back now.
type Defer struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	Until            string `json:"until"`
	Timezone         string `json:"timezone,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// MaxSplitChildren bounds how many children one split creates.
const MaxSplitChildren = 20

// Split breaks an issue into children (F09): each child is a new issue under it, in the same project and at the same
// priority, created as the caller's own (a person's start as drafts). The parent keeps its status; it becomes a
// container that is ready through its children. All children are created, or none.
type Split struct {
	OperationID      string       `json:"operationId"`
	ID               string       `json:"id"`
	ExpectedRevision int64        `json:"expectedRevision,string"`
	Children         []SplitChild `json:"children"`
}

type SplitChild struct {
	Title string `json:"title"`
	Type  string `json:"type,omitempty"` // default task
}

type SplitResult struct {
	Parent   Issue   `json:"parent"`
	Children []Issue `json:"children"`
}

// Problem is one thing wrong with a request, named by field so the caller can fix it without parsing prose.
type Problem struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ProblemsError reports every problem at once, not just the first.
func ProblemsError(problems []Problem) error {
	if len(problems) == 0 {
		return nil
	}
	first := problems[0]
	msg := first.Message
	if len(problems) > 1 {
		msg = fmt.Sprintf("%d problems; first: %s", len(problems), first.Message)
	}
	return FailWith("validation_failed", msg, first.Field, map[string]any{"problems": problems})
}

// ValidateFileFields checks what can be checked without the database, returning every problem.
func ValidateFileFields(in File) []Problem {
	var out []Problem
	bad := func(field, msg string) { out = append(out, Problem{Field: field, Code: "invalid", Message: msg}) }
	if strings.TrimSpace(in.Title) == "" || len(in.Title) > 500 {
		bad("title", "Title must contain 1–500 bytes")
	}
	if len(in.Description) > 100000 {
		bad("description", "Description exceeds 100000 bytes")
	}
	if in.Type != "" && !ValidType(in.Type) {
		bad("type", "Unknown issue type; one of "+strings.Join(IssueTypes, ", "))
	}
	if in.Priority != "" && !ValidPriority(in.Priority) {
		bad("priority", "Unknown priority; one of "+strings.Join(Priorities, ", "))
	}
	if len(in.Context) > MaxTextField {
		bad("context", fmt.Sprintf("context exceeds %d bytes", MaxTextField))
	}
	if len(in.ValidationPlan) > MaxTextField {
		bad("validationPlan", fmt.Sprintf("validationPlan exceeds %d bytes", MaxTextField))
	}
	if len(in.Acceptance) > MaxAcceptance {
		bad("acceptance", fmt.Sprintf("At most %d acceptance criteria", MaxAcceptance))
	}
	for _, a := range in.Acceptance {
		if t := strings.TrimSpace(a); t == "" || len(t) > MaxCriterionLen {
			bad("acceptance", fmt.Sprintf("Each acceptance criterion must contain 1–%d bytes", MaxCriterionLen))
			break
		}
	}
	if in.DedupeKey != "" && (len(in.DedupeKey) > MaxDedupeKey || hasControl(in.DedupeKey)) {
		bad("dedupeKey", fmt.Sprintf("dedupeKey is at most %d characters, with no control characters", MaxDedupeKey))
	}
	return out
}

var stopwords = map[string]bool{"the": true, "and": true, "for": true, "with": true, "that": true, "this": true, "from": true, "into": true, "when": true, "not": true,
	"are": true, "was": true, "can": true, "has": true, "have": true, "but": true, "all": true, "any": true, "its": true, "our": true, "you": true, "should": true, "does": true, "doesn": true}

// TitleWords returns a title's meaningful words: lower-case letters and digits, at least three characters,
// not an everyday word, each once, in order of first appearance.
func TitleWords(title string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) < 3 || stopwords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

// SimilarWords decides whether two titles are similar enough to suggest, returning the words they share.
// The rule is deliberately plain so it can be explained: they must share at least two meaningful words and
// at least half of the shorter title's meaningful words; a title with fewer than two such words is similar
// only to an identical set.
func SimilarWords(a, b []string) []string {
	set := map[string]bool{}
	for _, w := range b {
		set[w] = true
	}
	var shared []string
	for _, w := range a {
		if set[w] {
			shared = append(shared, w)
		}
	}
	short := len(a)
	if len(b) < short {
		short = len(b)
	}
	switch {
	case short == 0:
		return nil
	case short < 2:
		if len(a) == len(b) && len(shared) == len(a) {
			sort.Strings(shared)
			return shared
		}
		return nil
	case len(shared) >= 2 && 2*len(shared) >= short:
		return shared
	}
	return nil
}
