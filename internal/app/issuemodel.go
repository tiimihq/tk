package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

const columns = "i.id,i.identifier,i.workspace_id,i.title,i.description,i.status,i.creator_id,i.owner_id,i.executor_id,i.reviewer_id,i.revision,i.created_at,i.updated_at," +
	"i.type,i.priority,i.parent_id,i.rank,i.story_points,i.acceptance,i.context,i.validation_plan,i.execution_policy,i.work_kind,i.repository,i.base_ref,i.custom_fields,i.project_id,i.milestone_id,i.deferred_until,i.deferred_timezone"

type scanner interface{ Scan(...any) error }

func scan(row scanner) (domain.Issue, error) {
	var i domain.Issue
	var points sql.NullInt64
	var acceptance, custom string
	err := row.Scan(&i.ID, &i.Identifier, &i.WorkspaceID, &i.Title, &i.Description, &i.Status, &i.CreatorID, &i.OwnerID, &i.ExecutorID, &i.ReviewerID, &i.Revision, &i.CreatedAt, &i.UpdatedAt,
		&i.Type, &i.Priority, &i.ParentID, &i.Rank, &points, &acceptance, &i.Context, &i.ValidationPlan, &i.ExecutionPolicy, &i.WorkKind, &i.Repository, &i.BaseRef, &custom, &i.ProjectID, &i.MilestoneID, &i.DeferredUntil, &i.DeferredTimezone)
	if err != nil {
		return i, err
	}
	i.CustomFields = map[string]any{}
	if err = json.Unmarshal([]byte(custom), &i.CustomFields); err != nil || i.CustomFields == nil {
		i.CustomFields = map[string]any{}
	}
	if points.Valid {
		n := int(points.Int64)
		i.StoryPoints = &n
	}
	i.Acceptance = []string{}
	if err = json.Unmarshal([]byte(acceptance), &i.Acceptance); err != nil || i.Acceptance == nil {
		i.Acceptance = []string{}
	}
	return i, nil
}

func get(ctx context.Context, tx *sql.Tx, c domain.Context, id string) (domain.Issue, error) {
	i, e := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.workspace_id=? AND (i.id=? OR i.identifier=? OR i.id IN (SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?))", c.WorkspaceID, id, strings.ToUpper(id), c.WorkspaceID, strings.ToUpper(id)))
	if errors.Is(e, sql.ErrNoRows) {
		e = domain.Fail("not_found", "Issue not found", "id")
	}
	return i, e
}

// stampLayout is fixed-width (nanoseconds always nine digits), so timestamp strings sort
// chronologically. time.RFC3339Nano trims trailing zeros, which makes some strings sort wrongly.
const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(t time.Time) string { return t.UTC().Format(stampLayout) }
func now() string              { return stamp(time.Now()) }

// nextRank is the rank that places an issue at the bottom of its priority group.
func nextRank(ctx context.Context, tx *sql.Tx, workspaceID, priority, excludeID string) (int64, error) {
	var max sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT max(rank) FROM issue WHERE workspace_id=? AND priority=? AND id<>?", workspaceID, priority, excludeID).Scan(&max); err != nil {
		return 0, err
	}
	if !max.Valid {
		return rankGap, nil
	}
	return max.Int64 + rankGap, nil
}

const rankGap = 1024

// actorKind returns the kind of an actor in the workspace, or a validation error naming field.
func actorKind(ctx context.Context, tx *sql.Tx, workspaceID, id, field string) (string, error) {
	var kind string
	err := tx.QueryRowContext(ctx, "SELECT kind FROM actor WHERE id=? AND workspace_id=?", id, workspaceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.Fail("validation_failed", "No such person or agent in this workspace", field)
	}
	return kind, err
}

// facts gathers what readiness needs beyond the issue row.
func facts(ctx context.Context, tx *sql.Tx, i domain.Issue) (domain.ReadinessFacts, error) {
	var f domain.ReadinessFacts
	var err error
	if f.CustomFields, err = loadFieldDefs(ctx, tx, i.WorkspaceID); err != nil {
		return f, err
	}
	if f.Rules, err = loadActiveRules(ctx, tx, i.WorkspaceID); err != nil {
		return f, err
	}
	if i.ExecutorID != nil {
		if f.ExecutorKind, err = actorKind(ctx, tx, i.WorkspaceID, *i.ExecutorID, "executorId"); err != nil {
			return f, err
		}
		if f.ExecutorKind == "agent" {
			if profile, err := currentProfile(ctx, tx, *i.ExecutorID); err != nil {
				return f, err
			} else if profile != nil {
				f.ExecutorPolicies = profile.Policies
			}
		}
	}
	if i.OwnerID != nil {
		if f.OwnerKind, err = actorKind(ctx, tx, i.WorkspaceID, *i.OwnerID, "ownerId"); err != nil {
			return f, err
		}
	}
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issue WHERE parent_id=?)", i.ID).Scan(&f.HasChildren); err != nil {
		return f, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT b.identifier FROM issue_link l JOIN issue b ON b.id=l.from_id
 WHERE l.to_id=? AND l.kind='blocks' AND b.status NOT IN ('done','canceled') ORDER BY b.identifier`, i.ID)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return f, err
		}
		f.OpenBlockers = append(f.OpenBlockers, id)
	}
	return f, rows.Err()
}

// ancestors counts the ancestors of an issue and reports whether walking up meets `target`.
func ancestors(ctx context.Context, tx *sql.Tx, id, target string) (count int, meets bool, err error) {
	cur := id
	for n := 0; n < 16; n++ {
		var parent sql.NullString
		if err = tx.QueryRowContext(ctx, "SELECT parent_id FROM issue WHERE id=?", cur).Scan(&parent); err != nil {
			return
		}
		if !parent.Valid {
			return
		}
		count++
		if parent.String == target {
			meets = true
		}
		cur = parent.String
	}
	return count, meets, domain.Fail("validation_failed", "Hierarchy is deeper than supported", "parentId")
}

// subtreeHeight is how many levels exist below an issue (0 for a leaf).
func subtreeHeight(ctx context.Context, tx *sql.Tx, id string) (int, error) {
	var h int
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE d(id,lvl) AS (
  SELECT id,0 FROM issue WHERE parent_id=? UNION ALL SELECT i.id,d.lvl+1 FROM issue i JOIN d ON i.parent_id=d.id)
 SELECT coalesce(max(lvl)+1,0) FROM d`, id).Scan(&h)
	return h, err
}

// bump advances an issue's revision (optionally setting its rank) and records the history
// row that makes the change visible to every subscriber.
func bump(ctx context.Context, tx *sql.Tx, c domain.Context, id string, rank *int64, atMS int64) (domain.Issue, error) {
	stamp := now()
	var err error
	if rank != nil {
		_, err = tx.ExecContext(ctx, "UPDATE issue SET rank=?,revision=revision+1,updated_at=? WHERE id=?", *rank, stamp, id)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE issue SET revision=revision+1,updated_at=? WHERE id=?", stamp, id)
	}
	if err != nil {
		return domain.Issue{}, err
	}
	i, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", id))
	if err != nil {
		return i, err
	}
	return i, recordHistory(ctx, tx, c, i, atMS)
}

// recordHistory appends a committed revision with the time it was committed (the service clock, atMS).
func recordHistory(ctx context.Context, tx *sql.Tx, c domain.Context, i domain.Issue, atMS int64) error {
	raw, err := json.Marshal(i)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO history(issue_id,revision,actor_id,snapshot,at_ms) VALUES(?,?,?,?,?)", i.ID, i.Revision, c.Actor.ID, string(raw), atMS)
	return err
}

func checkText(field, v string, max int) error {
	if len(v) > max {
		return domain.Fail("validation_failed", fmt.Sprintf("%s exceeds %d bytes", field, max), field)
	}
	return nil
}

func validateAcceptance(list []string) ([]string, error) {
	if len(list) > domain.MaxAcceptance {
		return nil, domain.Fail("validation_failed", fmt.Sprintf("At most %d acceptance criteria", domain.MaxAcceptance), "acceptance")
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" || len(item) > domain.MaxCriterionLen {
			return nil, domain.Fail("validation_failed", fmt.Sprintf("Each acceptance criterion must contain 1–%d bytes", domain.MaxCriterionLen), "acceptance")
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) Create(ctx context.Context, c domain.Context, in domain.Create) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "create", in, func(tx *sql.Tx) (domain.Issue, error) {
		i, err := createIssue(ctx, tx, c, in)
		if err != nil {
			return i, err
		}
		return i, s.noteTriage(ctx, tx, c, i)
	})
}

// noteTriage tells the workspace's people that an agent put new work in triage.
func (s *Service) noteTriage(ctx context.Context, tx *sql.Tx, c domain.Context, i domain.Issue) error {
	if c.Actor.Kind != "agent" || i.Status != domain.StatusTriage {
		return nil
	}
	people, err := s.activeHumans(ctx, tx, c.WorkspaceID, c.Actor.ID)
	if err != nil {
		return err
	}
	_, err = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxTriageFiled, recipients: people, issue: &i, subjectKind: "issue", subjectID: i.ID, dedupe: i.ID, by: c.Actor.ID,
		summary: s.actorName(ctx, tx, c.Actor.ID) + " filed " + i.Identifier + " into triage"})
	return err
}

// createIssue inserts a new issue as the caller. People create into draft; an agent's discoveries go to triage.
func createIssue(ctx context.Context, tx *sql.Tx, c domain.Context, in domain.Create) (domain.Issue, error) {
	var i domain.Issue
	if err := validate(in.Title, in.Description); err != nil {
		return i, err
	}
	typ, prio := in.Type, in.Priority
	if typ == "" {
		typ = domain.TypeTask
	}
	if prio == "" {
		prio = domain.PriorityUnprioritized
	}
	if !domain.ValidType(typ) {
		return i, domain.Fail("validation_failed", "Unknown issue type", "type")
	}
	if !domain.ValidPriority(prio) {
		return i, domain.Fail("validation_failed", "Unknown priority", "priority")
	}
	var n int64
	if err := tx.QueryRowContext(ctx, "UPDATE workspace SET counter=counter+1 WHERE id=? RETURNING counter", c.WorkspaceID).Scan(&n); err != nil {
		return i, err
	}
	rank, err := nextRank(ctx, tx, c.WorkspaceID, prio, "")
	if err != nil {
		return i, err
	}
	stamp := now()
	i = domain.Issue{ID: newID(), Identifier: fmt.Sprintf("TI-%d", n), WorkspaceID: c.WorkspaceID, Title: strings.TrimSpace(in.Title), Description: in.Description,
		Status: domain.StatusDraft, CreatorID: c.Actor.ID, Revision: 1, CreatedAt: stamp, UpdatedAt: stamp,
		Type: typ, Priority: prio, Rank: rank, Acceptance: []string{}, WorkKind: domain.WorkOther, CustomFields: map[string]any{}}
	if c.Actor.Kind == "agent" {
		i.Status = domain.StatusTriage
	}
	if err = applyFieldDefaults(ctx, tx, &i); err != nil {
		return i, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at,type,priority,rank,custom_fields) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		i.ID, i.Identifier, i.WorkspaceID, i.Title, i.Description, i.Status, i.CreatorID, i.Revision, i.CreatedAt, i.UpdatedAt, i.Type, i.Priority, i.Rank, marshalCustom(i.CustomFields))
	return i, err
}

func (s *Service) Update(ctx context.Context, c domain.Context, in domain.Update) (domain.Issue, error) {
	return s.mutate(ctx, c, in.OperationID, "update", in, func(tx *sql.Tx) (domain.Issue, error) {
		i, e := get(ctx, tx, c, in.ID)
		if e != nil {
			return i, e
		}
		if i.Revision != in.ExpectedRevision {
			return i, domain.Fail("revision_conflict", "Issue changed; reload and reconcile your edit", "expectedRevision")
		}
		executorBefore, ownerBefore, reviewerBefore := i.ExecutorID, i.OwnerID, i.ReviewerID
		issueBefore := i
		briefBefore := domain.BriefOf(i)
		if e = applyPatch(ctx, tx, c, &i, in); e != nil {
			return i, e
		}
		// A Ready issue must keep satisfying readiness. Rejecting the edit (instead of silently
		// demoting) keeps "Ready" trustworthy for every client; move it out of Ready first.
		if i.Status == domain.StatusReady {
			f, e := facts(ctx, tx, i)
			if e != nil {
				return i, e
			}
			if r := domain.EvaluateReady(i, f); !r.Ready {
				return i, domain.FailWith("readiness_failed", "This edit would leave a Ready issue incomplete: "+r.Summary()+". Move it out of Ready first, or supply the missing fields in the same edit.", "", r)
			}
		}
		// Reassigning ends the previous executor's claim: they must not keep working on, or
		// mutate, an issue that now belongs to someone else. The issue returns to Ready if it
		// qualifies for its new executor, otherwise to Triage.
		if sameID(executorBefore, i.ExecutorID) == false {
			cl, e := activeClaim(ctx, tx, i.ID)
			if e != nil {
				return i, e
			}
			if cl != nil {
				if e = s.endClaim(ctx, tx, *cl, domain.ClaimSuperseded, "executor reassigned"); e != nil {
					return i, e
				}
				if i.Status == domain.StatusInProgress {
					if i.Status, e = statusAfterClaim(ctx, tx, i); e != nil {
						return i, e
					}
				}
			}
		}
		i.Revision++
		i.UpdatedAt = now()
		acceptance, _ := json.Marshal(i.Acceptance)
		var points any
		if i.StoryPoints != nil {
			points = *i.StoryPoints
		}
		_, e = tx.ExecContext(ctx, `UPDATE issue SET status=?,title=?,description=?,revision=?,updated_at=?,type=?,priority=?,parent_id=?,rank=?,owner_id=?,executor_id=?,reviewer_id=?,
 story_points=?,acceptance=?,context=?,validation_plan=?,execution_policy=?,work_kind=?,repository=?,base_ref=?,custom_fields=?,project_id=?,milestone_id=? WHERE id=?`,
			i.Status, i.Title, i.Description, i.Revision, i.UpdatedAt, i.Type, i.Priority, i.ParentID, i.Rank, i.OwnerID, i.ExecutorID, i.ReviewerID,
			points, string(acceptance), i.Context, i.ValidationPlan, i.ExecutionPolicy, i.WorkKind, i.Repository, i.BaseRef, marshalCustom(i.CustomFields), i.ProjectID, i.MilestoneID, i.ID)
		if e != nil {
			return i, e
		}
		for _, r := range []struct {
			role          string
			before, after *string
		}{{"owner", ownerBefore, i.OwnerID}, {"executor", executorBefore, i.ExecutorID}, {"reviewer", reviewerBefore, i.ReviewerID}} {
			if r.after == nil || sameID(r.before, r.after) {
				continue
			}
			if _, e = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxAssigned, recipients: []string{*r.after}, issue: &i, subjectKind: "issue", subjectID: i.ID,
				dedupe: i.ID + ":" + r.role + ":" + strconv.FormatInt(i.Revision, 10), by: c.Actor.ID,
				summary: s.actorName(ctx, tx, c.Actor.ID) + " made you the " + r.role + " of " + i.Identifier, detail: map[string]any{"role": r.role}}); e != nil {
				return i, e
			}
		}
		if e = s.noteSprintChange(ctx, tx, c, issueBefore, i); e != nil {
			return i, e
		}
		// If someone is executing this issue, tell them the work they were given has changed.
		return i, s.noteBriefChange(ctx, tx, c, briefBefore, i)
	})
}

// applyPatch validates and applies every supplied field to i. Nothing is written here.
func applyPatch(ctx context.Context, tx *sql.Tx, c domain.Context, i *domain.Issue, in domain.Update) error {
	changed := false
	text := func(dst *string, src *string, field string, max int) error {
		if src == nil {
			return nil
		}
		changed = true
		if err := checkText(field, *src, max); err != nil {
			return err
		}
		*dst = *src
		return nil
	}
	if in.Title != nil {
		changed = true
		i.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		changed = true
		i.Description = *in.Description
	}
	if e := validate(i.Title, i.Description); e != nil {
		return e
	}
	for _, f := range []struct {
		dst *string
		src *string
		n   string
		max int
	}{{&i.Context, in.Context, "context", domain.MaxTextField}, {&i.ValidationPlan, in.ValidationPlan, "validationPlan", domain.MaxTextField},
		{&i.Repository, in.Repository, "repository", domain.MaxRefField}, {&i.BaseRef, in.BaseRef, "baseRef", domain.MaxRefField}} {
		if e := text(f.dst, f.src, f.n, f.max); e != nil {
			return e
		}
	}
	if in.ExecutionPolicy != nil {
		changed = true
		if _, ok := domain.ExecutionPolicies[*in.ExecutionPolicy]; *in.ExecutionPolicy != "" && !ok {
			return domain.Fail("validation_failed", "Unsupported execution policy", "executionPolicy")
		}
		i.ExecutionPolicy = *in.ExecutionPolicy
	}
	if in.WorkKind != nil {
		changed = true
		if *in.WorkKind != domain.WorkCoding && *in.WorkKind != domain.WorkOther {
			return domain.Fail("validation_failed", "workKind must be coding or other", "workKind")
		}
		i.WorkKind = *in.WorkKind
	}
	if in.StoryPoints != nil {
		changed = true
		switch p := *in.StoryPoints; {
		case p == 0:
			i.StoryPoints = nil // clears; earlier estimates remain in the issue's history
		case p < domain.MinPoints || p > domain.MaxPoints:
			return domain.Fail("validation_failed", fmt.Sprintf("storyPoints must be %d–%d (0 clears it)", domain.MinPoints, domain.MaxPoints), "storyPoints")
		default:
			i.StoryPoints = &p
		}
	}
	if in.Acceptance != nil {
		changed = true
		list, e := validateAcceptance(*in.Acceptance)
		if e != nil {
			return e
		}
		i.Acceptance = list
	}
	if in.Type != nil {
		changed = true
		if !domain.ValidType(*in.Type) {
			return domain.Fail("validation_failed", "Unknown issue type", "type")
		}
		i.Type = *in.Type
	}
	if in.Priority != nil {
		changed = true
		if !domain.ValidPriority(*in.Priority) {
			return domain.Fail("validation_failed", "Unknown priority", "priority")
		}
		if *in.Priority != i.Priority {
			// A priority change moves the issue to the bottom of its new group; where it
			// belongs among its new neighbors is a separate, explicit reorder.
			rank, e := nextRank(ctx, tx, i.WorkspaceID, *in.Priority, i.ID)
			if e != nil {
				return e
			}
			i.Priority, i.Rank = *in.Priority, rank
		}
	}
	if in.ProjectID != nil || in.MilestoneID != nil {
		changed = true
		if err := applyProjectLinks(ctx, tx, i, in); err != nil {
			return err
		}
	}
	// People and agents. Roles are independent: setting one never changes another.
	for _, r := range []struct {
		dst   **string
		src   *string
		field string
		human bool
	}{{&i.OwnerID, in.OwnerID, "ownerId", true}, {&i.ExecutorID, in.ExecutorID, "executorId", false}, {&i.ReviewerID, in.ReviewerID, "reviewerId", true}} {
		if r.src == nil {
			continue
		}
		changed = true
		if *r.src == "" {
			*r.dst = nil
			continue
		}
		kind, e := actorKind(ctx, tx, i.WorkspaceID, *r.src, r.field)
		if e != nil {
			return e
		}
		var active int
		if e = tx.QueryRowContext(ctx, "SELECT active FROM actor WHERE id=?", *r.src).Scan(&active); e != nil {
			return e
		}
		if active != 1 {
			return domain.Fail("validation_failed", "This teammate is deactivated and cannot be assigned new work", r.field)
		}
		if r.human && kind != "human" {
			return domain.Fail("validation_failed", "This role must be held by a person", r.field)
		}
		id := *r.src
		*r.dst = &id
	}
	if in.ParentID != nil || in.Type != nil {
		if e := applyParent(ctx, tx, c, i, in); e != nil {
			return e
		}
		changed = true
	}
	if len(in.CustomFields) > 0 {
		if e := applyCustomValues(ctx, tx, c, i, in.CustomFields); e != nil {
			return e
		}
		changed = true
	}
	if !changed {
		return domain.Fail("validation_failed", "Supply at least one field to change", "patch")
	}
	return nil
}

// applyParent re-validates hierarchy when the parent or the type changes.
func applyParent(ctx context.Context, tx *sql.Tx, c domain.Context, i *domain.Issue, in domain.Update) error {
	if in.ParentID != nil {
		if *in.ParentID == "" {
			i.ParentID = nil
		} else {
			p, e := get(ctx, tx, c, *in.ParentID)
			if e != nil {
				if de, ok := e.(*domain.Error); ok && de.Code == "not_found" {
					return domain.Fail("validation_failed", "Parent issue not found in this workspace", "parentId")
				}
				return e
			}
			if p.ID == i.ID {
				return domain.Fail("validation_failed", "An issue cannot be its own parent", "parentId")
			}
			depth, meets, e := ancestors(ctx, tx, p.ID, i.ID)
			if e != nil {
				return e
			}
			if meets {
				return domain.Fail("validation_failed", "That parent is one of this issue's descendants; this would create a cycle", "parentId")
			}
			height, e := subtreeHeight(ctx, tx, i.ID)
			if e != nil {
				return e
			}
			if e = domain.ValidateHierarchy(i.Type, p.Type, depth, height); e != nil {
				return e
			}
			id := p.ID
			i.ParentID = &id
		}
	}
	if i.Type == domain.TypeEpic && i.ParentID != nil {
		return domain.Fail("validation_failed", "An epic is a top-level issue and cannot have a parent", "type")
	}
	return nil
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
