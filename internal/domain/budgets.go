package domain

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
)

// Budget warnings (B039). A policy names what it governs, over what window, with a limit and a
// warning threshold. It only warns. Tiimi observes usage after it has happened, delayed by how
// quickly it is collected, and has no way to stop a run, so a policy never claims otherwise.

const (
	BudgetScopeIssue     = "issue"
	BudgetScopeAgent     = "agent"
	BudgetScopeWorkspace = "workspace"

	MetricTokens        = "tokens"
	MetricEstimatedCost = "estimated_cost"

	WindowLifetime = "lifetime"
	WindowDay      = "day"
	WindowWeek     = "week"
	WindowMonth    = "month"

	LevelOK          = "ok"          // measured and complete, below the warning threshold
	LevelUnverified  = "unverified"  // below the threshold so far, but some use could not be measured: it may be higher
	LevelApproaching = "approaching" // at or past the warning threshold
	LevelExceeded    = "exceeded"    // at or past the limit

	DefaultWarnPercent = 80
)

// Enforcement says what a policy can actually do. Today it can only observe.
type Enforcement struct {
	Mode    string `json:"mode"`
	CanStop bool   `json:"canStop"`
	// Statement is shown wherever a budget is shown, so nobody reads a warning as a guarantee.
	Statement string `json:"statement"`
}

// ObserveOnly is the only enforcement Tiimi has. A managed adapter that can refuse work or request a
// stop would be a different, explicitly named mode; none exists.
var ObserveOnly = Enforcement{Mode: "observe_only", CanStop: false,
	Statement: "Tiimi only observes usage after it happens and cannot stop a run. Usage reaches Tiimi with a delay, and requests in flight can still push past a limit."}

type SetBudget struct {
	OperationID string `json:"operationId"`
	Scope       string `json:"scope"`
	ScopeID     string `json:"scopeId,omitempty"`
	Metric      string `json:"metric"`
	Window      string `json:"window"`
	// Limit is a whole number of tokens, or dollars as a plain decimal such as 25.00.
	Limit       string `json:"limit"`
	WarnPercent int    `json:"warnPercent,omitempty"`
	// Timezone is an IANA name deciding where days, weeks and months begin; empty means this machine's.
	Timezone string `json:"timezone,omitempty"`
	Note     string `json:"note,omitempty"`
}

type RetireBudget struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
}

type AckAlert struct {
	OperationID string `json:"operationId"`
	ID          int64  `json:"id,string"`
}

type Budget struct {
	ID          string  `json:"id"`
	Scope       string  `json:"scope"`
	ScopeID     string  `json:"scopeId"`
	ScopeLabel  string  `json:"scopeLabel"`
	Metric      string  `json:"metric"`
	Window      string  `json:"window"`
	Limit       string  `json:"limit"`
	WarnPercent int     `json:"warnPercent"`
	Timezone    string  `json:"timezone"`
	Note        string  `json:"note"`
	CreatedBy   string  `json:"createdBy"`
	CreatedAt   string  `json:"createdAt"`
	RetiredAt   *string `json:"retiredAt"`
	Replaces    *string `json:"replaces"`
}

// Measurement is what was measured against the limit in the current window.
type Measurement struct {
	// Value is a whole number of tokens or dollars as a decimal; for an incomplete measurement it is a floor.
	Value    string `json:"value"`
	Complete bool   `json:"complete"`
	Events   int    `json:"events"`
	// Unmeasured counts events that could not be fully measured (an unreported token category, or a model with no rate).
	Unmeasured int `json:"unmeasured"`
}

type BudgetStatus struct {
	Budget      Budget      `json:"budget"`
	Level       string      `json:"level"`
	WindowStart *string     `json:"windowStart"`
	WindowEnd   *string     `json:"windowEnd"`
	Measured    Measurement `json:"measured"`
	// Fraction is measured value over the limit, for a bar; it is a floor when the measurement is incomplete.
	Fraction    float64     `json:"fraction"`
	Enforcement Enforcement `json:"enforcement"`
	// ObservedThrough is when the newest usage in the window happened, so a reader can see how current it is.
	ObservedThrough *string  `json:"observedThrough"`
	Notes           []string `json:"notes"`
}

type BudgetAlertAck struct {
	ByID string `json:"byId"`
	At   string `json:"at"`
}

type BudgetAlert struct {
	ID          int64           `json:"id,string"`
	PolicyID    string          `json:"policyId"`
	Level       string          `json:"level"`
	WindowStart *string         `json:"windowStart"`
	Value       string          `json:"value"`
	Complete    bool            `json:"complete"`
	At          string          `json:"at"`
	Ack         *BudgetAlertAck `json:"ack"`
	// Budget is the policy as it was, so an alert can be read on its own.
	Budget Budget `json:"budget"`
}

var (
	tokenLimit = regexp.MustCompile(`^[1-9]\d{0,12}$`)
	costLimit  = regexp.MustCompile(`^(0|[1-9]\d{0,8})(\.\d{1,6})?$`)
)

// Normalize validates a policy and fills defaults. location is where windows begin.
func (in SetBudget) Normalize(localZone string) (SetBudget, *time.Location, error) {
	out := in
	out.ScopeID, out.Note, out.Timezone = strings.TrimSpace(in.ScopeID), strings.TrimSpace(in.Note), strings.TrimSpace(in.Timezone)
	switch in.Scope {
	case BudgetScopeWorkspace:
		if out.ScopeID != "" {
			return out, nil, Fail("validation_failed", "A workspace budget names no issue or agent", "scopeId")
		}
	case BudgetScopeIssue, BudgetScopeAgent:
		if out.ScopeID == "" {
			return out, nil, Fail("validation_failed", "Name the "+in.Scope+" this budget governs", "scopeId")
		}
	default:
		return out, nil, Fail("validation_failed", "scope is issue, agent or workspace", "scope")
	}
	switch in.Metric {
	case MetricTokens, MetricEstimatedCost:
	default:
		return out, nil, Fail("validation_failed", "metric is tokens or estimated_cost", "metric")
	}
	switch in.Window {
	case WindowLifetime, WindowDay, WindowWeek, WindowMonth:
	default:
		return out, nil, Fail("validation_failed", "window is lifetime, day, week or month", "window")
	}
	out.Limit = strings.TrimSpace(in.Limit)
	if in.Metric == MetricTokens && !tokenLimit.MatchString(out.Limit) {
		return out, nil, Fail("validation_failed", "A token limit is a whole number greater than zero", "limit")
	}
	if in.Metric == MetricEstimatedCost {
		if !costLimit.MatchString(out.Limit) {
			return out, nil, Fail("validation_failed", "A cost limit is dollars such as 25 or 25.50", "limit")
		}
		if v, _ := new(big.Rat).SetString(out.Limit); v.Sign() <= 0 {
			return out, nil, Fail("validation_failed", "A cost limit is greater than zero", "limit")
		}
	}
	if out.WarnPercent == 0 {
		out.WarnPercent = DefaultWarnPercent
	}
	if out.WarnPercent < 1 || out.WarnPercent > 99 {
		return out, nil, Fail("validation_failed", "The warning threshold is a percentage from 1 to 99 of the limit", "warnPercent")
	}
	if len(out.Note) > 300 || hasControl(out.Note) {
		return out, nil, Fail("validation_failed", "note is at most 300 characters", "note")
	}
	if out.Timezone == "" {
		out.Timezone = localZone
	}
	loc, err := time.LoadLocation(out.Timezone)
	if err != nil || len(out.Timezone) > 64 {
		return out, nil, Fail("validation_failed", "timezone must be an IANA name such as Europe/London", "timezone")
	}
	return out, loc, nil
}

// WindowBounds returns the calendar window containing now, in loc. Weeks begin on Monday. A lifetime
// window is unbounded (bounded is false). Windows are half open: [start, end).
func WindowBounds(window string, loc *time.Location, now time.Time) (start, end time.Time, bounded bool) {
	n := now.In(loc)
	switch window {
	case WindowDay:
		start = time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
		return start, time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, loc), true
	case WindowWeek:
		back := (int(n.Weekday()) + 6) % 7 // Monday = 0
		start = time.Date(n.Year(), n.Month(), n.Day()-back, 0, 0, 0, 0, loc)
		return start, time.Date(n.Year(), n.Month(), n.Day()-back+7, 0, 0, 0, 0, loc), true
	case WindowMonth:
		start = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, loc)
		return start, time.Date(n.Year(), n.Month()+1, 1, 0, 0, 0, 0, loc), true
	}
	return time.Time{}, time.Time{}, false
}

// Evaluate decides the level of a measurement against a limit. Being at or over a threshold is proven by
// even a partial measurement (the real figure can only be higher), but "below" is not: if some use could
// not be measured the answer is "unverified", never "ok".
func Evaluate(limit *big.Rat, warnPercent int, value *big.Rat, complete bool) string {
	if limit == nil || limit.Sign() <= 0 || value == nil {
		return LevelUnverified
	}
	if value.Cmp(limit) >= 0 {
		return LevelExceeded
	}
	warn := new(big.Rat).Mul(limit, big.NewRat(int64(warnPercent), 100))
	if value.Cmp(warn) >= 0 {
		return LevelApproaching
	}
	if !complete {
		return LevelUnverified
	}
	return LevelOK
}

// Describe names what a budget governs, for a person.
func (b Budget) Describe() string {
	what := map[string]string{MetricTokens: "tokens", MetricEstimatedCost: "estimated cost"}[b.Metric]
	win := map[string]string{WindowLifetime: "in total", WindowDay: "per day", WindowWeek: "per week", WindowMonth: "per month"}[b.Window]
	return fmt.Sprintf("%s %s for %s", what, win, b.ScopeLabel)
}
