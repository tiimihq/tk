package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

const projectCols = "id,name,objective,owner_id,target_date,health,health_note,health_by,health_ms,repositories,cover_sticker,cover_tone,revision,created_ms,created_by,updated_ms,archived_ms,archived_by"

func scanProject(row scanner) (domain.Project, error) {
	var p domain.Project
	var repos string
	var healthMS, created, updated sql.NullInt64
	var archivedMS sql.NullInt64
	if err := row.Scan(&p.ID, &p.Name, &p.Objective, &p.OwnerID, &p.TargetDate, &p.Health, &p.HealthNote, &p.HealthBy, &healthMS, &repos, &p.Cover.Sticker, &p.Cover.Tone, &p.Revision, &created, &p.CreatedBy, &updated, &archivedMS, &p.ArchivedBy); err != nil {
		return p, err
	}
	p.Repositories = []string{}
	if json.Unmarshal([]byte(repos), &p.Repositories) != nil || p.Repositories == nil {
		p.Repositories = []string{}
	}
	p.CreatedAt, p.UpdatedAt = msStamp(created.Int64), msStamp(updated.Int64)
	if healthMS.Valid {
		t := msStamp(healthMS.Int64)
		p.HealthAt = &t
	}
	if archivedMS.Valid {
		t := msStamp(archivedMS.Int64)
		p.ArchivedAt = &t
	}
	return p, nil
}

func loadProject(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Project, error) {
	p, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM project WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.Fail("not_found", "Project not found", "id")
	}
	return p, err
}

const milestoneCols = "id,project_id,name,description,target_date,state,state_note,state_ms,state_by,revision,created_ms,updated_ms"

func scanMilestone(row scanner) (domain.Milestone, error) {
	var m domain.Milestone
	var stateMS sql.NullInt64
	var created, updated int64
	if err := row.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Description, &m.TargetDate, &m.State, &m.StateNote, &stateMS, &m.StateBy, &m.Revision, &created, &updated); err != nil {
		return m, err
	}
	m.CreatedAt, m.UpdatedAt = msStamp(created), msStamp(updated)
	if stateMS.Valid {
		t := msStamp(stateMS.Int64)
		m.StateAt = &t
	}
	return m, nil
}

func loadMilestone(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Milestone, error) {
	m, err := scanMilestone(tx.QueryRowContext(ctx, "SELECT "+milestoneCols+" FROM milestone WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.Fail("not_found", "Milestone not found", "id")
	}
	return m, err
}

// applyProjectLinks sets an issue's project and milestone from an update. Nothing is written here.
func applyProjectLinks(ctx context.Context, tx *sql.Tx, i *domain.Issue, in domain.Update) error {
	before := i.ProjectID
	if in.ProjectID != nil {
		if *in.ProjectID == "" {
			i.ProjectID, i.MilestoneID = nil, nil
		} else {
			id := *in.ProjectID
			p, err := loadProject(ctx, tx, i.WorkspaceID, id)
			if err != nil {
				return relabel(err, "projectId")
			}
			if !sameID(before, &id) {
				if p.ArchivedAt != nil {
					return domain.Fail("validation_failed", "That project is archived. Restore it before linking work to it.", "projectId")
				}
				i.MilestoneID = nil // a milestone belongs to one project
			}
			i.ProjectID = &id
		}
	}
	if in.MilestoneID != nil {
		if *in.MilestoneID == "" {
			i.MilestoneID = nil
			return nil
		}
		id := *in.MilestoneID
		if i.ProjectID == nil {
			return domain.Fail("validation_failed", "Link the issue to the milestone's project first", "milestoneId")
		}
		m, err := loadMilestone(ctx, tx, i.WorkspaceID, id)
		if err != nil {
			return relabel(err, "milestoneId")
		}
		if m.ProjectID != *i.ProjectID {
			return domain.Fail("validation_failed", "That milestone belongs to a different project", "milestoneId")
		}
		if !sameID(i.MilestoneID, &id) && m.State != domain.MilestoneOpen {
			return domain.Fail("validation_failed", "That milestone is "+m.State+". Reopen it before linking new work to it.", "milestoneId")
		}
		i.MilestoneID = &id
	}
	return nil
}

func (s *Service) addProjectEvent(ctx context.Context, tx *sql.Tx, workspaceID, projectID string, milestoneID *string, actorID, kind string, detail any) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO project_event(workspace_id,project_id,milestone_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?,?)", workspaceID, projectID, milestoneID, s.nowMS(), actorID, kind, string(raw))
	return err
}

func activeOwner(ctx context.Context, tx *sql.Tx, workspaceID, id string) error {
	kind, err := actorKind(ctx, tx, workspaceID, id, "ownerId")
	if err != nil {
		return err
	}
	var active int
	if err = tx.QueryRowContext(ctx, "SELECT active FROM actor WHERE id=?", id).Scan(&active); err != nil {
		return err
	}
	if kind != "human" || active != 1 {
		return domain.Fail("validation_failed", "A project is owned by an active person", "ownerId")
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func isUnique(err error) bool { return err != nil && strings.Contains(err.Error(), "UNIQUE") }

// ---- progress ----

func progressOf(ctx context.Context, tx *sql.Tx, workspaceID string, where string, args ...any) (domain.Progress, error) {
	rows, err := tx.QueryContext(ctx, "SELECT i.status, i.story_points, EXISTS(SELECT 1 FROM issue c WHERE c.parent_id=i.id) FROM issue i WHERE i.workspace_id=? AND "+where, append([]any{workspaceID}, args...)...)
	if err != nil {
		return domain.Progress{}, err
	}
	defer rows.Close()
	var list []domain.ProgressRow
	for rows.Next() {
		var r domain.ProgressRow
		var pts sql.NullInt64
		var kids int
		if err = rows.Scan(&r.Status, &pts, &kids); err != nil {
			return domain.Progress{}, err
		}
		if pts.Valid {
			n := int(pts.Int64)
			r.Points = &n
		}
		r.HasChildren = kids == 1
		list = append(list, r)
	}
	if err = rows.Err(); err != nil {
		return domain.Progress{}, err
	}
	return domain.CountProgress(list), nil
}

// ---- writes ----

func (s *Service) CreateProject(ctx context.Context, c domain.Context, in domain.CreateProject) (domain.Project, error) {
	if err := requireHuman(c); err != nil {
		return domain.Project{}, err
	}
	return run(s, ctx, c, in.OperationID, "project_create", in, func(tx *sql.Tx) (domain.Project, *domain.Issue, error) {
		var zero domain.Project
		name, err := domain.ValidProjectName(in.Name)
		if err != nil {
			return zero, nil, err
		}
		objective, err := domain.ValidObjective(in.Objective)
		if err != nil {
			return zero, nil, err
		}
		target, err := domain.ValidDay("targetDate", in.TargetDate)
		if err != nil {
			return zero, nil, err
		}
		repos, err := domain.ValidRepositories(in.Repositories)
		if err != nil {
			return zero, nil, err
		}
		cover := domain.Cover{}
		if in.Cover != nil {
			cover = *in.Cover
		}
		if cover, err = domain.ValidCover(cover); err != nil {
			return zero, nil, err
		}
		if in.OwnerID != "" {
			if err = activeOwner(ctx, tx, c.WorkspaceID, in.OwnerID); err != nil {
				return zero, nil, err
			}
		}
		reposJSON, _ := json.Marshal(repos)
		id, now := newID(), s.nowMS()
		if _, err = tx.ExecContext(ctx, "INSERT INTO project(id,workspace_id,name,objective,owner_id,target_date,repositories,cover_sticker,cover_tone,created_ms,created_by,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
			id, c.WorkspaceID, name, objective, nullable(in.OwnerID), nullable(target), string(reposJSON), cover.Sticker, cover.Tone, now, c.Actor.ID, now); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "An open project already has that name", "name")
			}
			return zero, nil, err
		}
		if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, id, nil, c.Actor.ID, "created", map[string]any{"name": name}); err != nil {
			return zero, nil, err
		}
		p, err := loadProject(ctx, tx, c.WorkspaceID, id)
		return p, nil, err
	})
}

type change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

func (s *Service) UpdateProject(ctx context.Context, c domain.Context, in domain.UpdateProject) (domain.Project, error) {
	if err := requireHuman(c); err != nil {
		return domain.Project{}, err
	}
	return run(s, ctx, c, in.OperationID, "project_update", in, func(tx *sql.Tx) (domain.Project, *domain.Issue, error) {
		var zero domain.Project
		p, err := loadProject(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if p.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Project changed; reload and reconcile your edit", "expectedRevision")
		}
		if p.ArchivedAt != nil {
			return zero, nil, domain.Fail("invalid_state", "This project is archived. Restore it to change it.", "id")
		}
		changes := map[string]change{}
		after := p
		if in.Name != nil {
			if after.Name, err = domain.ValidProjectName(*in.Name); err != nil {
				return zero, nil, err
			}
		}
		if in.Objective != nil {
			if after.Objective, err = domain.ValidObjective(*in.Objective); err != nil {
				return zero, nil, err
			}
		}
		if in.OwnerID != nil {
			after.OwnerID = nil
			if *in.OwnerID != "" {
				if err = activeOwner(ctx, tx, c.WorkspaceID, *in.OwnerID); err != nil {
					return zero, nil, err
				}
				id := *in.OwnerID
				after.OwnerID = &id
			}
		}
		if in.TargetDate != nil {
			day, err := domain.ValidDay("targetDate", *in.TargetDate)
			if err != nil {
				return zero, nil, err
			}
			after.TargetDate = nil
			if day != "" {
				after.TargetDate = &day
			}
		}
		if in.Repositories != nil {
			if after.Repositories, err = domain.ValidRepositories(*in.Repositories); err != nil {
				return zero, nil, err
			}
		}
		if in.Cover != nil {
			if after.Cover, err = domain.ValidCover(*in.Cover); err != nil {
				return zero, nil, err
			}
		}
		if in.HealthNote != nil && in.Health == nil {
			return zero, nil, domain.Fail("validation_failed", "A health note goes with a health value", "healthNote")
		}
		healthChanged := false
		if in.Health != nil {
			h, err := domain.ValidHealth(*in.Health)
			if err != nil {
				return zero, nil, err
			}
			note := ""
			if in.HealthNote != nil {
				if note, err = domain.ValidHealthNote(*in.HealthNote); err != nil {
					return zero, nil, err
				}
			}
			if h == domain.HealthNone {
				note = "" // a note explains a health; with none set there is nothing to explain
			}
			after.Health, after.HealthNote = h, note
			healthChanged = true
		}
		diff := func(name string, a, b any) {
			ja, _ := json.Marshal(a)
			jb, _ := json.Marshal(b)
			if string(ja) != string(jb) {
				changes[name] = change{a, b}
			}
		}
		diff("name", p.Name, after.Name)
		diff("objective", p.Objective, after.Objective)
		diff("ownerId", p.OwnerID, after.OwnerID)
		diff("targetDate", p.TargetDate, after.TargetDate)
		diff("repositories", p.Repositories, after.Repositories)
		diff("cover", p.Cover, after.Cover)
		healthWas := p.Health + "|" + p.HealthNote
		if healthChanged && healthWas == after.Health+"|"+after.HealthNote {
			healthChanged = false // setting the same health again is not news, and keeps the date it was first set
		}
		if len(changes) == 0 && !healthChanged {
			return p, nil, nil
		}
		reposJSON, _ := json.Marshal(after.Repositories)
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "UPDATE project SET name=?,objective=?,owner_id=?,target_date=?,repositories=?,cover_sticker=?,cover_tone=?,revision=revision+1,updated_ms=? WHERE id=?",
			after.Name, after.Objective, after.OwnerID, after.TargetDate, string(reposJSON), after.Cover.Sticker, after.Cover.Tone, now, p.ID); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "An open project already has that name", "name")
			}
			return zero, nil, err
		}
		if len(changes) > 0 {
			if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, p.ID, nil, c.Actor.ID, "updated", map[string]any{"changes": changes}); err != nil {
				return zero, nil, err
			}
		}
		if healthChanged {
			var by, at any
			if after.Health != "" {
				by, at = c.Actor.ID, now
			}
			if _, err = tx.ExecContext(ctx, "UPDATE project SET health=?,health_note=?,health_by=?,health_ms=? WHERE id=?", after.Health, after.HealthNote, by, at, p.ID); err != nil {
				return zero, nil, err
			}
			if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, p.ID, nil, c.Actor.ID, "health_set", map[string]any{"from": p.Health, "to": after.Health, "note": after.HealthNote}); err != nil {
				return zero, nil, err
			}
			if err = s.noteHealth(ctx, tx, c.WorkspaceID, after, p.Health, after.Health, after.HealthNote, c.Actor.ID, p.Revision+1); err != nil {
				return zero, nil, err
			}
		}
		out, err := loadProject(ctx, tx, c.WorkspaceID, p.ID)
		return out, nil, err
	})
}

func (s *Service) setArchived(ctx context.Context, c domain.Context, in domain.ProjectRef, archive bool) (domain.Project, error) {
	if err := requireHuman(c); err != nil {
		return domain.Project{}, err
	}
	kind := "project_restore"
	if archive {
		kind = "project_archive"
	}
	return run(s, ctx, c, in.OperationID, kind, in, func(tx *sql.Tx) (domain.Project, *domain.Issue, error) {
		var zero domain.Project
		p, err := loadProject(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if p.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Project changed; reload and reconcile", "expectedRevision")
		}
		if (p.ArchivedAt != nil) == archive {
			if archive {
				return zero, nil, domain.Fail("invalid_state", "This project is already archived", "id")
			}
			return zero, nil, domain.Fail("invalid_state", "This project is not archived", "id")
		}
		now := s.nowMS()
		if archive {
			_, err = tx.ExecContext(ctx, "UPDATE project SET archived_ms=?,archived_by=?,revision=revision+1,updated_ms=? WHERE id=?", now, c.Actor.ID, now, p.ID)
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE project SET archived_ms=NULL,archived_by=NULL,revision=revision+1,updated_ms=? WHERE id=?", now, p.ID)
		}
		if err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "An open project already has this name; rename that one first", "id")
			}
			return zero, nil, err
		}
		ev := "restored"
		if archive {
			ev = "archived"
		}
		if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, p.ID, nil, c.Actor.ID, ev, map[string]any{}); err != nil {
			return zero, nil, err
		}
		out, err := loadProject(ctx, tx, c.WorkspaceID, p.ID)
		return out, nil, err
	})
}

func (s *Service) ArchiveProject(ctx context.Context, c domain.Context, in domain.ProjectRef) (domain.Project, error) {
	return s.setArchived(ctx, c, in, true)
}

func (s *Service) RestoreProject(ctx context.Context, c domain.Context, in domain.ProjectRef) (domain.Project, error) {
	return s.setArchived(ctx, c, in, false)
}

func (s *Service) CreateMilestone(ctx context.Context, c domain.Context, in domain.CreateMilestone) (domain.Milestone, error) {
	if err := requireHuman(c); err != nil {
		return domain.Milestone{}, err
	}
	return run(s, ctx, c, in.OperationID, "milestone_create", in, func(tx *sql.Tx) (domain.Milestone, *domain.Issue, error) {
		var zero domain.Milestone
		p, err := loadProject(ctx, tx, c.WorkspaceID, in.ProjectID)
		if err != nil {
			return zero, nil, relabel(err, "projectId")
		}
		if p.ArchivedAt != nil {
			return zero, nil, domain.Fail("invalid_state", "This project is archived. Restore it to add milestones.", "projectId")
		}
		name, err := domain.ValidMilestoneName(in.Name)
		if err != nil {
			return zero, nil, err
		}
		text, err := domain.ValidMilestoneText(in.Description)
		if err != nil {
			return zero, nil, err
		}
		day, err := domain.ValidDay("targetDate", in.TargetDate)
		if err != nil {
			return zero, nil, err
		}
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM milestone WHERE project_id=?", p.ID).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n >= domain.MaxMilestones {
			return zero, nil, domain.Fail("limit_reached", "A project has at most 50 milestones", "projectId")
		}
		id, now := newID(), s.nowMS()
		if _, err = tx.ExecContext(ctx, "INSERT INTO milestone(id,workspace_id,project_id,name,description,target_date,created_ms,created_by,updated_ms) VALUES(?,?,?,?,?,?,?,?,?)",
			id, c.WorkspaceID, p.ID, name, text, nullable(day), now, c.Actor.ID, now); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "This project already has a milestone with that name", "name")
			}
			return zero, nil, err
		}
		if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, p.ID, &id, c.Actor.ID, "milestone_created", map[string]any{"name": name, "targetDate": nullable(day)}); err != nil {
			return zero, nil, err
		}
		m, err := loadMilestone(ctx, tx, c.WorkspaceID, id)
		return m, nil, err
	})
}

func (s *Service) UpdateMilestone(ctx context.Context, c domain.Context, in domain.UpdateMilestone) (domain.Milestone, error) {
	if err := requireHuman(c); err != nil {
		return domain.Milestone{}, err
	}
	return run(s, ctx, c, in.OperationID, "milestone_update", in, func(tx *sql.Tx) (domain.Milestone, *domain.Issue, error) {
		var zero domain.Milestone
		m, err := loadMilestone(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if m.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Milestone changed; reload and reconcile your edit", "expectedRevision")
		}
		p, err := loadProject(ctx, tx, c.WorkspaceID, m.ProjectID)
		if err != nil {
			return zero, nil, err
		}
		if p.ArchivedAt != nil {
			return zero, nil, domain.Fail("invalid_state", "This milestone's project is archived. Restore it to change the milestone.", "id")
		}
		after := m
		if in.Name != nil {
			if after.Name, err = domain.ValidMilestoneName(*in.Name); err != nil {
				return zero, nil, err
			}
		}
		if in.Description != nil {
			if after.Description, err = domain.ValidMilestoneText(*in.Description); err != nil {
				return zero, nil, err
			}
		}
		if in.TargetDate != nil {
			day, err := domain.ValidDay("targetDate", *in.TargetDate)
			if err != nil {
				return zero, nil, err
			}
			after.TargetDate = nil
			if day != "" {
				after.TargetDate = &day
			}
		}
		changes := map[string]change{}
		diff := func(name string, a, b any) {
			ja, _ := json.Marshal(a)
			jb, _ := json.Marshal(b)
			if string(ja) != string(jb) {
				changes[name] = change{a, b}
			}
		}
		diff("name", m.Name, after.Name)
		diff("description", m.Description, after.Description)
		diff("targetDate", m.TargetDate, after.TargetDate)
		if len(changes) == 0 {
			return m, nil, nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE milestone SET name=?,description=?,target_date=?,revision=revision+1,updated_ms=? WHERE id=?", after.Name, after.Description, after.TargetDate, s.nowMS(), m.ID); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "This project already has a milestone with that name", "name")
			}
			return zero, nil, err
		}
		if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, m.ProjectID, &m.ID, c.Actor.ID, "milestone_updated", map[string]any{"changes": changes}); err != nil {
			return zero, nil, err
		}
		out, err := loadMilestone(ctx, tx, c.WorkspaceID, m.ID)
		return out, nil, err
	})
}

func (s *Service) SetMilestoneState(ctx context.Context, c domain.Context, in domain.SetMilestoneState) (domain.Milestone, error) {
	if err := requireHuman(c); err != nil {
		return domain.Milestone{}, err
	}
	return run(s, ctx, c, in.OperationID, "milestone_state", in, func(tx *sql.Tx) (domain.Milestone, *domain.Issue, error) {
		var zero domain.Milestone
		note, err := domain.ValidMilestoneState(in)
		if err != nil {
			return zero, nil, err
		}
		m, err := loadMilestone(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if m.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Milestone changed; reload and reconcile", "expectedRevision")
		}
		p, err := loadProject(ctx, tx, c.WorkspaceID, m.ProjectID)
		if err != nil {
			return zero, nil, err
		}
		if p.ArchivedAt != nil {
			return zero, nil, domain.Fail("invalid_state", "This milestone's project is archived. Restore it to change the milestone.", "id")
		}
		if m.State == in.State {
			return zero, nil, domain.Fail("invalid_state", "This milestone is already "+m.State, "state")
		}
		var by, at any
		now := s.nowMS()
		if in.State != domain.MilestoneOpen {
			by, at = c.Actor.ID, now
		}
		if _, err = tx.ExecContext(ctx, "UPDATE milestone SET state=?,state_note=?,state_by=?,state_ms=?,revision=revision+1,updated_ms=? WHERE id=?", in.State, note, by, at, now, m.ID); err != nil {
			return zero, nil, err
		}
		if err = s.addProjectEvent(ctx, tx, c.WorkspaceID, m.ProjectID, &m.ID, c.Actor.ID, "milestone_state", map[string]any{"from": m.State, "to": in.State, "note": note}); err != nil {
			return zero, nil, err
		}
		if err = s.noteMilestone(ctx, tx, c.WorkspaceID, p, m, in.State, note, c.Actor.ID, m.Revision+1); err != nil {
			return zero, nil, err
		}
		out, err := loadMilestone(ctx, tx, c.WorkspaceID, m.ID)
		return out, nil, err
	})
}

// ---- reads ----

// ListProjects returns projects with their headline numbers: open ones first, then archived when asked for.
func (s *Service) ListProjects(ctx context.Context, c domain.Context, q domain.ProjectQuery) ([]domain.ProjectSummary, error) {
	q, err := domain.ValidateProjectQuery(q)
	if err != nil {
		return nil, err
	}
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	where, args := "workspace_id=?", []any{c.WorkspaceID}
	if !q.IncludeArchived {
		where += " AND archived_ms IS NULL"
	}
	if q.Text != "" {
		where += " AND (lower(name) LIKE ? ESCAPE '\\' OR lower(objective) LIKE ? ESCAPE '\\')"
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q.Text)) + "%"
		args = append(args, like, like)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+projectCols+" FROM project WHERE "+where+" ORDER BY archived_ms IS NOT NULL, lower(name), id LIMIT ?", append(args, domain.MaxProjectsListed)...)
	if err != nil {
		return nil, err
	}
	var ps []domain.Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		ps = append(ps, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out := []domain.ProjectSummary{}
	for _, p := range ps {
		sum := domain.ProjectSummary{Project: p}
		if sum.Progress, err = progressOf(ctx, tx, c.WorkspaceID, "i.project_id=?", p.ID); err != nil {
			return nil, err
		}
		if err = tx.QueryRowContext(ctx, "SELECT count(*), coalesce(sum(state='open'),0) FROM milestone WHERE project_id=?", p.ID).Scan(&sum.Milestones, &sum.OpenMilestones); err != nil {
			return nil, err
		}
		out = append(out, sum)
	}
	return out, nil
}

// GetProject returns a project with its milestones and progress, each counted from its own linked issues.
func (s *Service) GetProject(ctx context.Context, c domain.Context, id string) (domain.ProjectDetail, error) {
	var zero domain.ProjectDetail
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	p, err := loadProject(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return zero, err
	}
	d := domain.ProjectDetail{Project: p, Milestones: []domain.MilestoneView{}}
	if d.Progress, err = progressOf(ctx, tx, c.WorkspaceID, "i.project_id=?", p.ID); err != nil {
		return zero, err
	}
	if d.Unplanned, err = progressOf(ctx, tx, c.WorkspaceID, "i.project_id=? AND i.milestone_id IS NULL", p.ID); err != nil {
		return zero, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+milestoneCols+" FROM milestone WHERE project_id=? ORDER BY state<>'open', coalesce(target_date,'9999-12-31'), lower(name), id", p.ID)
	if err != nil {
		return zero, err
	}
	var ms []domain.Milestone
	for rows.Next() {
		m, err := scanMilestone(rows)
		if err != nil {
			rows.Close()
			return zero, err
		}
		ms = append(ms, m)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return zero, err
	}
	for _, m := range ms {
		pr, err := progressOf(ctx, tx, c.WorkspaceID, "i.milestone_id=?", m.ID)
		if err != nil {
			return zero, err
		}
		d.Milestones = append(d.Milestones, domain.MilestoneView{Milestone: m, Progress: pr})
	}
	return d, nil
}

// ProjectEvents is the project's history, newest first.
func (s *Service) ProjectEvents(ctx context.Context, c domain.Context, id string) ([]domain.ProjectEvent, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = loadProject(ctx, tx, c.WorkspaceID, id); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,project_id,milestone_id,at_ms,actor_id,kind,detail FROM project_event WHERE project_id=? AND workspace_id=? ORDER BY id DESC LIMIT ?", id, c.WorkspaceID, domain.MaxProjectEventsOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ProjectEvent{}
	for rows.Next() {
		var e domain.ProjectEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.ProjectID, &e.MilestoneID, &at, &e.ActorID, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		e.Detail = map[string]any{}
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}
