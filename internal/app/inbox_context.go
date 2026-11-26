package app

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Notices about a project, a milestone or a sprint, and the context shown on notices about an issue.
//
// These follow the rules in inbox.go: written in the same transaction as the change, once per recipient,
// never to the person who made the change, and never as a reason to refuse or alter the change.
// Only people receive them. An agent's inbox stays limited to what it needs to do its work.

var healthWords = map[string]string{domain.HealthOnTrack: "on track", domain.HealthAtRisk: "at risk", domain.HealthOffTrack: "off track"}

// healthText is a health in words; an empty one is "not set".
func healthText(h string) string {
	if w, ok := healthWords[h]; ok {
		return w
	}
	return "not set"
}

// projectAudience is the project's owner when that is another active person, otherwise every other active
// person: a project with no owner is everyone's to notice.
func (s *Service) projectAudience(ctx context.Context, tx *sql.Tx, ws string, p domain.Project, actor string) ([]string, error) {
	return s.personAudience(ctx, tx, ws, actor, p.OwnerID)
}

// noteHealth tells the project's audience that a person changed its health.
func (s *Service) noteHealth(ctx context.Context, tx *sql.Tx, ws string, p domain.Project, from, to, note, actor string, revision int64) error {
	people, err := s.projectAudience(ctx, tx, ws, p, actor)
	if err != nil {
		return err
	}
	text := s.actorName(ctx, tx, actor) + " set the health of " + p.Name + " to " + healthText(to)
	if to == domain.HealthNone {
		text = s.actorName(ctx, tx, actor) + " cleared the health of " + p.Name + " (it was " + healthText(from) + ")"
	}
	_, err = s.raise(ctx, tx, ws, notice{kind: domain.InboxProjectHealth, recipients: people, subjectKind: "project", subjectID: p.ID,
		dedupe: p.ID + ":" + strconv.FormatInt(revision, 10), summary: text, by: actor,
		detail: map[string]any{"projectId": p.ID, "projectName": p.Name, "from": from, "to": to, "note": note}})
	return err
}

// noteMilestone tells the project's audience a milestone was reached, dropped or reopened.
func (s *Service) noteMilestone(ctx context.Context, tx *sql.Tx, ws string, p domain.Project, m domain.Milestone, to, note, actor string, revision int64) error {
	people, err := s.projectAudience(ctx, tx, ws, p, actor)
	if err != nil {
		return err
	}
	verb := map[string]string{domain.MilestoneReached: "marked the milestone " + m.Name + " reached", domain.MilestoneDropped: "dropped the milestone " + m.Name, domain.MilestoneOpen: "reopened the milestone " + m.Name}[to]
	_, err = s.raise(ctx, tx, ws, notice{kind: domain.InboxMilestoneState, recipients: people, subjectKind: "milestone", subjectID: m.ID,
		dedupe: m.ID + ":" + strconv.FormatInt(revision, 10), summary: s.actorName(ctx, tx, actor) + " " + verb + " in " + p.Name, by: actor,
		detail: map[string]any{"projectId": p.ID, "projectName": p.Name, "milestoneId": m.ID, "milestoneName": m.Name, "to": to, "note": note}})
	return err
}

// noteSprint tells every other active person that a sprint started or closed.
func (s *Service) noteSprint(ctx context.Context, tx *sql.Tx, ws string, sp domain.Sprint, kind, text, actor string, detail map[string]any) error {
	people, err := s.activeHumans(ctx, tx, ws, actor)
	if err != nil {
		return err
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["sprintId"], detail["sprintName"] = sp.ID, sp.Name
	_, err = s.raise(ctx, tx, ws, notice{kind: kind, recipients: people, subjectKind: "sprint", subjectID: sp.ID,
		dedupe: sp.ID, summary: s.actorName(ctx, tx, actor) + " " + text, by: actor, detail: detail})
	return err
}

// inboxContexts finds, for each issue, the project, milestone and open sprint it belongs to right now.
// An issue in none of them has no entry.
func inboxContexts(ctx context.Context, tx *sql.Tx, workspaceID string, ids []string) (map[string]*domain.InboxContext, error) {
	out := map[string]*domain.InboxContext{}
	if len(ids) == 0 {
		return out, nil
	}
	marks, args := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), []any{workspaceID}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, "SELECT i.id, coalesce(p.id,''), coalesce(p.name,''), p.archived_ms IS NOT NULL, coalesce(m.id,''), coalesce(m.name,''), coalesce(m.state,'') FROM issue i LEFT JOIN project p ON p.id=i.project_id LEFT JOIN milestone m ON m.id=i.milestone_id WHERE i.workspace_id=? AND i.id IN ("+marks+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pid, pname, mid, mname, mstate string
		var archived bool
		if err = rows.Scan(&id, &pid, &pname, &archived, &mid, &mname, &mstate); err != nil {
			return nil, err
		}
		if pid == "" && mid == "" {
			continue
		}
		cx := &domain.InboxContext{}
		if pid != "" {
			cx.Project = &domain.InboxRef{ID: pid, Name: pname}
			if archived {
				cx.Project.State = "archived"
			}
		}
		if mid != "" {
			cx.Milestone = &domain.InboxRef{ID: mid, Name: mname, State: mstate}
		}
		out[id] = cx
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	srows, err := tx.QueryContext(ctx, "SELECT sm.issue_id, s.id, s.name, s.state FROM sprint_member sm JOIN sprint s ON s.id=sm.sprint_id WHERE sm.workspace_id=? AND sm.removed_ms IS NULL AND s.state IN ('planned','active') AND sm.issue_id IN ("+marks+")", args...)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var issue string
		var r domain.InboxRef
		if err = srows.Scan(&issue, &r.ID, &r.Name, &r.State); err != nil {
			return nil, err
		}
		if out[issue] == nil {
			out[issue] = &domain.InboxContext{}
		}
		out[issue].Sprint = &r
	}
	return out, srows.Err()
}
