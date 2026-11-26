package domain

import (
	"strings"

	"github.com/tiimihq/tk/internal/pricing"
)

// Cost shapes (B032). Cost is an estimate derived from tokens with a rate; it is never billing.

// CostQuery picks the usage to price: one issue, one attempt, or (neither) everything in the workspace.
type CostQuery struct {
	IssueID   string `json:"issueId,omitempty"`
	AttemptID string `json:"attemptId,omitempty"`
}

// CardInfo describes the rate card an estimate used, so no figure is shown without its basis.
type CardInfo struct {
	ID         string           `json:"id"`
	Version    string           `json:"version"`
	CheckedAt  string           `json:"checkedAt"`
	AgeDays    int              `json:"ageDays"`
	Basis      string           `json:"basis"`
	NotModeled []string         `json:"notModeled"`
	Sources    []pricing.Source `json:"sources"`
}

// ModelCost is one model's share of a scope's usage.
type ModelCost struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Events   int    `json:"events"`
	Tokens   Totals `json:"tokens"`
	// Amount is exact US dollars for what could be priced, as a decimal string; null when nothing could.
	Amount *string `json:"amount"`
	// Status: complete (every event fully priced), partial (the amount is a floor), unpriced (none could be).
	Status   string `json:"status"`
	Priced   int    `json:"priced"`
	Partial  int    `json:"partial"`
	Unpriced int    `json:"unpriced"`
	// Rates are the distinct rates used (a price can change on a date within the usage).
	Rates []pricing.Rate `json:"rates"`
	// Reasons says why events were partial or unpriced, with how many.
	Reasons map[string]int `json:"reasons"`
	// AssumedStandard counts events priced as standard tier because their source did not say.
	AssumedStandard int `json:"assumedStandard"`
	// Approximate counts events that were summed batches priced at the base tier, since per-request length is unknown.
	Approximate int `json:"approximate"`
}

type CostSummary struct {
	Currency string `json:"currency"`
	Basis    string `json:"basis"`
	IssueID  string `json:"issueId,omitempty"`
	// Amount is the exact total of what could be priced; null when nothing could. When Status is not
	// "complete" it is a floor, never the whole cost.
	Amount    *string     `json:"amount"`
	Status    string      `json:"status"` // none | complete | partial | unpriced
	Events    int         `json:"events"`
	Priced    int         `json:"priced"`
	Partial   int         `json:"partial"`
	Unpriced  int         `json:"unpriced"`
	Contained int         `json:"contained"`
	Models    []ModelCost `json:"models"`
	Card      CardInfo    `json:"card"`
	Notes     []string    `json:"notes"`
}

// ManualRate is a rate a person entered, with who entered it and why.
type ManualRate struct {
	Rate pricing.Rate `json:"rate"`
	ByID string       `json:"byId"`
	At   string       `json:"at"`
	Note string       `json:"note"`
}

type RatesView struct {
	Card   CardInfo       `json:"card"`
	Rates  []pricing.Rate `json:"rates"`
	Manual []ManualRate   `json:"manual"`
}

type SetRate struct {
	OperationID string          `json:"operationId"`
	Provider    string          `json:"provider"`
	Model       string          `json:"model"`
	From        string          `json:"from,omitempty"`
	Base        pricing.Prices  `json:"base"`
	OverTokens  int64           `json:"overTokens,omitempty"`
	High        *pricing.Prices `json:"high,omitempty"`
	// Note says why this rate is used (an invoice, a contract, a price page); it is required and kept.
	Note string `json:"note"`
}

type ClearRate struct {
	OperationID string `json:"operationId"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	From        string `json:"from,omitempty"`
}

// Rate converts a SetRate into a validated manual rate.
func (in SetRate) Rate() (pricing.Rate, error) {
	if strings.TrimSpace(in.Provider) == "" || strings.TrimSpace(in.Model) == "" {
		return pricing.Rate{}, Fail("validation_failed", "A rate needs a provider and a model", "provider")
	}
	r := pricing.Rate{Provider: pricing.Provider(in.Provider), Model: pricing.Model(in.Model), From: strings.TrimSpace(in.From), OverTokens: in.OverTokens, Base: in.Base, High: in.High, Origin: pricing.OriginManual}
	if err := r.Validate(); err != nil {
		return r, Fail("validation_failed", err.Error(), "rate")
	}
	n := strings.TrimSpace(in.Note)
	if n == "" || len(n) > 300 || hasControl(n) {
		return r, Fail("validation_failed", "A note of 1–300 characters saying where this rate comes from is required", "note")
	}
	r.Note, r.Source = n, "entered by a person"
	return r, nil
}
