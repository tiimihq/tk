package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

// Cost estimates (B032).
//
// Tokens in the usage ledger are the record; a cost is derived from them on read with a dated rate, so
// a corrected or newer price can be applied to history and nothing stored goes stale. Every figure
// carries its basis. Rules that every function here upholds:
//   - It is an estimate of API list price, never billing; the card says so and so does the result.
//   - Unknown is not zero: a model with no rate, a mode that is not modelled (fast, priority, regional
//     multipliers) and categories nobody reported are named, counted and left out, and the amount then
//     says it is a floor.
//   - A parent's inclusive usage is not priced together with the children it contains.
//   - A person's own rate beats the card from its start date, is kept with who entered it and why, and
//     clearing it adds a row rather than erasing the history.

func ageDays(checked string, nowMS int64) int {
	t, err := time.Parse("2006-01-02", checked)
	if err != nil {
		return -1
	}
	d := int(time.UnixMilli(nowMS).Sub(t).Hours() / 24)
	if d < 0 {
		d = 0
	}
	return d
}

func (s *Service) cardInfo(c pricing.Card) domain.CardInfo {
	return domain.CardInfo{ID: c.ID, Version: c.Version, CheckedAt: c.CheckedAt, AgeDays: ageDays(c.CheckedAt, s.nowMS()), Basis: c.Basis, NotModeled: c.NotModeled, Sources: c.Sources}
}

type manualRow struct {
	rate pricing.Rate
	by   string
	at   int64
	note string
}

// manualRates returns the rates a person entered that are in force: the latest row per
// (provider, model, from) unless that row cleared it.
func manualRates(ctx context.Context, tx *sql.Tx, workspaceID string) ([]manualRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.rate,r.by_id,r.at_ms,r.note FROM rate_override r
 WHERE r.workspace_id=? AND r.id=(SELECT max(x.id) FROM rate_override x WHERE x.workspace_id=r.workspace_id AND x.provider=r.provider AND x.model=r.model AND x.from_date=r.from_date)
 AND r.rate IS NOT NULL ORDER BY r.provider,r.model,r.from_date`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []manualRow
	for rows.Next() {
		var raw sql.NullString
		var m manualRow
		if err = rows.Scan(&raw, &m.by, &m.at, &m.note); err != nil {
			return nil, err
		}
		if !raw.Valid || json.Unmarshal([]byte(raw.String), &m.rate) != nil {
			continue
		}
		m.rate.Origin = pricing.OriginManual
		if m.rate.CheckedAt == "" {
			m.rate.CheckedAt = time.UnixMilli(m.at).UTC().Format("2006-01-02")
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PricingRates shows the rate card and any rates people entered.
func (s *Service) PricingRates(ctx context.Context, c domain.Context) (domain.RatesView, error) {
	var out domain.RatesView
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	card := pricing.Default()
	out.Card, out.Rates, out.Manual = s.cardInfo(card), card.Rates, []domain.ManualRate{}
	ms, err := manualRates(ctx, tx, c.WorkspaceID)
	if err != nil {
		return out, err
	}
	for _, m := range ms {
		out.Manual = append(out.Manual, domain.ManualRate{Rate: m.rate, ByID: m.by, At: msStamp(m.at), Note: m.note})
	}
	return out, nil
}

// SetRate records a rate a person entered. It applies from its date to every estimate, past and future.
func (s *Service) SetRate(ctx context.Context, c domain.Context, in domain.SetRate) (domain.ManualRate, error) {
	return run(s, ctx, c, in.OperationID, "pricing_set_rate", in, func(tx *sql.Tx) (domain.ManualRate, *domain.Issue, error) {
		var zero domain.ManualRate
		r, err := in.Rate()
		if err != nil {
			return zero, nil, err
		}
		raw, _ := json.Marshal(r)
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "INSERT INTO rate_override(workspace_id,provider,model,from_date,rate,note,by_id,at_ms) VALUES(?,?,?,?,?,?,?,?)",
			c.WorkspaceID, r.Provider, r.Model, r.From, string(raw), r.Note, c.Actor.ID, now); err != nil {
			return zero, nil, err
		}
		r.CheckedAt = time.UnixMilli(now).UTC().Format("2006-01-02")
		return domain.ManualRate{Rate: r, ByID: c.Actor.ID, At: msStamp(now), Note: r.Note}, nil, nil
	})
}

// ClearRate removes a person's rate from use, keeping the history of it.
func (s *Service) ClearRate(ctx context.Context, c domain.Context, in domain.ClearRate) (domain.RatesView, error) {
	return run(s, ctx, c, in.OperationID, "pricing_clear_rate", in, func(tx *sql.Tx) (domain.RatesView, *domain.Issue, error) {
		var zero domain.RatesView
		prov, model, from := pricing.Provider(in.Provider), pricing.Model(in.Model), strings.TrimSpace(in.From)
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM rate_override r WHERE r.workspace_id=? AND r.provider=? AND r.model=? AND r.from_date=?
 AND r.id=(SELECT max(x.id) FROM rate_override x WHERE x.workspace_id=r.workspace_id AND x.provider=r.provider AND x.model=r.model AND x.from_date=r.from_date) AND r.rate IS NOT NULL`,
			c.WorkspaceID, prov, model, from).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n == 0 {
			return zero, nil, domain.Fail("not_found", "There is no rate of yours for that model and date", "model")
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO rate_override(workspace_id,provider,model,from_date,rate,note,by_id,at_ms) VALUES(?,?,?,?,NULL,'cleared',?,?)", c.WorkspaceID, prov, model, from, c.Actor.ID, s.nowMS()); err != nil {
			return zero, nil, err
		}
		card := pricing.Default()
		out := domain.RatesView{Card: s.cardInfo(card), Rates: card.Rates, Manual: []domain.ManualRate{}}
		ms, err := manualRates(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		for _, m := range ms {
			out.Manual = append(out.Manual, domain.ManualRate{Rate: m.rate, ByID: m.by, At: msStamp(m.at), Note: m.note})
		}
		return out, nil, nil
	})
}

type costEvent struct {
	id, provider, model, attemptID, sessionID, raw, granularity string
	occurred                                                    int64
	tokens                                                      domain.Tokens
	inclusive, conflict                                         bool
	replies                                                     int
}

func loadCostEvents(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]costEvent, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.provider,e.model,e.occurred_ms,e.fresh_input,e.cache_read,e.cache_write_5m,e.cache_write_1h,e.output,e.reasoning,
 e.inclusive,e.conflict,e.granularity,coalesce(e.replies,0),coalesce(e.attempt_id,''),coalesce(e.session_id,''),coalesce(o.raw,'{}')
 FROM usage_event e LEFT JOIN usage_observation o ON o.id=e.chosen_observation_id WHERE `+where+` ORDER BY e.rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []costEvent
	for rows.Next() {
		var e costEvent
		var f, cr, w5, w1, o, r sql.NullInt64
		var incl, conf int
		if err = rows.Scan(&e.id, &e.provider, &e.model, &e.occurred, &f, &cr, &w5, &w1, &o, &r, &incl, &conf, &e.granularity, &e.replies, &e.attemptID, &e.sessionID, &e.raw); err != nil {
			return nil, err
		}
		e.tokens = domain.Tokens{FreshInput: ptrInt(f), CacheRead: ptrInt(cr), CacheWrite5m: ptrInt(w5), CacheWrite1h: ptrInt(w1), Output: ptrInt(o), Reasoning: ptrInt(r)}
		e.inclusive, e.conflict = incl == 1, conf == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

// rawUsage pulls the provider's own usage object out of an observation's raw payload: collectors store
// {"usage": {...}}, others store the usage object itself.
func rawUsage(raw string) map[string]any {
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return map[string]any{}
	}
	if u, ok := m["usage"].(map[string]any); ok {
		return u
	}
	return m
}

type modelAcc struct {
	domain.ModelCost
	amount *big.Rat
	rates  map[string]pricing.Rate
	totals domain.Totals
}

func rateKey(r pricing.Rate) string {
	return r.Origin + "|" + r.From + "|" + r.Source + "|" + r.CheckedAt
}

// UsageCost estimates what a scope's usage would cost at API list prices, with its provenance.
func (s *Service) UsageCost(ctx context.Context, c domain.Context, q domain.CostQuery) (domain.CostSummary, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.CostSummary{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.CostSummary{}, err
	}
	return s.usageCostTx(ctx, tx, c, q)
}

// usageCostTx is UsageCost inside a transaction that has already authorized the caller.
func (s *Service) usageCostTx(ctx context.Context, tx *sql.Tx, c domain.Context, q domain.CostQuery) (domain.CostSummary, error) {
	var out domain.CostSummary
	if q.IssueID != "" && q.AttemptID != "" {
		return out, domain.Fail("validation_failed", "Give an issue or an attempt, not both", "issueId")
	}
	where, args := "e.workspace_id=?", []any{c.WorkspaceID}
	switch {
	case q.AttemptID != "":
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, q.AttemptID)
		if err != nil {
			return out, err
		}
		where += " AND e.attempt_id=?"
		args = append(args, a.id)
		out.IssueID = a.issueID
	case q.IssueID != "":
		i, err := get(ctx, tx, c, q.IssueID)
		if err != nil {
			return out, err
		}
		where += " AND e.issue_id=?"
		args = append(args, i.ID)
		out.IssueID = i.ID
	}
	return s.costOver(ctx, tx, c, where, args, out)
}

// costOver prices the events a WHERE clause selects. It is the whole cost engine; scopes and time
// windows (budgets) differ only in the clause they pass. out carries any fields the caller already set.
func (s *Service) costOver(ctx context.Context, tx *sql.Tx, c domain.Context, where string, args []any, out domain.CostSummary) (domain.CostSummary, error) {
	events, err := loadCostEvents(ctx, tx, where, args...)
	if err != nil {
		return out, err
	}
	// Which events are counted: a parent's inclusive report stands in for the children it contains.
	byAttempt := map[string][]costEvent{}
	for _, e := range events {
		byAttempt[e.attemptID] = append(byAttempt[e.attemptID], e)
	}
	contained := map[string]bool{}
	for attempt, list := range byAttempt {
		parents := map[string]string{}
		if attempt != "" {
			ps, err := tx.QueryContext(ctx, "SELECT id,coalesce(parent_id,'') FROM attempt_session WHERE attempt_id=?", attempt)
			if err != nil {
				return out, err
			}
			for ps.Next() {
				var id, parent string
				if err = ps.Scan(&id, &parent); err != nil {
					ps.Close()
					return out, err
				}
				parents[id] = parent
			}
			ps.Close()
		}
		var re []domain.RollupEvent
		for _, e := range list {
			sid := e.sessionID
			if attempt == "" {
				sid = ""
			}
			re = append(re, domain.RollupEvent{ID: e.id, SessionID: sid, Inclusive: e.inclusive, Conflict: e.conflict, Tokens: e.tokens})
		}
		_, cont := domain.Rollup(re, parents)
		for id := range cont {
			contained[id] = true
		}
	}

	card := pricing.Default()
	rates := append([]pricing.Rate{}, card.Rates...)
	ms, err := manualRates(ctx, tx, c.WorkspaceID)
	if err != nil {
		return out, err
	}
	for _, m := range ms {
		rates = append(rates, m.rate)
	}

	accs := map[string]*modelAcc{}
	total := new(big.Rat)
	anyAmount := false
	out.Models = []domain.ModelCost{}
	for _, e := range events {
		if contained[e.id] {
			out.Contained++
			continue
		}
		out.Events++
		prov := pricing.Provider(e.provider)
		key := prov + "|" + pricing.Model(e.model)
		a := accs[key]
		if a == nil {
			a = &modelAcc{amount: new(big.Rat), rates: map[string]pricing.Rate{}, totals: domain.NewTotals()}
			a.Provider, a.Model, a.Reasons = prov, pricing.Model(e.model), map[string]int{}
			accs[key] = a
		}
		a.Events++
		t, _ := domain.Rollup([]domain.RollupEvent{{ID: e.id, Tokens: e.tokens, Conflict: e.conflict}}, nil)
		a.totals.Merge(t)

		reason := func(m string) { a.Reasons[m]++ }
		at := time.UnixMilli(e.occurred)
		var rate *pricing.Rate
		if a.Model != "" {
			rate = pricing.Find(rates, prov, a.Model, at)
		}
		usage := rawUsage(e.raw)
		switch {
		case a.Model == "":
			a.Unpriced++
			reason("the source did not report a model")
			continue
		case rate == nil:
			a.Unpriced++
			reason("no rate for this model on " + at.UTC().Format("2006-01-02"))
			continue
		}
		if m := pricing.Modifier(usage); m != "" {
			a.Unpriced++
			reason(m)
			continue
		}
		use := *rate
		if e.granularity != domain.GranularityRequest && e.replies != 1 && use.OverTokens > 0 {
			// A summed batch has no per-request prompt length, so a length tier cannot be chosen: base prices, said so.
			use.OverTokens, use.High = 0, nil
			a.Approximate++
		}
		if !pricing.Stated(usage) {
			a.AssumedStandard++
		}
		quote := pricing.Estimate(use, pricing.Tokens{FreshInput: e.tokens.FreshInput, CacheRead: e.tokens.CacheRead, CacheWrite5m: e.tokens.CacheWrite5m, CacheWrite1h: e.tokens.CacheWrite1h, Output: e.tokens.Output})
		a.rates[rateKey(*rate)] = *rate
		switch quote.Status {
		case pricing.Complete:
			a.Priced++
		case pricing.Partial:
			a.Partial++
		default:
			a.Unpriced++
		}
		if len(quote.Missing) > 0 {
			reason("not reported: " + strings.Join(quote.Missing, ", "))
		}
		if len(quote.Unpriceable) > 0 {
			reason("no listed price for " + strings.Join(quote.Unpriceable, ", "))
		}
		if quote.Amount != nil {
			a.amount.Add(a.amount, quote.Amount)
			total.Add(total, quote.Amount)
			anyAmount = true
		}
	}

	keys := make([]string, 0, len(accs))
	for k := range accs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a := accs[k]
		m := a.ModelCost
		m.Tokens = a.totals.Finish()
		switch {
		case a.Priced+a.Partial == 0:
			m.Status = pricing.Unpriced
		case a.Partial == 0 && a.Unpriced == 0:
			m.Status = pricing.Complete
		default:
			m.Status = pricing.Partial
		}
		if a.Priced+a.Partial > 0 {
			v := pricing.Decimal(a.amount)
			m.Amount = &v
		}
		rk := make([]string, 0, len(a.rates))
		for r := range a.rates {
			rk = append(rk, r)
		}
		sort.Strings(rk)
		m.Rates = []pricing.Rate{}
		for _, r := range rk {
			m.Rates = append(m.Rates, a.rates[r])
		}
		out.Priced += m.Priced
		out.Partial += m.Partial
		out.Unpriced += m.Unpriced
		out.Models = append(out.Models, m)
	}
	out.Currency, out.Basis, out.Card = card.Currency, card.Basis, s.cardInfo(card)
	switch {
	case out.Events == 0:
		out.Status = "none"
	case out.Partial == 0 && out.Unpriced == 0:
		out.Status = pricing.Complete
	case anyAmount:
		out.Status = pricing.Partial
	default:
		out.Status = pricing.Unpriced
	}
	if anyAmount {
		v := pricing.Decimal(total)
		out.Amount = &v
	}
	out.Notes = costNotes(out)
	return out, nil
}

// costNotes are the plain-language caveats that go with a figure, so a screen cannot show it bare.
func costNotes(c domain.CostSummary) []string {
	n := []string{"An estimate of API list prices for these tokens. It is not an invoice, and a subscription is billed differently."}
	if c.Status == pricing.Partial || c.Status == pricing.Unpriced {
		n = append(n, fmt.Sprintf("%d of %d usage events could not be fully priced, so the amount is at least this much, not the whole cost.", c.Partial+c.Unpriced, c.Events))
	}
	assumed, approx := 0, 0
	for _, m := range c.Models {
		assumed += m.AssumedStandard
		approx += m.Approximate
	}
	if assumed > 0 {
		n = append(n, fmt.Sprintf("%d events did not say their service tier and were priced as standard.", assumed))
	}
	if approx > 0 {
		n = append(n, fmt.Sprintf("%d events are summed batches (for example imported from legacy tk) and were priced at the base tier because their individual prompt lengths are unknown.", approx))
	}
	if c.Card.AgeDays > 30 {
		n = append(n, fmt.Sprintf("The rate card was last checked %d days ago; provider prices may have changed.", c.Card.AgeDays))
	}
	return n
}
