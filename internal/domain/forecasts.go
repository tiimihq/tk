package domain

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Forecasts (B038). A forecast is a stated expectation of how much a task will consume. It is not
// recorded usage, not a rate-card cost, not billing and not a budget, and it is never derived from
// story points. It is optional: no issue needs one to become Ready.

const (
	ForecastManual        = "manual"
	ForecastAgentProposed = "agent_proposed"
	ForecastUnknown       = "unknown"

	ForecastActive   = "active"
	ForecastProposed = "proposed"

	BasisTotal     = "total"     // the numbers are for the whole task
	BasisRemaining = "remaining" // the numbers are what is still to come after what had been observed

	MaxForecastTokens = int64(1_000_000_000_000)
	MaxAssumptions    = 10
	MaxAssumptionLen  = 300
)

// Range is a low/likely/high expectation; nil is not stated.
type Range struct {
	Low    *int64 `json:"low"`
	Likely *int64 `json:"likely"`
	High   *int64 `json:"high"`
}

// CostRange is the same in US dollars as exact decimal strings.
type CostRange struct {
	Low    *string `json:"low"`
	Likely *string `json:"likely"`
	High   *string `json:"high"`
}

type SetForecast struct {
	OperationID string `json:"operationId"`
	IssueID     string `json:"issueId"`
	// Kind is manual or unknown for a person; an agent's is always recorded as agent_proposed.
	Kind        string    `json:"kind"`
	Basis       string    `json:"basis,omitempty"` // total (default) or remaining
	Tokens      Range     `json:"tokens"`
	Cost        CostRange `json:"cost"`
	Confidence  string    `json:"confidence,omitempty"` // a stated judgment: low, medium, high
	Method      string    `json:"method,omitempty"`
	Assumptions []string  `json:"assumptions,omitempty"`
	// Model is the model the forecast assumes; empty uses the executor's declared model.
	Model string `json:"model,omitempty"`
	// Reason says why this revises an earlier forecast; required when one exists.
	Reason string `json:"reason,omitempty"`
}

type ForecastDecision struct {
	Kind string `json:"kind"` // adopted | dismissed
	ByID string `json:"byId"`
	At   string `json:"at"`
	Note string `json:"note"`
}

type Forecast struct {
	ID               string            `json:"id"`
	IssueID          string            `json:"issueId"`
	Revision         int               `json:"revision"`
	Kind             string            `json:"kind"`
	Status           string            `json:"status"`
	Basis            string            `json:"basis"`
	ByID             string            `json:"byId"`
	At               string            `json:"at"`
	Method           string            `json:"method"`
	Confidence       string            `json:"confidence"`
	Tokens           Range             `json:"tokens"`
	Cost             CostRange         `json:"cost"`
	Assumptions      []string          `json:"assumptions"`
	Reason           string            `json:"reason"`
	BriefRevision    string            `json:"briefRevision"`
	ExecutorID       *string           `json:"executorId"`
	ProfileRevision  *int              `json:"profileRevision"`
	Model            string            `json:"model"`
	CardVersion      string            `json:"cardVersion"`
	ObservedTokens   *int64            `json:"observedTokens"`
	ObservedComplete bool              `json:"observedComplete"`
	AdoptedFrom      *string           `json:"adoptedFrom"`
	Decision         *ForecastDecision `json:"decision"`
}

// Observed is what the ledger has recorded for the task so far, for comparison with a forecast.
type Observed struct {
	// Tokens is input of every kind plus output; reasoning is inside output and not added.
	Tokens int64 `json:"tokens"`
	// Complete is false when some events did not report every category, so Tokens is a floor.
	Complete bool `json:"complete"`
	Events   int  `json:"events"`
}

const (
	PositionNone       = "none"    // there is no forecast
	PositionUnknown    = "unknown" // the forecast is explicitly Unknown, or states no token figure
	PositionWithin     = "within"  // observed use is inside the stated range
	PositionOverLikely = "over_likely"
	PositionOverHigh   = "over_high"
)

// Assessment compares a forecast with what has been observed. Total is the whole-task range (a
// "remaining" forecast is added to what had been observed when it was made); Remaining is what is
// still expected now; Position says where observed use stands.
type Assessment struct {
	Position  string `json:"position"`
	Total     Range  `json:"total"`
	Remaining Range  `json:"remaining"`
	// ObservedIsFloor is true when observed use is incomplete, so "within" cannot be promised.
	ObservedIsFloor bool `json:"observedIsFloor"`
}

var costDecimal = regexp.MustCompile(`^\d{1,9}(\.\d{1,6})?$`)

func ptr64(v int64) *int64 { return &v }

func rangeSet(r Range) []*int64 { return []*int64{r.Low, r.Likely, r.High} }

func validateRange(r Range) error {
	prev := int64(-1)
	for _, p := range rangeSet(r) {
		if p == nil {
			continue
		}
		if *p < 0 || *p > MaxForecastTokens {
			return Fail("validation_failed", fmt.Sprintf("Token figures are between 0 and %d", MaxForecastTokens), "tokens")
		}
		if *p < prev {
			return Fail("validation_failed", "A range must run low ≤ likely ≤ high", "tokens")
		}
		prev = *p
	}
	return nil
}

func validateCost(c CostRange) error {
	var prev *big.Rat
	for _, p := range []*string{c.Low, c.Likely, c.High} {
		if p == nil {
			continue
		}
		if !costDecimal.MatchString(*p) {
			return Fail("validation_failed", "Cost figures are plain dollar amounts such as 12.50", "cost")
		}
		v, _ := new(big.Rat).SetString(*p)
		if prev != nil && v.Cmp(prev) < 0 {
			return Fail("validation_failed", "A cost range must run low ≤ likely ≤ high", "cost")
		}
		prev = v
	}
	return nil
}

func hasTokens(r Range) bool   { return r.Low != nil || r.Likely != nil || r.High != nil }
func hasCost(c CostRange) bool { return c.Low != nil || c.Likely != nil || c.High != nil }

// Normalize checks a forecast and fixes what the caller cannot choose: an agent can only propose.
func (in SetForecast) Normalize(actorKind string) (SetForecast, error) {
	out := in
	out.IssueID, out.Method, out.Model, out.Reason = strings.TrimSpace(in.IssueID), strings.TrimSpace(in.Method), strings.TrimSpace(in.Model), strings.TrimSpace(in.Reason)
	switch in.Kind {
	case ForecastManual, ForecastUnknown:
	case "", ForecastAgentProposed:
		if actorKind != "agent" {
			if in.Kind == "" {
				return out, Fail("validation_failed", "kind is manual or unknown", "kind")
			}
			return out, Fail("validation_failed", "Only an agent can propose; a person's forecast is manual or unknown", "kind")
		}
	default:
		return out, Fail("validation_failed", "kind is manual or unknown", "kind")
	}
	if actorKind == "agent" {
		if in.Kind == ForecastManual {
			return out, Fail("validation_failed", "An agent's forecast is a proposal; a person decides whether to adopt it", "kind")
		}
		if in.Kind == "" {
			out.Kind = ForecastAgentProposed
		}
	}
	if out.Basis == "" {
		out.Basis = BasisTotal
	}
	if out.Basis != BasisTotal && out.Basis != BasisRemaining {
		return out, Fail("validation_failed", "basis is total or remaining", "basis")
	}
	if len(out.Method) > 80 || hasControl(out.Method) || len(out.Model) > 100 || hasControl(out.Model) {
		return out, Fail("validation_failed", "method is at most 80 characters and model at most 100", "method")
	}
	if len(out.Reason) > 500 {
		return out, Fail("validation_failed", "reason is at most 500 characters", "reason")
	}
	if len(in.Assumptions) > MaxAssumptions {
		return out, Fail("validation_failed", fmt.Sprintf("At most %d assumptions", MaxAssumptions), "assumptions")
	}
	out.Assumptions = nil
	for _, a := range in.Assumptions {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if len(a) > MaxAssumptionLen || hasControl(a) {
			return out, Fail("validation_failed", fmt.Sprintf("Each assumption is at most %d characters", MaxAssumptionLen), "assumptions")
		}
		out.Assumptions = append(out.Assumptions, a)
	}
	switch out.Confidence {
	case "", "low", "medium", "high":
	default:
		return out, Fail("validation_failed", "confidence is low, medium or high", "confidence")
	}
	if out.Kind == ForecastUnknown {
		if hasTokens(in.Tokens) || hasCost(in.Cost) || out.Confidence != "" {
			return out, Fail("validation_failed", "An unknown forecast states no figures and no confidence: saying it is unknown is the whole record", "kind")
		}
		out.Basis = BasisTotal
		return out, nil
	}
	if !hasTokens(in.Tokens) && !hasCost(in.Cost) {
		return out, Fail("validation_failed", "Give at least one figure, or record the forecast as unknown", "tokens")
	}
	if hasTokens(in.Tokens) && in.Tokens.Likely == nil && in.Tokens.High == nil {
		return out, Fail("validation_failed", "A lone low figure says nothing about what to expect; give a likely or a high figure too", "tokens")
	}
	if err := validateRange(in.Tokens); err != nil {
		return out, err
	}
	if err := validateCost(in.Cost); err != nil {
		return out, err
	}
	if out.Basis == BasisRemaining && hasCost(in.Cost) {
		return out, Fail("validation_failed", "A cost forecast is for the whole task; give remaining tokens or a total cost, not remaining cost", "cost")
	}
	if out.Basis == BasisRemaining && !hasTokens(in.Tokens) {
		return out, Fail("validation_failed", "A remaining forecast needs token figures", "tokens")
	}
	return out, nil
}

// Assess compares a forecast with observed use. A forecast made as "remaining" is added to the use
// that had been observed when it was made, so it always compares as a total.
func Assess(f *Forecast, observed Observed) Assessment {
	if f == nil {
		return Assessment{Position: PositionNone}
	}
	a := Assessment{ObservedIsFloor: !observed.Complete}
	if f.Kind == ForecastUnknown || !hasTokens(f.Tokens) {
		a.Position = PositionUnknown
		return a
	}
	base := int64(0)
	if f.Basis == BasisRemaining && f.ObservedTokens != nil {
		base = *f.ObservedTokens
	}
	total := func(p *int64) *int64 {
		if p == nil {
			return nil
		}
		return ptr64(*p + base)
	}
	a.Total = Range{Low: total(f.Tokens.Low), Likely: total(f.Tokens.Likely), High: total(f.Tokens.High)}
	rem := func(p *int64) *int64 {
		if p == nil {
			return nil
		}
		r := *p - observed.Tokens
		if r < 0 {
			r = 0
		}
		return ptr64(r)
	}
	a.Remaining = Range{Low: rem(a.Total.Low), Likely: rem(a.Total.Likely), High: rem(a.Total.High)}
	switch {
	case a.Total.High != nil && observed.Tokens > *a.Total.High:
		a.Position = PositionOverHigh
	case a.Total.Likely != nil && observed.Tokens > *a.Total.Likely:
		a.Position = PositionOverLikely
	default:
		a.Position = PositionWithin
	}
	return a
}

// CostComparison sets a cost forecast beside the recorded rate-card estimate. They are different
// things (a judgment before or during the work versus a derivation from recorded tokens) and are
// shown side by side, never merged.
type CostComparison struct {
	Forecast CostRange `json:"forecast"`
	// ForecastCardVersion is the rate card the forecaster had in mind when the forecast was written.
	ForecastCardVersion string  `json:"forecastCardVersion"`
	Recorded            *string `json:"recorded"`
	// RecordedStatus is none, complete, partial or unpriced; only "complete" is the whole recorded estimate.
	RecordedStatus string `json:"recordedStatus"`
}

// ForecastView is everything about one task's forecasting.
type ForecastView struct {
	IssueID string `json:"issueId"`
	// Current is the latest active forecast; Baseline is the first one, the original plan, never overwritten.
	Current   *Forecast  `json:"current"`
	Baseline  *Forecast  `json:"baseline"`
	Revisions []Forecast `json:"revisions"` // newest first, including proposals
	// Proposals are agent proposals no person has decided on yet.
	Proposals  []Forecast      `json:"proposals"`
	Observed   Observed        `json:"observed"`
	Assessment Assessment      `json:"assessment"`
	Cost       *CostComparison `json:"cost"`
}

type ForecastRef struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Note        string `json:"note,omitempty"`
}
