package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Teammates (B023): people and agents as actors with stable identity.
//
//   - An actor's ID never changes and nothing is ever deleted; deactivating keeps all history.
//   - An agent's model, harness and limits are execution profile *revisions*, append-only, and
//     each claim records the revision it ran under, so changing a model preserves history.
//   - A deactivated actor cannot act, claim, or be newly assigned work; claims it held end
//     safely, and the work still assigned to it is returned so a person can reassign it.
//   - Every change here is a person's decision. Agents cannot create or reconfigure teammates,
//     which would let an agent widen its own limits.

const teammateCols = "id,kind,coalesce(display_name,''),role,active,steward_id,origin,deactivated_at,deactivated_by,deactivation_reason"

func scanTeammate(row scanner) (domain.Teammate, error) {
	var t domain.Teammate
	var active int
	err := row.Scan(&t.ID, &t.Kind, &t.Name, &t.Role, &active, &t.StewardID, &t.Origin, &t.DeactivatedAt, &t.DeactivatedBy, &t.DeactivationReason)
	t.Active = active == 1
	return t, err
}

func scanProfile(row scanner) (domain.Profile, error) {
	var p domain.Profile
	var policies string
	err := row.Scan(&p.Revision, &p.Harness, &p.Environment, &p.Provider, &p.Model, &p.InstructionsRef, &policies, &p.MaxConcurrent, &p.Note, &p.CreatedAt, &p.CreatedBy)
	if err != nil {
		return p, err
	}
	if json.Unmarshal([]byte(policies), &p.Policies) != nil || p.Policies == nil {
		p.Policies = []string{}
	}
	return p, nil
}

const profileCols = "revision,harness,environment,provider,model,instructions_ref,policies,max_concurrent,note,created_at,created_by"

// currentProfile returns an agent's newest profile revision, or nil if it has none.
func currentProfile(ctx context.Context, tx *sql.Tx, agentID string) (*domain.Profile, error) {
	p, err := scanProfile(tx.QueryRowContext(ctx, "SELECT "+profileCols+" FROM execution_profile WHERE agent_id=? ORDER BY revision DESC LIMIT 1", agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

func openWork(ctx context.Context, tx *sql.Tx, id string) (domain.OpenWork, error) {
	var w domain.OpenWork
	err := tx.QueryRowContext(ctx, `SELECT
  coalesce(sum(executor_id=?1),0), coalesce(sum(owner_id=?1),0), coalesce(sum(reviewer_id=?1),0)
 FROM issue WHERE status NOT IN ('done','canceled') AND (executor_id=?1 OR owner_id=?1 OR reviewer_id=?1)`, id).Scan(&w.Executor, &w.Owner, &w.Reviewer)
	if err != nil {
		return w, err
	}
	err = tx.QueryRowContext(ctx, "SELECT count(*) FROM claim WHERE holder_id=? AND state='active'", id).Scan(&w.ActiveClaims)
	return w, err
}

func loadTeammate(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Teammate, error) {
	t, err := scanTeammate(tx.QueryRowContext(ctx, "SELECT "+teammateCols+" FROM actor WHERE id=? AND workspace_id=? AND kind IN ('human','agent')", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return t, domain.Fail("not_found", "No such teammate", "id")
	}
	if err != nil {
		return t, err
	}
	if t.Kind == "agent" {
		if t.Profile, err = currentProfile(ctx, tx, t.ID); err != nil {
			return t, err
		}
	}
	t.OpenWork, err = openWork(ctx, tx, t.ID)
	return t, err
}

func recordActorEvent(ctx context.Context, tx *sql.Tx, actorID, byID, kind string, detail any) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO actor_event(actor_id,at,by_id,kind,detail) VALUES(?,?,?,?,?)", actorID, now(), byID, kind, string(raw))
	return err
}

// nameTaken reports whether another active teammate already uses the name (case-insensitive).
func nameTaken(ctx context.Context, tx *sql.Tx, workspaceID, name, exceptID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM actor WHERE workspace_id=? AND kind IN ('human','agent') AND active=1 AND lower(display_name)=lower(?) AND id<>?", workspaceID, name, exceptID).Scan(&n)
	return n > 0, err
}

func requireActiveHuman(ctx context.Context, tx *sql.Tx, workspaceID, id, field string) error {
	var kind string
	var active int
	err := tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", id, workspaceID).Scan(&kind, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Fail("validation_failed", "No such person in this workspace", field)
	}
	if err != nil {
		return err
	}
	if kind != "human" || active != 1 {
		return domain.Fail("validation_failed", "This must be an active person", field)
	}
	return nil
}

func profileDetail(p domain.Profile) map[string]any {
	return map[string]any{"revision": p.Revision, "harness": p.Harness, "provider": p.Provider, "model": p.Model, "policies": p.Policies, "maxConcurrent": p.MaxConcurrent}
}

func insertProfile(ctx context.Context, tx *sql.Tx, agentID, byID string, p domain.Profile) error {
	policies, _ := json.Marshal(p.Policies)
	_, err := tx.ExecContext(ctx, "INSERT INTO execution_profile(agent_id,revision,harness,environment,provider,model,instructions_ref,policies,max_concurrent,note,created_at,created_by) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
		agentID, p.Revision, p.Harness, p.Environment, p.Provider, p.Model, p.InstructionsRef, string(policies), p.MaxConcurrent, p.Note, now(), byID)
	return err
}

// CreateAgent adds an agent teammate with a human steward and a first execution profile.
// Nothing here connects to or launches anything.
func (s *Service) CreateAgent(ctx context.Context, c domain.Context, in domain.CreateAgent) (domain.Teammate, error) {
	if err := requireHuman(c); err != nil {
		return domain.Teammate{}, err
	}
	return run(s, ctx, c, in.OperationID, "create_agent", in, func(tx *sql.Tx) (domain.Teammate, *domain.Issue, error) {
		var zero domain.Teammate
		name, err := domain.ValidateName(in.Name)
		if err != nil {
			return zero, nil, err
		}
		role, err := domain.ValidateRole(in.Role)
		if err != nil {
			return zero, nil, err
		}
		profile, err := domain.ValidateProfile(in.Profile)
		if err != nil {
			return zero, nil, err
		}
		steward := in.StewardID
		if steward == "" {
			steward = c.Actor.ID
		}
		if err = requireActiveHuman(ctx, tx, c.WorkspaceID, steward, "stewardId"); err != nil {
			return zero, nil, err
		}
		if taken, err := nameTaken(ctx, tx, c.WorkspaceID, name, ""); err != nil {
			return zero, nil, err
		} else if taken {
			return zero, nil, domain.Fail("already_exists", "An active teammate already has that name", "name")
		}
		id := newID()
		if _, err = tx.ExecContext(ctx, "INSERT INTO actor(id,workspace_id,kind,display_name,role,steward_id,origin) VALUES(?,?,'agent',?,?,?,'native')", id, c.WorkspaceID, name, role, steward); err != nil {
			return zero, nil, err
		}
		profile.Revision = 1
		if err = insertProfile(ctx, tx, id, c.Actor.ID, profile); err != nil {
			return zero, nil, err
		}
		if err = recordActorEvent(ctx, tx, id, c.Actor.ID, "created", map[string]any{"name": name, "stewardId": steward, "profile": profileDetail(profile)}); err != nil {
			return zero, nil, err
		}
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, id)
		return t, nil, err
	})
}

// UpdateTeammate renames, re-roles or changes the steward. The ID never changes.
func (s *Service) UpdateTeammate(ctx context.Context, c domain.Context, in domain.UpdateTeammate) (domain.Teammate, error) {
	if err := requireHuman(c); err != nil {
		return domain.Teammate{}, err
	}
	return run(s, ctx, c, in.OperationID, "update_teammate", in, func(tx *sql.Tx) (domain.Teammate, *domain.Issue, error) {
		var zero domain.Teammate
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if !t.Active {
			return zero, nil, domain.Fail("invalid_state", "Reactivate this teammate before changing it", "id")
		}
		if in.Name == nil && in.Role == nil && in.StewardID == nil {
			return zero, nil, domain.Fail("validation_failed", "Supply name, role or stewardId", "patch")
		}
		changed := false
		if in.Name != nil {
			name, err := domain.ValidateName(*in.Name)
			if err != nil {
				return zero, nil, err
			}
			if name != t.Name {
				if taken, err := nameTaken(ctx, tx, c.WorkspaceID, name, t.ID); err != nil {
					return zero, nil, err
				} else if taken {
					return zero, nil, domain.Fail("already_exists", "An active teammate already has that name", "name")
				}
				if _, err = tx.ExecContext(ctx, "UPDATE actor SET display_name=? WHERE id=?", name, t.ID); err != nil {
					return zero, nil, err
				}
				if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "renamed", map[string]string{"from": t.Name, "to": name}); err != nil {
					return zero, nil, err
				}
				changed = true
			}
		}
		if in.Role != nil {
			role, err := domain.ValidateRole(*in.Role)
			if err != nil {
				return zero, nil, err
			}
			if role != t.Role {
				if _, err = tx.ExecContext(ctx, "UPDATE actor SET role=? WHERE id=?", role, t.ID); err != nil {
					return zero, nil, err
				}
				if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "role_changed", map[string]string{"from": t.Role, "to": role}); err != nil {
					return zero, nil, err
				}
				changed = true
			}
		}
		if in.StewardID != nil {
			if t.Kind != "agent" {
				return zero, nil, domain.Fail("validation_failed", "Only an agent has a steward", "stewardId")
			}
			if err = requireActiveHuman(ctx, tx, c.WorkspaceID, *in.StewardID, "stewardId"); err != nil {
				return zero, nil, err
			}
			if t.StewardID == nil || *t.StewardID != *in.StewardID {
				if _, err = tx.ExecContext(ctx, "UPDATE actor SET steward_id=? WHERE id=?", *in.StewardID, t.ID); err != nil {
					return zero, nil, err
				}
				from := ""
				if t.StewardID != nil {
					from = *t.StewardID
				}
				if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "steward_changed", map[string]string{"from": from, "to": *in.StewardID}); err != nil {
					return zero, nil, err
				}
				changed = true
			}
		}
		if !changed {
			return zero, nil, domain.Fail("no_change", "Nothing would change", "patch")
		}
		out, err := loadTeammate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

// SetProfile adds a new execution profile revision. Earlier revisions are never edited, so
// work done under them stays explainable. A change that would leave a Ready issue assigned to
// this agent with a policy the new profile does not support is refused.
func (s *Service) SetProfile(ctx context.Context, c domain.Context, in domain.SetProfile) (domain.Teammate, error) {
	if err := requireHuman(c); err != nil {
		return domain.Teammate{}, err
	}
	return run(s, ctx, c, in.OperationID, "set_profile", in, func(tx *sql.Tx) (domain.Teammate, *domain.Issue, error) {
		var zero domain.Teammate
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if t.Kind != "agent" {
			return zero, nil, domain.Fail("validation_failed", "Only an agent has an execution profile", "id")
		}
		if !t.Active {
			return zero, nil, domain.Fail("invalid_state", "Reactivate this teammate before changing its profile", "id")
		}
		next, err := domain.ValidateProfile(in.Profile)
		if err != nil {
			return zero, nil, err
		}
		next.Revision = 1
		if t.Profile != nil {
			if domain.SameProfile(*t.Profile, next) {
				return zero, nil, domain.Fail("no_change", "The profile is already exactly this", "profile")
			}
			next.Revision = t.Profile.Revision + 1
		}
		// "Ready stays ready": do not strand Ready work this agent is assigned on a policy it can no longer run.
		rows, err := tx.QueryContext(ctx, "SELECT identifier,execution_policy FROM issue WHERE executor_id=? AND status='ready' ORDER BY identifier", t.ID)
		if err != nil {
			return zero, nil, err
		}
		var stranded []string
		for rows.Next() {
			var identifier, policy string
			if err = rows.Scan(&identifier, &policy); err != nil {
				rows.Close()
				return zero, nil, err
			}
			ok := false
			for _, p := range next.Policies {
				if p == policy {
					ok = true
				}
			}
			if !ok {
				stranded = append(stranded, identifier)
			}
		}
		rows.Close()
		if len(stranded) > 0 {
			return zero, nil, domain.FailWith("profile_conflict", "Ready work assigned to this agent uses an execution policy the new profile does not support: "+strings.Join(stranded, ", ")+". Change those issues first.", "profile.policies",
				map[string]any{"issues": stranded})
		}
		if err = insertProfile(ctx, tx, t.ID, c.Actor.ID, next); err != nil {
			return zero, nil, err
		}
		detail := profileDetail(next)
		if t.Profile != nil {
			detail["previous"] = profileDetail(*t.Profile)
		}
		if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "profile_revised", detail); err != nil {
			return zero, nil, err
		}
		out, err := loadTeammate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

// Deactivate retires a teammate without deleting anything. Claims it holds end and their issues
// return to Ready or Triage; open work still assigned to it is returned for a person to reassign.
func (s *Service) Deactivate(ctx context.Context, c domain.Context, in domain.Deactivate) (domain.DeactivationResult, error) {
	if err := requireHuman(c); err != nil {
		return domain.DeactivationResult{}, err
	}
	return run(s, ctx, c, in.OperationID, "deactivate", in, func(tx *sql.Tx) (domain.DeactivationResult, *domain.Issue, error) {
		var zero domain.DeactivationResult
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		switch {
		case t.ID == c.Actor.ID:
			return zero, nil, domain.Fail("validation_failed", "You cannot deactivate yourself", "id")
		case !t.Active:
			return zero, nil, domain.Fail("no_change", "Already deactivated", "id")
		}
		// The acting person is always another active person (self-deactivation is refused above),
		// so at least one person necessarily stays active.
		if t.Kind == "human" {
			rows, err := tx.QueryContext(ctx, "SELECT coalesce(display_name,id) FROM actor WHERE steward_id=? AND active=1 ORDER BY display_name", t.ID)
			if err != nil {
				return zero, nil, err
			}
			var dependents []string
			for rows.Next() {
				var n string
				rows.Scan(&n)
				dependents = append(dependents, n)
			}
			rows.Close()
			if len(dependents) > 0 {
				return zero, nil, domain.FailWith("has_dependents", "This person stewards active agents ("+strings.Join(dependents, ", ")+"); give them another steward first", "id", map[string]any{"agents": dependents})
			}
		}
		// End the claims it holds, exactly as a reassignment would.
		rows, err := tx.QueryContext(ctx, "SELECT "+claimCols+" FROM claim WHERE holder_id=? AND state='active'", t.ID)
		if err != nil {
			return zero, nil, err
		}
		var held []claimRow
		for rows.Next() {
			cl, err := scanClaim(rows)
			if err != nil {
				rows.Close()
				return zero, nil, err
			}
			held = append(held, cl)
		}
		rows.Close()
		for _, cl := range held {
			if err = s.endClaim(ctx, tx, cl, domain.ClaimSuperseded, "holder deactivated"); err != nil {
				return zero, nil, err
			}
			i, err := s.reopen(ctx, tx, cl.issueID)
			if err != nil {
				return zero, nil, err
			}
			if err = recordHistory(ctx, tx, c, i, s.nowMS()); err != nil {
				return zero, nil, err
			}
		}
		reason := clampReason(in.Reason, "")
		revoked := 0
		if t.Kind == "agent" {
			if revoked, err = s.revokeAllFor(ctx, tx, t.ID, c.Actor.ID, "the agent was deactivated"); err != nil {
				return zero, nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE actor SET active=0,deactivated_at=?,deactivated_by=?,deactivation_reason=? WHERE id=?", now(), c.Actor.ID, reason, t.ID); err != nil {
			return zero, nil, err
		}
		if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "deactivated", map[string]any{"reason": reason, "releasedClaims": len(held), "revokedCredentials": revoked}); err != nil {
			return zero, nil, err
		}
		out := domain.DeactivationResult{ReleasedClaims: len(held), NeedsAttention: []domain.AssignedIssue{}}
		if out.Teammate, err = loadTeammate(ctx, tx, c.WorkspaceID, t.ID); err != nil {
			return zero, nil, err
		}
		out.NeedsAttention, out.NeedsTotal, err = assignedWork(ctx, tx, t.ID, 100)
		return out, nil, err
	})
}

// assignedWork lists open issues an actor is still assigned to, in any role.
func assignedWork(ctx context.Context, tx *sql.Tx, id string, limit int) ([]domain.AssignedIssue, int, error) {
	var total int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM issue WHERE status NOT IN ('done','canceled') AND (executor_id=?1 OR owner_id=?1 OR reviewer_id=?1)", id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,identifier,title,status,executor_id=?1,owner_id=?1,reviewer_id=?1 FROM issue
 WHERE status NOT IN ('done','canceled') AND (executor_id=?1 OR owner_id=?1 OR reviewer_id=?1) ORDER BY identifier LIMIT ?2`, id, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.AssignedIssue{}
	for rows.Next() {
		var a domain.AssignedIssue
		var ex, ow, rv sql.NullBool
		if err = rows.Scan(&a.ID, &a.Identifier, &a.Title, &a.Status, &ex, &ow, &rv); err != nil {
			return nil, 0, err
		}
		a.Roles = []string{}
		for _, r := range []struct {
			on   sql.NullBool
			name string
		}{{ex, "executor"}, {ow, "owner"}, {rv, "reviewer"}} {
			if r.on.Valid && r.on.Bool {
				a.Roles = append(a.Roles, r.name)
			}
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// Reactivate brings a teammate back. Its history is untouched; it does not regain claims.
func (s *Service) Reactivate(ctx context.Context, c domain.Context, in domain.Reactivate) (domain.Teammate, error) {
	if err := requireHuman(c); err != nil {
		return domain.Teammate{}, err
	}
	return run(s, ctx, c, in.OperationID, "reactivate", in, func(tx *sql.Tx) (domain.Teammate, *domain.Issue, error) {
		var zero domain.Teammate
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if t.Active {
			return zero, nil, domain.Fail("no_change", "Already active", "id")
		}
		if taken, err := nameTaken(ctx, tx, c.WorkspaceID, t.Name, t.ID); err != nil {
			return zero, nil, err
		} else if taken {
			return zero, nil, domain.Fail("already_exists", "Another active teammate now has this name; rename one of them first", "name")
		}
		if t.Kind == "agent" && t.StewardID != nil {
			if err = requireActiveHuman(ctx, tx, c.WorkspaceID, *t.StewardID, "stewardId"); err != nil {
				return zero, nil, domain.Fail("validation_failed", "This agent's steward is no longer active; set a new steward first", "stewardId")
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE actor SET active=1,deactivated_at=NULL,deactivated_by=NULL,deactivation_reason='' WHERE id=?", t.ID); err != nil {
			return zero, nil, err
		}
		if err = recordActorEvent(ctx, tx, t.ID, c.Actor.ID, "reactivated", map[string]any{}); err != nil {
			return zero, nil, err
		}
		out, err := loadTeammate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

// ---- reads ----

func (s *Service) readTx(ctx context.Context, c domain.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// ListTeammates returns people first, then agents, each by name. Inactive teammates are
// included only on request, and are always marked.
func (s *Service) ListTeammates(ctx context.Context, c domain.Context, q domain.TeammateQuery) ([]domain.Teammate, error) {
	if q.Kind != "" && q.Kind != "human" && q.Kind != "agent" {
		return nil, domain.Fail("validation_failed", "kind must be human or agent", "kind")
	}
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	query := "SELECT id FROM actor WHERE workspace_id=? AND kind IN ('human','agent')"
	args := []any{c.WorkspaceID}
	if q.Kind != "" {
		query += " AND kind=?"
		args = append(args, q.Kind)
	}
	if !q.IncludeInactive {
		query += " AND active=1"
	}
	query += " ORDER BY CASE kind WHEN 'human' THEN 0 ELSE 1 END, coalesce(display_name,'')='', lower(coalesce(display_name,'')), id"
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []domain.Teammate{}
	for _, id := range ids {
		t, err := loadTeammate(ctx, tx, c.WorkspaceID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *Service) GetTeammate(ctx context.Context, c domain.Context, id string) (domain.Teammate, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return domain.Teammate{}, err
	}
	defer tx.Rollback()
	return loadTeammate(ctx, tx, c.WorkspaceID, id)
}

// Profiles returns every revision of an agent's profile, newest first.
func (s *Service) Profiles(ctx context.Context, c domain.Context, id string) ([]domain.Profile, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := loadTeammate(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if t.Kind != "agent" {
		return nil, domain.Fail("validation_failed", "Only an agent has an execution profile", "id")
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+profileCols+" FROM execution_profile WHERE agent_id=? ORDER BY revision DESC", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Events is a teammate's own audit trail, newest first.
func (s *Service) TeammateEvents(ctx context.Context, c domain.Context, id string) ([]domain.TeammateEvent, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := loadTeammate(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,at,by_id,kind,detail FROM actor_event WHERE actor_id=? ORDER BY id DESC LIMIT 100", t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.TeammateEvent{}
	for rows.Next() {
		var e domain.TeammateEvent
		var detail string
		if err = rows.Scan(&e.ID, &e.At, &e.ByID, &e.Kind, &detail); err != nil {
			return nil, err
		}
		var v any
		if json.Unmarshal([]byte(detail), &v) != nil {
			v = detail
		}
		e.Detail = v
		out = append(out, e)
	}
	return out, rows.Err()
}
