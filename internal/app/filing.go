package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Filing work (B027).
//
// Rules every function here upholds:
//   - Filing records who filed, and optionally the run they were in. The run must be the filer's own.
//   - An agent files into triage, and may file a child only under work it holds a claim on or filed itself.
//   - Similarity is a suggestion. Nothing is refused or merged because titles look alike.
//   - The same filer repeating a dedupe key gets the same issue back, whatever the operation ID.
//   - A merge is a recorded decision with a reason; it never deletes or rewrites the duplicate's history,
//     and it is refused once work has begun on the duplicate.
//   - Every problem with a request is reported at once, by field.

func asProblem(err error, fallbackField string) domain.Problem {
	var d *domain.Error
	if errors.As(err, &d) {
		f := d.Field
		if f == "" {
			f = fallbackField
		}
		return domain.Problem{Field: f, Code: d.Code, Message: d.Message}
	}
	return domain.Problem{Field: fallbackField, Code: "invalid", Message: err.Error()}
}

// similarIssues finds existing issues whose titles share meaningful words with title.
func similarIssues(ctx context.Context, tx *sql.Tx, workspaceID, title string) ([]domain.SimilarIssue, error) {
	words := domain.TitleWords(title)
	out := []domain.SimilarIssue{}
	if len(words) == 0 {
		return out, nil
	}
	if len(words) > 8 {
		words = words[:8]
	}
	quoted := make([]string, len(words))
	for n, w := range words {
		quoted[n] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"`
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.identifier,i.title,i.status,i.type FROM issue i JOIN issue_fts f ON f.id=i.id
 WHERE i.workspace_id=? AND issue_fts MATCH ? ORDER BY bm25(issue_fts),i.created_at DESC LIMIT 60`, workspaceID, strings.Join(quoted, " OR "))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s domain.SimilarIssue
		if err = rows.Scan(&s.ID, &s.Identifier, &s.Title, &s.Status, &s.Type); err != nil {
			return nil, err
		}
		if shared := domain.SimilarWords(words, domain.TitleWords(s.Title)); shared != nil {
			s.SharedWords = shared
			out = append(out, s)
			if len(out) == domain.MaxSimilar {
				break
			}
		}
	}
	return out, rows.Err()
}

// FileIssue adds an issue with provenance. See the package comment for the rules.
func (s *Service) FileIssue(ctx context.Context, c domain.Context, in domain.File) (domain.Filed, error) {
	return run(s, ctx, c, in.OperationID, "issue_file", in, func(tx *sql.Tx) (domain.Filed, *domain.Issue, error) {
		var zero domain.Filed
		problems := domain.ValidateFileFields(in)
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		isAgent := c.Actor.Kind == "agent"
		key := strings.TrimSpace(in.DedupeKey)
		if key != "" {
			var id string
			err := tx.QueryRowContext(ctx, "SELECT issue_id FROM issue_source WHERE workspace_id=? AND creator_id=? AND dedupe_key=?", c.WorkspaceID, c.Actor.ID, key).Scan(&id)
			if err == nil {
				existing, err := get(ctx, tx, c, id)
				if err != nil {
					return zero, nil, err
				}
				return domain.Filed{Issue: existing, Outcome: "existing", Similar: []domain.SimilarIssue{}}, nil, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return zero, nil, err
			}
		}

		// Start from a template: what the caller left empty is filled from it, and what the caller wrote wins.
		var tpl *domain.Template
		if in.TemplateID != "" {
			t, err := loadTemplate(ctx, tx, c.WorkspaceID, in.TemplateID)
			if err != nil {
				return zero, nil, domain.ProblemsError([]domain.Problem{asProblem(err, "templateId")})
			}
			merged, tproblems := domain.ApplyTemplate(t, in)
			if t.ProjectID != nil && in.ProjectID == "" {
				if p, perr := loadProject(ctx, tx, c.WorkspaceID, *t.ProjectID); perr != nil || p.ArchivedAt != nil {
					tproblems = append(tproblems, domain.Problem{Field: "templateId", Code: "invalid_state", Message: "The template " + t.Name + " points at a project that is archived; name another project or fix the template"})
				}
			}
			if len(tproblems) > 0 {
				return zero, nil, domain.ProblemsError(tproblems)
			}
			if problems = domain.ValidateFileFields(merged); len(problems) > 0 {
				return zero, nil, domain.ProblemsError(problems)
			}
			in, tpl = merged, &t
		}

		var sourceIssue *string
		if in.SourceAttemptID != "" {
			var actorID, issueID string
			err := tx.QueryRowContext(ctx, "SELECT actor_id,issue_id FROM attempt WHERE id=? AND workspace_id=?", in.SourceAttemptID, c.WorkspaceID).Scan(&actorID, &issueID)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				problems = append(problems, domain.Problem{Field: "sourceAttemptId", Code: "not_found", Message: "No such run in this workspace"})
			case err != nil:
				return zero, nil, err
			case actorID != c.Actor.ID:
				problems = append(problems, domain.Problem{Field: "sourceAttemptId", Code: "permission_denied", Message: "sourceAttemptId must be a run of your own; you cannot attribute work to someone else's run"})
			default:
				sourceIssue = &issueID
			}
		}
		var parent *domain.Issue
		if in.ParentID != "" {
			p, err := get(ctx, tx, c, in.ParentID)
			switch {
			case err != nil:
				problems = append(problems, asProblem(relabel(err, "parentId"), "parentId"))
			case isAgent && p.CreatorID != c.Actor.ID:
				cl, cerr := activeClaim(ctx, tx, p.ID)
				if cerr != nil {
					return zero, nil, cerr
				}
				if cl == nil || cl.holderID != c.Actor.ID {
					problems = append(problems, domain.Problem{Field: "parentId", Code: "permission_denied",
						Message: "An agent may file a child only under work it holds a claim on or filed itself"})
				} else {
					parent = &p
				}
			default:
				parent = &p
			}
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}

		similar, err := similarIssues(ctx, tx, c.WorkspaceID, in.Title)
		if err != nil {
			return zero, nil, err
		}
		i, err := createIssue(ctx, tx, c, domain.Create{Title: in.Title, Description: in.Description, Type: in.Type, Priority: in.Priority})
		if err != nil {
			return zero, nil, err
		}
		if parent != nil || len(in.Acceptance) > 0 || in.Context != "" || in.ValidationPlan != "" || len(in.CustomFields) > 0 || in.ProjectID != "" || in.MilestoneID != "" {
			patch := domain.Update{CustomFields: in.CustomFields}
			if in.ProjectID != "" {
				patch.ProjectID = &in.ProjectID
			}
			if in.MilestoneID != "" {
				patch.MilestoneID = &in.MilestoneID
			}
			if parent != nil {
				patch.ParentID = &parent.ID
			}
			if len(in.Acceptance) > 0 {
				patch.Acceptance = &in.Acceptance
			}
			if in.Context != "" {
				patch.Context = &in.Context
			}
			if in.ValidationPlan != "" {
				patch.ValidationPlan = &in.ValidationPlan
			}
			if err = applyPatch(ctx, tx, c, &i, patch); err != nil {
				return zero, nil, domain.ProblemsError([]domain.Problem{asProblem(err, "parentId")})
			}
			acc, _ := json.Marshal(i.Acceptance)
			if _, err = tx.ExecContext(ctx, "UPDATE issue SET parent_id=?,acceptance=?,context=?,validation_plan=?,custom_fields=?,project_id=?,milestone_id=? WHERE id=?", i.ParentID, string(acc), i.Context, i.ValidationPlan, marshalCustom(i.CustomFields), i.ProjectID, i.MilestoneID, i.ID); err != nil {
				return zero, nil, err
			}
		}
		via := "person"
		if isAgent {
			via = "agent"
		}
		var attempt any
		if in.SourceAttemptID != "" {
			attempt = in.SourceAttemptID
		}
		var dk any
		if key != "" {
			dk = key
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_source(issue_id,workspace_id,creator_id,created_via,source_attempt_id,source_issue_id,dedupe_key,created_ms) VALUES(?,?,?,?,?,?,?,?)",
			i.ID, c.WorkspaceID, c.Actor.ID, via, attempt, sourceIssue, dk, s.nowMS()); err != nil {
			return zero, nil, err
		}
		if tpl != nil {
			if _, err = tx.ExecContext(ctx, "INSERT INTO issue_template_use(issue_id,workspace_id,template_id,template_revision,template_name,used_ms) VALUES(?,?,?,?,?,?)",
				i.ID, c.WorkspaceID, tpl.ID, tpl.Revision, tpl.Name, s.nowMS()); err != nil {
				return zero, nil, err
			}
		}
		if err = s.noteTriage(ctx, tx, c, i); err != nil {
			return zero, nil, err
		}
		return domain.Filed{Issue: i, Outcome: "created", Similar: similar}, &i, nil
	})
}

// MergeDuplicate folds an issue into the one it repeats. See the package comment for the rules.
func (s *Service) MergeDuplicate(ctx context.Context, c domain.Context, in domain.MergeDuplicate) (domain.Merged, error) {
	return run(s, ctx, c, in.OperationID, "issue_merge", in, func(tx *sql.Tx) (domain.Merged, *domain.Issue, error) {
		var zero domain.Merged
		reason := strings.TrimSpace(in.Reason)
		if reason == "" || len(reason) > domain.MaxMergeReason {
			return zero, nil, domain.Fail("validation_failed", "A merge needs a reason of at most 500 bytes", "reason")
		}
		dup, err := get(ctx, tx, c, in.ID)
		if err != nil {
			return zero, nil, relabel(err, "id")
		}
		into, err := get(ctx, tx, c, in.IntoID)
		if err != nil {
			return zero, nil, relabel(err, "intoId")
		}
		if dup.ID == into.ID {
			return zero, nil, domain.Fail("validation_failed", "An issue cannot be merged into itself", "intoId")
		}
		if dup.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Issue changed; reload and reconcile", "expectedRevision")
		}
		switch dup.Status {
		case domain.StatusDraft, domain.StatusTriage, domain.StatusReady:
		default:
			return zero, nil, domain.Fail("merge_refused", "Only an issue that has not been started can be merged away; "+dup.Identifier+" is "+dup.Status+". Link it as a duplicate and ask a person to decide.", "id")
		}
		if c.Actor.Kind == "agent" && (dup.CreatorID != c.Actor.ID || dup.Status == domain.StatusReady) {
			return zero, nil, domain.Fail("permission_denied", "An agent may merge away only a draft or triage issue it filed itself", "id")
		}
		for _, check := range []struct{ q, msg string }{
			{"SELECT count(*) FROM attempt WHERE issue_id=?", "work has already been attempted on it"},
			{"SELECT count(*) FROM claim WHERE issue_id=? AND state='active'", "someone holds a claim on it"},
			{"SELECT count(*) FROM submission WHERE issue_id=?", "work was submitted for it"},
			{"SELECT count(*) FROM usage_event WHERE issue_id=?", "usage has been recorded against it"},
			{"SELECT count(*) FROM issue WHERE parent_id=?", "it has child issues"},
		} {
			var n int
			if err = tx.QueryRowContext(ctx, check.q, dup.ID).Scan(&n); err != nil {
				return zero, nil, err
			}
			if n > 0 {
				return zero, nil, domain.Fail("merge_refused", dup.Identifier+" cannot be merged away: "+check.msg+". Resolve that first, or link the issues and let a person decide.", "id")
			}
		}
		var final string
		err = tx.QueryRowContext(ctx, "SELECT (SELECT identifier FROM issue WHERE id=m.into_id) FROM issue_merge m WHERE m.duplicate_id=?", into.ID).Scan(&final)
		if err == nil {
			return zero, nil, domain.Fail("merge_refused", into.Identifier+" was itself merged into "+final+"; merge into "+final+" instead", "intoId")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return zero, nil, err
		}
		if into.Status == domain.StatusCanceled {
			return zero, nil, domain.Fail("merge_refused", into.Identifier+" is canceled; merge into an open issue", "intoId")
		}
		var reverse int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM issue_link WHERE from_id=? AND to_id=? AND kind='duplicates'", into.ID, dup.ID).Scan(&reverse); err != nil {
			return zero, nil, err
		}
		if reverse > 0 {
			return zero, nil, domain.Fail("merge_refused", into.Identifier+" is already marked as a duplicate of "+dup.Identifier, "intoId")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_link(workspace_id,from_id,to_id,kind,created_by,created_at) VALUES(?,?,?,'duplicates',?,?) ON CONFLICT DO NOTHING", c.WorkspaceID, dup.ID, into.ID, c.Actor.ID, now()); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO issue_merge(duplicate_id,workspace_id,into_id,actor_id,reason,at_ms) VALUES(?,?,?,?,?,?)", dup.ID, c.WorkspaceID, into.ID, c.Actor.ID, reason, s.nowMS()); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE issue SET status='canceled',deferred_until=NULL,deferred_until_ms=NULL,deferred_timezone=NULL,revision=revision+1,updated_at=? WHERE id=?", now(), dup.ID); err != nil {
			return zero, nil, err
		}
		intoAfter, err := bump(ctx, tx, c, into.ID, nil, s.nowMS())
		if err != nil {
			return zero, nil, err
		}
		dupAfter, err := get(ctx, tx, c, dup.ID)
		if err != nil {
			return zero, nil, err
		}
		return domain.Merged{Duplicate: dupAfter, Into: intoAfter}, &dupAfter, nil
	})
}

// IssueProvenance says where an issue came from and whether it was merged into another.
func (s *Service) IssueProvenance(ctx context.Context, c domain.Context, id string) (domain.Provenance, error) {
	var out domain.Provenance
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	i, err := get(ctx, tx, c, id)
	if err != nil {
		return out, err
	}
	out = domain.Provenance{IssueID: i.ID, CreatorID: i.CreatorID, Duplicates: []string{}}
	if err = tx.QueryRowContext(ctx, "SELECT kind FROM actor WHERE id=?", i.CreatorID).Scan(&out.CreatorKind); err != nil {
		return out, err
	}
	var via, att, srcIssue, srcIdent, key sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT s.created_via,s.source_attempt_id,s.source_issue_id,(SELECT identifier FROM issue WHERE id=s.source_issue_id),s.dedupe_key FROM issue_source s WHERE s.issue_id=?`, i.ID).Scan(&via, &att, &srcIssue, &srcIdent, &key)
	switch {
	case err == nil:
		out.FiledVia, out.SourceAttemptID, out.SourceIssueID, out.SourceIssue, out.DedupeKey = nstr(via), nstr(att), nstr(srcIssue), nstr(srcIdent), nstr(key)
	case !errors.Is(err, sql.ErrNoRows):
		return out, err
	}
	var use domain.TemplateUse
	var usedAt int64
	switch err = tx.QueryRowContext(ctx, "SELECT template_id,template_name,template_revision,used_ms FROM issue_template_use WHERE issue_id=?", i.ID).Scan(&use.TemplateID, &use.TemplateName, &use.TemplateRevision, &usedAt); {
	case err == nil:
		use.At = msStamp(usedAt)
		out.Template = &use
	case !errors.Is(err, sql.ErrNoRows):
		return out, err
	}
	if out.External, err = loadExternalOrigin(ctx, tx, i.ID); err != nil {
		return out, err
	}
	if out.Decisions, err = decisions(ctx, tx, i.ID); err != nil {
		return out, err
	}
	var rec domain.MergeRecord
	var at int64
	err = tx.QueryRowContext(ctx, `SELECT m.into_id,(SELECT identifier FROM issue WHERE id=m.into_id),m.actor_id,m.at_ms,m.reason FROM issue_merge m WHERE m.duplicate_id=?`, i.ID).Scan(&rec.IntoID, &rec.IntoIdentifier, &rec.ByID, &at, &rec.Reason)
	switch {
	case err == nil:
		rec.At = msStamp(at)
		out.MergedInto = &rec
	case !errors.Is(err, sql.ErrNoRows):
		return out, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT (SELECT identifier FROM issue WHERE id=m.duplicate_id) FROM issue_merge m WHERE m.into_id=? ORDER BY m.at_ms", i.ID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ident string
		if err = rows.Scan(&ident); err != nil {
			return out, err
		}
		out.Duplicates = append(out.Duplicates, ident)
	}
	return out, rows.Err()
}

func nstr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

// Schema describes the rules a caller needs to build valid requests, computed from the rules themselves.
func (s *Service) Schema(ctx context.Context, c domain.Context) (domain.Schema, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Schema{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.Schema{}, err
	}
	sc := domain.DescribeSchema(c.Actor)
	fl, err := fieldList(ctx, tx, c.WorkspaceID)
	if err != nil {
		return sc, err
	}
	for _, d := range fl.Fields {
		if !d.Archived {
			sc.CustomFields = append(sc.CustomFields, d)
		}
	}
	sc.SchemaRevision = fl.SchemaRevision
	prows, err := tx.QueryContext(ctx, "SELECT id,name FROM project WHERE workspace_id=? AND archived_ms IS NULL ORDER BY lower(name),id LIMIT ?", c.WorkspaceID, domain.MaxProjectsListed)
	if err != nil {
		return sc, err
	}
	for prows.Next() {
		var p domain.SchemaProject
		if err = prows.Scan(&p.ID, &p.Name); err != nil {
			prows.Close()
			return sc, err
		}
		p.Milestones = []domain.SchemaMilestone{}
		sc.Projects = append(sc.Projects, p)
	}
	prows.Close()
	for n := range sc.Projects {
		mrows, err := tx.QueryContext(ctx, "SELECT id,name FROM milestone WHERE project_id=? AND state='open' ORDER BY coalesce(target_date,'9999-12-31'),lower(name),id", sc.Projects[n].ID)
		if err != nil {
			return sc, err
		}
		for mrows.Next() {
			var m domain.SchemaMilestone
			if err = mrows.Scan(&m.ID, &m.Name); err != nil {
				mrows.Close()
				return sc, err
			}
			sc.Projects[n].Milestones = append(sc.Projects[n].Milestones, m)
		}
		mrows.Close()
	}
	if sc.Rules, err = schemaRules(ctx, tx, c.WorkspaceID); err != nil {
		return sc, err
	}
	if sc.Templates, err = schemaTemplates(ctx, tx, c.WorkspaceID); err != nil {
		return sc, err
	}
	return sc, nil
}
