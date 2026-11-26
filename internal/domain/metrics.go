package domain

import (
	"sort"
	"strings"
	"time"
)

// Metrics (B040). Every figure here is computed from recorded events (acceptances, returns, reopenings, attempts,
// usage, forecasts, sprint closes), never from a counter kept on the side, and every figure can be listed as the
// records it was computed from. The same definitions serve the analytics screen, CSV, agents and the CLI, so they
// cannot disagree. docs/tiimi-metrics.md is the written form of this file.
//
// Rules that run through all of it:
//   - A figure always carries what it does not cover (a denominator, an excluded count, a coverage note).
//   - Counts and ratios are numbers and numbers: a ratio is {num, den}, never a rounded percentage.
//   - Human story points are never added to, or converted into, agent work, tokens or money.
//   - Process success (an attempt ended well) is a different fact from acceptance (a person accepted the work).
//   - Nothing is ranked: no leaderboard of people, agents or models, and no productivity claim.

const (
	MetricsVersion       = 1
	MaxMetricsWindowDays = 366
	// MaxMetricsIssues bounds the work a query examines. A window with more is refused, never cut short.
	MaxMetricsIssues     = 5000
	MaxMetricRecords     = 200
	DefaultMetricRecords = 50
	// MinSpreadSamples is how many measurements a distribution needs before percentiles are shown.
	MinSpreadSamples = 5
)

// Names of the record lists a figure can be drilled into.
const (
	MetricAccepted        = "accepted"
	MetricCycleTime       = "cycle_time"
	MetricReviewResponse  = "review_response"
	MetricReturned        = "returned"
	MetricReopenedSince   = "reopened_since"
	MetricReviewPending   = "review_pending"
	MetricAgentAttempts   = "agent_attempts"
	MetricCanceled        = "canceled"
	MetricClosedNoReview  = "closed_without_review"
	MetricCostPerAccepted = "cost_per_accepted"
	MetricForecast        = "forecast"
)

var MetricNames = []string{MetricAccepted, MetricCycleTime, MetricReviewResponse, MetricReturned, MetricReopenedSince, MetricReviewPending,
	MetricAgentAttempts, MetricCanceled, MetricClosedNoReview, MetricCostPerAccepted, MetricForecast}

func ValidMetric(name string) bool { return in(MetricNames, name) }

// MetricsQuery selects what a report covers. The window is [From, To): From included, To excluded.
type MetricsQuery struct {
	From string `json:"from"`
	To   string `json:"to"`
	// ProjectID, Type and Executor narrow the work looked at. Executor is "human" or "agent": who did the work that was
	// reviewed, not who the issue is assigned to now.
	ProjectID string `json:"projectId,omitempty"`
	Type      string `json:"type,omitempty"`
	Executor  string `json:"executor,omitempty"`
}

// MetricsRecordsQuery pages through the records behind one figure.
type MetricsRecordsQuery struct {
	MetricsQuery
	Metric string `json:"metric"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

// Window is a validated query in milliseconds.
type Window struct{ FromMS, ToMS int64 }

// Normalize validates a query and returns its window. Every fault is reported together.
func (q MetricsQuery) Normalize() (Window, error) {
	var w Window
	var problems []Problem
	bad := func(field, msg string) {
		problems = append(problems, Problem{Field: field, Code: "invalid", Message: msg})
	}
	from, ferr := time.Parse(time.RFC3339, strings.TrimSpace(q.From))
	to, terr := time.Parse(time.RFC3339, strings.TrimSpace(q.To))
	if ferr != nil {
		bad("from", "from must be a time like 2026-11-01T00:00:00Z")
	}
	if terr != nil {
		bad("to", "to must be a time like 2026-12-01T00:00:00Z")
	}
	if ferr == nil && terr == nil {
		switch {
		case !to.After(from):
			bad("to", "to must be after from; the window includes from and excludes to")
		case to.Sub(from) > MaxMetricsWindowDays*24*time.Hour:
			bad("to", "A report covers at most 366 days; choose a shorter window")
		}
	}
	if q.Type != "" && !ValidType(q.Type) {
		bad("type", "Unknown issue type; one of "+strings.Join(IssueTypes, ", "))
	}
	if q.Executor != "" && q.Executor != "human" && q.Executor != "agent" {
		bad("executor", "executor is human or agent")
	}
	if len(problems) > 0 {
		return w, ProblemsError(problems)
	}
	return Window{FromMS: from.UnixMilli(), ToMS: to.UnixMilli()}, nil
}

// Normalize checks the paging of a records query as well.
func (q MetricsRecordsQuery) Normalize() (Window, int, int, error) {
	w, err := q.MetricsQuery.Normalize()
	if err != nil {
		return w, 0, 0, err
	}
	if !ValidMetric(q.Metric) {
		return w, 0, 0, Fail("validation_failed", "Unknown metric; one of "+strings.Join(MetricNames, ", "), "metric")
	}
	limit := q.Limit
	if limit == 0 {
		limit = DefaultMetricRecords
	}
	if limit < 1 || limit > MaxMetricRecords || q.Offset < 0 {
		return w, 0, 0, Fail("validation_failed", "limit is 1–200 and offset is not negative", "limit")
	}
	return w, limit, q.Offset, nil
}

// Ratio is a count out of a total. Neither is rounded or turned into a percentage here; Den is 0 when there is
// nothing to divide by, and then there is no rate.
type Ratio struct {
	Num int `json:"num"`
	Den int `json:"den"`
}

// Spread describes a set of durations in milliseconds. Percentiles appear only when there are enough measurements
// to mean something; with fewer, N, Min and Max are what can honestly be said.
type Spread struct {
	N      int    `json:"n"`
	Enough bool   `json:"enough"`
	Min    *int64 `json:"min"`
	Max    *int64 `json:"max"`
	P25    *int64 `json:"p25"`
	Median *int64 `json:"median"`
	P75    *int64 `json:"p75"`
	P90    *int64 `json:"p90"`
}

// SpreadOf summarizes durations. Percentiles are nearest-rank, so each one is a duration that was observed.
func SpreadOf(values []int64) Spread {
	sp := Spread{N: len(values)}
	if len(values) == 0 {
		return sp
	}
	v := append([]int64(nil), values...)
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	lo, hi := v[0], v[len(v)-1]
	sp.Min, sp.Max = &lo, &hi
	if len(v) < MinSpreadSamples {
		return sp
	}
	at := func(num, den int) *int64 {
		rank := (num*len(v) + den - 1) / den // ceil(p*n)
		if rank < 1 {
			rank = 1
		}
		x := v[rank-1]
		return &x
	}
	sp.Enough = true
	sp.P25, sp.Median, sp.P75, sp.P90 = at(25, 100), at(50, 100), at(75, 100), at(90, 100)
	return sp
}

type MetricsWindow struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DeliveryPanel counts accepted work. A person accepting it is the only thing that counts: work imported as done
// has no acceptance and is shown separately.
type DeliveryPanel struct {
	// Accepted is distinct issues with an acceptance in the window (an issue accepted twice counts once).
	Accepted   int            `json:"accepted"`
	ByType     map[string]int `json:"byType"`
	ByExecutor map[string]int `json:"byExecutor"`
	// ReopenedSince of those were reopened after being accepted; StillAccepted = Accepted - ReopenedSince.
	ReopenedSince int `json:"reopenedSince"`
	StillAccepted int `json:"stillAccepted"`
	// Canceled issues moved to canceled in the window, merged duplicates included (Merged says how many were duplicates).
	// None of them is throughput.
	Canceled int `json:"canceled"`
	Merged   int `json:"merged"`
	// ClosedWithoutReview moved to done in the window with no acceptance on record (for example imported as done).
	ClosedWithoutReview int `json:"closedWithoutReview"`
}

// CyclePanel is first work start to acceptance, in wall-clock time (waiting included).
type CyclePanel struct {
	Spread Spread `json:"spread"`
	// Unmeasured accepted issues had no attempt start, or an acceptance recorded before it.
	Unmeasured int `json:"unmeasured"`
}

// ReviewPanel is the wait for, and the outcome of, review.
type ReviewPanel struct {
	// Delay is submission to the first review response, for responses made in the window. It is waiting time, not
	// the reviewer's effort.
	Delay Spread `json:"delay"`
	// Accepted, Returned and Withdrawn are the responses recorded in the window; Withdrawn is the worker's, not a review.
	Accepted  int `json:"accepted"`
	Returned  int `json:"returned"`
	Withdrawn int `json:"withdrawn"`
	// ReturnRate is Returned out of Accepted+Returned responses.
	ReturnRate Ratio `json:"returnRate"`
	// ReopenRate is the issues accepted in the window that were reopened since, out of the issues accepted in it.
	ReopenRate Ratio `json:"reopenRate"`
	// Pending is waiting for a review right now, whatever the window; PendingAge is how long they have waited.
	Pending    int    `json:"pending"`
	PendingAge Spread `json:"pendingAge"`
	AsOf       string `json:"asOf"`
}

// AgentPanel separates how an agent's runs ended from what a person made of its work.
type AgentPanel struct {
	// Attempts ended in the window by an agent, by how they ended. Succeeded means the run finished, not that the work is good.
	Attempts map[string]int `json:"attempts"`
	Total    int            `json:"total"`
	// HumanAttempts ended in the window by a person are not part of this panel.
	HumanAttempts int `json:"humanAttempts"`
	// Reviewed is what people decided, in the window, about work an agent submitted.
	ReviewedAccepted int `json:"reviewedAccepted"`
	ReviewedReturned int `json:"reviewedReturned"`
}

// SprintCommitment is one closed sprint, read from its recorded commitment and close. Human points and agent work
// are separate columns and are never added.
type SprintCommitment struct {
	SprintID             string `json:"sprintId"`
	Name                 string `json:"name"`
	ClosedAt             string `json:"closedAt"`
	CommittedHumanPoints int    `json:"committedHumanPoints"`
	CompletedHumanPoints int    `json:"completedHumanPoints"`
	CommittedHumanIssues int    `json:"committedHumanIssues"`
	CompletedHumanIssues int    `json:"completedHumanIssues"`
	HumanUnpointed       int    `json:"humanUnpointed"`
	CommittedAgentIssues int    `json:"committedAgentIssues"`
	CompletedAgentIssues int    `json:"completedAgentIssues"`
	// Scope churn after the start, kept apart from the commitment.
	Added           int `json:"added"`
	Removed         int `json:"removed"`
	EstimateChanges int `json:"estimateChanges"`
	Reassigned      int `json:"reassigned"`
}

// CommitmentPanel lists sprints closed in the window. It does not follow the project, type or executor filters.
type CommitmentPanel struct {
	Sprints []SprintCommitment `json:"sprints"`
	Notes   []string           `json:"notes"`
}

// UsagePanel is usage incurred inside the window, whichever issue it belongs to or when that issue was accepted.
type UsagePanel struct {
	Cost CostSummary `json:"cost"`
	// Unattributed is usage in the window that is charged to no issue. It is in no project or type, so it is counted
	// only when no filter is set.
	Unattributed int  `json:"unattributed"`
	Filtered     bool `json:"filtered"`
}

// CostPerAcceptedPanel is the whole recorded cost, at any time, of the issues accepted in the window. It is not the
// cost incurred in the window; both figures exist and say which they are.
type CostPerAcceptedPanel struct {
	Issues int `json:"issues"`
	// Complete issues were fully priced; Partial and Unpriced have usage that could not all be priced; NoUsage has none recorded.
	Complete int `json:"complete"`
	Partial  int `json:"partial"`
	Unpriced int `json:"unpriced"`
	NoUsage  int `json:"noUsage"`
	// CompleteTotal and Average cover only the fully priced issues. FloorTotal adds what the partial ones could be priced
	// for, and is at least the cost, never the whole of it.
	CompleteTotal *string `json:"completeTotal"`
	Average       *string `json:"average"`
	FloorTotal    *string `json:"floorTotal"`
	Currency      string  `json:"currency"`
	Basis         string  `json:"basis"`
}

// ForecastAccuracy says where observed use stands against each accepted issue's forecast.
type ForecastAccuracy struct {
	Within     int `json:"within"`
	OverLikely int `json:"overLikely"`
	OverHigh   int `json:"overHigh"`
	// Unknown forecasts state no token figure; None have no forecast at all.
	Unknown int `json:"unknown"`
	None    int `json:"none"`
	// IncompleteObserved of the compared ones had usage that did not report every category, so "within" is not promised.
	IncompleteObserved int `json:"incompleteObserved"`
}

// ForecastPanel compares the original plan (the first forecast) and the current one with recorded token use.
type ForecastPanel struct {
	Accepted int              `json:"accepted"`
	Baseline ForecastAccuracy `json:"baseline"`
	Current  ForecastAccuracy `json:"current"`
}

// MetricsReport is every panel for one window and filter.
type MetricsReport struct {
	Version     int                  `json:"version"`
	Window      MetricsWindow        `json:"window"`
	Filters     MetricsQuery         `json:"filters"`
	GeneratedAt string               `json:"generatedAt"`
	Delivery    DeliveryPanel        `json:"delivery"`
	Cycle       CyclePanel           `json:"cycle"`
	Review      ReviewPanel          `json:"review"`
	Agents      AgentPanel           `json:"agents"`
	Commitment  CommitmentPanel      `json:"commitment"`
	Usage       UsagePanel           `json:"usage"`
	CostPerAcc  CostPerAcceptedPanel `json:"costPerAccepted"`
	Forecast    ForecastPanel        `json:"forecast"`
	// Empty is true when nothing at all happened in the window; a screen shows an empty state, not a chart of zeros.
	Empty bool     `json:"empty"`
	Notes []string `json:"notes"`
}

// MetricRecord is one thing a figure was computed from.
type MetricRecord struct {
	Metric       string  `json:"metric"`
	IssueID      string  `json:"issueId"`
	Identifier   string  `json:"identifier"`
	Title        string  `json:"title"`
	At           string  `json:"at"`
	SubmissionID string  `json:"submissionId,omitempty"`
	AttemptID    string  `json:"attemptId,omitempty"`
	Label        string  `json:"label,omitempty"`
	DurationMS   *int64  `json:"durationMs,omitempty"`
	Amount       *string `json:"amount,omitempty"`
	Note         string  `json:"note,omitempty"`
}

type MetricRecords struct {
	Metric  string         `json:"metric"`
	Total   int            `json:"total"`
	Offset  int            `json:"offset"`
	Limit   int            `json:"limit"`
	Records []MetricRecord `json:"records"`
}

// MetricDefinition is what one figure counts, out of what, and how the awkward cases are treated.
type MetricDefinition struct {
	ID          string `json:"id"`
	Panel       string `json:"panel"`
	Name        string `json:"name"`
	Counts      string `json:"counts"`
	Denominator string `json:"denominator"`
	Treatment   string `json:"treatment"`
	// Records is the metric name to drill into; empty when the figure is a total with no per-issue list.
	Records string `json:"records,omitempty"`
}

// MetricDefinitions are the definitions behind MetricsReport, in reading order.
func MetricDefinitions() []MetricDefinition {
	return []MetricDefinition{
		{"delivery.accepted", "delivery", "Accepted throughput", "Distinct issues with an acceptance by a person in the window.", "None; shown with the split by type and by who did the work.",
			"An issue accepted twice in the window counts once. Reopenings are shown beside it. Imported-as-done work, canceled work and merged duplicates are not throughput.", MetricAccepted},
		{"delivery.reopened_since", "delivery", "Reopened since", "Issues accepted in the window whose latest acceptance in it was later reopened.", "Issues accepted in the window.", "An issue reopened and not yet accepted again is still counted as accepted in the window, and as reopened. One reopened and accepted again inside the window counts as accepted, not reopened; each acceptance is still a review response.", MetricReopenedSince},
		{"delivery.canceled", "delivery", "Canceled", "Issues that moved to canceled in the window, merged duplicates included.", "None.", "Never throughput. Merged says how many were duplicates folded into another issue.", MetricCanceled},
		{"delivery.closed_without_review", "delivery", "Closed without review", "Issues that moved to done in the window with no acceptance on record, for example imported as done.", "None.", "Shown so that done and accepted are not confused. Not throughput.", MetricClosedNoReview},
		{"cycle.time", "cycle", "Cycle time", "Time from an issue's first attempt starting to its acceptance in the window.", "Accepted issues with a recorded start.", "Wall-clock time, waiting and review included. A reopened issue is measured to its latest acceptance in the window and flagged. Percentiles appear with at least 5 measurements.", MetricCycleTime},
		{"review.delay", "review", "Review delay", "Time from a submission to the first review response (acceptance or return) made in the window.", "Responses made in the window.", "Waiting time, not reviewer effort. A worker's withdrawal is not a response and is counted apart.", MetricReviewResponse},
		{"review.return_rate", "review", "Returned for changes", "Responses in the window that returned the work.", "Accepted and returned responses in the window.", "A ratio of two counts. Self-review is still a review.", MetricReturned},
		{"review.reopen_rate", "review", "Reopen rate", "Issues accepted in the window that were reopened since.", "Issues accepted in the window.", "A cohort, so it can rise after the window closes.", MetricReopenedSince},
		{"review.pending", "review", "Waiting for review now", "Submissions awaiting a decision at the moment of the report.", "None.", "Not limited to the window, since a past queue is not recorded. Filters still apply.", MetricReviewPending},
		{"agents.attempts", "agents", "Agent attempts", "Attempts by an agent that ended in the window, by how they ended.", "None.", "Succeeded means the run finished. It is not task quality; acceptance is the quality signal and is counted separately.", MetricAgentAttempts},
		{"agents.reviewed", "agents", "Agent work reviewed", "Accepted and returned responses in the window about work an agent submitted.", "Responses about agent work in the window.", "Separate from attempts: a run can succeed and its work be returned.", MetricReviewResponse},
		{"commitment.sprints", "commitment", "Human commitment", "For sprints closed in the window: human points committed, completed, and the scope changes after the start.", "None.", "Read from each sprint's recorded commitment and close. Human points are never combined with agent work, tokens or money. Not narrowed by project, type or executor.", ""},
		{"usage.incurred", "usage", "Usage incurred in the window", "Tokens and estimated list-price cost of usage events that occurred in the window.", "None.", "Counts usage whatever issue it belongs to. Unattributed usage is counted apart. An estimate at API list prices, not an invoice.", ""},
		{"cost.per_accepted", "costPerAccepted", "Cost of accepted work", "The whole recorded cost, at any time, of issues accepted in the window.", "Issues accepted in the window.", "Failed and reworked attempts are included. The average covers fully priced issues only; partial and unpriced issues are counted and shown, never averaged in. Different from usage incurred in the window.", MetricCostPerAccepted},
		{"forecast.accuracy", "forecast", "Forecast against recorded use", "Where recorded token use stands against the original and the current forecast, for issues accepted in the window.", "Issues accepted in the window.", "Tokens only. Story points are never converted. Unknown and missing forecasts are counted, and incomplete usage is flagged.", MetricForecast},
	}
}
