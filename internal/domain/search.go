package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Search (B016): one query for the issue list, saved views, the CLI and agents.

const (
	MaxSearchLimit  = 100
	MaxSearchOffset = 100000
	MaxSearchText   = 500
	// MaxCounted bounds the total a search counts; beyond it the total is reported as "at least".
	MaxCounted   = 10000
	MaxViews     = 100
	MaxViewName  = 80
	Me           = "me"
	ReasonID     = "identifier"
	ReasonText   = "text"
	ReasonFilter = "filter"
)

var SearchStatuses = []string{StatusDraft, StatusTriage, StatusReady, StatusInProgress, StatusInReview, StatusDone, StatusCanceled}

// Segment is a piece of matched text; Hit marks the words that matched. Text is plain text, never markup.
type Segment struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit,omitempty"`
}

// Match says why an issue is in the results: its identifier or alias was asked for, its title or context contains
// the words (with the words marked), or only the filters chose it.
type Match struct {
	IssueID string    `json:"issueId"`
	Reason  string    `json:"reason"`
	Fields  []string  `json:"fields"`
	Title   []Segment `json:"title,omitempty"`
	Snippet []Segment `json:"snippet,omitempty"`
}

// IndexStatus says whether text search covers every issue as it is now.
type IndexStatus struct {
	Issues   int `json:"issues"`
	Indexed  int `json:"indexed"`
	Missing  int `json:"missing"`
	Orphaned int `json:"orphaned"`
	Outdated int `json:"outdated"`
	// Current is true when every issue is indexed with its current title and context, and nothing else is.
	Current   bool   `json:"current"`
	CheckedAt string `json:"checkedAt"`
}

// ValidateQuery checks a query's filters and bounds. Every fault is reported together.
func ValidateQuery(q Query) error {
	var problems []Problem
	bad := func(field, msg string) {
		problems = append(problems, Problem{Field: field, Code: "invalid", Message: msg})
	}
	if q.Limit < 0 || q.Limit > MaxSearchLimit {
		bad("limit", fmt.Sprintf("limit is 1–%d", MaxSearchLimit))
	}
	if q.Offset < 0 || q.Offset > MaxSearchOffset {
		bad("offset", fmt.Sprintf("offset is 0–%d", MaxSearchOffset))
	}
	if len(q.Text) > MaxSearchText || !utf8.ValidString(q.Text) {
		bad("text", fmt.Sprintf("Search text is at most %d bytes of text", MaxSearchText))
	}
	if q.Status != "" && !in(SearchStatuses, q.Status) {
		bad("status", "Unknown status; one of "+strings.Join(SearchStatuses, ", "))
	}
	if q.Status != "" && q.Open && Terminal(q.Status) {
		bad("open", "open leaves out "+q.Status+" work, so nothing could match")
	}
	if q.Type != "" && !ValidType(q.Type) {
		bad("type", "Unknown issue type; one of "+strings.Join(IssueTypes, ", "))
	}
	if q.Priority != "" && !ValidPriority(q.Priority) {
		bad("priority", "Unknown priority; one of "+strings.Join(Priorities, ", "))
	}
	if q.Sort != "" && q.Sort != "created" && q.Sort != "rank" {
		bad("sort", "sort is created or rank")
	}
	switch q.Deferred {
	case "", "hide", "only":
	default:
		bad("deferred", "deferred is hide or only")
	}
	switch q.ExecutorKind {
	case "", "human", "agent", "none":
	default:
		bad("executorKind", "executorKind is human, agent or none")
	}
	if q.ExecutorKind == "none" && q.ExecutorID != "" {
		bad("executorKind", "executorKind none means no executor, so it cannot be combined with executorId")
	}
	for f, v := range map[string]string{"ownerId": q.OwnerID, "executorId": q.ExecutorID, "reviewerId": q.ReviewerID} {
		if len(v) > 64 {
			bad(f, f+" is a teammate id or me")
		}
	}
	return ProblemsError(problems)
}

// SavedView is a named query a person saved, for everyone in the workspace to use. A view keeps the query, not
// results, so it always shows the work as it is now; "me" in it means whoever opens it.
type SavedView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Query     Query  `json:"query"`
	CreatedBy string `json:"createdBy"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	Revision  int64  `json:"revision,string"`
}

type CreateView struct {
	OperationID string `json:"operationId"`
	Name        string `json:"name"`
	Query       Query  `json:"query"`
}

type UpdateView struct {
	OperationID      string  `json:"operationId"`
	ID               string  `json:"id"`
	ExpectedRevision int64   `json:"expectedRevision,string"`
	Name             *string `json:"name,omitempty"`
	Query            *Query  `json:"query,omitempty"`
}

type ViewRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
}

func ValidViewName(s string) (string, error) { return cleanLine("name", s, MaxViewName, true) }

// ViewQuery is what a view stores: the filters and text, never a page position.
func ViewQuery(q Query) Query {
	q.Limit, q.Offset = 0, 0
	q.Text = strings.TrimSpace(q.Text)
	return q
}
