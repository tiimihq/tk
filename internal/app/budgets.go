package app

import (
	"context"
	"database/sql"
	"errors"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Budget warnings (B039).
//
// A budget names what it governs (a scope and a metric), over what window, with a limit and a warning
// threshold. It only warns. Rules that every function here upholds:
//   - It never claims to stop anything: every status carries the observe-only statement.
//   - The measurement is the same one shown everywhere else (the usage ledger, priced by the cost engine),
//     over the policy's window, in the policy's own time zone.
//   - A level is never better than the evidence: at or past a threshold is proven by even a partial
//     measurement, but "below" with some use unmeasured is "unverified", not "ok".
//   - A change to a policy retires it and adds its replacement, so what was in force is always known.
//   - A warning is raised once per level per window and kept; a person acknowledges it.

const budgetCols = "id,scope,scope_id,metric,win,limit_value,warn_percent,timezone,note,created_by,created_ms,retired_ms,replaces"

// localZoneName is this machine's IANA zone, for policies that name none.
func localZoneName() string {
	if tz := os.Getenv("TZ"); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			name := link[i+len("zoneinfo/"):]
			if _, err := time.LoadLocation(name); err == nil {
				return name
			}
		}
	}
	return "UTC"
}

func scanBudget(row scanner) (domain.Budget, error) {
	var b domain.Budget
	var created int64
	var retired sql.NullInt64
	var replaces sql.NullString
	if err := row.Scan(&b.ID, &b.Scope, &b.ScopeID, &b.Metric, &b.Window, &b.Limit, &b.WarnPercent, &b.Timezone, &b.Note, &b.CreatedBy, &created, &retired, &replaces); err != nil {
		return b, err
	}
	b.CreatedAt = msStamp(created)
	if retired.Valid {
		v := msStamp(retired.Int64)
		b.RetiredAt = &v
	}
	if replaces.Valid {
		v := replaces.String
		b.Replaces = &v
	}
	return b, nil
}

func budgetLabel(ctx context.Context, tx *sql.Tx, workspaceID string, b domain.Budget) string {
	switch b.Scope {
	case domain.BudgetScopeWorkspace:
		return "the whole workspace"
	case domain.BudgetScopeIssue:
		var ident, title string
		if tx.QueryRowContext(ctx, "SELECT identifier,title FROM issue WHERE id=? AND workspace_id=?", b.ScopeID, workspaceID).Scan(&ident, &title) == nil {
			return ident + " " + title
		}
	case domain.BudgetScopeAgent:
		var name string
		if tx.QueryRowContext(ctx, "SELECT display_name FROM actor WHERE id=? AND workspace_id=?", b.ScopeID, workspaceID).Scan(&name) == nil {
			return name
		}
	}
	return b.ScopeID
}

func loadBudget(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Budget, error) {
	b, err := scanBudget(tx.QueryRowContext(ctx, "SELECT "+budgetCols+" FROM budget_policy WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return b, domain.Fail("not_found", "Budget not found", "id")
	}
	if err == nil {
		b.ScopeLabel = budgetLabel(ctx, tx, workspaceID, b)
	}
	return b, err
}

// SetBudget adds a policy. If one is already live for the same scope, metric and window it is retired
// and the new one records that it replaces it.
func (s *Service) SetBudget(ctx context.Context, c domain.Context, in domain.SetBudget) (domain.Budget, error) {
	return run(s, ctx, c, in.OperationID, "budget_set", in, func(tx *sql.Tx) (domain.Budget, *domain.Issue, error) {
		var zero domain.Budget
		norm, _, err := in.Normalize(localZoneName())
		if err != nil {
			return zero, nil, err
		}
		switch norm.Scope {
		case domain.BudgetScopeIssue:
			i, err := get(ctx, tx, c, norm.ScopeID)
			if err != nil {
				return zero, nil, err
			}
			norm.ScopeID = i.ID
		case domain.BudgetScopeAgent:
			var kind string
			err := tx.QueryRowContext(ctx, "SELECT kind FROM actor WHERE id=? AND workspace_id=?", norm.ScopeID, c.WorkspaceID).Scan(&kind)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != "agent") {
				return zero, nil, domain.Fail("validation_failed", "That is not an agent in this workspace", "scopeId")
			}
			if err != nil {
				return zero, nil, err
			}
		}
		now := s.nowMS()
		var replaces any
		var old string
		err = tx.QueryRowContext(ctx, "SELECT id FROM budget_policy WHERE workspace_id=? AND scope=? AND scope_id=? AND metric=? AND win=? AND retired_ms IS NULL", c.WorkspaceID, norm.Scope, norm.ScopeID, norm.Metric, norm.Window).Scan(&old)
		if err == nil {
			if _, err = tx.ExecContext(ctx, "UPDATE budget_policy SET retired_ms=?,retired_by=? WHERE id=?", now, c.Actor.ID, old); err != nil {
				return zero, nil, err
			}
			replaces = old
		} else if !errors.Is(err, sql.ErrNoRows) {
			return zero, nil, err
		}
		id := newID()
		if _, err = tx.ExecContext(ctx, `INSERT INTO budget_policy(id,workspace_id,scope,scope_id,metric,win,limit_value,warn_percent,timezone,note,created_by,created_ms,replaces) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, c.WorkspaceID, norm.Scope, norm.ScopeID, norm.Metric, norm.Window, norm.Limit, norm.WarnPercent, norm.Timezone, norm.Note, c.Actor.ID, now, replaces); err != nil {
			return zero, nil, err
		}
		b, err := loadBudget(ctx, tx, c.WorkspaceID, id)
		return b, nil, err
	})
}

// RetireBudget switches a policy off, keeping it and its alerts.
func (s *Service) RetireBudget(ctx context.Context, c domain.Context, in domain.RetireBudget) (domain.Budget, error) {
	return run(s, ctx, c, in.OperationID, "budget_retire", in, func(tx *sql.Tx) (domain.Budget, *domain.Issue, error) {
		var zero domain.Budget
		b, err := loadBudget(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if b.RetiredAt != nil {
			return zero, nil, domain.Fail("validation_failed", "That budget is already retired", "id")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE budget_policy SET retired_ms=?,retired_by=? WHERE id=?", s.nowMS(), c.Actor.ID, b.ID); err != nil {
			return zero, nil, err
		}
		out, err := loadBudget(ctx, tx, c.WorkspaceID, b.ID)
		return out, nil, err
	})
}

// measure prices or counts the policy's scope over its current window.
func (s *Service) measure(ctx context.Context, tx *sql.Tx, c domain.Context, b domain.Budget, now time.Time) (domain.BudgetStatus, int64, error) {
	st := domain.BudgetStatus{Budget: b, Enforcement: domain.ObserveOnly, Notes: []string{}}
	loc, err := time.LoadLocation(b.Timezone)
	if err != nil {
		loc = time.UTC
	}
	where, args := "e.workspace_id=?", []any{c.WorkspaceID}
	switch b.Scope {
	case domain.BudgetScopeIssue:
		where += " AND e.issue_id=?"
		args = append(args, b.ScopeID)
	case domain.BudgetScopeAgent:
		where += " AND e.attempt_id IN (SELECT id FROM attempt WHERE workspace_id=? AND actor_id=?)"
		args = append(args, c.WorkspaceID, b.ScopeID)
	}
	var windowStartMS int64
	if start, end, bounded := domain.WindowBounds(b.Window, loc, now); bounded {
		where += " AND e.occurred_ms>=? AND e.occurred_ms<?"
		args = append(args, start.UnixMilli(), end.UnixMilli())
		windowStartMS = start.UnixMilli()
		ss, es := stamp(start), stamp(end)
		st.WindowStart, st.WindowEnd = &ss, &es
	}
	cost, err := s.costOver(ctx, tx, c, where, args, domain.CostSummary{})
	if err != nil {
		return st, 0, err
	}
	m := domain.Measurement{Events: cost.Events, Complete: true}
	switch b.Metric {
	case domain.MetricTokens:
		var total int64
		unknown := 0
		for _, mc := range cost.Models {
			total += mc.Tokens.TotalInput() + mc.Tokens.Output
			for _, n := range mc.Tokens.Unknown {
				if n > unknown {
					unknown = n
				}
			}
		}
		m.Value, m.Unmeasured, m.Complete = itoa64(total), unknown, unknown == 0
	default:
		m.Value = "0.00"
		if cost.Amount != nil {
			m.Value = *cost.Amount
		}
		m.Unmeasured = cost.Partial + cost.Unpriced
		m.Complete = m.Unmeasured == 0
	}
	st.Measured = m
	limit, _ := new(big.Rat).SetString(b.Limit)
	value, _ := new(big.Rat).SetString(m.Value)
	st.Level = domain.Evaluate(limit, b.WarnPercent, value, m.Complete)
	if limit != nil && limit.Sign() > 0 && value != nil {
		f, _ := new(big.Rat).Quo(value, limit).Float64()
		st.Fraction = f
	}
	var newest sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT max(e.occurred_ms) FROM usage_event e WHERE "+where, args...).Scan(&newest); err != nil {
		return st, 0, err
	}
	if newest.Valid {
		v := msStamp(newest.Int64)
		st.ObservedThrough = &v
	}
	if !m.Complete {
		what := "tokens in some events were not reported"
		if b.Metric == domain.MetricEstimatedCost {
			what = "some events could not be priced"
		}
		st.Notes = append(st.Notes, "The figure is a lower bound: "+what+" ("+itoa64(int64(m.Unmeasured))+"), so the real amount may be higher.")
	}
	return st, windowStartMS, nil
}

func itoa64(n int64) string { return formatInt(n) }

func (s *Service) liveBudgets(ctx context.Context, tx *sql.Tx, workspaceID string) ([]domain.Budget, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+budgetCols+" FROM budget_policy WHERE workspace_id=? AND retired_ms IS NULL ORDER BY scope,metric,win,created_ms", workspaceID)
	if err != nil {
		return nil, err
	}
	var out []domain.Budget
	for rows.Next() {
		b, err := scanBudget(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, b)
	}
	rows.Close()
	for i := range out {
		out[i].ScopeLabel = budgetLabel(ctx, tx, workspaceID, out[i])
	}
	return out, nil
}

// Budgets lists the live policies with where each stands now.
func (s *Service) Budgets(ctx context.Context, c domain.Context) ([]domain.BudgetStatus, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	live, err := s.liveBudgets(ctx, tx, c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	now := time.UnixMilli(s.nowMS())
	out := []domain.BudgetStatus{}
	for _, b := range live {
		st, _, err := s.measure(ctx, tx, c, b, now)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// EvaluateBudgets is the background pass: it records a warning the first time a policy reaches a level in
// a window. It reads usage and writes only alerts; it never touches work.
func (s *Service) EvaluateBudgets(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT workspace_id FROM budget_policy WHERE retired_ms IS NULL")
	if err != nil {
		return err
	}
	var workspaces []string
	for rows.Next() {
		var w string
		if err = rows.Scan(&w); err != nil {
			rows.Close()
			return err
		}
		workspaces = append(workspaces, w)
	}
	rows.Close()
	for _, w := range workspaces {
		if err := s.evaluateWorkspaceBudgets(ctx, w); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) evaluateWorkspaceBudgets(ctx context.Context, workspaceID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	sys, err := s.systemContext(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	live, err := s.liveBudgets(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	now, fired := time.UnixMilli(s.nowMS()), false
	for _, b := range live {
		st, windowStart, err := s.measure(ctx, tx, sys, b, now)
		if err != nil {
			return err
		}
		if st.Level != domain.LevelApproaching && st.Level != domain.LevelExceeded {
			continue
		}
		complete := 0
		if st.Measured.Complete {
			complete = 1
		}
		res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO budget_alert(workspace_id,policy_id,window_start_ms,level,value,complete,at_ms) VALUES(?,?,?,?,?,?,?)",
			workspaceID, b.ID, windowStart, st.Level, st.Measured.Value, complete, s.nowMS())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			fired = true
			alertID, _ := res.LastInsertId()
			people, err := s.activeHumans(ctx, tx, workspaceID, "")
			if err != nil {
				return err
			}
			what := "is approaching its limit"
			if st.Level == domain.LevelExceeded {
				what = "is over its limit"
			}
			if _, err = s.raise(ctx, tx, workspaceID, notice{kind: domain.InboxBudgetAlert, recipients: people, subjectKind: "budget_alert", subjectID: itoa64(alertID), dedupe: itoa64(alertID),
				summary: "The " + b.Window + " " + strings.ReplaceAll(b.Metric, "_", " ") + " budget for " + budgetLabel(ctx, tx, workspaceID, b) + " " + what,
				detail:  map[string]any{"policyId": b.ID, "level": st.Level, "alertId": alertID}}); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if fired {
		s.feed.notify()
	}
	return nil
}

func scanAlert(ctx context.Context, tx *sql.Tx, workspaceID string, row scanner) (domain.BudgetAlert, error) {
	var a domain.BudgetAlert
	var at, windowMS int64
	var complete int
	if err := row.Scan(&a.ID, &a.PolicyID, &windowMS, &a.Level, &a.Value, &complete, &at); err != nil {
		return a, err
	}
	a.Complete, a.At = complete == 1, msStamp(at)
	if windowMS != 0 {
		v := msStamp(windowMS)
		a.WindowStart = &v
	}
	var ackBy sql.NullString
	var ackAt sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT by_id,at_ms FROM budget_alert_ack WHERE alert_id=?", a.ID).Scan(&ackBy, &ackAt)
	if err == nil {
		a.Ack = &domain.BudgetAlertAck{ByID: ackBy.String, At: msStamp(ackAt.Int64)}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	b, err := loadBudget(ctx, tx, workspaceID, a.PolicyID)
	a.Budget = b
	return a, err
}

const alertCols = "id,policy_id,window_start_ms,level,value,complete,at_ms"

// BudgetAlerts lists warnings, unacknowledged first and newest first within each.
func (s *Service) BudgetAlerts(ctx context.Context, c domain.Context) ([]domain.BudgetAlert, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+alertCols+" FROM budget_alert a WHERE workspace_id=? ORDER BY (SELECT count(*) FROM budget_alert_ack k WHERE k.alert_id=a.id), id DESC LIMIT 100", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var p string
		var w, at int64
		var l, v string
		var cm int
		if err = rows.Scan(&id, &p, &w, &l, &v, &cm, &at); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []domain.BudgetAlert{}
	for _, id := range ids {
		a, err := scanAlert(ctx, tx, c.WorkspaceID, tx.QueryRowContext(ctx, "SELECT "+alertCols+" FROM budget_alert WHERE id=?", id))
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// AckBudgetAlert records that a person has seen a warning.
func (s *Service) AckBudgetAlert(ctx context.Context, c domain.Context, in domain.AckAlert) (domain.BudgetAlert, error) {
	return run(s, ctx, c, in.OperationID, "budget_ack", in, func(tx *sql.Tx) (domain.BudgetAlert, *domain.Issue, error) {
		var zero domain.BudgetAlert
		if c.Actor.Kind != "human" {
			return zero, nil, domain.Fail("permission_denied", "Only a person acknowledges a budget warning", "id")
		}
		a, err := scanAlert(ctx, tx, c.WorkspaceID, tx.QueryRowContext(ctx, "SELECT "+alertCols+" FROM budget_alert WHERE id=? AND workspace_id=?", in.ID, c.WorkspaceID))
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil, domain.Fail("not_found", "Alert not found", "id")
		}
		if err != nil {
			return zero, nil, err
		}
		if a.Ack != nil {
			return a, nil, nil
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO budget_alert_ack(alert_id,by_id,at_ms) VALUES(?,?,?)", a.ID, c.Actor.ID, s.nowMS()); err != nil {
			return zero, nil, err
		}
		out, err := scanAlert(ctx, tx, c.WorkspaceID, tx.QueryRowContext(ctx, "SELECT "+alertCols+" FROM budget_alert WHERE id=?", a.ID))
		return out, nil, err
	})
}
