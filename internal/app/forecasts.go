package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

// Forecasts (B038).
//
// A forecast is a stated expectation of a task's cumulative consumption: a person's range, an agent's
// proposal, or an explicit Unknown. Rules that every function here upholds:
//   - It is optional and never gates Ready; nothing about readiness reads it.
//   - It is never derived from story points, and recorded usage, rate-card cost, billing and budgets
//     stay separate things shown beside it.
//   - Revisions are appended. The first active one is the planning baseline and is never overwritten;
//     a person who revises must say why.
//   - An agent can only propose. A proposal changes nothing until a person adopts it, which appends a
//     new active revision; dismissing it keeps the record.
//   - Each revision records what it was written against (brief revision, executor, model, rate card,
//     and the usage already observed), so it can be read in its context later.

const forecastCols = `id,issue_id,revision,kind,status,basis,by_id,at_ms,method,confidence,tokens_low,tokens_likely,tokens_high,cost_low,cost_likely,cost_high,
 assumptions,reason,brief_revision,executor_id,profile_revision,model,card_version,observed_tokens,observed_complete,adopted_from`

func nullStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func scanForecast(row scanner) (domain.Forecast, error) {
	var f domain.Forecast
	var at int64
	var tl, tk, th, obs, prof sql.NullInt64
	var cl, ck, ch, exec, adopted sql.NullString
	var assumptions string
	var brief int64
	var complete int
	if err := row.Scan(&f.ID, &f.IssueID, &f.Revision, &f.Kind, &f.Status, &f.Basis, &f.ByID, &at, &f.Method, &f.Confidence, &tl, &tk, &th, &cl, &ck, &ch,
		&assumptions, &f.Reason, &brief, &exec, &prof, &f.Model, &f.CardVersion, &obs, &complete, &adopted); err != nil {
		return f, err
	}
	f.At = msStamp(at)
	f.Tokens = domain.Range{Low: ptrInt(tl), Likely: ptrInt(tk), High: ptrInt(th)}
	str := func(v sql.NullString) *string {
		if !v.Valid {
			return nil
		}
		s := v.String
		return &s
	}
	f.Cost = domain.CostRange{Low: str(cl), Likely: str(ck), High: str(ch)}
	_ = json.Unmarshal([]byte(assumptions), &f.Assumptions)
	if f.Assumptions == nil {
		f.Assumptions = []string{}
	}
	f.BriefRevision = formatInt(brief)
	f.ExecutorID, f.AdoptedFrom = str(exec), str(adopted)
	if prof.Valid {
		n := int(prof.Int64)
		f.ProfileRevision = &n
	}
	f.ObservedTokens, f.ObservedComplete = ptrInt(obs), complete == 1
	return f, nil
}

func formatInt(n int64) string { return strconv.FormatInt(n, 10) }

// observedOf is the use recorded for an issue so far: input of every kind plus output.
func (s *Service) observedOf(ctx context.Context, tx *sql.Tx, c domain.Context, issueID string) (domain.Observed, error) {
	u, err := s.usageSummaryTx(ctx, tx, c, domain.UsageQuery{IssueID: issueID})
	if err != nil {
		return domain.Observed{}, err
	}
	return domain.Observed{Tokens: u.Totals.TotalInput() + u.Totals.Output, Complete: u.Totals.Complete, Events: u.Totals.Events}, nil
}

func loadForecasts(ctx context.Context, tx *sql.Tx, issueID string) ([]domain.Forecast, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+forecastCols+" FROM forecast WHERE issue_id=? ORDER BY revision DESC", issueID)
	if err != nil {
		return nil, err
	}
	var out []domain.Forecast
	for rows.Next() {
		f, err := scanForecast(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	rows.Close()
	for i := range out {
		var d domain.ForecastDecision
		var at int64
		err := tx.QueryRowContext(ctx, "SELECT kind,by_id,at_ms,note FROM forecast_decision WHERE forecast_id=?", out[i].ID).Scan(&d.Kind, &d.ByID, &at, &d.Note)
		if err == nil {
			d.At = msStamp(at)
			out[i].Decision = &d
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return out, nil
}

// SetForecast records a forecast, or an agent's proposal, for an issue.
func (s *Service) SetForecast(ctx context.Context, c domain.Context, in domain.SetForecast) (domain.Forecast, error) {
	return run(s, ctx, c, in.OperationID, "forecast_set", in, func(tx *sql.Tx) (domain.Forecast, *domain.Issue, error) {
		var zero domain.Forecast
		norm, err := in.Normalize(c.Actor.Kind)
		if err != nil {
			return zero, nil, err
		}
		issue, err := get(ctx, tx, c, norm.IssueID)
		if err != nil {
			return zero, nil, err
		}
		existing, err := loadForecasts(ctx, tx, issue.ID)
		if err != nil {
			return zero, nil, err
		}
		status := domain.ForecastActive
		if c.Actor.Kind == "agent" {
			status = domain.ForecastProposed
		}
		hasActive := false
		for _, f := range existing {
			if f.Status == domain.ForecastActive {
				hasActive = true
			}
		}
		if status == domain.ForecastActive && hasActive && norm.Reason == "" {
			return zero, nil, domain.Fail("validation_failed", "Say why this revises the earlier forecast; the original plan is kept and the reason is part of its history", "reason")
		}
		observed, err := s.observedOf(ctx, tx, c, issue.ID)
		if err != nil {
			return zero, nil, err
		}
		var profileRev sql.NullInt64
		model := norm.Model
		if issue.ExecutorID != nil {
			var pm string
			var pr int64
			if err = tx.QueryRowContext(ctx, "SELECT revision,model FROM execution_profile WHERE agent_id=? ORDER BY revision DESC LIMIT 1", *issue.ExecutorID).Scan(&pr, &pm); err == nil {
				profileRev = sql.NullInt64{Int64: pr, Valid: true}
				if model == "" {
					model = pm
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return zero, nil, err
			}
		}
		card := ""
		if norm.Cost.Low != nil || norm.Cost.Likely != nil || norm.Cost.High != nil {
			card = pricing.Default().Version
		}
		var maxRev sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT max(revision) FROM forecast WHERE issue_id=?", issue.ID).Scan(&maxRev); err != nil {
			return zero, nil, err
		}
		id, now := newID(), s.nowMS()
		assumptions, _ := json.Marshal(append([]string{}, norm.Assumptions...))
		complete := 0
		if observed.Complete {
			complete = 1
		}
		var exec any
		if issue.ExecutorID != nil {
			exec = *issue.ExecutorID
		}
		var prof any
		if profileRev.Valid {
			prof = profileRev.Int64
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO forecast(id,workspace_id,issue_id,revision,kind,status,basis,by_id,at_ms,method,confidence,tokens_low,tokens_likely,tokens_high,cost_low,cost_likely,cost_high,
 assumptions,reason,brief_revision,executor_id,profile_revision,model,card_version,observed_tokens,observed_complete) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, c.WorkspaceID, issue.ID, maxRev.Int64+1, norm.Kind, status, norm.Basis, c.Actor.ID, now, norm.Method, norm.Confidence,
			nullInt(norm.Tokens.Low), nullInt(norm.Tokens.Likely), nullInt(norm.Tokens.High), nullStrPtr(norm.Cost.Low), nullStrPtr(norm.Cost.Likely), nullStrPtr(norm.Cost.High),
			string(assumptions), norm.Reason, issue.Revision, exec, prof, model, card, observed.Tokens, complete); err != nil {
			return zero, nil, err
		}
		f, err := scanForecast(tx.QueryRowContext(ctx, "SELECT "+forecastCols+" FROM forecast WHERE id=?", id))
		return f, nil, err
	})
}

// Forecasts returns everything about one issue's forecasting, with where observed use stands.
func (s *Service) Forecasts(ctx context.Context, c domain.Context, issueRef string) (domain.ForecastView, error) {
	var out domain.ForecastView
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	issue, err := get(ctx, tx, c, issueRef)
	if err != nil {
		return out, err
	}
	all, err := loadForecasts(ctx, tx, issue.ID)
	if err != nil {
		return out, err
	}
	out.IssueID, out.Revisions, out.Proposals = issue.ID, all, []domain.Forecast{}
	if out.Revisions == nil {
		out.Revisions = []domain.Forecast{}
	}
	for i := range all { // newest first
		f := all[i]
		if f.Status == domain.ForecastActive {
			if out.Current == nil {
				cur := f
				out.Current = &cur
			}
			base := f
			out.Baseline = &base // keeps being overwritten until the oldest active one is reached
		}
		if f.Status == domain.ForecastProposed && f.Decision == nil {
			out.Proposals = append(out.Proposals, f)
		}
	}
	if out.Observed, err = s.observedOf(ctx, tx, c, issue.ID); err != nil {
		return out, err
	}
	out.Assessment = domain.Assess(out.Current, out.Observed)
	if out.Current != nil && (out.Current.Cost.Low != nil || out.Current.Cost.Likely != nil || out.Current.Cost.High != nil) {
		cost, err := s.usageCostTx(ctx, tx, c, domain.CostQuery{IssueID: issue.ID})
		if err != nil {
			return out, err
		}
		out.Cost = &domain.CostComparison{Forecast: out.Current.Cost, ForecastCardVersion: out.Current.CardVersion, Recorded: cost.Amount, RecordedStatus: cost.Status}
	}
	return out, nil
}

func loadForecast(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Forecast, error) {
	f, err := scanForecast(tx.QueryRowContext(ctx, "SELECT "+forecastCols+" FROM forecast WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return f, domain.Fail("not_found", "Forecast not found", "id")
	}
	return f, err
}

func openProposal(ctx context.Context, tx *sql.Tx, c domain.Context, id string) (domain.Forecast, error) {
	if c.Actor.Kind != "human" {
		return domain.Forecast{}, domain.Fail("permission_denied", "Only a person can decide on a proposal", "id")
	}
	f, err := loadForecast(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return f, err
	}
	if f.Status != domain.ForecastProposed {
		return f, domain.Fail("validation_failed", "That forecast is not a proposal", "id")
	}
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM forecast_decision WHERE forecast_id=?", id).Scan(&n); err != nil {
		return f, err
	}
	if n > 0 {
		return f, domain.Fail("already_decided", "That proposal has already been decided", "id")
	}
	return f, nil
}

// AdoptForecast makes an agent's proposal the current forecast by appending an active revision.
func (s *Service) AdoptForecast(ctx context.Context, c domain.Context, in domain.ForecastRef) (domain.Forecast, error) {
	return run(s, ctx, c, in.OperationID, "forecast_adopt", in, func(tx *sql.Tx) (domain.Forecast, *domain.Issue, error) {
		var zero domain.Forecast
		p, err := openProposal(ctx, tx, c, in.ID)
		if err != nil {
			return zero, nil, err
		}
		note := strings.TrimSpace(in.Note)
		if len(note) > 500 {
			return zero, nil, domain.Fail("validation_failed", "note is at most 500 characters", "note")
		}
		issue, err := get(ctx, tx, c, p.IssueID)
		if err != nil {
			return zero, nil, err
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "INSERT INTO forecast_decision(workspace_id,forecast_id,kind,by_id,at_ms,note) VALUES(?,?,'adopted',?,?,?)", c.WorkspaceID, p.ID, c.Actor.ID, now, note); err != nil {
			return zero, nil, err
		}
		var maxRev int64
		if err = tx.QueryRowContext(ctx, "SELECT max(revision) FROM forecast WHERE issue_id=?", p.IssueID).Scan(&maxRev); err != nil {
			return zero, nil, err
		}
		reason := note
		if reason == "" {
			reason = "Adopted the proposal"
		}
		assumptions, _ := json.Marshal(p.Assumptions)
		complete := 0
		if p.ObservedComplete {
			complete = 1
		}
		var exec, prof, obs any
		if p.ExecutorID != nil {
			exec = *p.ExecutorID
		}
		if p.ProfileRevision != nil {
			prof = *p.ProfileRevision
		}
		if p.ObservedTokens != nil {
			obs = *p.ObservedTokens
		}
		id := newID()
		// The adopted revision keeps the proposal's own context (brief revision, observed use) because that is what its numbers mean.
		if _, err = tx.ExecContext(ctx, `INSERT INTO forecast(id,workspace_id,issue_id,revision,kind,status,basis,by_id,at_ms,method,confidence,tokens_low,tokens_likely,tokens_high,cost_low,cost_likely,cost_high,
 assumptions,reason,brief_revision,executor_id,profile_revision,model,card_version,observed_tokens,observed_complete,adopted_from) VALUES(?,?,?,?,?,'active',?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, c.WorkspaceID, p.IssueID, maxRev+1, domain.ForecastAgentProposed, p.Basis, c.Actor.ID, now, p.Method, p.Confidence,
			nullInt(p.Tokens.Low), nullInt(p.Tokens.Likely), nullInt(p.Tokens.High), nullStrPtr(p.Cost.Low), nullStrPtr(p.Cost.Likely), nullStrPtr(p.Cost.High),
			string(assumptions), reason, issue.Revision, exec, prof, p.Model, p.CardVersion, obs, complete, p.ID); err != nil {
			return zero, nil, err
		}
		f, err := scanForecast(tx.QueryRowContext(ctx, "SELECT "+forecastCols+" FROM forecast WHERE id=?", id))
		return f, nil, err
	})
}

// DismissForecast records that a person decided not to adopt a proposal. The proposal is kept.
func (s *Service) DismissForecast(ctx context.Context, c domain.Context, in domain.ForecastRef) (domain.Forecast, error) {
	return run(s, ctx, c, in.OperationID, "forecast_dismiss", in, func(tx *sql.Tx) (domain.Forecast, *domain.Issue, error) {
		var zero domain.Forecast
		p, err := openProposal(ctx, tx, c, in.ID)
		if err != nil {
			return zero, nil, err
		}
		note := strings.TrimSpace(in.Note)
		if len(note) > 500 {
			return zero, nil, domain.Fail("validation_failed", "note is at most 500 characters", "note")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO forecast_decision(workspace_id,forecast_id,kind,by_id,at_ms,note) VALUES(?,?,'dismissed',?,?,?)", c.WorkspaceID, p.ID, c.Actor.ID, s.nowMS(), note); err != nil {
			return zero, nil, err
		}
		f, err := loadForecast(ctx, tx, c.WorkspaceID, p.ID)
		if err != nil {
			return zero, nil, err
		}
		fs, err := loadForecasts(ctx, tx, f.IssueID)
		if err != nil {
			return zero, nil, err
		}
		for _, x := range fs {
			if x.ID == f.ID {
				return x, nil, nil
			}
		}
		return f, nil, nil
	})
}
