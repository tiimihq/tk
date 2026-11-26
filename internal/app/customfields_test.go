package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) field(in domain.CreateField) domain.FieldDef {
	e.t.Helper()
	in.OperationID = op()
	d, err := e.s.CreateField(context.Background(), e.person, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}
func (e *claimEnv) fields() domain.FieldList {
	e.t.Helper()
	l, err := e.s.FieldsList(context.Background(), e.person)
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}
func (e *claimEnv) reload(d domain.FieldDef) domain.FieldDef {
	for _, f := range e.fields().Fields {
		if f.ID == d.ID {
			return f
		}
	}
	e.t.Fatalf("field %s vanished", d.ID)
	return d
}
func (e *claimEnv) editField(d domain.FieldDef, f func(*domain.UpdateField)) (domain.FieldDef, error) {
	in := domain.UpdateField{OperationID: op(), ID: d.ID, ExpectedRevision: d.Revision}
	f(&in)
	return e.s.UpdateField(context.Background(), e.person, in)
}
func (e *claimEnv) setValues(who domain.Context, i domain.Issue, vals map[string]any) (domain.Issue, error) {
	return e.s.Update(context.Background(), who, domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, CustomFields: vals})
}
func (e *claimEnv) mustSet(i domain.Issue, vals map[string]any) domain.Issue {
	e.t.Helper()
	out, err := e.setValues(e.person, i, vals)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}
func errCodeOf(err error) string {
	var d *domain.Error
	if errors.As(err, &d) {
		return d.Code
	}
	return ""
}
func optionID(d domain.FieldDef, label string) string {
	for _, o := range d.Options {
		if o.Label == label {
			return o.ID
		}
	}
	return ""
}

func TestFieldsAreDefinedByPeopleOnlyAndListedWithARevision(t *testing.T) {
	e := newClaimEnv(t)
	before := e.fields()
	if len(before.Fields) != 0 || before.SchemaRevision != 0 {
		t.Fatalf("%+v", before)
	}
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}, Description: "How risky"})
	if !strings.HasPrefix(risk.ID, "cf_") || risk.Revision != 1 || !risk.AgentEditable || len(risk.Options) != 2 || !strings.HasPrefix(risk.Options[0].ID, "o_") {
		t.Fatalf("%+v", risk)
	}
	e.field(domain.CreateField{Label: "Customer", Type: "text"})
	if l := e.fields(); len(l.Fields) != 2 || l.SchemaRevision != 2 {
		t.Fatalf("%+v", l)
	}
	for name, err := range map[string]error{
		"create": func() error {
			_, err := e.s.CreateField(context.Background(), e.a1, domain.CreateField{OperationID: op(), Label: "Agent field", Type: "text"})
			return err
		}(),
		"update": func() error {
			_, err := e.s.UpdateField(context.Background(), e.a1, domain.UpdateField{OperationID: op(), ID: risk.ID, ExpectedRevision: 1, Label: sptr("x")})
			return err
		}(),
		"archive": func() error {
			_, err := e.s.ArchiveField(context.Background(), e.a1, domain.FieldRef{OperationID: op(), ID: risk.ID, ExpectedRevision: 1})
			return err
		}(),
	} {
		if err == nil {
			t.Errorf("an agent was allowed to %s a field", name)
		}
	}
	if len(e.fields().Fields) != 2 {
		t.Fatal("an agent changed the schema")
	}
	// retry-safe
	in := domain.CreateField{OperationID: "field-op-0001", Label: "Estimate notes", Type: "text"}
	a, err := e.s.CreateField(context.Background(), e.person, in)
	b, err2 := e.s.CreateField(context.Background(), e.person, in)
	if err != nil || err2 != nil || a.ID != b.ID || len(e.fields().Fields) != 3 {
		t.Fatalf("%v %v", err, err2)
	}
}

func TestFieldDefinitionRefusals(t *testing.T) {
	e := newClaimEnv(t)
	cases := map[string]domain.CreateField{
		"no label":              {Type: "text"},
		"unknown type":          {Label: "x", Type: "formula"},
		"options on text":       {Label: "x", Type: "text", Options: []domain.OptionInput{{Label: "a"}}},
		"select without opts":   {Label: "x", Type: "select"},
		"duplicate options":     {Label: "x", Type: "select", Options: []domain.OptionInput{{Label: "A"}, {Label: " a "}}},
		"bad issue type":        {Label: "x", Type: "text", IssueTypes: []string{"saga"}},
		"bad rule":              {Label: "x", Type: "text", Required: &domain.RequiredWhen{}},
		"default of wrong type": {Label: "x", Type: "number", Default: "ten"},
		"default not an option": {Label: "x", Type: "select", Options: []domain.OptionInput{{Label: "A"}}, Default: "o_nope"},
	}
	for name, in := range cases {
		in.OperationID = op()
		if _, err := e.s.CreateField(context.Background(), e.person, in); errCodeOf(err) != "validation_failed" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.fields().Fields) != 0 {
		t.Fatal("a refused definition was stored")
	}
	e.field(domain.CreateField{Label: "Risk", Type: "text"})
	if _, err := e.s.CreateField(context.Background(), e.person, domain.CreateField{OperationID: op(), Label: " risk ", Type: "number"}); errCodeOf(err) != "already_exists" {
		t.Fatalf("labels are unique among active fields, case-insensitively: %v", err)
	}
}

func TestSettingTypedValuesAndClearingThem(t *testing.T) {
	e := newClaimEnv(t)
	txt := e.field(domain.CreateField{Label: "Customer", Type: "text"})
	num := e.field(domain.CreateField{Label: "Hours", Type: "number"})
	flag := e.field(domain.CreateField{Label: "Customer visible", Type: "boolean"})
	due := e.field(domain.CreateField{Label: "Due", Type: "date"})
	link := e.field(domain.CreateField{Label: "Ticket", Type: "url"})
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}})
	tags := e.field(domain.CreateField{Label: "Areas", Type: "multi_select", Options: []domain.OptionInput{{Label: "UI"}, {Label: "API"}, {Label: "Docs"}}})
	i := newIssue(t, e.s, e.person, "Typed")
	if len(i.CustomFields) != 0 {
		t.Fatalf("a new issue starts with no values: %v", i.CustomFields)
	}
	i = e.mustSet(i, map[string]any{txt.ID: "Acme", num.ID: 12.5, flag.ID: false, due.ID: "2027-03-01", link.ID: "https://example.com/t/1",
		risk.ID: optionID(risk, "High"), tags.ID: []any{optionID(tags, "API"), optionID(tags, "UI")}})
	if i.CustomFields[txt.ID] != "Acme" || i.CustomFields[num.ID] != 12.5 || i.CustomFields[flag.ID] != false || len(i.CustomFields) != 7 || i.Revision != 2 {
		t.Fatalf("%+v", i)
	}
	got, _ := e.s.Get(context.Background(), e.person, i.ID)
	raw, _ := json.Marshal(got.CustomFields)
	if !strings.Contains(string(raw), optionID(risk, "High")) {
		t.Fatalf("a read does not show what was written: %s", raw)
	}
	// history carries the values, so a change is attributable
	var snap string
	if err := e.db.QueryRow("SELECT snapshot FROM history WHERE issue_id=? AND revision=2", i.ID).Scan(&snap); err != nil || !strings.Contains(snap, "Acme") {
		t.Fatalf("%v %s", err, snap)
	}
	// clearing: null removes it, other values stay; a boolean false is kept
	i = e.mustSet(i, map[string]any{txt.ID: nil, tags.ID: []any{}})
	if _, has := i.CustomFields[txt.ID]; has {
		t.Fatalf("a cleared text value remained: %v", i.CustomFields)
	}
	if _, has := i.CustomFields[tags.ID]; has {
		t.Fatalf("an empty list is a cleared value: %v", i.CustomFields)
	}
	if i.CustomFields[flag.ID] != false {
		t.Fatal("false was lost")
	}
	// every wrong shape is refused with the field named, and changes nothing
	rev := i.Revision
	for name, vals := range map[string]map[string]any{
		"text as number":     {txt.ID: 4.0},
		"number as text":     {num.ID: "4"},
		"bad date":           {due.ID: "2027-13-01"},
		"bad url":            {link.ID: "javascript:x"},
		"unknown option":     {risk.ID: "o_nope"},
		"label not id":       {risk.ID: "High"},
		"unknown field":      {"cf_nope": "x"},
		"mixed good and bad": {txt.ID: "fine", num.ID: "bad"},
	} {
		out, err := e.setValues(e.person, i, vals)
		var d *domain.Error
		if !errors.As(err, &d) || d.Code != "validation_failed" || !strings.HasPrefix(d.Field, "customFields.") {
			t.Errorf("%s: %v", name, err)
		}
		_ = out
	}
	if cur := e.issue(i.ID); cur.Revision != rev || cur.CustomFields[txt.ID] != nil {
		t.Fatalf("a refused change was partly applied: %+v", cur)
	}
}

func TestRenamingNeverBreaksAnything(t *testing.T) {
	e := newClaimEnv(t)
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}})
	i := e.mustSet(newIssue(t, e.s, e.person, "Renames"), map[string]any{risk.ID: optionID(risk, "High")})
	risk2, err := e.editField(risk, func(u *domain.UpdateField) {
		u.Label = sptr("Delivery risk")
		u.RenameOptions = map[string]string{optionID(risk, "High"): "Severe"}
	})
	if err != nil || risk2.ID != risk.ID || risk2.Label != "Delivery risk" || risk2.Revision != 2 || optionID(risk2, "Severe") != optionID(risk, "High") {
		t.Fatalf("%+v %v", risk2, err)
	}
	// the stored value still means the same option, and the same ID still works in a new call
	if cur := e.issue(i.ID); cur.CustomFields[risk.ID] != optionID(risk, "High") {
		t.Fatalf("%v", cur.CustomFields)
	}
	j := e.mustSet(newIssue(t, e.s, e.person, "Another"), map[string]any{risk.ID: optionID(risk, "Low")})
	if j.CustomFields[risk.ID] != optionID(risk, "Low") {
		t.Fatal("an ID from before the rename stopped working")
	}
	// a stale editor is told
	if _, err = e.editField(risk, func(u *domain.UpdateField) { u.Description = sptr("stale") }); errCodeOf(err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	// renaming to a taken option label, or another active field's label, is refused
	if _, err = e.editField(risk2, func(u *domain.UpdateField) { u.RenameOptions = map[string]string{optionID(risk, "High"): "low"} }); err == nil {
		t.Fatal("two options with one label")
	}
	other := e.field(domain.CreateField{Label: "Other", Type: "text"})
	if _, err = e.editField(other, func(u *domain.UpdateField) { u.Label = sptr("delivery risk") }); errCodeOf(err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	// nothing to change is refused, and the type cannot be changed because there is no way to ask
	if _, err = e.editField(risk2, func(u *domain.UpdateField) {}); err == nil {
		t.Fatal("an empty update was accepted")
	}
}

func TestArchivingKeepsValuesAndStopsNewOnes(t *testing.T) {
	e := newClaimEnv(t)
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}})
	i := e.mustSet(newIssue(t, e.s, e.person, "Archive me"), map[string]any{risk.ID: optionID(risk, "High")})
	// archive an option: the stored value stays, nobody can pick it again
	risk, err := e.editField(risk, func(u *domain.UpdateField) { u.ArchiveOptions = []string{optionID(risk, "High")} })
	if err != nil {
		t.Fatal(err)
	}
	if cur := e.issue(i.ID); cur.CustomFields[risk.ID] != optionID(risk, "High") {
		t.Fatal("archiving an option erased stored values")
	}
	if _, err = e.setValues(e.person, i, map[string]any{risk.ID: optionID(risk, "High")}); err == nil {
		t.Fatal("an archived option was chosen again")
	}
	if risk, err = e.editField(risk, func(u *domain.UpdateField) { u.RestoreOptions = []string{optionID(risk, "High")} }); err != nil {
		t.Fatal(err)
	}
	// archive the whole field
	arch, err := e.s.ArchiveField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: risk.ID, ExpectedRevision: risk.Revision})
	if err != nil || !arch.Archived {
		t.Fatalf("%+v %v", arch, err)
	}
	cur := e.issue(i.ID)
	if cur.CustomFields[risk.ID] != optionID(risk, "High") {
		t.Fatal("archiving a field erased stored values")
	}
	if _, err = e.setValues(e.person, cur, map[string]any{risk.ID: optionID(risk, "Low")}); errCodeOf(err) != "field_archived" {
		t.Fatalf("%v", err)
	}
	// clearing is allowed, so a person can tidy up
	cleared, err := e.setValues(e.person, cur, map[string]any{risk.ID: nil})
	if err != nil || len(cleared.CustomFields) != 0 {
		t.Fatalf("%+v %v", cleared, err)
	}
	if _, err = e.editField(arch, func(u *domain.UpdateField) { u.Label = sptr("x") }); errCodeOf(err) != "field_archived" {
		t.Fatalf("an archived field must be restored before editing: %v", err)
	}
	// an archived field's label is free again; restoring while another uses it is refused
	again := e.field(domain.CreateField{Label: "Risk", Type: "text"})
	if _, err = e.s.RestoreField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: risk.ID, ExpectedRevision: arch.Revision}); errCodeOf(err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ArchiveField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: again.ID, ExpectedRevision: again.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.RestoreField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: risk.ID, ExpectedRevision: arch.Revision}); err != nil {
		t.Fatal(err)
	}
	// the default cannot rest on an option that is being archived
	d := e.field(domain.CreateField{Label: "Size", Type: "select", Options: []domain.OptionInput{{Label: "S"}, {Label: "L"}}})
	d, err = e.editField(d, func(u *domain.UpdateField) { u.Default = optionID(d, "S") })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.editField(d, func(u *domain.UpdateField) { u.ArchiveOptions = []string{optionID(d, "S")} }); errCodeOf(err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
}

func TestRequiredFieldsGateReadyWithStructuredRequirements(t *testing.T) {
	e := newClaimEnv(t)
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}, Required: &domain.RequiredWhen{OnReady: true}})
	sandbox := e.field(domain.CreateField{Label: "Sandboxed", Type: "boolean", Required: &domain.RequiredWhen{OnReady: true, ExecutorKind: "agent"}})
	i := newIssue(t, e.s, e.person, "Needs fields")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome")
		u.Priority = sptr("high")
		u.OwnerID = sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"It works"}
		u.ExecutorID = sptr(e.a1.Actor.ID)
		u.Context = sptr("ctx")
		u.ValidationPlan = sptr("run tests")
		u.ExecutionPolicy = sptr("review-gated")
	})
	r, err := e.s.Readiness(context.Background(), e.person, i.ID)
	if err != nil || r.Ready {
		t.Fatalf("%+v %v", r, err)
	}
	fields := map[string]string{}
	for _, m := range r.Missing {
		fields[m.Field] = m.Code
	}
	if fields["customFields."+risk.ID] != "required" || fields["customFields."+sandbox.ID] != "required" || len(fields) != 2 {
		t.Fatalf("%+v", r.Missing)
	}
	// the same refusal comes from the transition, with the requirement attached
	_, err = e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	var d *domain.Error
	if !errors.As(err, &d) || d.Code != "readiness_failed" || !strings.Contains(d.Message, "Risk") {
		t.Fatalf("%v", err)
	}
	i = e.mustSet(i, map[string]any{risk.ID: optionID(risk, "Low")})
	if r, _ = e.s.Readiness(context.Background(), e.person, i.ID); len(r.Missing) != 1 {
		t.Fatalf("%+v", r.Missing)
	}
	i = e.mustSet(i, map[string]any{sandbox.ID: false}) // false is an answer
	if r, _ = e.s.Readiness(context.Background(), e.person, i.ID); !r.Ready {
		t.Fatalf("%+v", r.Missing)
	}
	if _, err = e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	// archiving a required field lifts the requirement for work not yet ready
	j := newIssue(t, e.s, e.person, "Later")
	if _, err = e.s.ArchiveField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: risk.ID, ExpectedRevision: risk.Revision}); err != nil {
		t.Fatal(err)
	}
	r, _ = e.s.Readiness(context.Background(), e.person, j.ID)
	for _, m := range r.Missing {
		if m.Field == "customFields."+risk.ID {
			t.Fatal("an archived field is still required")
		}
	}
}

func TestDefaultsApplyToNewIssuesOfTheRightType(t *testing.T) {
	e := newClaimEnv(t)
	sev := e.field(domain.CreateField{Label: "Severity", Type: "select", Options: []domain.OptionInput{{Label: "Minor"}, {Label: "Major"}}, IssueTypes: []string{"bug"}})
	sev, err := e.editField(sev, func(u *domain.UpdateField) { u.Default = optionID(sev, "Minor") })
	if err != nil {
		t.Fatal(err)
	}
	note := e.field(domain.CreateField{Label: "Note", Type: "text", Default: "n/a"})
	bug := e.mustFile(e.person, domain.File{Title: "A bug", Type: "bug"}).Issue
	task := e.mustFile(e.person, domain.File{Title: "A task", Type: "task"}).Issue
	if bug.CustomFields[sev.ID] != optionID(sev, "Minor") || bug.CustomFields[note.ID] != "n/a" {
		t.Fatalf("%v", bug.CustomFields)
	}
	if _, has := task.CustomFields[sev.ID]; has || task.CustomFields[note.ID] != "n/a" {
		t.Fatalf("a default leaked onto the wrong type: %v", task.CustomFields)
	}
	// a field that does not apply to a type cannot be set on it, though changing type keeps the stored value
	if _, err = e.setValues(e.person, task, map[string]any{sev.ID: optionID(sev, "Major")}); errCodeOf(err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	moved, err := e.s.Update(context.Background(), e.person, domain.Update{OperationID: op(), ID: bug.ID, ExpectedRevision: bug.Revision, Type: sptr("task")})
	if err != nil || moved.CustomFields[sev.ID] != optionID(sev, "Minor") {
		t.Fatalf("%+v %v", moved, err)
	}
	// an archived field's default is not applied
	if _, err = e.s.ArchiveField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: note.ID, ExpectedRevision: note.Revision}); err != nil {
		t.Fatal(err)
	}
	if later := e.mustFile(e.person, domain.File{Title: "After archive"}).Issue; later.CustomFields[note.ID] != nil {
		t.Fatalf("%v", later.CustomFields)
	}
}

func TestAgentsSetValuesUnlessAFieldForbidsIt(t *testing.T) {
	e := newClaimEnv(t)
	open := e.field(domain.CreateField{Label: "Area", Type: "text"})
	no := false
	locked := e.field(domain.CreateField{Label: "Budget code", Type: "text", AgentEditable: &no})
	i := newIssue(t, e.s, e.person, "Agent edits")
	i, err := e.setValues(e.a1, i, map[string]any{open.ID: "billing"})
	if err != nil || i.CustomFields[open.ID] != "billing" {
		t.Fatalf("%+v %v", i, err)
	}
	if _, err = e.setValues(e.a1, i, map[string]any{locked.ID: "X-1"}); errCodeOf(err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err = e.setValues(e.a1, i, map[string]any{locked.ID: nil}); errCodeOf(err) != "permission_denied" {
		t.Fatalf("an agent must not clear a locked field either: %v", err)
	}
	i, err = e.setValues(e.person, i, map[string]any{locked.ID: "X-1"})
	if err != nil || i.CustomFields[locked.ID] != "X-1" {
		t.Fatal(err)
	}
	// filing follows the same rule, and sets values at creation
	got, err := e.file(e.a1, domain.File{Title: "Filed with a field", CustomFields: map[string]any{open.ID: "search"}})
	if err != nil || got.Issue.CustomFields[open.ID] != "search" {
		t.Fatalf("%+v %v", got, err)
	}
	before := e.count("SELECT count(*) FROM issue")
	if _, err = e.file(e.a1, domain.File{Title: "Filed with a locked field", CustomFields: map[string]any{locked.ID: "x"}}); err == nil {
		t.Fatal("an agent set a locked field while filing")
	}
	if e.count("SELECT count(*) FROM issue") != before {
		t.Fatal("a refused filing left an issue")
	}
	if p, err := e.file(e.person, domain.File{Title: "Person filing", CustomFields: map[string]any{locked.ID: "ok"}}); err != nil || p.Issue.CustomFields[locked.ID] != "ok" {
		t.Fatalf("%v", err)
	}
}

func TestSearchByCustomField(t *testing.T) {
	e := newClaimEnv(t)
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}})
	hours := e.field(domain.CreateField{Label: "Hours", Type: "number"})
	flag := e.field(domain.CreateField{Label: "Visible", Type: "boolean"})
	areas := e.field(domain.CreateField{Label: "Areas", Type: "multi_select", Options: []domain.OptionInput{{Label: "UI"}, {Label: "API"}}})
	cust := e.field(domain.CreateField{Label: "Customer", Type: "text"})
	a := e.mustSet(newIssue(t, e.s, e.person, "A"), map[string]any{risk.ID: optionID(risk, "High"), hours.ID: 8.0, flag.ID: true, areas.ID: []any{optionID(areas, "UI"), optionID(areas, "API")}, cust.ID: "Acme"})
	b := e.mustSet(newIssue(t, e.s, e.person, "B"), map[string]any{risk.ID: optionID(risk, "Low"), hours.ID: 2.5, flag.ID: false, areas.ID: []any{optionID(areas, "API")}})
	newIssue(t, e.s, e.person, "C")
	find := func(id, value string) []string {
		t.Helper()
		r, err := e.s.Search(context.Background(), e.person, domain.Query{FieldID: id, FieldValue: value, Sort: "created"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range r.Issues {
			out = append(out, i.Title)
		}
		return out
	}
	eq := func(got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	eq(find(risk.ID, optionID(risk, "High")), "A")
	eq(find(hours.ID, "2.5"), "B")
	eq(find(flag.ID, "true"), "A")
	eq(find(flag.ID, "false"), "B")
	eq(find(areas.ID, optionID(areas, "API")), "B", "A")
	eq(find(areas.ID, optionID(areas, "UI")), "A")
	eq(find(cust.ID, "Acme"), "A")
	eq(find(cust.ID, "Nobody"))
	_ = b
	for name, q := range map[string]domain.Query{
		"unknown field": {FieldID: "cf_nope", FieldValue: "x"}, "no value": {FieldID: risk.ID}, "value only": {FieldValue: "x"},
		"bad number": {FieldID: hours.ID, FieldValue: "abc"}, "bad bool": {FieldID: flag.ID, FieldValue: "yes"},
		"injection": {FieldID: `cf_x"); DROP TABLE issue;--`, FieldValue: "x"},
	} {
		if _, err := e.s.Search(context.Background(), e.person, q); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if e.count("SELECT count(*) FROM issue") != 3 {
		t.Fatal("issues went missing")
	}
	_ = a
}

func TestSchemaListsActiveFieldsAndAChangingRevision(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	s0, _ := e.s.Schema(ctx, e.a1)
	if len(s0.CustomFields) != 0 || s0.SchemaRevision != 0 {
		t.Fatalf("%+v", s0)
	}
	f := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}}, Required: &domain.RequiredWhen{OnReady: true}})
	s1, _ := e.s.Schema(ctx, e.a1)
	if len(s1.CustomFields) != 1 || s1.CustomFields[0].ID != f.ID || s1.CustomFields[0].Required == nil || s1.SchemaRevision != 1 || s1.Actor.Kind != "agent" {
		t.Fatalf("%+v", s1)
	}
	f, _ = e.editField(f, func(u *domain.UpdateField) { u.Label = sptr("Delivery risk") })
	s2, _ := e.s.Schema(ctx, e.a1)
	if s2.SchemaRevision != 2 || s2.CustomFields[0].Label != "Delivery risk" {
		t.Fatalf("%+v", s2)
	}
	e.s.ArchiveField(ctx, e.person, domain.FieldRef{OperationID: op(), ID: f.ID, ExpectedRevision: f.Revision})
	s3, _ := e.s.Schema(ctx, e.a1)
	if len(s3.CustomFields) != 0 || s3.SchemaRevision != 3 {
		t.Fatalf("an archived field is not offered, and the revision still moved: %+v", s3)
	}
	// agents can read definitions; list and events are both visible to them
	if l, err := e.s.FieldsList(ctx, e.a1); err != nil || len(l.Fields) != 1 || !l.Fields[0].Archived {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestFieldHistoryIsAppendOnlyAndExported(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	f := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}}})
	f, _ = e.editField(f, func(u *domain.UpdateField) { u.Label = sptr("Delivery risk") })
	e.s.ArchiveField(context.Background(), e.person, domain.FieldRef{OperationID: op(), ID: f.ID, ExpectedRevision: f.Revision})
	ev, err := e.s.FieldEvents(context.Background(), e.person, f.ID)
	if err != nil || len(ev) != 3 || ev[0].Kind != "archived" || ev[2].Kind != "created" {
		t.Fatalf("%+v %v", ev, err)
	}
	if _, err = e.db.Exec("UPDATE custom_field_event SET kind='created'"); err == nil {
		t.Fatal("history was edited")
	}
	if _, err = e.db.Exec("DELETE FROM custom_field_event"); err == nil {
		t.Fatal("history was deleted")
	}
	i := newIssue(t, e.s, e.person, "Exported")
	e.mustSet(i, map[string]any{f.ID: nil})
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["customFields"] != 1 || res.Counts["customFieldEvents"] != 3 {
		t.Fatalf("%v", res.Counts)
	}
	raw, _ := os.ReadFile(res.Path)
	if !strings.Contains(string(raw), f.ID) || !strings.Contains(string(raw), "Delivery risk") {
		t.Fatal("the export does not carry the definition")
	}
}
