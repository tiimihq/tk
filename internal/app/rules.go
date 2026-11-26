package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Readiness rules and rule templates (B028). The rules of the feature are in docs/tiimi-readiness-rules.md and
// domain/rules.go; this file stores them, reports their effect and adopts presets.
//
// What every function here upholds:
//   - Only a person defines, changes, archives or adopts a rule. Anyone who may read issues may read rules.
//   - A rule only ever adds a requirement; nothing here can remove or relax a built-in one.
//   - Saving a rule says what it means for work that is already Ready (its impact), and saves it either way.
//   - Rules are archived, never deleted; every change is an append-only event.
//   - Readiness reads the active rules through facts(), the one place every client's answer comes from.

func newRuleID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "rule_" + hex.EncodeToString(b[:])
}

const ruleCols = "id,name,description,when_json,requires,message,preset_id,preset_version,archived_ms,revision,created_ms,created_by,updated_ms"

func scanRule(row scanner) (domain.Rule, error) {
	var r domain.Rule
	var when, requires string
	var pid sql.NullString
	var pver, archived sql.NullInt64
	var created, updated int64
	if err := row.Scan(&r.ID, &r.Name, &r.Description, &when, &requires, &r.Message, &pid, &pver, &archived, &r.Revision, &created, &r.CreatedBy, &updated); err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(when), &r.When)
	r.When = r.When.Normalized()
	if json.Unmarshal([]byte(requires), &r.Requires) != nil || r.Requires == nil {
		r.Requires = []string{}
	}
	if pid.Valid {
		r.AdoptedFrom = &domain.PresetRef{ID: pid.String, Version: int(pver.Int64)}
	}
	r.Stale = []string{}
	r.Archived = archived.Valid
	r.CreatedAt, r.UpdatedAt = msStamp(created), msStamp(updated)
	return r, nil
}

func loadRule(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Rule, error) {
	r, err := scanRule(tx.QueryRowContext(ctx, "SELECT "+ruleCols+" FROM readiness_rule WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.Fail("not_found", "Rule not found", "id")
	}
	return r, err
}

// loadActiveRules is what readiness reads. Rules whose custom field targets have gone stale are returned
// as they are; evaluation skips a target it cannot find.
func loadActiveRules(ctx context.Context, tx *sql.Tx, workspaceID string) ([]domain.Rule, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+ruleCols+" FROM readiness_rule WHERE workspace_id=? AND archived_ms IS NULL ORDER BY lower(name), id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func addRuleEvent(ctx context.Context, tx *sql.Tx, c domain.Context, r domain.Rule, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO readiness_rule_event(workspace_id,rule_id,at_ms,actor_id,kind,revision,detail) VALUES(?,?,?,?,?,?,?)", c.WorkspaceID, r.ID, at, c.Actor.ID, kind, r.Revision, string(raw))
	return err
}

func ruleUnique(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") && strings.Contains(err.Error(), "readiness_rule") {
		return domain.Fail("already_exists", "An active rule already has that name; choose another or archive the other", "name")
	}
	return err
}

// markStale fills Rule.Stale: custom field targets that are missing or archived.
func markStale(r *domain.Rule, defs []domain.FieldDef) {
	r.Stale = []string{}
	for _, t := range r.Requires {
		if !strings.HasPrefix(t, domain.CustomRequirementPrefix) {
			continue
		}
		id := strings.TrimPrefix(t, domain.CustomRequirementPrefix)
		ok := false
		for _, d := range defs {
			if d.ID == id && !d.Archived {
				ok = true
			}
		}
		if !ok {
			r.Stale = append(r.Stale, t)
		}
	}
}

// checkRule validates a rule against the workspace as it is now: every project exists, every custom field
// target exists and is active. It returns the rule with its values normalised and every fault found.
func (s *Service) checkRule(ctx context.Context, tx *sql.Tx, c domain.Context, r domain.Rule, earlier []domain.Problem) (domain.Rule, error) {
	problems := append([]domain.Problem{}, earlier...)
	var p []domain.Problem
	r.When, p = domain.ValidateWhen(r.When)
	problems = append(problems, p...)
	r.Requires, p = domain.ValidateRequires(r.Requires)
	problems = append(problems, p...)
	for _, id := range r.When.ProjectIDs {
		if _, err := loadProject(ctx, tx, c.WorkspaceID, id); err != nil {
			if isCode(err, "not_found") {
				problems = append(problems, domain.Problem{Field: "when.projectIds", Code: "not_found", Message: "There is no project " + id})
			} else {
				return r, err
			}
		}
	}
	defs, err := loadFieldDefs(ctx, tx, c.WorkspaceID)
	if err != nil {
		return r, err
	}
	for _, t := range r.Requires {
		if !strings.HasPrefix(t, domain.CustomRequirementPrefix) {
			continue
		}
		id := strings.TrimPrefix(t, domain.CustomRequirementPrefix)
		found := false
		for _, d := range defs {
			if d.ID == id {
				found = true
				if d.Archived {
					problems = append(problems, domain.Problem{Field: "requires", Code: "invalid_state", Message: "The custom field " + d.Label + " is archived; a rule cannot require it"})
				}
			}
		}
		if !found {
			problems = append(problems, domain.Problem{Field: "requires", Code: "not_found", Message: "There is no custom field " + id})
		}
	}
	if len(problems) > 0 {
		return r, domain.ProblemsError(problems)
	}
	return r, nil
}

func writeRule(ctx context.Context, tx *sql.Tx, workspaceID string, r domain.Rule, createdBy string, create bool, now int64) error {
	when, _ := json.Marshal(r.When)
	requires, _ := json.Marshal(r.Requires)
	if create {
		var pid, pver any
		if r.AdoptedFrom != nil {
			pid, pver = r.AdoptedFrom.ID, r.AdoptedFrom.Version
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO readiness_rule(id,workspace_id,name,description,when_json,requires,message,preset_id,preset_version,archived_ms,revision,created_ms,created_by,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,NULL,1,?,?,?)",
			r.ID, workspaceID, r.Name, r.Description, string(when), string(requires), r.Message, pid, pver, now, createdBy, now)
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE readiness_rule SET name=?,description=?,when_json=?,requires=?,message=?,revision=revision+1,updated_ms=? WHERE id=? AND workspace_id=?",
		r.Name, r.Description, string(when), string(requires), r.Message, now, r.ID, workspaceID)
	return err
}

const maxImpactScan = 2000

// ruleImpact counts the Ready issues the stored rule would stop passing, by evaluating each one with the
// rules as they now are (the caller has just written the rule in the same transaction).
func (s *Service) ruleImpact(ctx context.Context, tx *sql.Tx, workspaceID, ruleID string) (domain.RuleImpact, error) {
	out := domain.RuleImpact{Examples: []string{}}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.workspace_id=? AND i.status='ready' ORDER BY i.identifier LIMIT ?", workspaceID, maxImpactScan)
	if err != nil {
		return out, err
	}
	var issues []domain.Issue
	for rows.Next() {
		i, err := scan(rows)
		if err != nil {
			rows.Close()
			return out, err
		}
		issues = append(issues, i)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	for _, i := range issues {
		f, err := facts(ctx, tx, i)
		if err != nil {
			return out, err
		}
		if i.Type == domain.TypeEpic || f.HasChildren {
			continue
		}
		for _, m := range domain.EvaluateReady(i, f).Missing {
			if m.Rule == ruleID {
				out.ReadyIssues++
				if len(out.Examples) < domain.MaxImpactExamples {
					out.Examples = append(out.Examples, i.Identifier)
				}
				break
			}
		}
	}
	return out, nil
}

func (s *Service) ruleResult(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.RuleResult, error) {
	r, err := loadRule(ctx, tx, workspaceID, id)
	if err != nil {
		return domain.RuleResult{}, err
	}
	defs, err := loadFieldDefs(ctx, tx, workspaceID)
	if err != nil {
		return domain.RuleResult{}, err
	}
	markStale(&r, defs)
	impact := domain.RuleImpact{Examples: []string{}}
	if !r.Archived {
		if impact, err = s.ruleImpact(ctx, tx, workspaceID, id); err != nil {
			return domain.RuleResult{}, err
		}
	}
	return domain.RuleResult{Rule: r, Impact: impact}, nil
}

func (s *Service) countRules(ctx context.Context, tx *sql.Tx, workspaceID string) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM readiness_rule WHERE workspace_id=?", workspaceID).Scan(&n)
	return n, err
}

// CreateRule defines a rule. Only a person does. The result says how many Ready issues it would stop passing.
func (s *Service) CreateRule(ctx context.Context, c domain.Context, in domain.CreateRule) (domain.RuleResult, error) {
	if err := requireHuman(c); err != nil {
		return domain.RuleResult{}, err
	}
	return run(s, ctx, c, in.OperationID, "rule_create", in, func(tx *sql.Tx) (domain.RuleResult, *domain.Issue, error) {
		var zero domain.RuleResult
		n, err := s.countRules(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		if n >= domain.MaxRules {
			return zero, nil, domain.Fail("limit_reached", "A workspace holds at most 100 rules, archived ones included", "name")
		}
		return s.insertRule(ctx, tx, c, domain.Rule{ID: newRuleID(), Name: in.Name, Description: in.Description, When: in.When, Requires: in.Requires, Message: in.Message}, domain.RuleEventCreated, map[string]any{"name": in.Name})
	})
}

func (s *Service) insertRule(ctx context.Context, tx *sql.Tx, c domain.Context, r domain.Rule, kind string, detail map[string]any) (domain.RuleResult, *domain.Issue, error) {
	var zero domain.RuleResult
	var problems []domain.Problem
	keep := func(err error) {
		if err != nil {
			problems = append(problems, asProblem(err, "name"))
		}
	}
	var err error
	r.Name, err = domain.ValidRuleName(r.Name)
	keep(err)
	r.Description, err = domain.ValidRuleDesc(r.Description)
	keep(err)
	r.Message, err = domain.ValidRuleMessage(r.Message)
	keep(err)
	if r, err = s.checkRule(ctx, tx, c, r, problems); err != nil {
		return zero, nil, err
	}
	now := s.nowMS()
	if err = writeRule(ctx, tx, c.WorkspaceID, r, c.Actor.ID, true, now); err != nil {
		return zero, nil, ruleUnique(err)
	}
	r.Revision = 1
	if err = addRuleEvent(ctx, tx, c, r, kind, detail, now); err != nil {
		return zero, nil, err
	}
	out, err := s.ruleResult(ctx, tx, c.WorkspaceID, r.ID)
	return out, nil, err
}

// AdoptRule creates a rule from a built-in rule template. The new rule is independent of the template.
func (s *Service) AdoptRule(ctx context.Context, c domain.Context, in domain.AdoptRule) (domain.RuleResult, error) {
	if err := requireHuman(c); err != nil {
		return domain.RuleResult{}, err
	}
	p, ok := domain.PresetByID(in.PresetID)
	if !ok {
		return domain.RuleResult{}, domain.Fail("not_found", "There is no rule template "+in.PresetID, "presetId")
	}
	return run(s, ctx, c, in.OperationID, "rule_adopt", in, func(tx *sql.Tx) (domain.RuleResult, *domain.Issue, error) {
		var zero domain.RuleResult
		n, err := s.countRules(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		if n >= domain.MaxRules {
			return zero, nil, domain.Fail("limit_reached", "A workspace holds at most 100 rules, archived ones included", "name")
		}
		name := p.Name
		if strings.TrimSpace(in.Name) != "" {
			name = in.Name
		}
		r := domain.Rule{ID: newRuleID(), Name: name, Description: p.Description, When: p.When, Requires: append([]string{}, p.Requires...), Message: p.Message, AdoptedFrom: &domain.PresetRef{ID: p.ID, Version: p.Version}}
		return s.insertRule(ctx, tx, c, r, domain.RuleEventAdopted, map[string]any{"preset": p.ID, "version": p.Version, "name": name})
	})
}

// UpdateRule changes the named fields of an active rule.
func (s *Service) UpdateRule(ctx context.Context, c domain.Context, in domain.UpdateRule) (domain.RuleResult, error) {
	if err := requireHuman(c); err != nil {
		return domain.RuleResult{}, err
	}
	return run(s, ctx, c, in.OperationID, "rule_update", in, func(tx *sql.Tx) (domain.RuleResult, *domain.Issue, error) {
		var zero domain.RuleResult
		before, err := loadRule(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, relabel(err, "id")
		}
		if before.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Rule changed; reload and reconcile your edit", "expectedRevision")
		}
		if before.Archived {
			return zero, nil, domain.Fail("invalid_state", "This rule is archived. Restore it to change it.", "id")
		}
		r := before
		var problems []domain.Problem
		keep := func(field string, err error) {
			if err != nil {
				problems = append(problems, asProblem(err, field))
			}
		}
		if in.Name != nil {
			r.Name, err = domain.ValidRuleName(*in.Name)
			keep("name", err)
		}
		if in.Description != nil {
			r.Description, err = domain.ValidRuleDesc(*in.Description)
			keep("description", err)
		}
		if in.Message != nil {
			r.Message, err = domain.ValidRuleMessage(*in.Message)
			keep("message", err)
		}
		if in.When != nil {
			r.When = *in.When
		}
		if in.Requires != nil {
			r.Requires = *in.Requires
		}
		if r, err = s.checkRule(ctx, tx, c, r, problems); err != nil {
			return zero, nil, err
		}
		changed := ruleChanges(before, r)
		if len(changed) == 0 {
			out, err := s.ruleResult(ctx, tx, c.WorkspaceID, before.ID)
			return out, nil, err
		}
		now := s.nowMS()
		if err = writeRule(ctx, tx, c.WorkspaceID, r, c.Actor.ID, false, now); err != nil {
			return zero, nil, ruleUnique(err)
		}
		r.Revision = before.Revision + 1
		if err = addRuleEvent(ctx, tx, c, r, domain.RuleEventUpdated, map[string]any{"changed": changed}, now); err != nil {
			return zero, nil, err
		}
		out, err := s.ruleResult(ctx, tx, c.WorkspaceID, r.ID)
		return out, nil, err
	})
}

func ruleChanges(a, b domain.Rule) []string {
	var out []string
	for _, p := range []struct {
		name string
		x, y any
	}{{"name", a.Name, b.Name}, {"description", a.Description, b.Description}, {"when", a.When, b.When}, {"requires", a.Requires, b.Requires}, {"message", a.Message, b.Message}} {
		if !reflect.DeepEqual(p.x, p.y) {
			out = append(out, p.name)
		}
	}
	return out
}

func (s *Service) setRuleArchived(ctx context.Context, c domain.Context, in domain.RuleRef, archive bool) (domain.RuleResult, error) {
	if err := requireHuman(c); err != nil {
		return domain.RuleResult{}, err
	}
	op, kind := "rule_restore", domain.RuleEventRestored
	if archive {
		op, kind = "rule_archive", domain.RuleEventArchived
	}
	return run(s, ctx, c, in.OperationID, op, in, func(tx *sql.Tx) (domain.RuleResult, *domain.Issue, error) {
		var zero domain.RuleResult
		r, err := loadRule(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, relabel(err, "id")
		}
		if r.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Rule changed; reload and reconcile", "expectedRevision")
		}
		if r.Archived == archive {
			if archive {
				return zero, nil, domain.Fail("invalid_state", "This rule is already archived", "id")
			}
			return zero, nil, domain.Fail("invalid_state", "This rule is not archived", "id")
		}
		now := s.nowMS()
		var at any
		if archive {
			at = now
		}
		if _, err = tx.ExecContext(ctx, "UPDATE readiness_rule SET archived_ms=?,revision=revision+1,updated_ms=? WHERE id=?", at, now, r.ID); err != nil {
			return zero, nil, ruleUnique(err)
		}
		r.Revision++
		if err = addRuleEvent(ctx, tx, c, r, kind, map[string]any{}, now); err != nil {
			return zero, nil, err
		}
		out, err := s.ruleResult(ctx, tx, c.WorkspaceID, r.ID)
		return out, nil, err
	})
}

func (s *Service) ArchiveRule(ctx context.Context, c domain.Context, in domain.RuleRef) (domain.RuleResult, error) {
	return s.setRuleArchived(ctx, c, in, true)
}

func (s *Service) RestoreRule(ctx context.Context, c domain.Context, in domain.RuleRef) (domain.RuleResult, error) {
	return s.setRuleArchived(ctx, c, in, false)
}

// ListRules returns rules, active first by name, each marked stale where a custom field target has gone.
func (s *Service) ListRules(ctx context.Context, c domain.Context, q domain.RuleQuery) ([]domain.Rule, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	where := "workspace_id=?"
	if !q.IncludeArchived {
		where += " AND archived_ms IS NULL"
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+ruleCols+" FROM readiness_rule WHERE "+where+" ORDER BY archived_ms IS NOT NULL, lower(name), id", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	defs, err := loadFieldDefs(ctx, tx, c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Rule, 0, len(list))
	for _, r := range list {
		markStale(&r, defs)
		out = append(out, r)
	}
	return out, nil
}

// GetRule returns one rule with its impact on Ready work as it stands now.
func (s *Service) GetRule(ctx context.Context, c domain.Context, id string) (domain.RuleResult, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.RuleResult{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.RuleResult{}, err
	}
	out, err := s.ruleResult(ctx, tx, c.WorkspaceID, id)
	return out, relabel(err, "id")
}

// RulePresets lists the built-in rule templates. They are the same for everyone.
func (s *Service) RulePresets(ctx context.Context, c domain.Context) ([]domain.RulePreset, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	out := make([]domain.RulePreset, 0, len(domain.RulePresets))
	for _, p := range domain.RulePresets {
		p.When = p.When.Normalized()
		out = append(out, p)
	}
	return out, nil
}

// RuleEvents is the append-only history of one rule, newest first.
func (s *Service) RuleEvents(ctx context.Context, c domain.Context, id string) ([]domain.RuleEvent, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	if _, err = loadRule(ctx, tx, c.WorkspaceID, id); err != nil {
		return nil, relabel(err, "id")
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,rule_id,at_ms,actor_id,kind,revision,detail FROM readiness_rule_event WHERE workspace_id=? AND rule_id=? ORDER BY id DESC LIMIT ?", c.WorkspaceID, id, domain.MaxRuleEventsOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RuleEvent{}
	for rows.Next() {
		var e domain.RuleEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.RuleID, &at, &e.ActorID, &e.Kind, &e.Revision, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// schemaRules is what an agent learns about the active rules.
func schemaRules(ctx context.Context, tx *sql.Tx, workspaceID string) ([]domain.SchemaRule, error) {
	rules, err := loadActiveRules(ctx, tx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.SchemaRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, domain.SchemaRule{ID: r.ID, Name: r.Name, Description: r.Description, When: r.When, Requires: r.Requires, Message: r.Message})
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}
