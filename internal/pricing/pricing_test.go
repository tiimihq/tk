package pricing

import (
	"math/big"
	"strings"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }
func day(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}
func find(t *testing.T, provider, model, at string) *Rate {
	t.Helper()
	r := Find(Default().Rates, provider, model, day(at))
	if r == nil {
		t.Fatalf("no rate for %s/%s on %s", provider, model, at)
	}
	return r
}

func TestTheShippedCardIsValidAndComplete(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Version == "" || c.CheckedAt == "" || len(c.Sources) < 3 || len(c.NotModeled) == 0 || !strings.Contains(c.Basis, "never an invoice") && !strings.Contains(c.Basis, "not an invoice") {
		t.Fatalf("%+v", c)
	}
	for _, r := range c.Rates {
		if r.Source == "" || r.CheckedAt == "" || r.Origin != OriginCard {
			t.Errorf("%s/%s has no provenance: %+v", r.Provider, r.Model, r)
		}
		if r.Provider == "anthropic" && (r.Base.Input == "" || r.Base.CacheRead == "" || r.Base.CacheWrite5m == "" || r.Base.CacheWrite1h == "" || r.Base.Output == "") {
			t.Errorf("an Anthropic rate must price every category: %s", r.Model)
		}
	}
	// Every model this machine's tools actually reported has a rate: a card that lacks them prices nothing.
	for _, m := range [][2]string{{"anthropic", "claude-opus-5-5"}, {"anthropic", "claude-sonnet-5-5"}, {"anthropic", "claude-fable-5-2"}, {"anthropic", "claude-opus-5"}, {"anthropic", "claude-haiku-5-5"},
		{"openai", "gpt-6-sol"}, {"openai", "gpt-6-astra"}, {"openai", "gpt-5.6-sol"}, {"openai", "gpt-5.5"}, {"openai", "gpt-5.6-luna"}, {"openai", "gpt-5.3-codex"}} {
		find(t, m[0], m[1], "2026-11-19")
	}
}

func TestExactArithmeticAtListPrices(t *testing.T) {
	// claude-opus-5-5: $4 in, $0.20 read, $5 5m write, $8 1h write, $20 out per million.
	r := find(t, "anthropic", "claude-opus-5-5", "2026-11-19")
	q := Estimate(*r, Tokens{FreshInput: i64(1_200), CacheRead: i64(8_000), CacheWrite5m: i64(200), CacheWrite1h: i64(100), Output: i64(450)})
	// 1200*4 + 8000*0.2 + 200*5 + 100*8 + 450*20 = 4800+1600+1000+800+9000 = 17200 micro-dollars
	if q.Status != Complete || q.Amount.Cmp(big.NewRat(17200, 1_000_000)) != 0 || Decimal(q.Amount) != "0.0172" || q.Tier != "base" || q.PromptTokens != 9500 {
		t.Fatalf("%+v %s", q, Decimal(q.Amount))
	}
	// Exact: a million tokens at a fractional price is not rounded.
	r = find(t, "openai", "gpt-5.6-luna", "2026-11-19")
	q = Estimate(*r, Tokens{FreshInput: i64(100_000), CacheRead: i64(0), Output: i64(100_000)})
	if Decimal(q.Amount) != "0.14" { // 100k * $0.20/M + 100k * $1.20/M
		t.Fatalf("%s", Decimal(q.Amount))
	}
	if Decimal(nil) != "" || Decimal(big.NewRat(3, 1)) != "3.00" || Decimal(big.NewRat(1, 3)) != "0.33333333" {
		t.Fatal("decimal formatting")
	}
}

func TestPromptLengthTiersCountEveryInputCategory(t *testing.T) {
	r := find(t, "anthropic", "claude-haiku-5-5", "2026-11-19") // up to 100k prompt: $0.10 in, over: $0.50
	low := Estimate(*r, Tokens{FreshInput: i64(50_000), CacheRead: i64(50_000), CacheWrite5m: i64(0), CacheWrite1h: i64(0), Output: i64(0)})
	high := Estimate(*r, Tokens{FreshInput: i64(50_000), CacheRead: i64(50_001), CacheWrite5m: i64(0), CacheWrite1h: i64(0), Output: i64(0)})
	if low.Tier != "base" || high.Tier != "high" {
		t.Fatalf("a cache read counts toward the prompt: %s %s", low.Tier, high.Tier)
	}
	// Over the threshold the whole request pays the higher prices.
	if Decimal(high.Amount) != "0.02750005" { // 50000*0.50 + 50001*0.05 = 25000+2500.05 micro-dollars
		t.Fatalf("%s", Decimal(high.Amount))
	}
	o := find(t, "openai", "gpt-6-sol", "2026-11-19")
	if Estimate(*o, Tokens{FreshInput: i64(272_000), CacheRead: i64(0), Output: i64(0)}).Tier != "base" || Estimate(*o, Tokens{FreshInput: i64(272_001), CacheRead: i64(0), Output: i64(0)}).Tier != "high" {
		t.Fatal("the threshold is exclusive")
	}
}

func TestUnknownIsNotZeroAndAPartialAmountIsAFloor(t *testing.T) {
	r := find(t, "anthropic", "claude-sonnet-5-5", "2026-11-19")
	q := Estimate(*r, Tokens{FreshInput: i64(1_000_000), Output: i64(1_000_000)}) // cache categories were not reported
	if q.Status != Partial || len(q.Missing) != 3 || Decimal(q.Amount) != "12.00" {
		t.Fatalf("%+v", q)
	}
	none := Estimate(*r, Tokens{})
	if none.Status != Unpriced || none.Amount != nil || len(none.Missing) != 5 {
		t.Fatalf("nothing known is not free: %+v", none)
	}
	// A known zero is a real zero, not a gap.
	zero := Estimate(*r, Tokens{FreshInput: i64(0), CacheRead: i64(0), CacheWrite5m: i64(0), CacheWrite1h: i64(0), Output: i64(0)})
	if zero.Status != Complete || zero.Amount.Sign() != 0 {
		t.Fatalf("%+v", zero)
	}
}

func TestATokenCategoryWithNoListedPriceIsNeverQuietlyFree(t *testing.T) {
	r := find(t, "openai", "gpt-5.5-pro", "2026-11-19") // no cached-input price listed
	q := Estimate(*r, Tokens{FreshInput: i64(1000), CacheRead: i64(500), CacheWrite5m: i64(0), CacheWrite1h: i64(0), Output: i64(100)})
	if q.Status != Partial || len(q.Unpriceable) != 1 || q.Unpriceable[0] != "cache reads" {
		t.Fatalf("%+v", q)
	}
	// OpenAI lists no cache-write price; a recorded cache write cannot be priced.
	o := find(t, "openai", "gpt-6-sol", "2026-11-19")
	q = Estimate(*o, Tokens{FreshInput: i64(10), CacheRead: i64(0), CacheWrite5m: i64(50), CacheWrite1h: i64(0), Output: i64(1)})
	if q.Status != Partial || q.Unpriceable[0] != "5-minute cache writes" {
		t.Fatalf("%+v", q)
	}
}

func TestRatesApplyFromTheirDateAndAManualRateWins(t *testing.T) {
	if Decimal(Estimate(*find(t, "google", "gemini-3.8-flash", "2026-12-31"), Tokens{FreshInput: i64(1_000_000)}).Amount) != "0.75" {
		t.Fatal("before the change")
	}
	if Decimal(Estimate(*find(t, "google", "gemini-3.8-flash", "2027-01-01"), Tokens{FreshInput: i64(1_000_000)}).Amount) != "1.50" {
		t.Fatal("from the change")
	}
	rates := append([]Rate{}, Default().Rates...)
	rates = append(rates, Rate{Provider: "anthropic", Model: "claude-opus-5-5", Base: Prices{Input: "1", Output: "2"}, Origin: OriginManual, Note: "negotiated"})
	r := Find(rates, "anthropic", "claude-opus-5-5", day("2026-11-19"))
	if r.Origin != OriginManual || r.Base.Input != "1" {
		t.Fatalf("a person's own rate beats the card: %+v", r)
	}
	// ...but not before its own start date.
	rates[len(rates)-1].From = "2030-01-01"
	if Find(rates, "anthropic", "claude-opus-5-5", day("2026-11-19")).Origin != OriginCard {
		t.Fatal("a manual rate must not apply before it takes effect")
	}
}

func TestModelMatchingIsExactOrADatedVariantOnly(t *testing.T) {
	d := day("2026-11-19")
	rates := Default().Rates
	for model, want := range map[string]string{
		"claude-opus-5-5-20261001": "claude-opus-5-5", // dated variant
		"CLAUDE-SONNET-5-5":        "claude-sonnet-5-5",
		"models/gemini-3.6-flash":  "gemini-3.6-flash",
		"claude-opus-4-1-20250805": "claude-opus-4-1",
		"claude-opus-4-20250514":   "claude-opus-4",
	} {
		prov := "anthropic"
		if strings.HasPrefix(strings.ToLower(model), "models/") {
			prov = "gemini"
		}
		r := Find(rates, prov, model, d)
		if r == nil || r.Model != want {
			t.Errorf("%s -> %+v, want %s", model, r, want)
		}
	}
	for _, miss := range [][2]string{{"anthropic", "claude-opus-5-5x"}, {"anthropic", "claude-opus-6"}, {"openai", "gpt-5.5-pr"}, {"openai", "gpt-6"}, {"anthropic", ""}, {"mistral", "mistral-large"}} {
		if r := Find(rates, miss[0], miss[1], d); r != nil {
			t.Errorf("%v must not match: %+v", miss, r)
		}
	}
	// A different model is never priced as a similarly named one.
	if r := Find(rates, "openai", "gpt-5.5-pro", d); r == nil || r.Model != "gpt-5.5-pro" {
		t.Fatalf("%+v", r)
	}
	if r := Find(rates, "openai", "gpt-5.5", d); r == nil || r.Model != "gpt-5.5" {
		t.Fatalf("%+v", r)
	}
}

func TestModesThatAreNotModelledAreNamedNotGuessed(t *testing.T) {
	std := map[string]any{"service_tier": "standard", "speed": "standard", "inference_geo": "global"}
	if Modifier(std) != "" || !Stated(std) || Modifier(map[string]any{}) != "" || Stated(map[string]any{"input_tokens": 1.0}) {
		t.Fatal("standard and silent are both unmodified")
	}
	for k, v := range map[string]string{"service_tier": "priority", "speed": "fast", "inference_geo": "us"} {
		if m := Modifier(map[string]any{k: v}); m == "" {
			t.Errorf("%s=%s must be flagged", k, v)
		}
	}
	if Modifier(map[string]any{"inference_geo": "not_available"}) != "" {
		t.Fatal("not_available is not a regional multiplier")
	}
}

func TestRatesAreValidated(t *testing.T) {
	ok := Rate{Provider: "anthropic", Model: "m", Base: Prices{Input: "1.5", Output: "2"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Rate{
		"upper":    {Provider: "Anthropic", Model: "m", Base: Prices{Input: "1"}},
		"noprice":  {Provider: "a", Model: "m"},
		"junk":     {Provider: "a", Model: "m", Base: Prices{Input: "1e3"}},
		"negative": {Provider: "a", Model: "m", Base: Prices{Input: "-1"}},
		"date":     {Provider: "a", Model: "m", From: "2026-13-45", Base: Prices{Input: "1"}},
		"tier":     {Provider: "a", Model: "m", OverTokens: 10, Base: Prices{Input: "1"}},
		"empty":    {Provider: "", Model: "m", Base: Prices{Input: "1"}},
	}
	for name, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if (Card{Rates: []Rate{ok, ok}}).Validate() == nil {
		t.Fatal("two rates from the same date must be refused")
	}
}
