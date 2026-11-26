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

// Task templates (B028). See domain/templates.go for the rules. This file is the part that stores them and
// uses them. A template is read by anyone who may read issues and defined only by a person; using one is
// filing an issue (issues.file with templateId), so every rule of filing still applies to what comes out.

const templateCols = "id,name,description,issue_type,title_prefix,body,priority,acceptance,context,validation_plan,custom_fields,project_id,archived_ms,revision,created_ms,created_by,updated_ms"

func newTemplateID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "tpl_" + hex.EncodeToString(b[:])
}

func scanTemplate(row scanner) (domain.Template, error) {
	var t domain.Template
	var acceptance, custom string
	var project sql.NullString
	var archived sql.NullInt64
	var created, updated int64
	if err := row.Scan(&t.ID, &t.Name, &t.Description, &t.Type, &t.TitlePrefix, &t.Body, &t.Priority, &acceptance, &t.Context, &t.ValidationPlan, &custom, &project, &archived, &t.Revision, &created, &t.CreatedBy, &updated); err != nil {
		return t, err
	}
	if json.Unmarshal([]byte(acceptance), &t.Acceptance) != nil || t.Acceptance == nil {
		t.Acceptance = []string{}
	}
	if json.Unmarshal([]byte(custom), &t.CustomFields) != nil || t.CustomFields == nil {
		t.CustomFields = map[string]any{}
	}
	t.ProjectID = nstr(project)
	t.Archived = archived.Valid
	t.CreatedAt, t.UpdatedAt = msStamp(created), msStamp(updated)
	return t, nil
}

func loadTemplate(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.Template, error) {
	t, err := scanTemplate(tx.QueryRowContext(ctx, "SELECT "+templateCols+" FROM issue_template WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return t, domain.Fail("not_found", "Template not found", "templateId")
	}
	return t, err
}

func addTemplateEvent(ctx context.Context, tx *sql.Tx, c domain.Context, t domain.Template, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO issue_template_event(workspace_id,template_id,at_ms,actor_id,kind,revision,detail) VALUES(?,?,?,?,?,?,?)", c.WorkspaceID, t.ID, at, c.Actor.ID, kind, t.Revision, string(raw))
	return err
}

func templateUnique(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") && strings.Contains(err.Error(), "issue_template") {
		return domain.Fail("already_exists", "An active template already has that name; choose another or archive the other", "name")
	}
	return err
}

// checkTemplate validates everything a template holds against the rules a new issue is held to, and against
// the workspace as it is now: the project is open, each custom field exists, applies to the type, accepts the
// value, and is one an agent may use. It returns the template with its values normalised, and every fault found.
func (s *Service) checkTemplate(ctx context.Context, tx *sql.Tx, c domain.Context, t domain.Template) (domain.Template, error) {
	problems := domain.ValidTemplateBrief(t.Type, t.Priority, t.Context, t.ValidationPlan, t.Acceptance)
	t.Acceptance = domain.CleanAcceptance(t.Acceptance)
	if t.ProjectID != nil {
		p, err := loadProject(ctx, tx, c.WorkspaceID, *t.ProjectID)
		switch {
		case err != nil:
			problems = append(problems, asProblem(relabel(err, "projectId"), "projectId"))
		case p.ArchivedAt != nil:
			problems = append(problems, domain.Problem{Field: "projectId", Code: "invalid_state", Message: "The project " + p.Name + " is archived; a template cannot point at it"})
		}
	}
	// Custom values: validated as a person would set them on a new issue of this type. A template saved by a
	// person may hold a value for a field agents cannot edit; the agent who uses it is refused at that point.
	scratch := domain.Issue{WorkspaceID: c.WorkspaceID, Type: t.Type, CustomFields: map[string]any{}}
	ids := make([]string, 0, len(t.CustomFields))
	for id := range t.CustomFields {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := applyCustomValues(ctx, tx, domain.Context{WorkspaceID: c.WorkspaceID, Actor: domain.Actor{ID: c.Actor.ID, Kind: "human"}}, &scratch, map[string]any{id: t.CustomFields[id]}); err != nil {
			problems = append(problems, asProblem(err, domain.CustomRequirementPrefix+id))
		}
	}
	if len(problems) > 0 {
		return t, domain.ProblemsError(problems)
	}
	t.CustomFields = scratch.CustomFields
	if t.CustomFields == nil {
		t.CustomFields = map[string]any{}
	}
	return t, nil
}

func writeTemplate(ctx context.Context, tx *sql.Tx, workspaceID string, t domain.Template, createdBy string, create bool, now int64) error {
	acceptance, _ := json.Marshal(t.Acceptance)
	var project any
	if t.ProjectID != nil {
		project = *t.ProjectID
	}
	if create {
		_, err := tx.ExecContext(ctx, "INSERT INTO issue_template("+templateCols+",workspace_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,NULL,1,?,?,?,?)",
			t.ID, t.Name, t.Description, t.Type, t.TitlePrefix, t.Body, t.Priority, string(acceptance), t.Context, t.ValidationPlan, marshalCustom(t.CustomFields), project, now, createdBy, now, workspaceID)
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE issue_template SET name=?,description=?,issue_type=?,title_prefix=?,body=?,priority=?,acceptance=?,context=?,validation_plan=?,custom_fields=?,project_id=?,revision=revision+1,updated_ms=? WHERE id=? AND workspace_id=?",
		t.Name, t.Description, t.Type, t.TitlePrefix, t.Body, t.Priority, string(acceptance), t.Context, t.ValidationPlan, marshalCustom(t.CustomFields), project, now, t.ID, workspaceID)
	return err
}

// CreateTemplate defines a template. Only a person does.
func (s *Service) CreateTemplate(ctx context.Context, c domain.Context, in domain.CreateTemplate) (domain.Template, error) {
	if err := requireHuman(c); err != nil {
		return domain.Template{}, err
	}
	return run(s, ctx, c, in.OperationID, "template_create", in, func(tx *sql.Tx) (domain.Template, *domain.Issue, error) {
		var zero domain.Template
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM issue_template WHERE workspace_id=?", c.WorkspaceID).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n >= domain.MaxTemplates {
			return zero, nil, domain.Fail("limit_reached", "A workspace holds at most 100 templates, archived ones included; edit or reuse an existing one", "name")
		}
		t := domain.Template{ID: newTemplateID(), Type: in.Type, Priority: in.Priority, Acceptance: in.Acceptance, Context: in.Context, ValidationPlan: in.ValidationPlan, CustomFields: in.CustomFields}
		if t.Type == "" {
			t.Type = domain.TypeTask
		}
		var problems []domain.Problem
		keep := func(err error) {
			if err != nil {
				problems = append(problems, asProblem(err, "name"))
			}
		}
		var err error
		t.Name, err = domain.ValidTemplateName(in.Name)
		keep(err)
		t.Description, err = domain.ValidTemplateDescription(in.Description)
		keep(err)
		t.TitlePrefix, err = domain.ValidTemplatePrefix(in.TitlePrefix)
		keep(err)
		t.Body, err = domain.ValidTemplateBody(in.Body)
		keep(err)
		if in.ProjectID != "" {
			id := in.ProjectID
			t.ProjectID = &id
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		if t, err = s.checkTemplate(ctx, tx, c, t); err != nil {
			return zero, nil, err
		}
		now := s.nowMS()
		if err = writeTemplate(ctx, tx, c.WorkspaceID, t, c.Actor.ID, true, now); err != nil {
			return zero, nil, templateUnique(err)
		}
		t.Revision = 1
		if err = addTemplateEvent(ctx, tx, c, t, domain.TemplateEventCreated, map[string]any{"name": t.Name, "type": t.Type}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadTemplate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

// UpdateTemplate changes the named fields of an active template. Issues already made from it are untouched.
func (s *Service) UpdateTemplate(ctx context.Context, c domain.Context, in domain.UpdateTemplate) (domain.Template, error) {
	if err := requireHuman(c); err != nil {
		return domain.Template{}, err
	}
	return run(s, ctx, c, in.OperationID, "template_update", in, func(tx *sql.Tx) (domain.Template, *domain.Issue, error) {
		var zero domain.Template
		before, err := loadTemplate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, relabel(err, "id")
		}
		if before.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Template changed; reload and reconcile your edit", "expectedRevision")
		}
		if before.Archived {
			return zero, nil, domain.Fail("invalid_state", "This template is archived. Restore it to change it.", "id")
		}
		t := before
		t.CustomFields = map[string]any{}
		for k, v := range before.CustomFields {
			t.CustomFields[k] = v
		}
		var problems []domain.Problem
		keep := func(field string, err error) {
			if err != nil {
				problems = append(problems, asProblem(err, field))
			}
		}
		if in.Name != nil {
			t.Name, err = domain.ValidTemplateName(*in.Name)
			keep("name", err)
		}
		if in.Description != nil {
			t.Description, err = domain.ValidTemplateDescription(*in.Description)
			keep("description", err)
		}
		if in.TitlePrefix != nil {
			t.TitlePrefix, err = domain.ValidTemplatePrefix(*in.TitlePrefix)
			keep("titlePrefix", err)
		}
		if in.Body != nil {
			t.Body, err = domain.ValidTemplateBody(*in.Body)
			keep("body", err)
		}
		if in.Type != nil {
			t.Type = *in.Type
		}
		if in.Priority != nil {
			t.Priority = *in.Priority
		}
		if in.Acceptance != nil {
			t.Acceptance = *in.Acceptance
		}
		if in.Context != nil {
			t.Context = *in.Context
		}
		if in.ValidationPlan != nil {
			t.ValidationPlan = *in.ValidationPlan
		}
		for k, v := range in.CustomFields {
			if v == nil {
				delete(t.CustomFields, k)
			} else {
				t.CustomFields[k] = v
			}
		}
		if in.ProjectID != nil {
			t.ProjectID = nil
			if *in.ProjectID != "" {
				id := *in.ProjectID
				t.ProjectID = &id
			}
		}
		if len(problems) > 0 {
			return zero, nil, domain.ProblemsError(problems)
		}
		// The whole template is checked again, not only what was touched: a field may have been archived since
		// it was saved, and a template that cannot be used should say so rather than fail later at filing.
		// To drop a stale value, send that field with a null value.
		if t, err = s.checkTemplate(ctx, tx, c, t); err != nil {
			return zero, nil, err
		}
		changed := templateChanges(before, t)
		if len(changed) == 0 {
			return before, nil, nil
		}
		now := s.nowMS()
		if err = writeTemplate(ctx, tx, c.WorkspaceID, t, c.Actor.ID, false, now); err != nil {
			return zero, nil, templateUnique(err)
		}
		t.Revision = before.Revision + 1
		if err = addTemplateEvent(ctx, tx, c, t, domain.TemplateEventUpdated, map[string]any{"changed": changed}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadTemplate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

// templateChanges names the fields that differ, in a fixed order.
func templateChanges(a, b domain.Template) []string {
	var out []string
	pairs := []struct {
		name string
		x, y any
	}{{"name", a.Name, b.Name}, {"description", a.Description, b.Description}, {"type", a.Type, b.Type}, {"titlePrefix", a.TitlePrefix, b.TitlePrefix},
		{"body", a.Body, b.Body}, {"priority", a.Priority, b.Priority}, {"acceptance", a.Acceptance, b.Acceptance}, {"context", a.Context, b.Context},
		{"validationPlan", a.ValidationPlan, b.ValidationPlan}, {"customFields", a.CustomFields, b.CustomFields}, {"projectId", a.ProjectID, b.ProjectID}}
	for _, p := range pairs {
		if !reflect.DeepEqual(p.x, p.y) {
			out = append(out, p.name)
		}
	}
	return out
}

func (s *Service) setTemplateArchived(ctx context.Context, c domain.Context, in domain.TemplateRef, archive bool) (domain.Template, error) {
	if err := requireHuman(c); err != nil {
		return domain.Template{}, err
	}
	op, kind := "template_restore", domain.TemplateEventRestored
	if archive {
		op, kind = "template_archive", domain.TemplateEventArchived
	}
	return run(s, ctx, c, in.OperationID, op, in, func(tx *sql.Tx) (domain.Template, *domain.Issue, error) {
		var zero domain.Template
		t, err := loadTemplate(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, relabel(err, "id")
		}
		if t.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "Template changed; reload and reconcile", "expectedRevision")
		}
		if t.Archived == archive {
			if archive {
				return zero, nil, domain.Fail("invalid_state", "This template is already archived", "id")
			}
			return zero, nil, domain.Fail("invalid_state", "This template is not archived", "id")
		}
		now := s.nowMS()
		var at any
		if archive {
			at = now
		}
		if _, err = tx.ExecContext(ctx, "UPDATE issue_template SET archived_ms=?,revision=revision+1,updated_ms=? WHERE id=?", at, now, t.ID); err != nil {
			return zero, nil, templateUnique(err)
		}
		t.Revision++
		if err = addTemplateEvent(ctx, tx, c, t, kind, map[string]any{}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadTemplate(ctx, tx, c.WorkspaceID, t.ID)
		return out, nil, err
	})
}

func (s *Service) ArchiveTemplate(ctx context.Context, c domain.Context, in domain.TemplateRef) (domain.Template, error) {
	return s.setTemplateArchived(ctx, c, in, true)
}

func (s *Service) RestoreTemplate(ctx context.Context, c domain.Context, in domain.TemplateRef) (domain.Template, error) {
	return s.setTemplateArchived(ctx, c, in, false)
}

// ListTemplates returns templates, active first by name.
func (s *Service) ListTemplates(ctx context.Context, c domain.Context, q domain.TemplateQuery) ([]domain.Template, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	if q.Type != "" && !domain.ValidType(q.Type) {
		return nil, domain.Fail("validation_failed", "Unknown issue type", "type")
	}
	where, args := []string{"workspace_id=?"}, []any{c.WorkspaceID}
	if !q.IncludeArchived {
		where = append(where, "archived_ms IS NULL")
	}
	if q.Type != "" {
		where, args = append(where, "issue_type=?"), append(args, q.Type)
	}
	if q.ProjectID != "" {
		where, args = append(where, "(project_id IS NULL OR project_id=?)"), append(args, q.ProjectID)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+templateCols+" FROM issue_template WHERE "+strings.Join(where, " AND ")+" ORDER BY archived_ms IS NOT NULL, lower(name), id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Template{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) GetTemplate(ctx context.Context, c domain.Context, id string) (domain.Template, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.Template{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.Template{}, err
	}
	t, err := loadTemplate(ctx, tx, c.WorkspaceID, id)
	return t, relabel(err, "id")
}

// TemplateEvents is the append-only history of one template, newest first.
func (s *Service) TemplateEvents(ctx context.Context, c domain.Context, id string) ([]domain.TemplateEvent, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	if _, err = loadTemplate(ctx, tx, c.WorkspaceID, id); err != nil {
		return nil, relabel(err, "id")
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,template_id,at_ms,actor_id,kind,revision,detail FROM issue_template_event WHERE workspace_id=? AND template_id=? ORDER BY id DESC LIMIT ?", c.WorkspaceID, id, domain.MaxTemplateEventsOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.TemplateEvent{}
	for rows.Next() {
		var e domain.TemplateEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.TemplateID, &at, &e.ByID, &e.Kind, &e.Revision, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// schemaTemplates lists the active templates for schema.describe.
func schemaTemplates(ctx context.Context, tx *sql.Tx, workspaceID string) ([]domain.SchemaTemplate, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,name,description,issue_type,project_id FROM issue_template WHERE workspace_id=? AND archived_ms IS NULL ORDER BY lower(name),id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SchemaTemplate{}
	for rows.Next() {
		var t domain.SchemaTemplate
		var project sql.NullString
		if err = rows.Scan(&t.ID, &t.Name, &t.Description, &t.Type, &project); err != nil {
			return nil, err
		}
		t.ProjectID = nstr(project)
		out = append(out, t)
	}
	return out, rows.Err()
}
