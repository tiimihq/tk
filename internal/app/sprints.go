package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

const sprintCols = "id,name,goal,start_day,end_day,timezone,state,capacity_points,capacity_agent_runs,capacity_reviews,revision,created_ms,updated_ms,started_ms,closed_ms,canceled_ms,close_note,cancel_reason"

func (s *Service) scanSprint(row scanner) (domain.Sprint, error) {
	var sp domain.Sprint
	var created, updated int64
	var started, closed, canceled sql.NullInt64
	var pts, runs, reviews sql.NullInt64
	if err := row.Scan(&sp.ID, &sp.Name, &sp.Goal, &sp.StartDay, &sp.EndDay, &sp.Timezone, &sp.State, &pts, &runs, &reviews, &sp.Revision, &created, &updated, &started, &closed, &canceled, &sp.CloseNote, &sp.CancelReason); err != nil {
		return sp, err
	}
	sp.CreatedAt, sp.UpdatedAt = msStamp(created), msStamp(updated)
	for _, c := range []struct {
		v   sql.NullInt64
		dst **int
	}{{pts, &sp.Capacity.HumanPoints}, {runs, &sp.Capacity.AgentRuns}, {reviews, &sp.Capacity.Reviews}} {
		if c.v.Valid {
			n := int(c.v.Int64)
			*c.dst = &n
		}
	}
	for _, t := range []struct {
		v   sql.NullInt64
		dst **string
	}{{started, &sp.StartedAt}, {closed, &sp.ClosedAt}, {canceled, &sp.CanceledAt}} {
		if t.v.Valid {
			x := msStamp(t.v.Int64)
			*t.dst = &x
		}
	}
	start, end, err := domain.SprintBounds(sp.StartDay, sp.EndDay, sp.Timezone)
	if err != nil {
		return sp, err
	}
	sp.StartsAt, sp.EndsAt = stamp(start), stamp(end)
	sp.Overdue = sp.State == domain.SprintActive && !time.UnixMilli(s.nowMS()).Before(end)
	return sp, nil
}

func (s *Service) loadSprint(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Sprint, error) {
	sp, err := s.scanSprint(tx.QueryRowContext(ctx, "SELECT "+sprintCols+" FROM sprint WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return sp, domain.Fail("not_found", "Sprint not found", "id")
	}
	return sp, err
}

func (s *Service) addSprintEvent(ctx context.Context, tx *sql.Tx, workspaceID, sprintID string, issueID *string, actorID, kind string, detail any) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO sprint_event(workspace_id,sprint_id,issue_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?,?)", workspaceID, sprintID, issueID, s.nowMS(), actorID, kind, string(raw))
	return err
}

// sprintItem reads an issue as sprint scope sees it now.
func sprintItem(ctx context.Context, tx *sql.Tx, i domain.Issue) (domain.SprintItem, []string, error) {
	f, err := facts(ctx, tx, i)
	if err != nil {
		return domain.SprintItem{}, nil, err
	}
	it := domain.SprintItem{IssueID: i.ID, Identifier: i.Identifier, Status: i.Status, Priority: i.Priority, Points: i.StoryPoints, ExecutorID: i.ExecutorID,
		ExecutorKind: f.ExecutorKind, HasChildren: f.HasChildren, Blocked: len(f.OpenBlockers) > 0, ProjectID: i.ProjectID}
	return it, f.OpenBlockers, nil
}

func (s *Service) overlapping(ctx context.Context, tx *sql.Tx, workspaceID, exceptID string, start, end time.Time) (string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,name,start_day,end_day,timezone FROM sprint WHERE workspace_id=? AND state<>'canceled' AND id<>?", workspaceID, exceptID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, sd, ed, tz string
		if err = rows.Scan(&id, &name, &sd, &ed, &tz); err != nil {
			return "", err
		}
		os, oe, err := domain.SprintBounds(sd, ed, tz)
		if err != nil {
			continue
		}
		if start.Before(oe) && os.Before(end) {
			return name, nil
		}
	}
	return "", rows.Err()
}

func mergeCapacity(base domain.Capacity, set domain.Capacity, clear []string) (domain.Capacity, error) {
	out := base
	if set.HumanPoints != nil {
		out.HumanPoints = set.HumanPoints
	}
	if set.AgentRuns != nil {
		out.AgentRuns = set.AgentRuns
	}
	if set.Reviews != nil {
		out.Reviews = set.Reviews
	}
	for _, c := range clear {
		switch c {
		case "humanPoints":
			out.HumanPoints = nil
		case "agentRuns":
			out.AgentRuns = nil
		case "reviews":
			out.Reviews = nil
		default:
			return out, domain.Fail("validation_failed", "clearCapacity names humanPoints, agentRuns or reviews", "clearCapacity")
		}
	}
	return out, nil
}

func intOrNil(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// ---- planning ----

func (s *Service) CreateSprint(ctx context.Context, c domain.Context, in domain.CreateSprint) (domain.Sprint, error) {
	if err := requireHuman(c); err != nil {
		return domain.Sprint{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_create", in, func(tx *sql.Tx) (domain.Sprint, *domain.Issue, error) {
		var zero domain.Sprint
		name, err := domain.ValidSprintName(in.Name)
		if err != nil {
			return zero, nil, err
		}
		goal, err := domain.ValidSprintGoal(in.Goal)
		if err != nil {
			return zero, nil, err
		}
		zone := strings.TrimSpace(in.Timezone)
		if zone == "" {
			zone = localZoneName()
		}
		start, end, err := domain.SprintBounds(in.StartDay, in.EndDay, zone)
		if err != nil {
			return zero, nil, err
		}
		if err = domain.ValidCapacity(in.Capacity); err != nil {
			return zero, nil, err
		}
		if other, err := s.overlapping(ctx, tx, c.WorkspaceID, "", start, end); err != nil {
			return zero, nil, err
		} else if other != "" {
			return zero, nil, domain.Fail("sprint_overlap", "These dates overlap the sprint "+other, "startDay")
		}
		id, now := newID(), s.nowMS()
		sd, _ := domain.ValidDay("startDay", in.StartDay)
		ed, _ := domain.ValidDay("endDay", in.EndDay)
		if _, err = tx.ExecContext(ctx, "INSERT INTO sprint(id,workspace_id,name,goal,start_day,end_day,timezone,capacity_points,capacity_agent_runs,capacity_reviews,created_ms,created_by,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)",
			id, c.WorkspaceID, name, goal, sd, ed, zone, intOrNil(in.Capacity.HumanPoints), intOrNil(in.Capacity.AgentRuns), intOrNil(in.Capacity.Reviews), now, c.Actor.ID, now); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "A sprint with that name already exists", "name")
			}
			return zero, nil, err
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, id, nil, c.Actor.ID, "created", map[string]any{"name": name, "startDay": sd, "endDay": ed, "timezone": zone}); err != nil {
			return zero, nil, err
		}
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, id)
		return sp, nil, err
	})
}

func (s *Service) UpdateSprint(ctx context.Context, c domain.Context, in domain.UpdateSprint) (domain.Sprint, error) {
	if err := requireHuman(c); err != nil {
		return domain.Sprint{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_update", in, func(tx *sql.Tx) (domain.Sprint, *domain.Issue, error) {
		var zero domain.Sprint
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if sp.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Sprint changed; reload and reconcile your edit", "expectedRevision")
		}
		if sp.State == domain.SprintClosed || sp.State == domain.SprintCanceled {
			return zero, nil, domain.Fail("invalid_state", "A "+sp.State+" sprint is never changed", "id")
		}
		after := sp
		changes := map[string]change{}
		if in.Name != nil {
			if after.Name, err = domain.ValidSprintName(*in.Name); err != nil {
				return zero, nil, err
			}
		}
		if in.Goal != nil {
			if after.Goal, err = domain.ValidSprintGoal(*in.Goal); err != nil {
				return zero, nil, err
			}
		}
		datesGiven := in.StartDay != nil || in.EndDay != nil || in.Timezone != nil
		if datesGiven {
			if sp.State == domain.SprintActive {
				return zero, nil, domain.Fail("invalid_state", "An active sprint's dates and zone are fixed; close it and plan another", "startDay")
			}
			if in.StartDay != nil {
				after.StartDay = *in.StartDay
			}
			if in.EndDay != nil {
				after.EndDay = *in.EndDay
			}
			if in.Timezone != nil {
				after.Timezone = strings.TrimSpace(*in.Timezone)
			}
			start, end, err := domain.SprintBounds(after.StartDay, after.EndDay, after.Timezone)
			if err != nil {
				return zero, nil, err
			}
			after.StartDay, _ = domain.ValidDay("startDay", after.StartDay)
			after.EndDay, _ = domain.ValidDay("endDay", after.EndDay)
			if other, err := s.overlapping(ctx, tx, c.WorkspaceID, sp.ID, start, end); err != nil {
				return zero, nil, err
			} else if other != "" {
				return zero, nil, domain.Fail("sprint_overlap", "These dates overlap the sprint "+other, "startDay")
			}
		}
		if err = domain.ValidCapacity(in.Capacity); err != nil {
			return zero, nil, err
		}
		if after.Capacity, err = mergeCapacity(sp.Capacity, in.Capacity, in.ClearCapacity); err != nil {
			return zero, nil, err
		}
		diff := func(name string, a, b any) {
			ja, _ := json.Marshal(a)
			jb, _ := json.Marshal(b)
			if string(ja) != string(jb) {
				changes[name] = change{a, b}
			}
		}
		diff("name", sp.Name, after.Name)
		diff("goal", sp.Goal, after.Goal)
		diff("startDay", sp.StartDay, after.StartDay)
		diff("endDay", sp.EndDay, after.EndDay)
		diff("timezone", sp.Timezone, after.Timezone)
		diff("capacity", sp.Capacity, after.Capacity)
		if len(changes) == 0 {
			return sp, nil, nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE sprint SET name=?,goal=?,start_day=?,end_day=?,timezone=?,capacity_points=?,capacity_agent_runs=?,capacity_reviews=?,revision=revision+1,updated_ms=? WHERE id=?",
			after.Name, after.Goal, after.StartDay, after.EndDay, after.Timezone, intOrNil(after.Capacity.HumanPoints), intOrNil(after.Capacity.AgentRuns), intOrNil(after.Capacity.Reviews), s.nowMS(), sp.ID); err != nil {
			if isUnique(err) {
				return zero, nil, domain.Fail("already_exists", "A sprint with that name already exists", "name")
			}
			return zero, nil, err
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, nil, c.Actor.ID, "updated", map[string]any{"changes": changes}); err != nil {
			return zero, nil, err
		}
		out, err := s.loadSprint(ctx, tx, c.WorkspaceID, sp.ID)
		return out, nil, err
	})
}

// ---- scope ----

type memberRow struct {
	id            int64
	issueID       string
	addedMS       int64
	addedWhile    string
	statusAtAdd   string
	pointsAtAdd   sql.NullInt64
	executorAtAdd sql.NullString
}

func openMembers(ctx context.Context, tx *sql.Tx, sprintID string) ([]memberRow, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,issue_id,added_ms,added_while,status_at_add,points_at_add,executor_at_add FROM sprint_member WHERE sprint_id=? AND removed_ms IS NULL ORDER BY id", sprintID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memberRow
	for rows.Next() {
		var m memberRow
		if err = rows.Scan(&m.id, &m.issueID, &m.addedMS, &m.addedWhile, &m.statusAtAdd, &m.pointsAtAdd, &m.executorAtAdd); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) insertMember(ctx context.Context, tx *sql.Tx, workspaceID, sprintID string, i domain.Issue, by, while string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO sprint_member(workspace_id,sprint_id,issue_id,added_ms,added_by,added_while,status_at_add,points_at_add,executor_at_add) VALUES(?,?,?,?,?,?,?,?,?)",
		workspaceID, sprintID, i.ID, s.nowMS(), by, while, i.Status, intOrNil(i.StoryPoints), i.ExecutorID)
	return err
}

func dedupeStrings(in []string) []string {
	seen, out := map[string]bool{}, []string{}
	for _, x := range in {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// AddToSprint commits issues to a planned or active sprint. Every problem with every issue is reported together
// and nothing is added unless all of them can be.
func (s *Service) AddToSprint(ctx context.Context, c domain.Context, in domain.SprintScope) (domain.SprintDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SprintDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_add", in, func(tx *sql.Tx) (domain.SprintDetail, *domain.Issue, error) {
		var zero domain.SprintDetail
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.SprintID)
		if err != nil {
			return zero, nil, relabel(err, "sprintId")
		}
		if sp.State != domain.SprintPlanned && sp.State != domain.SprintActive {
			return zero, nil, domain.Fail("invalid_state", "Work can only be added to a planned or active sprint; this one is "+sp.State, "sprintId")
		}
		ids := dedupeStrings(in.IssueIDs)
		if len(ids) == 0 {
			return zero, nil, domain.Fail("validation_failed", "Name at least one issue", "issueIds")
		}
		current, err := openMembers(ctx, tx, sp.ID)
		if err != nil {
			return zero, nil, err
		}
		if len(current)+len(ids) > domain.MaxSprintMembers {
			return zero, nil, domain.Fail("limit_reached", "A sprint holds at most 200 issues", "issueIds")
		}
		var problems []domain.Problem
		var toAdd []domain.Issue
		for _, ref := range ids {
			i, err := get(ctx, tx, c, ref)
			if err != nil {
				problems = append(problems, asProblem(relabel(err, "issueIds"), "issueIds"))
				continue
			}
			var inSprint, inName string
			err = tx.QueryRowContext(ctx, "SELECT m.sprint_id, sp.name FROM sprint_member m JOIN sprint sp ON sp.id=m.sprint_id WHERE m.issue_id=? AND m.removed_ms IS NULL", i.ID).Scan(&inSprint, &inName)
			if err == nil {
				if inSprint != sp.ID {
					problems = append(problems, domain.Problem{Field: "issueIds", Code: "in_sprint", Message: i.Identifier + " is already in the sprint " + inName + "; take it out of there first"})
				}
				continue // already in this sprint: nothing to do, so a retry is harmless
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return zero, nil, err
			}
			it, _, err := sprintItem(ctx, tx, i)
			if err != nil {
				return zero, nil, err
			}
			if p := domain.CommitProblems(it); len(p) > 0 {
				problems = append(problems, p...)
				continue
			}
			toAdd = append(toAdd, i)
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		for _, i := range toAdd {
			if err = s.insertMember(ctx, tx, c.WorkspaceID, sp.ID, i, c.Actor.ID, sp.State); err != nil {
				return zero, nil, err
			}
			iid := i.ID
			if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, &iid, c.Actor.ID, "scope_added", map[string]any{"identifier": i.Identifier, "points": intOrNil(i.StoryPoints), "executorId": i.ExecutorID, "afterStart": sp.State == domain.SprintActive, "reason": strings.TrimSpace(in.Reason)}); err != nil {
				return zero, nil, err
			}
		}
		d, err := s.sprintDetail(ctx, tx, c, sp.ID)
		return d, nil, err
	})
}

// RemoveFromSprint takes issues out of a planned or active sprint, keeping the record that they were in it.
func (s *Service) RemoveFromSprint(ctx context.Context, c domain.Context, in domain.SprintScope) (domain.SprintDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SprintDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_remove", in, func(tx *sql.Tx) (domain.SprintDetail, *domain.Issue, error) {
		var zero domain.SprintDetail
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.SprintID)
		if err != nil {
			return zero, nil, relabel(err, "sprintId")
		}
		if sp.State != domain.SprintPlanned && sp.State != domain.SprintActive {
			return zero, nil, domain.Fail("invalid_state", "Work can only be removed from a planned or active sprint; this one is "+sp.State, "sprintId")
		}
		reason, err := domain.ValidSprintNote("reason", in.Reason)
		if err != nil {
			return zero, nil, err
		}
		ids := dedupeStrings(in.IssueIDs)
		if len(ids) == 0 {
			return zero, nil, domain.Fail("validation_failed", "Name at least one issue", "issueIds")
		}
		var problems []domain.Problem
		var found []domain.Issue
		for _, ref := range ids {
			i, err := get(ctx, tx, c, ref)
			if err != nil {
				problems = append(problems, asProblem(relabel(err, "issueIds"), "issueIds"))
				continue
			}
			var n int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sprint_member WHERE sprint_id=? AND issue_id=? AND removed_ms IS NULL", sp.ID, i.ID).Scan(&n); err != nil {
				return zero, nil, err
			}
			if n == 0 {
				problems = append(problems, domain.Problem{Field: "issueIds", Code: "not_in_sprint", Message: i.Identifier + " is not in this sprint"})
				continue
			}
			found = append(found, i)
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		now := s.nowMS()
		for _, i := range found {
			if _, err = tx.ExecContext(ctx, "UPDATE sprint_member SET removed_ms=?,removed_by=?,outcome='removed',reason=? WHERE sprint_id=? AND issue_id=? AND removed_ms IS NULL", now, c.Actor.ID, reason, sp.ID, i.ID); err != nil {
				return zero, nil, err
			}
			iid := i.ID
			if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, &iid, c.Actor.ID, "scope_removed", map[string]any{"identifier": i.Identifier, "points": intOrNil(i.StoryPoints), "executorId": i.ExecutorID, "afterStart": sp.State == domain.SprintActive, "reason": reason}); err != nil {
				return zero, nil, err
			}
		}
		d, err := s.sprintDetail(ctx, tx, c, sp.ID)
		return d, nil, err
	})
}

// ---- lifecycle ----

func (s *Service) currentItems(ctx context.Context, tx *sql.Tx, c domain.Context, sprintID string) ([]domain.SprintItem, []memberRow, error) {
	members, err := openMembers(ctx, tx, sprintID)
	if err != nil {
		return nil, nil, err
	}
	items := make([]domain.SprintItem, 0, len(members))
	for _, m := range members {
		i, err := get(ctx, tx, c, m.issueID)
		if err != nil {
			return nil, nil, err
		}
		it, _, err := sprintItem(ctx, tx, i)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, it)
	}
	return items, members, nil
}

func (s *Service) saveSnapshot(ctx context.Context, tx *sql.Tx, workspaceID, sprintID, kind, actorID string, data any) error {
	raw, _ := json.Marshal(data)
	_, err := tx.ExecContext(ctx, "INSERT INTO sprint_snapshot(workspace_id,sprint_id,kind,at_ms,actor_id,data) VALUES(?,?,?,?,?,?)", workspaceID, sprintID, kind, s.nowMS(), actorID, string(raw))
	return err
}

// StartSprint commits the sprint: its scope as it stands is frozen as the original commitment.
func (s *Service) StartSprint(ctx context.Context, c domain.Context, in domain.SprintRef) (domain.SprintDetail, error) {
	if err := requireHuman(c); err != nil {
		return domain.SprintDetail{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_start", in, func(tx *sql.Tx) (domain.SprintDetail, *domain.Issue, error) {
		var zero domain.SprintDetail
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if sp.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Sprint changed; reload and reconcile", "expectedRevision")
		}
		if sp.State != domain.SprintPlanned {
			return zero, nil, domain.Fail("invalid_state", "Only a planned sprint can be started; this one is "+sp.State, "id")
		}
		_, end, _ := domain.SprintBounds(sp.StartDay, sp.EndDay, sp.Timezone)
		if !time.UnixMilli(s.nowMS()).Before(end) {
			return zero, nil, domain.Fail("sprint_window_passed", "This sprint's last day has passed. Change its dates (while it is planned) or plan another.", "id")
		}
		var other string
		err = tx.QueryRowContext(ctx, "SELECT name FROM sprint WHERE workspace_id=? AND state='active'", c.WorkspaceID).Scan(&other)
		if err == nil {
			return zero, nil, domain.Fail("sprint_active", "The sprint "+other+" is still active; close it before starting another", "id")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return zero, nil, err
		}
		items, _, err := s.currentItems(ctx, tx, c, sp.ID)
		if err != nil {
			return zero, nil, err
		}
		if len(items) == 0 {
			return zero, nil, domain.Fail("empty_sprint", "A sprint with nothing in it has no commitment to start; add work first", "id")
		}
		var problems []domain.Problem
		for _, it := range items {
			problems = append(problems, domain.CommitProblems(it)...)
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "UPDATE sprint SET state='active',started_ms=?,started_by=?,revision=revision+1,updated_ms=? WHERE id=?", now, c.Actor.ID, now, sp.ID); err != nil {
			return zero, nil, err
		}
		snap := domain.SprintSnapshot{At: msStamp(now), ByID: c.Actor.ID, Items: items, Totals: domain.CountSprint(items)}
		if err = s.saveSnapshot(ctx, tx, c.WorkspaceID, sp.ID, "commitment", c.Actor.ID, snap); err != nil {
			return zero, nil, err
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, nil, c.Actor.ID, "started", map[string]any{"totals": snap.Totals}); err != nil {
			return zero, nil, err
		}
		if err = s.noteSprint(ctx, tx, c.WorkspaceID, sp, domain.InboxSprintStarted, "started the sprint "+sp.Name+" with "+plural(snap.Totals.Issues, "issue", "issues"), c.Actor.ID,
			map[string]any{"issues": snap.Totals.Issues, "humanPoints": snap.Totals.HumanPoints, "agentIssues": snap.Totals.AgentIssues}); err != nil {
			return zero, nil, err
		}
		d, err := s.sprintDetail(ctx, tx, c, sp.ID)
		return d, nil, err
	})
}

// CancelSprint abandons a sprint that never started. Its scope is released and the record kept.
func (s *Service) CancelSprint(ctx context.Context, c domain.Context, in domain.SprintRef) (domain.Sprint, error) {
	if err := requireHuman(c); err != nil {
		return domain.Sprint{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_cancel", in, func(tx *sql.Tx) (domain.Sprint, *domain.Issue, error) {
		var zero domain.Sprint
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if sp.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Sprint changed; reload and reconcile", "expectedRevision")
		}
		if sp.State != domain.SprintPlanned {
			return zero, nil, domain.Fail("invalid_state", "Only a planned sprint can be canceled; an active one is closed", "id")
		}
		reason, err := domain.ValidSprintNote("reason", in.Reason)
		if err != nil {
			return zero, nil, err
		}
		if reason == "" {
			return zero, nil, domain.Fail("validation_failed", "Say why the sprint is being canceled", "reason")
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "UPDATE sprint_member SET removed_ms=?,removed_by=?,outcome='sprint_canceled' WHERE sprint_id=? AND removed_ms IS NULL", now, c.Actor.ID, sp.ID); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE sprint SET state='canceled',canceled_ms=?,canceled_by=?,cancel_reason=?,revision=revision+1,updated_ms=? WHERE id=?", now, c.Actor.ID, reason, now, sp.ID); err != nil {
			return zero, nil, err
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, nil, c.Actor.ID, "canceled", map[string]any{"reason": reason}); err != nil {
			return zero, nil, err
		}
		out, err := s.loadSprint(ctx, tx, c.WorkspaceID, sp.ID)
		return out, nil, err
	})
}

func (s *Service) sprintChanges(ctx context.Context, tx *sql.Tx, sprintID string, sinceMS int64) ([]domain.ScopeChange, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.at_ms,e.actor_id,e.kind,coalesce(e.issue_id,''),e.detail FROM sprint_event e WHERE e.sprint_id=? AND e.at_ms>=? AND e.kind IN ('scope_added','scope_removed','estimate_changed','executor_changed') ORDER BY e.id`, sprintID, sinceMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ScopeChange{}
	for rows.Next() {
		var at int64
		var actor, kind, issue, raw string
		if err = rows.Scan(&at, &actor, &kind, &issue, &raw); err != nil {
			return nil, err
		}
		var d struct {
			Identifier string  `json:"identifier"`
			Points     *int    `json:"points"`
			AfterStart bool    `json:"afterStart"`
			Reason     string  `json:"reason"`
			From       *string `json:"from"`
			To         *string `json:"to"`
			FromKind   string  `json:"fromKind"`
			ToKind     string  `json:"toKind"`
			FromPoints *int    `json:"fromPoints"`
			ToPoints   *int    `json:"toPoints"`
		}
		_ = json.Unmarshal([]byte(raw), &d)
		if (kind == "scope_added" || kind == "scope_removed") && !d.AfterStart {
			continue // planning changes before the start are the plan, not changes to it
		}
		out = append(out, domain.ScopeChange{At: msStamp(at), ActorID: actor, Kind: kind, IssueID: issue, Identifier: d.Identifier, Points: d.Points, From: d.From, To: d.To,
			FromKind: d.FromKind, ToKind: d.ToKind, FromPoints: d.FromPoints, ToPoints: d.ToPoints, Reason: d.Reason})
	}
	return out, rows.Err()
}

// CloseSprint ends an active sprint. Done work stays with it; each unfinished issue goes to the backlog or to the
// next planned sprint as chosen. The closing summary is written once and never changed.
func (s *Service) CloseSprint(ctx context.Context, c domain.Context, in domain.CloseSprint) (domain.SprintReport, error) {
	if err := requireHuman(c); err != nil {
		return domain.SprintReport{}, err
	}
	return run(s, ctx, c, in.OperationID, "sprint_close", in, func(tx *sql.Tx) (domain.SprintReport, *domain.Issue, error) {
		var zero domain.SprintReport
		sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if sp.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Sprint changed; reload and reconcile", "expectedRevision")
		}
		if sp.State != domain.SprintActive {
			return zero, nil, domain.Fail("invalid_state", "Only an active sprint can be closed; this one is "+sp.State, "id")
		}
		note, err := domain.ValidSprintNote("note", in.Note)
		if err != nil {
			return zero, nil, err
		}
		items, members, err := s.currentItems(ctx, tx, c, sp.ID)
		if err != nil {
			return zero, nil, err
		}
		var unfinished []string
		for _, it := range items {
			if it.Status != domain.StatusDone && it.Status != domain.StatusCanceled {
				unfinished = append(unfinished, it.IssueID)
			}
		}
		plan, err := domain.PlanCarryover(in.Carryover, unfinished)
		if err != nil {
			return zero, nil, err
		}
		var next domain.Sprint
		if in.Carryover.NextSprintID != "" {
			if next, err = s.loadSprint(ctx, tx, c.WorkspaceID, in.Carryover.NextSprintID); err != nil {
				return zero, nil, relabel(err, "carryover.nextSprintId")
			}
			if next.ID == sp.ID || next.State != domain.SprintPlanned {
				return zero, nil, domain.Fail("validation_failed", "Work is carried into a different, planned sprint", "carryover.nextSprintId")
			}
		}
		if next.ID != "" {
			existing, err := openMembers(ctx, tx, next.ID)
			if err != nil {
				return zero, nil, err
			}
			carrying := 0
			for _, d := range plan {
				if d == domain.CarryNext {
					carrying++
				}
			}
			if len(existing)+carrying > domain.MaxSprintMembers {
				return zero, nil, domain.Fail("limit_reached", "The next sprint would hold more than 200 issues", "carryover.nextSprintId")
			}
		}
		commit, err := s.loadSnapshot(ctx, tx, sp.ID, "commitment")
		if err != nil {
			return zero, nil, err
		}
		started := time.Now().UnixMilli()
		if sp.StartedAt != nil {
			if t := parseStamp(*sp.StartedAt); t != nil {
				started = t.UnixMilli()
			}
		}
		changes, err := s.sprintChanges(ctx, tx, sp.ID, started)
		if err != nil {
			return zero, nil, err
		}
		now := s.nowMS()
		cl := domain.SprintClose{At: msStamp(now), ByID: c.Actor.ID, Note: note, Items: []domain.ClosedItem{}, Added: []domain.ScopeChange{}, Removed: []domain.ScopeChange{}, Estimates: []domain.ScopeChange{}, Reassigned: []domain.ScopeChange{}}
		_, end, _ := domain.SprintBounds(sp.StartDay, sp.EndDay, sp.Timezone)
		cl.Early, cl.Late = time.UnixMilli(now).Before(end), !time.UnixMilli(now).Before(end)
		if commit != nil {
			cl.Committed = commit.Totals
		}
		reassigned := map[string]bool{}
		for _, ch := range changes {
			switch ch.Kind {
			case "scope_added":
				cl.Added = append(cl.Added, ch)
			case "scope_removed":
				cl.Removed = append(cl.Removed, ch)
			case "estimate_changed":
				cl.Estimates = append(cl.Estimates, ch)
			case "executor_changed":
				cl.Reassigned = append(cl.Reassigned, ch)
				reassigned[ch.IssueID] = true
			}
		}
		var doneItems []domain.SprintItem
		for n, it := range items {
			m := members[n]
			ci := domain.ClosedItem{SprintItem: it, AddedAfterStart: m.addedWhile == domain.SprintActive, Reassigned: reassigned[it.IssueID]}
			switch {
			case it.Status == domain.StatusDone:
				ci.Outcome = domain.OutcomeDone
				doneItems = append(doneItems, it)
			case it.Status == domain.StatusCanceled:
				ci.Outcome = domain.OutcomeCanceled
				cl.Canceled++
			case plan[it.IssueID] == domain.CarryNext:
				ci.Outcome = domain.OutcomeCarriedOver
				id := next.ID
				ci.CarriedTo = &id
				cl.Carried++
			default:
				ci.Outcome = domain.OutcomeBacklog
				cl.Returned++
			}
			cl.Items = append(cl.Items, ci)
		}
		cl.Completed = domain.CountSprint(doneItems)
		// Close out the members first, so each issue is free to join the next sprint.
		for _, ci := range cl.Items {
			if _, err = tx.ExecContext(ctx, "UPDATE sprint_member SET removed_ms=?,removed_by=?,outcome=?,carried_to=? WHERE sprint_id=? AND issue_id=? AND removed_ms IS NULL", now, c.Actor.ID, ci.Outcome, ci.CarriedTo, sp.ID, ci.IssueID); err != nil {
				return zero, nil, err
			}
		}
		for _, ci := range cl.Items {
			if ci.Outcome != domain.OutcomeCarriedOver {
				continue
			}
			i, err := get(ctx, tx, c, ci.IssueID)
			if err != nil {
				return zero, nil, err
			}
			if err = s.insertMember(ctx, tx, c.WorkspaceID, next.ID, i, c.Actor.ID, domain.SprintPlanned); err != nil {
				return zero, nil, err
			}
			iid := i.ID
			if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, next.ID, &iid, c.Actor.ID, "carried_in", map[string]any{"identifier": i.Identifier, "fromSprintId": sp.ID, "points": intOrNil(i.StoryPoints)}); err != nil {
				return zero, nil, err
			}
		}
		if err = s.saveSnapshot(ctx, tx, c.WorkspaceID, sp.ID, "close", c.Actor.ID, cl); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE sprint SET state='closed',closed_ms=?,closed_by=?,close_note=?,revision=revision+1,updated_ms=? WHERE id=?", now, c.Actor.ID, note, now, sp.ID); err != nil {
			return zero, nil, err
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sp.ID, nil, c.Actor.ID, "closed", map[string]any{"completed": cl.Completed, "carried": cl.Carried, "returned": cl.Returned, "canceled": cl.Canceled}); err != nil {
			return zero, nil, err
		}
		if err = s.noteSprint(ctx, tx, c.WorkspaceID, sp, domain.InboxSprintClosed, "closed the sprint "+sp.Name+": "+strconv.Itoa(cl.Completed.Issues)+" of "+plural(len(cl.Items), "issue", "issues")+" done, "+strconv.Itoa(cl.Carried+cl.Returned)+" unfinished", c.Actor.ID,
			map[string]any{"done": cl.Completed.Issues, "members": len(cl.Items), "carried": cl.Carried, "returned": cl.Returned, "canceled": cl.Canceled}); err != nil {
			return zero, nil, err
		}
		rep, err := s.sprintReport(ctx, tx, c, sp.ID)
		return rep, nil, err
	})
}

func parseStamp(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

func (s *Service) loadSnapshot(ctx context.Context, tx *sql.Tx, sprintID, kind string) (*domain.SprintSnapshot, error) {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT data FROM sprint_snapshot WHERE sprint_id=? AND kind=?", sprintID, kind).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snap domain.SprintSnapshot
	if err = json.Unmarshal([]byte(raw), &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// ---- reads ----

func (s *Service) sprintDetail(ctx context.Context, tx *sql.Tx, c domain.Context, id string) (domain.SprintDetail, error) {
	var zero domain.SprintDetail
	sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return zero, err
	}
	d := domain.SprintDetail{Sprint: sp, Members: []domain.SprintMember{}, Changes: []domain.ScopeChange{}}
	members, err := openMembers(ctx, tx, sp.ID)
	if err != nil {
		return zero, err
	}
	var items []domain.SprintItem
	for _, m := range members {
		i, err := get(ctx, tx, c, m.issueID)
		if err != nil {
			return zero, err
		}
		it, blockers, err := sprintItem(ctx, tx, i)
		if err != nil {
			return zero, err
		}
		var pts *int
		if m.pointsAtAdd.Valid {
			n := int(m.pointsAtAdd.Int64)
			pts = &n
		}
		if blockers == nil {
			blockers = []string{}
		}
		d.Members = append(d.Members, domain.SprintMember{SprintItem: it, Title: i.Title, AddedAt: msStamp(m.addedMS), AddedAfterStart: m.addedWhile == domain.SprintActive,
			StatusAtAdd: m.statusAtAdd, PointsAtAdd: pts, BlockedBy: blockers, Problems: nonNilProblems(domain.CommitProblems(it))})
		items = append(items, it)
	}
	d.Totals = domain.CountSprint(items)
	if d.Committed, err = s.loadSnapshot(ctx, tx, sp.ID, "commitment"); err != nil {
		return zero, err
	}
	if sp.State == domain.SprintActive {
		if t := parseStamp(*sp.StartedAt); t != nil {
			if d.Changes, err = s.sprintChanges(ctx, tx, sp.ID, t.UnixMilli()); err != nil {
				return zero, err
			}
		}
	}
	return d, nil
}

func nonNilProblems(p []domain.Problem) []domain.Problem {
	if p == nil {
		return []domain.Problem{}
	}
	return p
}

// GetSprint returns a sprint with its current members. For a closed sprint the members are those at close.
func (s *Service) GetSprint(ctx context.Context, c domain.Context, id string) (domain.SprintDetail, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return domain.SprintDetail{}, err
	}
	defer tx.Rollback()
	d, err := s.sprintDetail(ctx, tx, c, id)
	if err != nil {
		return d, err
	}
	if d.State == domain.SprintClosed {
		return s.closedDetail(ctx, tx, c, d)
	}
	return d, nil
}

// closedDetail lists a closed sprint's members from the frozen summary, so a later change to an issue (a
// new title aside) cannot change what the sprint recorded.
func (s *Service) closedDetail(ctx context.Context, tx *sql.Tx, c domain.Context, d domain.SprintDetail) (domain.SprintDetail, error) {
	cl, err := s.loadClose(ctx, tx, d.ID)
	if err != nil || cl == nil {
		return d, err
	}
	d.Members = []domain.SprintMember{}
	var items []domain.SprintItem
	for _, ci := range cl.Items {
		title := ""
		_ = tx.QueryRowContext(ctx, "SELECT title FROM issue WHERE id=?", ci.IssueID).Scan(&title)
		d.Members = append(d.Members, domain.SprintMember{SprintItem: ci.SprintItem, Title: title, AddedAfterStart: ci.AddedAfterStart, BlockedBy: []string{}, Problems: []domain.Problem{}})
		items = append(items, ci.SprintItem)
	}
	d.Totals = domain.CountSprint(items)
	return d, nil
}

func (s *Service) loadClose(ctx context.Context, tx *sql.Tx, sprintID string) (*domain.SprintClose, error) {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT data FROM sprint_snapshot WHERE sprint_id=? AND kind='close'", sprintID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cl domain.SprintClose
	if err = json.Unmarshal([]byte(raw), &cl); err != nil {
		return nil, err
	}
	return &cl, nil
}

func (s *Service) sprintReport(ctx context.Context, tx *sql.Tx, c domain.Context, id string) (domain.SprintReport, error) {
	var zero domain.SprintReport
	sp, err := s.loadSprint(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return zero, err
	}
	if sp.State != domain.SprintClosed {
		return zero, domain.Fail("invalid_state", "Only a closed sprint has a report; this one is "+sp.State, "id")
	}
	cl, err := s.loadClose(ctx, tx, sp.ID)
	if err != nil || cl == nil {
		return zero, errors.Join(err, errors.New("closed sprint without a closing summary"))
	}
	rep := domain.SprintReport{Sprint: sp, Closing: *cl, AcceptedAfterClose: []domain.AcceptedLater{}}
	if rep.Committed, err = s.loadSnapshot(ctx, tx, sp.ID, "commitment"); err != nil {
		return zero, err
	}
	closedMS := int64(0)
	if sp.ClosedAt != nil {
		if t := parseStamp(*sp.ClosedAt); t != nil {
			closedMS = t.UnixMilli()
		}
	}
	for _, ci := range cl.Items {
		if ci.Outcome != domain.OutcomeCarriedOver && ci.Outcome != domain.OutcomeBacklog {
			continue
		}
		var status string
		if err = tx.QueryRowContext(ctx, "SELECT status FROM issue WHERE id=?", ci.IssueID).Scan(&status); err != nil {
			return zero, err
		}
		if status != domain.StatusDone {
			continue
		}
		var decided sql.NullInt64
		err = tx.QueryRowContext(ctx, "SELECT decided_ms FROM submission WHERE issue_id=? AND state IN ('accepted','reopened') ORDER BY number DESC LIMIT 1", ci.IssueID).Scan(&decided)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !decided.Valid) {
			rep.AcceptedUnknown++
			continue
		}
		if err != nil {
			return zero, err
		}
		if decided.Int64 > closedMS {
			at := msStamp(decided.Int64)
			rep.AcceptedAfterClose = append(rep.AcceptedAfterClose, domain.AcceptedLater{IssueID: ci.IssueID, Identifier: ci.Identifier, AcceptedAt: &at})
		}
	}
	return rep, nil
}

// SprintReport returns a closed sprint's frozen summary, with work accepted after the close read live.
func (s *Service) SprintReport(ctx context.Context, c domain.Context, id string) (domain.SprintReport, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return domain.SprintReport{}, err
	}
	defer tx.Rollback()
	return s.sprintReport(ctx, tx, c, id)
}

// ListSprints returns sprints newest first (by start day), with their live totals.
func (s *Service) ListSprints(ctx context.Context, c domain.Context, q domain.SprintQuery) ([]domain.SprintSummary, error) {
	if q.State != "" && q.State != domain.SprintPlanned && q.State != domain.SprintActive && q.State != domain.SprintClosed && q.State != domain.SprintCanceled {
		return nil, domain.Fail("validation_failed", "state must be planned, active, closed or canceled", "state")
	}
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	where, args := "workspace_id=?", []any{c.WorkspaceID}
	if q.State != "" {
		where, args = where+" AND state=?", append(args, q.State)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+sprintCols+" FROM sprint WHERE "+where+" ORDER BY start_day DESC, id LIMIT ?", append(args, domain.MaxSprintsListed)...)
	if err != nil {
		return nil, err
	}
	var sps []domain.Sprint
	for rows.Next() {
		sp, err := s.scanSprint(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		sps = append(sps, sp)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out := []domain.SprintSummary{}
	for _, sp := range sps {
		d, err := s.sprintDetail(ctx, tx, c, sp.ID)
		if err != nil {
			return nil, err
		}
		if sp.State == domain.SprintClosed {
			if d, err = s.closedDetail(ctx, tx, c, d); err != nil {
				return nil, err
			}
		}
		out = append(out, domain.SprintSummary{Sprint: sp, Totals: d.Totals})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartDay > out[j].StartDay })
	return out, nil
}

// SprintEvents is the sprint's history, newest first.
func (s *Service) SprintEvents(ctx context.Context, c domain.Context, id string) ([]domain.SprintEvent, error) {
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.loadSprint(ctx, tx, c.WorkspaceID, id); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,issue_id,at_ms,actor_id,kind,detail FROM sprint_event WHERE sprint_id=? AND workspace_id=? ORDER BY id DESC LIMIT 500", id, c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SprintEvent{}
	for rows.Next() {
		var e domain.SprintEvent
		var at int64
		var raw string
		if err = rows.Scan(&e.ID, &e.IssueID, &at, &e.ActorID, &e.Kind, &raw); err != nil {
			return nil, err
		}
		e.At, e.Detail = msStamp(at), map[string]any{}
		_ = json.Unmarshal([]byte(raw), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// noteSprintChange records an estimate or executor change on work in the active sprint. The commitment snapshot is
// never edited; the change is an event, so a report can say what moved and when.
func (s *Service) noteSprintChange(ctx context.Context, tx *sql.Tx, c domain.Context, before, after domain.Issue) error {
	pointsChanged := intOrNil(before.StoryPoints) != intOrNil(after.StoryPoints)
	execChanged := !sameID(before.ExecutorID, after.ExecutorID)
	if !pointsChanged && !execChanged {
		return nil
	}
	var sprintID string
	err := tx.QueryRowContext(ctx, "SELECT m.sprint_id FROM sprint_member m JOIN sprint sp ON sp.id=m.sprint_id WHERE m.issue_id=? AND m.removed_ms IS NULL AND sp.state='active'", after.ID).Scan(&sprintID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	iid := after.ID
	if pointsChanged {
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sprintID, &iid, c.Actor.ID, "estimate_changed", map[string]any{"identifier": after.Identifier, "fromPoints": intOrNil(before.StoryPoints), "toPoints": intOrNil(after.StoryPoints), "points": intOrNil(after.StoryPoints)}); err != nil {
			return err
		}
	}
	if execChanged {
		kindOf := func(id *string) string {
			if id == nil {
				return ""
			}
			var k string
			_ = tx.QueryRowContext(ctx, "SELECT kind FROM actor WHERE id=?", *id).Scan(&k)
			return k
		}
		if err = s.addSprintEvent(ctx, tx, c.WorkspaceID, sprintID, &iid, c.Actor.ID, "executor_changed", map[string]any{"identifier": after.Identifier, "from": before.ExecutorID, "to": after.ExecutorID, "fromKind": kindOf(before.ExecutorID), "toKind": kindOf(after.ExecutorID), "points": intOrNil(after.StoryPoints)}); err != nil {
			return err
		}
	}
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
