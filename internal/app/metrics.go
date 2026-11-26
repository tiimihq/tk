package app

import (
	"context"
	"database/sql"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

// Metrics (B040). One read transaction gathers the recorded events a window covers into row sets; the report's
// figures and the drill-down lists are both built from those same rows, so a count and its records cannot
// disagree. Nothing here writes, and nothing is cached: a figure is as fresh as the events.
//
// The definitions are in domain.MetricDefinitions and docs/tiimi-metrics.md.

// mIssue is the issue a row is about.
type mIssue struct{ id, identifier, title, typ string }

type acceptedRow struct {
	issue        mIssue
	submissionID string
	atMS         int64
	mode         string // who did the work that was accepted: human or agent
	reopened     bool   // the accepted submission was reopened afterwards
	startMS      *int64 // the issue's first attempt start
}

type responseRow struct {
	issue              mIssue
	submissionID, kind string
	atMS, submittedMS  int64
	mode               string
}

type pendingRow struct {
	issue        mIssue
	submissionID string
	submittedMS  int64
	mode         string
}

type metricAttempt struct {
	issue            mIssue
	attemptID, state string
	endedMS          int64
	mode             string
}

type transitionRow struct {
	issue  mIssue
	atMS   int64
	merged bool
}

// metricRows are the records of one report.
type metricRows struct {
	accepted    []acceptedRow
	responses   []responseRow
	pending     []pendingRow
	attempts    []metricAttempt
	canceled    []transitionRow
	closedNoRev []transitionRow
	// cost and forecast hold per-accepted-issue results, in the order of accepted.
	cost     []costRow
	forecast []forecastRow
}

type costRow struct {
	status string
	amount *string
}

type forecastRow struct{ baseline, current string }

// issueFilter is the part of a WHERE clause that narrows the work looked at. i is the issue alias; kind is the SQL
// that yields the executor's kind for the row (empty when the row has none to filter on).
func issueFilter(q domain.MetricsQuery, kind string) (string, []any) {
	var sb strings.Builder
	var args []any
	if q.ProjectID != "" {
		sb.WriteString(" AND i.project_id=?")
		args = append(args, q.ProjectID)
	}
	if q.Type != "" {
		sb.WriteString(" AND i.type=?")
		args = append(args, q.Type)
	}
	if q.Executor != "" && kind != "" {
		sb.WriteString(" AND " + kind + "=?")
		args = append(args, q.Executor)
	}
	return sb.String(), args
}

func (q mQuery) filtered() bool { return q.ProjectID != "" || q.Type != "" || q.Executor != "" }

type mQuery struct {
	domain.MetricsQuery
	w   domain.Window
	now int64
}

func tooMany(n int) error {
	if n <= domain.MaxMetricsIssues {
		return nil
	}
	return domain.Fail("window_too_large", "More than 5,000 issues are in this window; choose a shorter window or add a filter. A report never counts a part of the work and calls it all.", "to")
}

func (s *Service) collectAccepted(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) ([]acceptedRow, error) {
	f, fargs := issueFilter(q.MetricsQuery, "a.kind")
	args := append([]any{c.WorkspaceID, q.w.FromMS, q.w.ToMS}, fargs...)
	rows, err := tx.QueryContext(ctx, `SELECT e.issue_id,i.identifier,i.title,i.type,e.submission_id,e.at_ms,a.kind
 FROM review_event e JOIN issue i ON i.id=e.issue_id JOIN submission s ON s.id=e.submission_id
 JOIN attempt t ON t.id=s.attempt_id JOIN actor a ON a.id=t.actor_id
 WHERE e.workspace_id=? AND e.kind='accepted' AND e.at_ms>=? AND e.at_ms<?`+f+` ORDER BY e.at_ms,e.id`, args...)
	if err != nil {
		return nil, err
	}
	latest := map[string]acceptedRow{}
	for rows.Next() {
		var r acceptedRow
		if err = rows.Scan(&r.issue.id, &r.issue.identifier, &r.issue.title, &r.issue.typ, &r.submissionID, &r.atMS, &r.mode); err != nil {
			rows.Close()
			return nil, err
		}
		latest[r.issue.id] = r // ordered by time, so the last one wins: an issue accepted twice counts once
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = tooMany(len(latest)); err != nil {
		return nil, err
	}
	out := make([]acceptedRow, 0, len(latest))
	for _, r := range latest {
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM review_event WHERE submission_id=? AND kind='reopened'", r.submissionID).Scan(&n); err != nil {
			return nil, err
		}
		r.reopened = n > 0
		var start sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT min(started_ms) FROM attempt WHERE issue_id=?", r.issue.id).Scan(&start); err != nil {
			return nil, err
		}
		if start.Valid {
			v := start.Int64
			r.startMS = &v
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].atMS != out[j].atMS {
			return out[i].atMS > out[j].atMS
		}
		return out[i].issue.id < out[j].issue.id
	})
	return out, nil
}

func (s *Service) collectResponses(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) ([]responseRow, error) {
	f, fargs := issueFilter(q.MetricsQuery, "a.kind")
	args := append([]any{c.WorkspaceID, q.w.FromMS, q.w.ToMS}, fargs...)
	rows, err := tx.QueryContext(ctx, `SELECT e.submission_id,e.issue_id,i.identifier,i.title,i.type,e.kind,e.at_ms,s.submitted_ms,a.kind
 FROM review_event e JOIN issue i ON i.id=e.issue_id JOIN submission s ON s.id=e.submission_id
 JOIN attempt t ON t.id=s.attempt_id JOIN actor a ON a.id=t.actor_id
 WHERE e.workspace_id=? AND e.kind IN ('accepted','returned','withdrawn') AND e.at_ms>=? AND e.at_ms<?`+f+` ORDER BY e.at_ms DESC,e.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []responseRow
	for rows.Next() {
		var r responseRow
		if err = rows.Scan(&r.submissionID, &r.issue.id, &r.issue.identifier, &r.issue.title, &r.issue.typ, &r.kind, &r.atMS, &r.submittedMS, &r.mode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, tooMany(len(out))
}

func (s *Service) collectPending(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) ([]pendingRow, error) {
	f, fargs := issueFilter(q.MetricsQuery, "a.kind")
	args := append([]any{c.WorkspaceID}, fargs...)
	rows, err := tx.QueryContext(ctx, `SELECT s.id,s.issue_id,i.identifier,i.title,i.type,s.submitted_ms,a.kind
 FROM submission s JOIN issue i ON i.id=s.issue_id JOIN attempt t ON t.id=s.attempt_id JOIN actor a ON a.id=t.actor_id
 WHERE s.workspace_id=? AND s.state='pending'`+f+` ORDER BY s.submitted_ms,s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pendingRow
	for rows.Next() {
		var r pendingRow
		if err = rows.Scan(&r.submissionID, &r.issue.id, &r.issue.identifier, &r.issue.title, &r.issue.typ, &r.submittedMS, &r.mode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) collectAttempts(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) ([]metricAttempt, error) {
	f, fargs := issueFilter(q.MetricsQuery, "a.kind")
	args := append([]any{c.WorkspaceID, q.w.FromMS, q.w.ToMS}, fargs...)
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.issue_id,i.identifier,i.title,i.type,t.state,t.ended_ms,a.kind
 FROM attempt t JOIN issue i ON i.id=t.issue_id JOIN actor a ON a.id=t.actor_id
 WHERE t.workspace_id=? AND t.ended_ms>=? AND t.ended_ms<? AND t.state IN ('succeeded','failed','canceled','interrupted')`+f+` ORDER BY t.ended_ms DESC,t.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metricAttempt
	for rows.Next() {
		var r metricAttempt
		if err = rows.Scan(&r.attemptID, &r.issue.id, &r.issue.identifier, &r.issue.title, &r.issue.typ, &r.state, &r.endedMS, &r.mode); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, tooMany(len(out))
}

// collectTransitions finds issues that moved into canceled or done inside the window, from the issue history: the
// revision where the status became the new one. A later edit of a done issue is not a transition.
func (s *Service) collectTransitions(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) (canceled, closedNoReview []transitionRow, err error) {
	f, fargs := issueFilter(q.MetricsQuery, "ex.kind")
	args := append([]any{c.WorkspaceID}, fargs...)
	rows, err := tx.QueryContext(ctx, `SELECT x.issue_id,i.identifier,i.title,i.type,x.st,x.at_ms,coalesce(x.at,'')
 FROM (SELECT h.issue_id AS issue_id, json_extract(h.snapshot,'$.status') AS st, h.at_ms AS at_ms, json_extract(h.snapshot,'$.updatedAt') AS at,
        (SELECT json_extract(p.snapshot,'$.status') FROM history p WHERE p.issue_id=h.issue_id AND p.revision=h.revision-1) AS prev
       FROM history h) x
 JOIN issue i ON i.id=x.issue_id LEFT JOIN actor ex ON ex.id=i.executor_id
 WHERE x.st IN ('canceled','done') AND coalesce(x.prev,'')<>x.st AND i.workspace_id=?`+f+` ORDER BY x.issue_id`, args...)
	if err != nil {
		return nil, nil, err
	}
	type cand struct {
		r  transitionRow
		st string
	}
	var cands []cand
	for rows.Next() {
		var r transitionRow
		var st, at string
		var atMS sql.NullInt64
		if err = rows.Scan(&r.issue.id, &r.issue.identifier, &r.issue.title, &r.issue.typ, &st, &atMS, &at); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if atMS.Valid {
			r.atMS = atMS.Int64 // when the revision was committed
		} else {
			// Revisions from before schema 28 carry no commit time; the snapshot's own updatedAt places them.
			t, perr := time.Parse(time.RFC3339Nano, at)
			if perr != nil {
				continue // a revision with no usable time cannot be placed in a window; it is not guessed
			}
			r.atMS = t.UnixMilli()
		}
		if r.atMS >= q.w.FromMS && r.atMS < q.w.ToMS {
			cands = append(cands, cand{r, st})
		}
	}
	if err = rows.Close(); err != nil {
		return nil, nil, err
	}
	merged := map[string]bool{}
	mrows, err := tx.QueryContext(ctx, "SELECT duplicate_id FROM issue_merge WHERE workspace_id=? AND at_ms>=? AND at_ms<?", c.WorkspaceID, q.w.FromMS, q.w.ToMS)
	if err != nil {
		return nil, nil, err
	}
	for mrows.Next() {
		var id string
		if err = mrows.Scan(&id); err != nil {
			mrows.Close()
			return nil, nil, err
		}
		merged[id] = true
	}
	if err = mrows.Close(); err != nil {
		return nil, nil, err
	}
	for _, cd := range cands {
		if cd.st == domain.StatusCanceled {
			cd.r.merged = merged[cd.r.issue.id]
			canceled = append(canceled, cd.r)
			continue
		}
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM review_event WHERE issue_id=? AND kind='accepted' AND at_ms<=?", cd.r.issue.id, cd.r.atMS).Scan(&n); err != nil {
			return nil, nil, err
		}
		if n == 0 {
			closedNoReview = append(closedNoReview, cd.r)
		}
	}
	if err = tooMany(len(canceled) + len(closedNoReview)); err != nil {
		return nil, nil, err
	}
	return canceled, closedNoReview, nil
}

// priceAccepted gives each accepted issue's whole recorded cost.
func (s *Service) priceAccepted(ctx context.Context, tx *sql.Tx, c domain.Context, accepted []acceptedRow) ([]costRow, error) {
	out := make([]costRow, 0, len(accepted))
	for _, a := range accepted {
		sum, err := s.usageCostTx(ctx, tx, c, domain.CostQuery{IssueID: a.issue.id})
		if err != nil {
			return nil, err
		}
		out = append(out, costRow{status: sum.Status, amount: sum.Amount})
	}
	return out, nil
}

// compareForecasts classifies each accepted issue's original and current forecast against recorded token use.
func (s *Service) compareForecasts(ctx context.Context, tx *sql.Tx, c domain.Context, accepted []acceptedRow) ([]forecastRow, error) {
	out := make([]forecastRow, 0, len(accepted))
	for _, a := range accepted {
		all, err := loadForecasts(ctx, tx, a.issue.id)
		if err != nil {
			return nil, err
		}
		var cur, base *domain.Forecast
		for i := range all { // newest first
			if all[i].Status != domain.ForecastActive {
				continue
			}
			f := all[i]
			if cur == nil {
				cur = &f
			}
			b := all[i]
			base = &b
		}
		obs, err := s.observedOf(ctx, tx, c, a.issue.id)
		if err != nil {
			return nil, err
		}
		out = append(out, forecastRow{baseline: forecastPosition(base, obs), current: forecastPosition(cur, obs)})
	}
	return out, nil
}

// forecastPosition is where observed use stands, with "none" for no forecast and a "+floor" suffix when the use
// observed was incomplete, so "within" is never promised.
func forecastPosition(f *domain.Forecast, obs domain.Observed) string {
	a := domain.Assess(f, obs)
	p := a.Position
	if (p == domain.PositionWithin || p == domain.PositionOverLikely || p == domain.PositionOverHigh) && !obs.Complete {
		p += "+floor"
	}
	return p
}

func (s *Service) newMQuery(q domain.MetricsQuery) (mQuery, error) {
	w, err := q.Normalize()
	if err != nil {
		return mQuery{}, err
	}
	return mQuery{MetricsQuery: q, w: w, now: s.nowMS()}, nil
}

// MetricsDefinitions says what every figure means.
func (s *Service) MetricsDefinitions(ctx context.Context, c domain.Context) ([]domain.MetricDefinition, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	return domain.MetricDefinitions(), nil
}

// Metrics reports every panel for a window.
func (s *Service) Metrics(ctx context.Context, c domain.Context, in domain.MetricsQuery) (domain.MetricsReport, error) {
	var zero domain.MetricsReport
	q, err := s.newMQuery(in)
	if err != nil {
		return zero, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	var rows metricRows
	if rows.accepted, err = s.collectAccepted(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rows.responses, err = s.collectResponses(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rows.pending, err = s.collectPending(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rows.attempts, err = s.collectAttempts(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rows.canceled, rows.closedNoRev, err = s.collectTransitions(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rows.cost, err = s.priceAccepted(ctx, tx, c, rows.accepted); err != nil {
		return zero, err
	}
	if rows.forecast, err = s.compareForecasts(ctx, tx, c, rows.accepted); err != nil {
		return zero, err
	}
	rep := domain.MetricsReport{Version: domain.MetricsVersion, Filters: in,
		Window:      domain.MetricsWindow{From: msStamp(q.w.FromMS), To: msStamp(q.w.ToMS)},
		GeneratedAt: msStamp(q.now), Notes: []string{}}
	rep.Delivery, rep.Cycle = deliveryPanel(rows), cyclePanel(rows)
	rep.Review, rep.Agents = reviewPanel(rows, q), agentPanel(rows)
	rep.CostPerAcc, rep.Forecast = costPanel(rows), forecastPanel(rows)
	if rep.Commitment, err = s.commitmentPanel(ctx, tx, c, q); err != nil {
		return zero, err
	}
	if rep.Usage, err = s.usagePanel(ctx, tx, c, q); err != nil {
		return zero, err
	}
	rep.Empty = len(rows.accepted)+len(rows.responses)+len(rows.attempts)+len(rows.canceled)+len(rows.closedNoRev)+len(rep.Commitment.Sprints)+rep.Usage.Cost.Events+rep.Usage.Unattributed == 0
	rep.Notes = reportNotes(q)
	return rep, nil
}

func reportNotes(q mQuery) []string {
	n := []string{"Every figure is computed from recorded events and can be listed as the records behind it (metrics.records).",
		"Nothing here ranks people, agents or models, and nothing claims that AI made work faster: the work is not comparable enough for that."}
	if q.filtered() {
		n = append(n, "A project, type or executor filter narrows delivery, cycle, review, agents, cost of accepted work and forecasts. Sprint commitment is never narrowed. Usage is narrowed by project, type and (for usage tied to an attempt) executor, and usage charged to no issue is left out.")
	}
	return n
}

func deliveryPanel(r metricRows) domain.DeliveryPanel {
	p := domain.DeliveryPanel{ByType: map[string]int{}, ByExecutor: map[string]int{}}
	for _, a := range r.accepted {
		p.Accepted++
		p.ByType[a.issue.typ]++
		p.ByExecutor[a.mode]++
		if a.reopened {
			p.ReopenedSince++
		}
	}
	p.StillAccepted = p.Accepted - p.ReopenedSince
	p.Canceled, p.ClosedWithoutReview = len(r.canceled), len(r.closedNoRev)
	for _, t := range r.canceled {
		if t.merged {
			p.Merged++
		}
	}
	return p
}

func cycleOf(a acceptedRow) (int64, bool) {
	if a.startMS == nil || a.atMS < *a.startMS {
		return 0, false
	}
	return a.atMS - *a.startMS, true
}

func cyclePanel(r metricRows) domain.CyclePanel {
	var p domain.CyclePanel
	var vals []int64
	for _, a := range r.accepted {
		if d, ok := cycleOf(a); ok {
			vals = append(vals, d)
		} else {
			p.Unmeasured++
		}
	}
	p.Spread = domain.SpreadOf(vals)
	return p
}

func reviewPanel(r metricRows, q mQuery) domain.ReviewPanel {
	p := domain.ReviewPanel{AsOf: msStamp(q.now)}
	var delays, ages []int64
	for _, x := range r.responses {
		switch x.kind {
		case "accepted":
			p.Accepted++
		case "returned":
			p.Returned++
		case "withdrawn":
			p.Withdrawn++
			continue
		}
		if d := x.atMS - x.submittedMS; d >= 0 {
			delays = append(delays, d)
		}
	}
	p.Delay = domain.SpreadOf(delays)
	p.ReturnRate = domain.Ratio{Num: p.Returned, Den: p.Accepted + p.Returned}
	reopened := 0
	for _, a := range r.accepted {
		if a.reopened {
			reopened++
		}
	}
	p.ReopenRate = domain.Ratio{Num: reopened, Den: len(r.accepted)}
	for _, x := range r.pending {
		p.Pending++
		if d := q.now - x.submittedMS; d >= 0 {
			ages = append(ages, d)
		}
	}
	p.PendingAge = domain.SpreadOf(ages)
	return p
}

func agentPanel(r metricRows) domain.AgentPanel {
	p := domain.AgentPanel{Attempts: map[string]int{"succeeded": 0, "failed": 0, "interrupted": 0, "canceled": 0}}
	for _, a := range r.attempts {
		if a.mode != "agent" {
			p.HumanAttempts++
			continue
		}
		p.Total++
		p.Attempts[a.state]++
	}
	for _, x := range r.responses {
		if x.mode != "agent" {
			continue
		}
		switch x.kind {
		case "accepted":
			p.ReviewedAccepted++
		case "returned":
			p.ReviewedReturned++
		}
	}
	return p
}

func ratOf(s *string) *big.Rat {
	if s == nil {
		return nil
	}
	r, ok := new(big.Rat).SetString(*s)
	if !ok {
		return nil
	}
	return r
}

func costPanel(r metricRows) domain.CostPerAcceptedPanel {
	card := pricing.Default()
	p := domain.CostPerAcceptedPanel{Issues: len(r.accepted), Currency: card.Currency, Basis: card.Basis}
	complete, floor := new(big.Rat), new(big.Rat)
	anyFloor := false
	for _, c := range r.cost {
		switch c.status {
		case pricing.Complete:
			p.Complete++
			if v := ratOf(c.amount); v != nil {
				complete.Add(complete, v)
				floor.Add(floor, v)
				anyFloor = true
			}
		case pricing.Partial:
			p.Partial++
			if v := ratOf(c.amount); v != nil {
				floor.Add(floor, v)
				anyFloor = true
			}
		case pricing.Unpriced:
			p.Unpriced++
		default:
			p.NoUsage++
		}
	}
	if p.Complete > 0 {
		t := pricing.Decimal(complete)
		avg := pricing.Decimal(new(big.Rat).Quo(complete, new(big.Rat).SetInt64(int64(p.Complete))))
		p.CompleteTotal, p.Average = &t, &avg
	}
	if anyFloor {
		f := pricing.Decimal(floor)
		p.FloorTotal = &f
	}
	return p
}

func tally(a *domain.ForecastAccuracy, pos string) {
	floor := strings.HasSuffix(pos, "+floor")
	pos = strings.TrimSuffix(pos, "+floor")
	switch pos {
	case domain.PositionNone:
		a.None++
	case domain.PositionUnknown:
		a.Unknown++
	case domain.PositionWithin:
		a.Within++
	case domain.PositionOverLikely:
		a.OverLikely++
	case domain.PositionOverHigh:
		a.OverHigh++
	}
	if floor {
		a.IncompleteObserved++
	}
}

func forecastPanel(r metricRows) domain.ForecastPanel {
	p := domain.ForecastPanel{Accepted: len(r.accepted)}
	for _, f := range r.forecast {
		tally(&p.Baseline, f.baseline)
		tally(&p.Current, f.current)
	}
	return p
}

func (s *Service) commitmentPanel(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) (domain.CommitmentPanel, error) {
	p := domain.CommitmentPanel{Sprints: []domain.SprintCommitment{}, Notes: []string{"Human points are shown apart from agent work and are never combined with it, with tokens or with money."}}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM sprint WHERE workspace_id=? AND state='closed' AND closed_ms>=? AND closed_ms<? ORDER BY closed_ms,id", c.WorkspaceID, q.w.FromMS, q.w.ToMS)
	if err != nil {
		return p, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return p, err
		}
		ids = append(ids, id)
	}
	if err = rows.Close(); err != nil {
		return p, err
	}
	for _, id := range ids {
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, id)
		if err != nil {
			return p, err
		}
		cl, err := s.loadClose(ctx, tx, id)
		if err != nil {
			return p, err
		}
		if cl == nil {
			continue
		}
		closed := ""
		if sp.ClosedAt != nil {
			closed = *sp.ClosedAt
		}
		p.Sprints = append(p.Sprints, domain.SprintCommitment{SprintID: id, Name: sp.Name, ClosedAt: closed,
			CommittedHumanPoints: cl.Committed.HumanPoints, CompletedHumanPoints: cl.Completed.HumanPoints,
			CommittedHumanIssues: cl.Committed.HumanIssues, CompletedHumanIssues: cl.Completed.HumanIssues, HumanUnpointed: cl.Committed.HumanUnpointed,
			CommittedAgentIssues: cl.Committed.AgentIssues, CompletedAgentIssues: cl.Completed.AgentIssues,
			Added: len(cl.Added), Removed: len(cl.Removed), EstimateChanges: len(cl.Estimates), Reassigned: len(cl.Reassigned)})
	}
	return p, nil
}

func (s *Service) usagePanel(ctx context.Context, tx *sql.Tx, c domain.Context, q mQuery) (domain.UsagePanel, error) {
	p := domain.UsagePanel{Filtered: q.filtered()}
	where, args := "e.workspace_id=? AND e.occurred_ms>=? AND e.occurred_ms<?", []any{c.WorkspaceID, q.w.FromMS, q.w.ToMS}
	if q.ProjectID != "" || q.Type != "" {
		sub, sargs := "SELECT i.id FROM issue i WHERE i.workspace_id=?", []any{c.WorkspaceID}
		if q.ProjectID != "" {
			sub += " AND i.project_id=?"
			sargs = append(sargs, q.ProjectID)
		}
		if q.Type != "" {
			sub += " AND i.type=?"
			sargs = append(sargs, q.Type)
		}
		where += " AND e.issue_id IN (" + sub + ")"
		args = append(args, sargs...)
	}
	if q.Executor != "" {
		where += " AND e.attempt_id IN (SELECT t.id FROM attempt t JOIN actor a ON a.id=t.actor_id WHERE a.kind=?)"
		args = append(args, q.Executor)
	}
	cost, err := s.costOver(ctx, tx, c, where, args, domain.CostSummary{})
	if err != nil {
		return p, err
	}
	p.Cost = cost
	if !q.filtered() {
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM usage_event WHERE workspace_id=? AND issue_id IS NULL AND occurred_ms>=? AND occurred_ms<?", c.WorkspaceID, q.w.FromMS, q.w.ToMS).Scan(&p.Unattributed); err != nil {
			return p, err
		}
	}
	return p, nil
}

// MetricRecords lists the records behind one figure, newest first. Its total is the figure's count.
func (s *Service) MetricRecords(ctx context.Context, c domain.Context, in domain.MetricsRecordsQuery) (domain.MetricRecords, error) {
	var zero domain.MetricRecords
	w, limit, offset, err := in.Normalize()
	if err != nil {
		return zero, err
	}
	q := mQuery{MetricsQuery: in.MetricsQuery, w: w, now: s.nowMS()}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	var all []domain.MetricRecord
	switch in.Metric {
	case domain.MetricAccepted, domain.MetricCycleTime, domain.MetricReopenedSince, domain.MetricCostPerAccepted, domain.MetricForecast:
		acc, err := s.collectAccepted(ctx, tx, c, q)
		if err != nil {
			return zero, err
		}
		var costs []costRow
		var fcs []forecastRow
		if in.Metric == domain.MetricCostPerAccepted {
			if costs, err = s.priceAccepted(ctx, tx, c, acc); err != nil {
				return zero, err
			}
		}
		if in.Metric == domain.MetricForecast {
			if fcs, err = s.compareForecasts(ctx, tx, c, acc); err != nil {
				return zero, err
			}
		}
		for i, a := range acc {
			rec := domain.MetricRecord{Metric: in.Metric, IssueID: a.issue.id, Identifier: a.issue.identifier, Title: a.issue.title, At: msStamp(a.atMS), SubmissionID: a.submissionID, Label: a.mode}
			switch in.Metric {
			case domain.MetricCycleTime:
				d, ok := cycleOf(a)
				if !ok {
					continue
				}
				rec.DurationMS = &d
				if a.reopened {
					rec.Note = "reopened since"
				}
			case domain.MetricReopenedSince:
				if !a.reopened {
					continue
				}
			case domain.MetricCostPerAccepted:
				rec.Label, rec.Amount = costs[i].status, costs[i].amount
			case domain.MetricForecast:
				rec.Label = "original: " + fcs[i].baseline + "; current: " + fcs[i].current
			}
			all = append(all, rec)
		}
	case domain.MetricReviewResponse, domain.MetricReturned:
		rs, err := s.collectResponses(ctx, tx, c, q)
		if err != nil {
			return zero, err
		}
		for _, x := range rs {
			if in.Metric == domain.MetricReturned && x.kind != "returned" {
				continue
			}
			rec := domain.MetricRecord{Metric: in.Metric, IssueID: x.issue.id, Identifier: x.issue.identifier, Title: x.issue.title, At: msStamp(x.atMS), SubmissionID: x.submissionID, Label: x.kind + " (" + x.mode + "'s work)"}
			if d := x.atMS - x.submittedMS; x.kind != "withdrawn" && d >= 0 {
				rec.DurationMS = &d
			}
			all = append(all, rec)
		}
	case domain.MetricReviewPending:
		ps, err := s.collectPending(ctx, tx, c, q)
		if err != nil {
			return zero, err
		}
		for _, x := range ps {
			d := q.now - x.submittedMS
			all = append(all, domain.MetricRecord{Metric: in.Metric, IssueID: x.issue.id, Identifier: x.issue.identifier, Title: x.issue.title, At: msStamp(x.submittedMS), SubmissionID: x.submissionID, Label: x.mode + "'s work", DurationMS: &d})
		}
	case domain.MetricAgentAttempts:
		as, err := s.collectAttempts(ctx, tx, c, q)
		if err != nil {
			return zero, err
		}
		for _, x := range as {
			if x.mode == "agent" {
				all = append(all, domain.MetricRecord{Metric: in.Metric, IssueID: x.issue.id, Identifier: x.issue.identifier, Title: x.issue.title, At: msStamp(x.endedMS), AttemptID: x.attemptID, Label: x.state})
			}
		}
	case domain.MetricCanceled, domain.MetricClosedNoReview:
		cn, cl, err := s.collectTransitions(ctx, tx, c, q)
		if err != nil {
			return zero, err
		}
		list := cn
		if in.Metric == domain.MetricClosedNoReview {
			list = cl
		}
		for _, x := range list {
			label := "canceled"
			if x.merged {
				label = "merged duplicate"
			}
			if in.Metric == domain.MetricClosedNoReview {
				label = "done, no acceptance on record"
			}
			all = append(all, domain.MetricRecord{Metric: in.Metric, IssueID: x.issue.id, Identifier: x.issue.identifier, Title: x.issue.title, At: msStamp(x.atMS), Label: label})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].At != all[j].At {
			return all[i].At > all[j].At
		}
		return all[i].IssueID < all[j].IssueID
	})
	out := domain.MetricRecords{Metric: in.Metric, Total: len(all), Offset: offset, Limit: limit, Records: []domain.MetricRecord{}}
	if offset < len(all) {
		end := offset + limit
		if end > len(all) {
			end = len(all)
		}
		out.Records = all[offset:end]
	}
	return out, nil
}
