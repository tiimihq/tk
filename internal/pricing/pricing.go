// Package pricing turns token counts into an estimated cost, and says exactly how.
//
// Tokens are the permanent record; money is derived from them with a rate card, so a changed price
// can be re-applied to history without touching the ledger. An estimate here is the API list price
// of the same tokens. It is not an invoice and not what a subscription costs, and the package never
// presents it as either. Every result carries where its rate came from, the date that rate was
// checked, and what could not be priced. Unknown is not zero: a request whose model has no rate, or
// whose mode is not modelled, is reported as unpriced, never as free.
//
// The package is pure (no database, no clock, no network) so the same rules can serve the desktop app,
// the command line and, later, other surfaces.
package pricing

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Prices are US dollars per million tokens as exact decimal strings. An empty price means the
// provider lists none for that category (for example OpenAI has no cache-write price).
type Prices struct {
	Input        string `json:"input,omitempty"`
	CacheRead    string `json:"cacheRead,omitempty"`
	CacheWrite5m string `json:"cacheWrite5m,omitempty"`
	CacheWrite1h string `json:"cacheWrite1h,omitempty"`
	Output       string `json:"output,omitempty"`
}

const (
	OriginCard   = "card"
	OriginManual = "manual"
)

// Rate is one model's price from a date. A rate with OverTokens>0 and High set is tiered: a request
// whose prompt exceeds OverTokens pays High for the whole request.
type Rate struct {
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	From       string  `json:"from,omitempty"` // YYYY-MM-DD it takes effect; empty = always
	OverTokens int64   `json:"overTokens,omitempty"`
	Base       Prices  `json:"base"`
	High       *Prices `json:"high,omitempty"`
	Source     string  `json:"source,omitempty"`
	CheckedAt  string  `json:"checkedAt,omitempty"`
	Note       string  `json:"note,omitempty"`
	// Origin is "card" for the shipped list prices and "manual" for a rate a person entered.
	Origin string `json:"origin,omitempty"`
}

type Source struct {
	Provider  string `json:"provider"`
	URL       string `json:"url"`
	CheckedAt string `json:"checkedAt"`
}

// Card is a dated set of list prices with its provenance.
type Card struct {
	ID         string   `json:"id"`
	Version    string   `json:"version"`
	Currency   string   `json:"currency"`
	Unit       string   `json:"unit"`
	CheckedAt  string   `json:"checkedAt"`
	Basis      string   `json:"basis"`
	NotModeled []string `json:"notModeled"`
	Sources    []Source `json:"sources"`
	Rates      []Rate   `json:"rates"`
}

//go:embed ratecard.json
var embedded []byte

var (
	once sync.Once
	card Card
	cerr error
)

// Default is the rate card shipped with this build.
func Default() Card {
	once.Do(func() {
		cerr = json.Unmarshal(embedded, &card)
		if cerr == nil {
			cerr = card.Validate()
		}
		for i := range card.Rates {
			card.Rates[i].Origin = OriginCard
		}
	})
	if cerr != nil {
		panic("pricing: the embedded rate card is invalid: " + cerr.Error())
	}
	return card
}

var decimal = regexp.MustCompile(`^\d{1,6}(\.\d{1,8})?$`)
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (p Prices) validate() error {
	for name, v := range map[string]string{"input": p.Input, "cacheRead": p.CacheRead, "cacheWrite5m": p.CacheWrite5m, "cacheWrite1h": p.CacheWrite1h, "output": p.Output} {
		if v != "" && !decimal.MatchString(v) {
			return fmt.Errorf("%s price %q is not a plain decimal number", name, v)
		}
	}
	return nil
}

// Validate checks a rate: a known provider and model, a plain decimal price per category, a real date.
func (r Rate) Validate() error {
	if strings.TrimSpace(r.Provider) == "" || strings.TrimSpace(r.Model) == "" || len(r.Provider) > 40 || len(r.Model) > 100 {
		return fmt.Errorf("a rate needs a provider (at most 40 characters) and a model (at most 100)")
	}
	if r.Provider != strings.ToLower(r.Provider) || r.Model != strings.ToLower(r.Model) {
		return fmt.Errorf("provider and model are lower case")
	}
	if r.From != "" {
		if !dateRe.MatchString(r.From) {
			return fmt.Errorf("from must be a date like 2026-12-01")
		}
		if _, err := time.Parse("2006-01-02", r.From); err != nil {
			return fmt.Errorf("from is not a real date")
		}
	}
	if err := r.Base.validate(); err != nil {
		return err
	}
	if r.Base.Input == "" && r.Base.Output == "" && r.Base.CacheRead == "" && r.Base.CacheWrite5m == "" && r.Base.CacheWrite1h == "" {
		return fmt.Errorf("a rate needs at least one price")
	}
	if r.OverTokens < 0 || r.OverTokens > 100_000_000 {
		return fmt.Errorf("overTokens is between 0 and 100,000,000")
	}
	if (r.OverTokens > 0) != (r.High != nil) {
		return fmt.Errorf("a tiered rate needs both overTokens and a higher price list")
	}
	if r.High != nil {
		if err := r.High.validate(); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks every rate and that no model has two rates from the same date.
func (c Card) Validate() error {
	seen := map[string]bool{}
	for _, r := range c.Rates {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("%s/%s: %w", r.Provider, r.Model, err)
		}
		k := r.Provider + "|" + r.Model + "|" + r.From
		if seen[k] {
			return fmt.Errorf("%s/%s has two rates from %q", r.Provider, r.Model, r.From)
		}
		seen[k] = true
	}
	return nil
}

// Provider maps what a log reports to the provider whose list applies.
func Provider(p string) string {
	switch p = strings.ToLower(strings.TrimSpace(p)); p {
	case "", "anthropic":
		return "anthropic"
	case "openai":
		return "openai"
	case "google", "gemini", "vertex", "google-vertex":
		return "google"
	}
	return p
}

// Model normalizes a reported model id for matching.
func Model(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	return strings.TrimPrefix(m, "models/") // Gemini sometimes reports "models/<id>"
}

func (r Rate) matches(provider, model string) bool {
	return r.Provider == provider && (model == r.Model || strings.HasPrefix(model, r.Model+"-20")) // a dated variant of the same model
}

// Find returns the rate in force for a model at a time: among those that have taken effect, a
// manual rate beats the card, and a later start date beats an earlier one. nil means no rate.
func Find(rates []Rate, provider, model string, at time.Time) *Rate {
	provider, model = Provider(provider), Model(model)
	var best *Rate
	better := func(a, b *Rate) bool { // is a better than b
		if (a.Origin == OriginManual) != (b.Origin == OriginManual) {
			return a.Origin == OriginManual
		}
		if a.From != b.From {
			return a.From > b.From
		}
		return len(a.Model) > len(b.Model)
	}
	for i := range rates {
		r := &rates[i]
		if !r.matches(provider, model) {
			continue
		}
		if r.From != "" {
			if from, err := time.Parse("2006-01-02", r.From); err != nil || at.Before(from) {
				continue
			}
		}
		if best == nil || better(r, best) {
			best = r
		}
	}
	return best
}

// Tokens are one request's counts; nil is unknown.
type Tokens struct{ FreshInput, CacheRead, CacheWrite5m, CacheWrite1h, Output *int64 }

const (
	Complete = "complete" // every category was known and had a price
	Partial  = "partial"  // some categories could not be priced, so the amount is a floor
	Unpriced = "unpriced" // nothing could be priced
)

// Quote is an estimate for one request (or one summed batch).
type Quote struct {
	// Amount is exact US dollars for what could be priced; nil when nothing could.
	Amount *big.Rat
	Status string
	// Missing are categories whose tokens were not reported; Unpriceable are categories with tokens but no listed price.
	Missing, Unpriceable []string
	// Tier is "high" when the request's prompt crossed the rate's threshold.
	Tier         string
	PromptTokens int64
}

var million = big.NewRat(1_000_000, 1)

func ratPrice(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return r
}

// Estimate prices one request with a rate. The prompt size that selects a tier counts every input
// category: fresh, cache reads and cache writes.
func Estimate(rate Rate, t Tokens) Quote {
	q := Quote{}
	for _, p := range []*int64{t.FreshInput, t.CacheRead, t.CacheWrite5m, t.CacheWrite1h} {
		if p != nil {
			q.PromptTokens += *p
		}
	}
	prices := rate.Base
	q.Tier = "base"
	if rate.OverTokens > 0 && rate.High != nil && q.PromptTokens > rate.OverTokens {
		prices, q.Tier = *rate.High, "high"
	}
	total := new(big.Rat)
	priced := 0
	for _, c := range []struct {
		name  string
		n     *int64
		price string
	}{{"fresh input", t.FreshInput, prices.Input}, {"cache reads", t.CacheRead, prices.CacheRead}, {"5-minute cache writes", t.CacheWrite5m, prices.CacheWrite5m},
		{"1-hour cache writes", t.CacheWrite1h, prices.CacheWrite1h}, {"output", t.Output, prices.Output}} {
		switch {
		case c.n == nil:
			q.Missing = append(q.Missing, c.name)
		case *c.n == 0:
			priced++ // known to be none: nothing to charge, nothing missing
		case c.price == "":
			q.Unpriceable = append(q.Unpriceable, c.name)
		default:
			p := ratPrice(c.price)
			if p == nil {
				q.Unpriceable = append(q.Unpriceable, c.name)
				continue
			}
			total.Add(total, new(big.Rat).Quo(new(big.Rat).Mul(new(big.Rat).SetInt64(*c.n), p), million))
			priced++
		}
	}
	switch {
	case len(q.Missing)+len(q.Unpriceable) == 0:
		q.Status, q.Amount = Complete, total
	case priced > 0 && total.Sign() >= 0:
		q.Status, q.Amount = Partial, total
	default:
		q.Status = Unpriced
	}
	return q
}

// Modifier says why a request's own usage record shows a mode this package does not price: a
// non-standard service tier, fast mode, or non-global inference geography. "" means standard, or that
// the source did not say.
func Modifier(usage map[string]any) string {
	str := func(k string) string { s, _ := usage[k].(string); return strings.ToLower(strings.TrimSpace(s)) }
	if v := str("service_tier"); v != "" && v != "standard" {
		return "service tier " + v + " is not priced"
	}
	if v := str("speed"); v != "" && v != "standard" {
		return v + " mode is not priced"
	}
	if v := str("inference_geo"); v != "" && v != "global" && v != "not_available" {
		return "inference geography " + v + " carries a multiplier that is not priced"
	}
	return ""
}

// Stated reports whether the usage record says its tier at all. When it does not, the standard tier is
// assumed and the result says so.
func Stated(usage map[string]any) bool {
	for _, k := range []string{"service_tier", "speed"} {
		if s, _ := usage[k].(string); s != "" {
			return true
		}
	}
	return false
}

// Decimal renders exact dollars as a plain decimal with at least two and at most eight places.
func Decimal(r *big.Rat) string {
	if r == nil {
		return ""
	}
	s := r.FloatString(8)
	s = strings.TrimRight(s, "0")
	if i := strings.Index(s, "."); i >= 0 && len(s)-i-1 < 2 {
		s += strings.Repeat("0", 2-(len(s)-i-1))
	}
	return s
}
