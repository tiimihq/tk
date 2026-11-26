package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Typed custom fields (B028).
//
// Rules every function here upholds:
//   - A field's ID never changes. Labels and option labels can be renamed freely; saved views and agent calls
//     use IDs, so a rename breaks nothing.
//   - A field's type is fixed at creation. Changing it would reinterpret stored values, so the way out is to
//     archive the field and create another.
//   - Archiving hides a field and keeps every stored value; restoring brings it back as it was.
//   - Only a person defines or changes fields. An agent can set a field's value unless the field says agents
//     may not.
//   - The same rules apply wherever a value is written: update, filing, the desktop and the command line.
//   - A required field is part of readiness, with the same structured requirement as any core field.

const fieldCols = "id,label,description,type,options,default_value,issue_types,required_when,agent_editable,archived,revision,created_ms,updated_ms"

func newFieldID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "cf_" + hex.EncodeToString(b[:])
}

func newOptionID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "o_" + hex.EncodeToString(b[:])
}

func scanField(row scanner) (domain.FieldDef, error) {
	var d domain.FieldDef
	var options, issueTypes string
	var def, req sql.NullString
	var agent, archived int
	var created, updated int64
	if err := row.Scan(&d.ID, &d.Label, &d.Description, &d.Type, &options, &def, &issueTypes, &req, &agent, &archived, &d.Revision, &created, &updated); err != nil {
		return d, err
	}
	if json.Unmarshal([]byte(options), &d.Options) != nil || d.Options == nil {
		d.Options = []domain.FieldOption{}
	}
	if json.Unmarshal([]byte(issueTypes), &d.IssueTypes) != nil || d.IssueTypes == nil {
		d.IssueTypes = []string{}
	}
	if def.Valid {
		_ = json.Unmarshal([]byte(def.String), &d.Default)
	}
	if req.Valid && req.String != "null" {
		var r domain.RequiredWhen
		if json.Unmarshal([]byte(req.String), &r) == nil {
			d.Required = &r
		}
	}
	d.AgentEditable, d.Archived = agent == 1, archived == 1
	d.CreatedAt, d.UpdatedAt = msStamp(created), msStamp(updated)
	return d, nil
}

func loadFieldDefs(ctx context.Context, tx *sql.Tx, workspaceID string) ([]domain.FieldDef, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+fieldCols+" FROM custom_field WHERE workspace_id=? ORDER BY archived,lower(label),id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.FieldDef{}
	for rows.Next() {
		d, err := scanField(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func loadField(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.FieldDef, error) {
	d, err := scanField(tx.QueryRowContext(ctx, "SELECT "+fieldCols+" FROM custom_field WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, domain.Fail("not_found", "Custom field not found", "id")
	}
	return d, err
}

func schemaRevision(ctx context.Context, tx *sql.Tx, workspaceID string) (int64, error) {
	var n int64
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM custom_field_event WHERE workspace_id=?", workspaceID).Scan(&n)
	return n, err
}

func addFieldEvent(ctx context.Context, tx *sql.Tx, c domain.Context, id, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO custom_field_event(workspace_id,field_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?)", c.WorkspaceID, id, at, c.Actor.ID, kind, string(raw))
	return err
}

func marshalCustom(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// FieldsList returns every definition, active first, with the schema revision.
func (s *Service) FieldsList(ctx context.Context, c domain.Context) (domain.FieldList, error) {
	var out domain.FieldList
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	return fieldList(ctx, tx, c.WorkspaceID)
}

func fieldList(ctx context.Context, tx *sql.Tx, workspaceID string) (domain.FieldList, error) {
	var out domain.FieldList
	var err error
	if out.Fields, err = loadFieldDefs(ctx, tx, workspaceID); err != nil {
		return out, err
	}
	out.SchemaRevision, err = schemaRevision(ctx, tx, workspaceID)
	return out, err
}

// FieldEvents is the append-only history of one field's definition.
func (s *Service) FieldEvents(ctx context.Context, c domain.Context, id string) ([]domain.FieldEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,field_id,at_ms,actor_id,kind,detail FROM custom_field_event WHERE workspace_id=? AND field_id=? ORDER BY id DESC LIMIT 100", c.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.FieldEvent{}
	for rows.Next() {
		var e domain.FieldEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.FieldID, &at, &e.ActorID, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

func uniqueLabelError(err error) error {
	if err != nil && strings.Contains(err.Error(), "custom_field_label") || err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") && strings.Contains(err.Error(), "custom_field") {
		return domain.Fail("already_exists", "A field with that label already exists; choose another label or archive the other", "label")
	}
	return err
}

func writeField(ctx context.Context, tx *sql.Tx, workspaceID string, d domain.FieldDef, createdBy string, create bool, now int64) error {
	options, _ := json.Marshal(d.Options)
	types, _ := json.Marshal(d.IssueTypes)
	var def any
	if d.Default != nil {
		raw, _ := json.Marshal(d.Default)
		def = string(raw)
	}
	var req any
	if d.Required != nil {
		raw, _ := json.Marshal(d.Required)
		req = string(raw)
	}
	agent, archived := 0, 0
	if d.AgentEditable {
		agent = 1
	}
	if d.Archived {
		archived = 1
	}
	if create {
		_, err := tx.ExecContext(ctx, "INSERT INTO custom_field(id,workspace_id,label,description,type,options,default_value,issue_types,required_when,agent_editable,archived,revision,created_ms,created_by,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			d.ID, workspaceID, d.Label, d.Description, d.Type, string(options), def, string(types), req, agent, archived, d.Revision, now, createdBy, now)
		return uniqueLabelError(err)
	}
	_, err := tx.ExecContext(ctx, "UPDATE custom_field SET label=?,description=?,options=?,default_value=?,issue_types=?,required_when=?,agent_editable=?,archived=?,revision=?,updated_ms=? WHERE id=?",
		d.Label, d.Description, string(options), def, string(types), req, agent, archived, d.Revision, now, d.ID)
	return uniqueLabelError(err)
}

// CreateField defines a new field.
func (s *Service) CreateField(ctx context.Context, c domain.Context, in domain.CreateField) (domain.FieldDef, error) {
	return run(s, ctx, c, in.OperationID, "field_create", in, func(tx *sql.Tx) (domain.FieldDef, *domain.Issue, error) {
		var zero domain.FieldDef
		if err := requireHuman(c); err != nil {
			return zero, nil, err
		}
		if err := domain.ValidateFieldText(in.Label, in.Description); err != nil {
			return zero, nil, err
		}
		if !domain.ValidFieldType(in.Type) {
			return zero, nil, domain.Fail("validation_failed", "type must be one of "+strings.Join(domain.FieldTypes, ", "), "type")
		}
		isSelect := in.Type == domain.FieldSelect || in.Type == domain.FieldMultiSelect
		if !isSelect && len(in.Options) > 0 {
			return zero, nil, domain.Fail("validation_failed", "Only select and multi_select fields have options", "options")
		}
		if isSelect && (len(in.Options) == 0 || len(in.Options) > domain.MaxFieldOptions) {
			return zero, nil, domain.Fail("validation_failed", "A select field needs 1-100 options", "options")
		}
		types, err := domain.ValidateFieldIssueTypes(in.IssueTypes)
		if err != nil {
			return zero, nil, err
		}
		if err = domain.ValidateRequired(in.Required); err != nil {
			return zero, nil, err
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM custom_field WHERE workspace_id=?", c.WorkspaceID).Scan(&count); err != nil {
			return zero, nil, err
		}
		if count >= domain.MaxFieldsPerWorkspace {
			return zero, nil, domain.Fail("limit_reached", "A workspace has at most 100 custom fields; archive some or reuse one", "")
		}
		now := s.nowMS()
		d := domain.FieldDef{ID: newFieldID(), Label: strings.TrimSpace(in.Label), Description: in.Description, Type: in.Type, Options: []domain.FieldOption{},
			IssueTypes: types, Required: in.Required, AgentEditable: in.AgentEditable == nil || *in.AgentEditable, Revision: 1}
		seen := map[string]bool{}
		for _, o := range in.Options {
			if err = domain.ValidateOptionLabel(o.Label); err != nil {
				return zero, nil, err
			}
			key := strings.ToLower(strings.TrimSpace(o.Label))
			if seen[key] {
				return zero, nil, domain.Fail("validation_failed", "Two options have the same label: "+strings.TrimSpace(o.Label), "options")
			}
			seen[key] = true
			d.Options = append(d.Options, domain.FieldOption{ID: newOptionID(), Label: strings.TrimSpace(o.Label)})
		}
		if in.Default != nil {
			if d.Default, err = domain.NormalizeValue(d, in.Default); err != nil {
				return zero, nil, relabel(err, "default")
			}
		}
		if err = writeField(ctx, tx, c.WorkspaceID, d, c.Actor.ID, true, now); err != nil {
			return zero, nil, err
		}
		if err = addFieldEvent(ctx, tx, c, d.ID, "created", map[string]any{"label": d.Label, "type": d.Type}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadField(ctx, tx, c.WorkspaceID, d.ID)
		return out, nil, err
	})
}

// UpdateField changes a definition. The type cannot change.
func (s *Service) UpdateField(ctx context.Context, c domain.Context, in domain.UpdateField) (domain.FieldDef, error) {
	return run(s, ctx, c, in.OperationID, "field_update", in, func(tx *sql.Tx) (domain.FieldDef, *domain.Issue, error) {
		var zero domain.FieldDef
		if err := requireHuman(c); err != nil {
			return zero, nil, err
		}
		d, err := loadField(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if d.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "The field changed; reload and reconcile", "expectedRevision")
		}
		if d.Archived {
			return zero, nil, domain.Fail("field_archived", "This field is archived; restore it before changing it", "id")
		}
		changed := []string{}
		if in.Label != nil || in.Description != nil {
			label, desc := d.Label, d.Description
			if in.Label != nil {
				label = *in.Label
			}
			if in.Description != nil {
				desc = *in.Description
			}
			if err = domain.ValidateFieldText(label, desc); err != nil {
				return zero, nil, err
			}
			if strings.TrimSpace(label) != d.Label {
				changed = append(changed, "label")
			}
			if desc != d.Description {
				changed = append(changed, "description")
			}
			d.Label, d.Description = strings.TrimSpace(label), desc
		}
		isSelect := d.Type == domain.FieldSelect || d.Type == domain.FieldMultiSelect
		if (len(in.AddOptions) > 0 || len(in.RenameOptions) > 0 || len(in.ArchiveOptions) > 0 || len(in.RestoreOptions) > 0) && !isSelect {
			return zero, nil, domain.Fail("validation_failed", "Only select and multi_select fields have options", "options")
		}
		idx := func(id string) int {
			for n, o := range d.Options {
				if o.ID == id {
					return n
				}
			}
			return -1
		}
		labelTaken := func(label, except string) bool {
			for _, o := range d.Options {
				if o.ID != except && strings.EqualFold(strings.TrimSpace(o.Label), strings.TrimSpace(label)) {
					return true
				}
			}
			return false
		}
		for _, o := range in.AddOptions {
			if err = domain.ValidateOptionLabel(o.Label); err != nil {
				return zero, nil, err
			}
			if labelTaken(o.Label, "") {
				return zero, nil, domain.Fail("validation_failed", "An option with that label exists: "+strings.TrimSpace(o.Label), "options")
			}
			if len(d.Options) >= domain.MaxFieldOptions {
				return zero, nil, domain.Fail("validation_failed", "At most 100 options", "options")
			}
			d.Options = append(d.Options, domain.FieldOption{ID: newOptionID(), Label: strings.TrimSpace(o.Label)})
			changed = append(changed, "options")
		}
		renames := make([]string, 0, len(in.RenameOptions))
		for id := range in.RenameOptions {
			renames = append(renames, id)
		}
		sort.Strings(renames)
		for _, id := range renames {
			n := idx(id)
			label := in.RenameOptions[id]
			if n < 0 {
				return zero, nil, domain.Fail("validation_failed", "No such option "+id, "options")
			}
			if err = domain.ValidateOptionLabel(label); err != nil {
				return zero, nil, err
			}
			if labelTaken(label, id) {
				return zero, nil, domain.Fail("validation_failed", "An option with that label exists: "+strings.TrimSpace(label), "options")
			}
			d.Options[n].Label = strings.TrimSpace(label)
			changed = append(changed, "options")
		}
		for _, id := range in.ArchiveOptions {
			n := idx(id)
			if n < 0 {
				return zero, nil, domain.Fail("validation_failed", "No such option "+id, "options")
			}
			d.Options[n].Archived = true
			changed = append(changed, "options")
		}
		for _, id := range in.RestoreOptions {
			n := idx(id)
			if n < 0 {
				return zero, nil, domain.Fail("validation_failed", "No such option "+id, "options")
			}
			d.Options[n].Archived = false
			changed = append(changed, "options")
		}
		if in.IssueTypes != nil {
			if d.IssueTypes, err = domain.ValidateFieldIssueTypes(*in.IssueTypes); err != nil {
				return zero, nil, err
			}
			changed = append(changed, "issueTypes")
		}
		if in.Required != nil && in.ClearRequired {
			return zero, nil, domain.Fail("validation_failed", "Give a requirement or clear it, not both", "required")
		}
		if in.Required != nil {
			if err = domain.ValidateRequired(in.Required); err != nil {
				return zero, nil, err
			}
			d.Required = in.Required
			changed = append(changed, "required")
		}
		if in.ClearRequired {
			d.Required = nil
			changed = append(changed, "required")
		}
		if in.AgentEditable != nil {
			d.AgentEditable = *in.AgentEditable
			changed = append(changed, "agentEditable")
		}
		if in.Default != nil && in.ClearDefault {
			return zero, nil, domain.Fail("validation_failed", "Give a default or clear it, not both", "default")
		}
		if in.ClearDefault {
			d.Default = nil
			changed = append(changed, "default")
		}
		if in.Default != nil {
			d.Default = nil
			if d.Default, err = domain.NormalizeValue(d, in.Default); err != nil {
				return zero, nil, relabel(err, "default")
			}
			changed = append(changed, "default")
		} else if d.Default != nil {
			// An archived option cannot remain the default.
			if _, err = domain.NormalizeValue(d, d.Default); err != nil {
				return zero, nil, domain.Fail("validation_failed", "The default uses an option that is no longer available; clear or change the default first", "default")
			}
		}
		if len(changed) == 0 {
			return zero, nil, domain.Fail("validation_failed", "Supply at least one change", "patch")
		}
		d.Revision++
		now := s.nowMS()
		if err = writeField(ctx, tx, c.WorkspaceID, d, c.Actor.ID, false, now); err != nil {
			return zero, nil, err
		}
		if err = addFieldEvent(ctx, tx, c, d.ID, "updated", map[string]any{"changed": dedupe(changed)}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadField(ctx, tx, c.WorkspaceID, d.ID)
		return out, nil, err
	})
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (s *Service) setFieldArchived(ctx context.Context, c domain.Context, in domain.FieldRef, kind, op string, archived bool) (domain.FieldDef, error) {
	return run(s, ctx, c, in.OperationID, op, in, func(tx *sql.Tx) (domain.FieldDef, *domain.Issue, error) {
		var zero domain.FieldDef
		if err := requireHuman(c); err != nil {
			return zero, nil, err
		}
		d, err := loadField(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if d.Revision != in.ExpectedRevision {
			return zero, nil, domain.Fail("revision_conflict", "The field changed; reload and reconcile", "expectedRevision")
		}
		if d.Archived == archived {
			return zero, nil, domain.Fail("validation_failed", "The field is already "+kind, "id")
		}
		d.Archived = archived
		d.Revision++
		now := s.nowMS()
		if err = writeField(ctx, tx, c.WorkspaceID, d, c.Actor.ID, false, now); err != nil {
			return zero, nil, err
		}
		if err = addFieldEvent(ctx, tx, c, d.ID, kind, map[string]any{"label": d.Label}, now); err != nil {
			return zero, nil, err
		}
		out, err := loadField(ctx, tx, c.WorkspaceID, d.ID)
		return out, nil, err
	})
}

// ArchiveField hides a field and keeps every stored value.
func (s *Service) ArchiveField(ctx context.Context, c domain.Context, in domain.FieldRef) (domain.FieldDef, error) {
	return s.setFieldArchived(ctx, c, in, "archived", "field_archive", true)
}

// RestoreField brings an archived field back as it was.
func (s *Service) RestoreField(ctx context.Context, c domain.Context, in domain.FieldRef) (domain.FieldDef, error) {
	return s.setFieldArchived(ctx, c, in, "restored", "field_restore", false)
}

// applyCustomValues validates and applies value changes to i. Nothing is written here.
func applyCustomValues(ctx context.Context, tx *sql.Tx, c domain.Context, i *domain.Issue, vals map[string]any) error {
	if len(vals) == 0 {
		return nil
	}
	defs, err := loadFieldDefs(ctx, tx, i.WorkspaceID)
	if err != nil {
		return err
	}
	byID := map[string]domain.FieldDef{}
	for _, d := range defs {
		byID[d.ID] = d
	}
	next := map[string]any{}
	for k, v := range i.CustomFields {
		next[k] = v
	}
	ids := make([]string, 0, len(vals))
	for id := range vals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		field := domain.CustomRequirementPrefix + id
		d, ok := byID[id]
		if !ok {
			return domain.Fail("validation_failed", "No such custom field "+id+"; fields.list shows the available ones", field)
		}
		if c.Actor.Kind == "agent" && !d.AgentEditable {
			return domain.Fail("permission_denied", d.Label+" can be changed by a person only", field)
		}
		norm, err := domain.NormalizeValue(d, vals[id])
		if err != nil {
			return err
		}
		if norm == nil {
			delete(next, id)
			continue
		}
		if d.Archived {
			return domain.Fail("field_archived", d.Label+" is archived; its stored values are kept, but it cannot be set", field)
		}
		if !d.AppliesTo(i.Type) {
			return domain.Fail("validation_failed", d.Label+" does not apply to "+i.Type+" issues", field)
		}
		next[id] = norm
	}
	i.CustomFields = next
	return nil
}

// applyFieldDefaults gives a new issue the default of every field that applies to its type.
func applyFieldDefaults(ctx context.Context, tx *sql.Tx, i *domain.Issue) error {
	defs, err := loadFieldDefs(ctx, tx, i.WorkspaceID)
	if err != nil {
		return err
	}
	for _, d := range defs {
		if d.Archived || d.Default == nil || !d.AppliesTo(i.Type) {
			continue
		}
		if i.CustomFields == nil {
			i.CustomFields = map[string]any{}
		}
		i.CustomFields[d.ID] = d.Default
	}
	return nil
}

// customFieldClause builds the exact-match filter for one custom field. The field must exist; its ID is then
// safe to place in a JSON path, and the value is always a bound parameter.
func customFieldClause(ctx context.Context, tx *sql.Tx, workspaceID, id, value string) (string, []any, error) {
	if id == "" || value == "" {
		return "", nil, domain.Fail("validation_failed", "A custom field filter needs both fieldId and fieldValue", "fieldId")
	}
	d, err := loadField(ctx, tx, workspaceID, id)
	if err != nil {
		return "", nil, relabel(err, "fieldId")
	}
	path := `$."` + d.ID + `"`
	switch d.Type {
	case domain.FieldBoolean:
		switch value {
		case "true":
			return " AND json_extract(i.custom_fields,?)=1", []any{path}, nil
		case "false":
			return " AND json_extract(i.custom_fields,?)=0", []any{path}, nil
		}
		return "", nil, domain.Fail("validation_failed", "fieldValue must be true or false for a boolean field", "fieldValue")
	case domain.FieldNumber:
		f, serr := strconv.ParseFloat(value, 64)
		if serr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", nil, domain.Fail("validation_failed", "fieldValue must be a number for a number field", "fieldValue")
		}
		return " AND json_extract(i.custom_fields,?)=?", []any{path, f}, nil
	case domain.FieldMultiSelect:
		return " AND EXISTS (SELECT 1 FROM json_each(i.custom_fields,?) WHERE value=?)", []any{path, value}, nil
	}
	return " AND json_extract(i.custom_fields,?)=?", []any{path, value}, nil
}
