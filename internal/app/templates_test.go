package app

import (
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) template(in domain.CreateTemplate) domain.Template {
	e.t.Helper()
	in.OperationID = op()
	t, err := e.s.CreateTemplate(bg, e.person, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return t
}

func (e *claimEnv) fileFrom(c domain.Context, in domain.File) (domain.Filed, error) {
	in.OperationID = op()
	return e.s.FileIssue(bg, c, in)
}

func fieldsOf(t *testing.T, err error) []string {
	t.Helper()
	de, ok := err.(*domain.Error)
	if !ok {
		t.Fatalf("%v", err)
	}
	var out []string
	if d, ok := de.Details.(map[string]any); ok {
		if ps, ok := d["problems"].([]domain.Problem); ok {
			for _, p := range ps {
				out = append(out, p.Field)
			}
		}
	}
	return out
}

func bugTemplate(e *claimEnv) domain.Template {
	return e.template(domain.CreateTemplate{Name: " Bug report ", Description: "For defects", Type: "bug", TitlePrefix: "Bug:", Body: "Steps to reproduce:\n1.", Priority: "high",
		Acceptance: []string{" It no longer fails "}, Context: "Check the logs first", ValidationPlan: "Re-run the failing test"})
}

func TestCreatingATemplateKeepsWhatWasSaidAndTrimsIt(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	if tp.ID == "" || !strings.HasPrefix(tp.ID, "tpl_") || tp.Name != "Bug report" || tp.Type != "bug" || tp.TitlePrefix != "Bug:" || tp.Body != "Steps to reproduce:\n1." || tp.Priority != "high" ||
		len(tp.Acceptance) != 1 || tp.Acceptance[0] != "It no longer fails" || tp.Revision != 1 || tp.Archived || tp.CreatedBy != e.person.Actor.ID || tp.ProjectID != nil || len(tp.CustomFields) != 0 {
		t.Fatalf("%+v", tp)
	}
	plain := e.template(domain.CreateTemplate{Name: "Plain"})
	if plain.Type != "task" || plain.Priority != "" || plain.Acceptance == nil || plain.CustomFields == nil {
		t.Fatalf("defaults: %+v", plain)
	}
	got, err := e.s.GetTemplate(bg, e.person, tp.ID)
	if err != nil || got.ID != tp.ID || got.Name != "Bug report" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = e.s.GetTemplate(bg, e.person, "tpl_nope"); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	ev, err := e.s.TemplateEvents(bg, e.person, tp.ID)
	if err != nil || len(ev) != 1 || ev[0].Kind != "created" || ev[0].Revision != 1 || ev[0].ByID != e.person.Actor.ID {
		t.Fatalf("%+v %v", ev, err)
	}
}

func TestACreateIsRetrySafe(t *testing.T) {
	e := newClaimEnv(t)
	id := op()
	for n := 0; n < 3; n++ {
		if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: id, Name: "Once"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count("SELECT count(*) FROM issue_template"); n != 1 {
		t.Fatalf("%d templates", n)
	}
	if n := e.count("SELECT count(*) FROM issue_template_event"); n != 1 {
		t.Fatalf("%d events", n)
	}
}

func TestOnlyAPersonDefinesTemplatesButAnyoneCanReadThem(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	if _, err := e.s.CreateTemplate(bg, e.a1, domain.CreateTemplate{OperationID: op(), Name: "Mine"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.UpdateTemplate(bg, e.a1, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, Name: sptr("Hijacked")}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	for _, f := range []func(domain.Context, domain.TemplateRef) (domain.Template, error){
		func(c domain.Context, r domain.TemplateRef) (domain.Template, error) {
			return e.s.ArchiveTemplate(bg, c, r)
		},
		func(c domain.Context, r domain.TemplateRef) (domain.Template, error) {
			return e.s.RestoreTemplate(bg, c, r)
		},
	} {
		if _, err := f(e.a1, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 1}); codeOf(t, err) != "permission_denied" {
			t.Fatalf("%v", err)
		}
	}
	list, err := e.s.ListTemplates(bg, e.a1, domain.TemplateQuery{})
	if err != nil || len(list) != 1 || list[0].Name != "Bug report" {
		t.Fatalf("%+v %v", list, err)
	}
	if got, err := e.s.GetTemplate(bg, e.a1, tp.ID); err != nil || got.Context != "Check the logs first" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, _ := e.s.GetTemplate(bg, e.person, tp.ID); got.Name != "Bug report" || got.Revision != 1 {
		t.Fatalf("an agent's refused attempts changed the template: %+v", got)
	}
}

func TestEveryFaultInATemplateIsReportedTogether(t *testing.T) {
	e := newClaimEnv(t)
	_, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: " ", Type: "saga", Priority: "asap", Acceptance: []string{""}, ProjectID: "nope",
		CustomFields: map[string]any{"cf_missing": "x"}, TitlePrefix: strings.Repeat("p", 101)})
	got := strings.Join(fieldsOf(t, err), ",")
	for _, want := range []string{"name", "titlePrefix"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q not reported: %s", want, got)
		}
	}
	// Field-level faults (name, prefix) stop first; the rest are found once those are fixed, all together.
	_, err = e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Ok", Type: "saga", Priority: "asap", Acceptance: []string{""}, ProjectID: "nope", CustomFields: map[string]any{"cf_missing": "x"}})
	got = strings.Join(fieldsOf(t, err), ",")
	for _, want := range []string{"type", "priority", "acceptance", "projectId", "customFields.cf_missing"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q not reported: %s", want, got)
		}
	}
	if n := e.count("SELECT count(*) FROM issue_template"); n != 0 {
		t.Fatalf("a refused template was stored: %d", n)
	}
}

func TestNamesAreUniqueAmongActiveTemplatesOnly(t *testing.T) {
	e := newClaimEnv(t)
	a := e.template(domain.CreateTemplate{Name: "Spike"})
	if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "SPIKE"}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	arch, err := e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: a.ID, ExpectedRevision: 1})
	if err != nil || !arch.Archived || arch.Revision != 2 {
		t.Fatalf("%+v %v", arch, err)
	}
	b := e.template(domain.CreateTemplate{Name: "spike"}) // the name is free again
	if _, err = e.s.RestoreTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: a.ID, ExpectedRevision: 2}); codeOf(t, err) != "already_exists" {
		t.Fatalf("restoring over a live name: %v", err)
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: b.ID, ExpectedRevision: 1, Name: sptr("Spike")}); err != nil {
		t.Fatalf("renaming to the archived one's name is fine: %v", err)
	}
	c := e.template(domain.CreateTemplate{Name: "Other"})
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: c.ID, ExpectedRevision: 1, Name: sptr("spike")}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
}

func TestUpdatingATemplateIsRevisionCheckedAndRecordsWhatChanged(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	up, err := e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, Priority: sptr("urgent"), Acceptance: &[]string{"a", "b"}})
	if err != nil || up.Revision != 2 || up.Priority != "urgent" || len(up.Acceptance) != 2 || up.Body != tp.Body {
		t.Fatalf("%+v %v", up, err)
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, Priority: sptr("low")}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	// Saying the same thing again is not a change: no new revision, no event.
	same, err := e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 2, Priority: sptr("urgent"), Name: sptr("Bug report")})
	if err != nil || same.Revision != 2 {
		t.Fatalf("%+v %v", same, err)
	}
	ev, _ := e.s.TemplateEvents(bg, e.person, tp.ID)
	if len(ev) != 2 || ev[0].Kind != "updated" || ev[0].Revision != 2 {
		t.Fatalf("%+v", ev)
	}
	changed, _ := ev[0].Detail["changed"].([]any)
	if len(changed) != 2 || changed[0] != "priority" || changed[1] != "acceptance" {
		t.Fatalf("%v", ev[0].Detail)
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 2, Type: sptr("saga")}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: "tpl_nope", ExpectedRevision: 1}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	// An archived template is not edited; it is restored first.
	if _, err = e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 3, Priority: sptr("low")}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 3}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("archiving twice: %v", err)
	}
	if _, err = e.s.RestoreTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 2}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	r, err := e.s.RestoreTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 3})
	if err != nil || r.Archived || r.Revision != 4 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = e.s.RestoreTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: 4}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("restoring a live template: %v", err)
	}
	ev, _ = e.s.TemplateEvents(bg, e.person, tp.ID)
	var kinds []string
	for _, x := range ev {
		kinds = append(kinds, x.Kind)
	}
	if strings.Join(kinds, ",") != "restored,archived,updated,created" {
		t.Fatalf("%v", kinds)
	}
}

func TestListingFiltersByTypeProjectAndArchive(t *testing.T) {
	e := newClaimEnv(t)
	p, q := e.project("Alpha"), e.project("Beta")
	general := e.template(domain.CreateTemplate{Name: "General"})
	inAlpha := e.template(domain.CreateTemplate{Name: "Alpha story", Type: "story", ProjectID: p.ID})
	e.template(domain.CreateTemplate{Name: "Beta bug", Type: "bug", ProjectID: q.ID})
	old := e.template(domain.CreateTemplate{Name: "Aardvark (old)"})
	if _, err := e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: old.ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	names := func(q domain.TemplateQuery) string {
		l, err := e.s.ListTemplates(bg, e.person, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range l {
			out = append(out, x.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(domain.TemplateQuery{}); got != "Alpha story,Beta bug,General" {
		t.Fatalf("%s", got)
	}
	if got := names(domain.TemplateQuery{IncludeArchived: true}); got != "Alpha story,Beta bug,General,Aardvark (old)" {
		t.Fatalf("archived last: %s", got)
	}
	if got := names(domain.TemplateQuery{ProjectID: p.ID}); got != "Alpha story,General" {
		t.Fatalf("%s", got)
	}
	if got := names(domain.TemplateQuery{Type: "bug"}); got != "Beta bug" {
		t.Fatalf("%s", got)
	}
	if _, err := e.s.ListTemplates(bg, e.person, domain.TemplateQuery{Type: "saga"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	_, _ = general, inAlpha
}

func TestAProjectTemplateNeedsAnOpenProjectAndLinksNewWork(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Launch")
	tp := e.template(domain.CreateTemplate{Name: "Launch task", ProjectID: p.ID})
	filed, err := e.fileFrom(e.person, domain.File{Title: "Do it", TemplateID: tp.ID})
	if err != nil || filed.Issue.ProjectID == nil || *filed.Issue.ProjectID != p.ID {
		t.Fatalf("%+v %v", filed.Issue.ProjectID, err)
	}
	other := e.project("Other")
	filed, err = e.fileFrom(e.person, domain.File{Title: "Elsewhere", TemplateID: tp.ID, ProjectID: other.ID})
	if err != nil || *filed.Issue.ProjectID != other.ID {
		t.Fatalf("the caller's project wins: %v", err)
	}
	if _, err = e.s.ArchiveProject(bg, e.person, domain.ProjectRef{OperationID: op(), ID: p.ID, ExpectedRevision: e.detail(p).Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.fileFrom(e.person, domain.File{Title: "Late", TemplateID: tp.ID}); codeOf(t, err) != "validation_failed" || !strings.Contains(err.Error(), "template Launch task points at a project that is archived") {
		t.Fatalf("using a template whose project is archived: %v", err)
	}
	if f, err := e.fileFrom(e.person, domain.File{Title: "Late but elsewhere", TemplateID: tp.ID, ProjectID: other.ID}); err != nil || *f.Issue.ProjectID != other.ID {
		t.Fatalf("naming another project works: %v", err)
	}
	if _, err = e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Dead end", ProjectID: p.ID}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("a new template cannot point at an archived project: %v", err)
	}
}

func TestStartingFromATemplateFillsTheBriefAndTheCallerWins(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	f, err := e.fileFrom(e.person, domain.File{Title: "Login fails", TemplateID: tp.ID})
	if err != nil || f.Outcome != "created" {
		t.Fatalf("%+v %v", f, err)
	}
	i := f.Issue
	if i.Title != "Bug: Login fails" || i.Type != "bug" || i.Priority != "high" || i.Description != "Steps to reproduce:\n1." || len(i.Acceptance) != 1 || i.Acceptance[0] != "It no longer fails" ||
		i.Context != "Check the logs first" || i.ValidationPlan != "Re-run the failing test" || i.Status != "draft" {
		t.Fatalf("%+v", i)
	}
	g, err := e.fileFrom(e.person, domain.File{Title: "Bug: Crash", Description: "It crashes", Priority: "low", Acceptance: []string{"No crash"}, Context: "mine", ValidationPlan: "mine too", TemplateID: tp.ID})
	if err != nil || g.Issue.Title != "Bug: Crash" || g.Issue.Description != "It crashes" || g.Issue.Priority != "low" || g.Issue.Acceptance[0] != "No crash" || g.Issue.Context != "mine" || g.Issue.ValidationPlan != "mine too" {
		t.Fatalf("%+v %v", g.Issue, err)
	}
	if _, err = e.fileFrom(e.person, domain.File{Title: "Wrong kind", Type: "story", TemplateID: tp.ID}); codeOf(t, err) != "validation_failed" || !strings.Contains(err.Error(), "bug") {
		t.Fatalf("%v", err)
	}
	if _, err = e.fileFrom(e.person, domain.File{Title: "Ghost", TemplateID: "tpl_ghost"}); codeOf(t, err) != "validation_failed" || strings.Join(fieldsOf(t, err), ",") != "templateId" {
		t.Fatalf("%v", err)
	}
	if n := e.count("SELECT count(*) FROM issue"); n != 2 {
		t.Fatalf("a refused filing left an issue: %d", n)
	}
}

func TestATemplateNeverSuppliesAuthorityOrCommitment(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	f, err := e.fileFrom(e.person, domain.File{Title: "From a template", TemplateID: tp.ID})
	if err != nil {
		t.Fatal(err)
	}
	i := f.Issue
	if i.OwnerID != nil || i.ExecutorID != nil || i.ReviewerID != nil || i.StoryPoints != nil || i.ExecutionPolicy != "" || i.ParentID != nil || i.Status != "draft" {
		t.Fatalf("a template granted something: %+v", i)
	}
	if n := e.count("SELECT count(*) FROM claim WHERE issue_id=?", i.ID) + e.count("SELECT count(*) FROM forecast WHERE issue_id=?", i.ID) + e.count("SELECT count(*) FROM sprint_member WHERE issue_id=?", i.ID); n != 0 {
		t.Fatalf("%d claims, forecasts or sprint places", n)
	}
	var cols string
	if err := e.db.QueryRow("SELECT group_concat(name) FROM pragma_table_info('issue_template')").Scan(&cols); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"owner", "executor", "reviewer", "status", "policy", "points", "budget", "claim", "credential", "scope"} {
		if strings.Contains(cols, bad) {
			t.Fatalf("the template table has a %q column: %s", bad, cols)
		}
	}
}

func TestAnIssueMadeFromATemplateIsIndependentOfIt(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	f, _ := e.fileFrom(e.person, domain.File{Title: "Independent", TemplateID: tp.ID})
	prov, err := e.s.IssueProvenance(bg, e.person, f.Issue.ID)
	if err != nil || prov.Template == nil || prov.Template.TemplateID != tp.ID || prov.Template.TemplateName != "Bug report" || prov.Template.TemplateRevision != 1 {
		t.Fatalf("%+v %v", prov.Template, err)
	}
	up, err := e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, Name: sptr("Defect"), Body: sptr("New skeleton"), Priority: sptr("low")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: tp.ID, ExpectedRevision: up.Revision}); err != nil {
		t.Fatal(err)
	}
	after, err := e.s.Get(bg, e.person, f.Issue.ID)
	if err != nil || after.Description != "Steps to reproduce:\n1." || after.Priority != "high" || after.Revision != f.Issue.Revision {
		t.Fatalf("editing or archiving a template changed an issue: %+v %v", after, err)
	}
	prov, _ = e.s.IssueProvenance(bg, e.person, f.Issue.ID)
	if prov.Template == nil || prov.Template.TemplateName != "Bug report" || prov.Template.TemplateRevision != 1 {
		t.Fatalf("the record of what was used changed: %+v", prov.Template)
	}
	// An issue edits freely: nothing ties it back.
	if _, err = e.s.Update(bg, e.person, domain.Update{OperationID: op(), ID: f.Issue.ID, ExpectedRevision: after.Revision, Title: sptr("Renamed"), Priority: sptr("low")}); err != nil {
		t.Fatal(err)
	}
	// Archived templates cannot start new work.
	if _, err = e.fileFrom(e.person, domain.File{Title: "Too late", TemplateID: tp.ID}); codeOf(t, err) != "validation_failed" || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("%v", err)
	}
	plain, _ := e.fileFrom(e.person, domain.File{Title: "No template"})
	if prov, _ = e.s.IssueProvenance(bg, e.person, plain.Issue.ID); prov.Template != nil {
		t.Fatalf("%+v", prov.Template)
	}
}

func TestTheUseRecordIsWrittenOnceAndNeverForARepeatedFiling(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	first, err := e.fileFrom(e.a1, domain.File{Title: "Found", TemplateID: tp.ID, DedupeKey: "found-1"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.fileFrom(e.a1, domain.File{Title: "Found", TemplateID: tp.ID, DedupeKey: "found-1"})
	if err != nil || again.Outcome != "existing" || again.Issue.ID != first.Issue.ID {
		t.Fatalf("%+v %v", again, err)
	}
	if n := e.count("SELECT count(*) FROM issue_template_use"); n != 1 {
		t.Fatalf("%d use records", n)
	}
	// A retried operation returns the first result and records nothing more.
	opID := op()
	for n := 0; n < 3; n++ {
		if _, err = e.s.FileIssue(bg, e.person, domain.File{OperationID: opID, Title: "Retried", TemplateID: tp.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count("SELECT count(*) FROM issue_template_use"); n != 2 {
		t.Fatalf("%d use records", n)
	}
	for _, q := range []string{"UPDATE issue_template_use SET template_name='x'", "DELETE FROM issue_template_use", "UPDATE issue_template_event SET kind='updated'", "DELETE FROM issue_template_event", "DELETE FROM issue_template"} {
		if _, err := e.db.Exec(q); err == nil {
			t.Fatalf("%s was allowed", q)
		}
	}
}

func TestAnAgentStartingFromATemplateStillFilesIntoTriageAndKeepsTheFilingRules(t *testing.T) {
	e := newClaimEnv(t)
	other := e.anotherPerson("Robin")
	tp := bugTemplate(e)
	f, err := e.fileFrom(e.a1, domain.File{Title: "Agent found a crash", TemplateID: tp.ID})
	if err != nil || f.Issue.Status != "triage" || f.Issue.CreatorID != e.a1.Actor.ID || f.Issue.Title != "Bug: Agent found a crash" || f.Issue.ExecutorID != nil {
		t.Fatalf("%+v %v", f.Issue, err)
	}
	if got := e.ofKind(other, domain.InboxTriageFiled); len(got) != 1 || got[0].IssueID != f.Issue.ID {
		t.Fatalf("the triage notice did not come with it: %+v", got)
	}
	// A value a person locked cannot be set by an agent through a template either.
	locked := e.field(domain.CreateField{Label: "Customer", Type: "text", AgentEditable: boolp(false)})
	withLocked := e.template(domain.CreateTemplate{Name: "Customer bug", Type: "bug", CustomFields: map[string]any{locked.ID: "Acme"}})
	if _, err = e.fileFrom(e.a1, domain.File{Title: "Nope", TemplateID: withLocked.ID}); codeOf(t, err) == "" || !strings.Contains(err.Error(), "person") {
		t.Fatalf("an agent set a locked field through a template: %v", err)
	}
	g, err := e.fileFrom(e.person, domain.File{Title: "Fine for a person", TemplateID: withLocked.ID})
	if err != nil || g.Issue.CustomFields[locked.ID] != "Acme" {
		t.Fatalf("%+v %v", g.Issue.CustomFields, err)
	}
	if n := e.count("SELECT count(*) FROM issue WHERE title='Bug: Nope' OR title='Nope'"); n != 0 {
		t.Fatalf("a refused filing left an issue")
	}
}

func boolp(b bool) *bool { return &b }

func TestTemplateCustomValuesAreCheckedWhenSavedAndWhenUsed(t *testing.T) {
	e := newClaimEnv(t)
	risk := e.field(domain.CreateField{Label: "Risk", Type: "select", Options: []domain.OptionInput{{Label: "Low"}, {Label: "High"}}})
	sev := e.field(domain.CreateField{Label: "Severity", Type: "number", IssueTypes: []string{"bug"}})
	high := ""
	for _, o := range risk.Options {
		if o.Label == "High" {
			high = o.ID
		}
	}
	if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Bad value", CustomFields: map[string]any{risk.ID: "High"}}); err == nil {
		t.Fatal("a label was accepted where a choice ID is required")
	}
	if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Wrong type", Type: "task", CustomFields: map[string]any{sev.ID: 3}}); err == nil || !strings.Contains(err.Error(), "does not apply") {
		t.Fatalf("a field that does not apply to the type: %v", err)
	}
	tp, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Risky bug", Type: "bug", CustomFields: map[string]any{risk.ID: high, sev.ID: 3}})
	if err != nil || tp.CustomFields[risk.ID] != high || tp.CustomFields[sev.ID] != float64(3) && tp.CustomFields[sev.ID] != 3 {
		t.Fatalf("%+v %v", tp.CustomFields, err)
	}
	f, err := e.fileFrom(e.person, domain.File{Title: "Risky", TemplateID: tp.ID, CustomFields: map[string]any{risk.ID: nil}})
	if err != nil || f.Issue.CustomFields[risk.ID] != nil || f.Issue.CustomFields[sev.ID] == nil {
		t.Fatalf("an explicit null should clear the template's value only: %+v %v", f.Issue.CustomFields, err)
	}
	// A null removes a value from a template; a stale one must be removed before anything else can be saved.
	if _, err = e.s.ArchiveField(bg, e.person, domain.FieldRef{OperationID: op(), ID: sev.ID, ExpectedRevision: sev.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.fileFrom(e.person, domain.File{Title: "Stale", TemplateID: tp.ID}); err == nil {
		t.Fatal("a template carrying an archived field's value was used silently")
	}
	if _, err = e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, Priority: sptr("low")}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("an unrelated edit while a stale value remains: %v", err)
	}
	fixed, err := e.s.UpdateTemplate(bg, e.person, domain.UpdateTemplate{OperationID: op(), ID: tp.ID, ExpectedRevision: 1, CustomFields: map[string]any{sev.ID: nil}})
	if err != nil || fixed.CustomFields[sev.ID] != nil || fixed.CustomFields[risk.ID] != high {
		t.Fatalf("%+v %v", fixed.CustomFields, err)
	}
	if _, err = e.fileFrom(e.person, domain.File{Title: "Works again", TemplateID: tp.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestTheSchemaListsActiveTemplatesForAnAgent(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	gone := e.template(domain.CreateTemplate{Name: "Gone"})
	if _, err := e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: gone.ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	sc, err := e.s.Schema(bg, e.a1)
	if err != nil || len(sc.Templates) != 1 || sc.Templates[0].ID != tp.ID || sc.Templates[0].Type != "bug" || sc.Templates[0].Description != "For defects" {
		t.Fatalf("%+v %v", sc.Templates, err)
	}
}

func TestEditingOneThingIsEnoughToChangeATemplate(t *testing.T) {
	e := newClaimEnv(t)
	p := e.project("Launch")
	tp := bugTemplate(e)
	rev := int64(1)
	step := func(name string, u domain.UpdateTemplate) domain.Template {
		t.Helper()
		u.OperationID, u.ID, u.ExpectedRevision = op(), tp.ID, rev
		out, err := e.s.UpdateTemplate(bg, e.person, u)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Revision != rev+1 {
			t.Fatalf("%s did not count as a change: revision %d", name, out.Revision)
		}
		rev = out.Revision
		ev, _ := e.s.TemplateEvents(bg, e.person, tp.ID)
		if ch, _ := ev[0].Detail["changed"].([]any); len(ch) != 1 || ch[0] != name {
			t.Fatalf("%s: recorded %v", name, ev[0].Detail)
		}
		return out
	}
	step("body", domain.UpdateTemplate{Body: sptr("A different skeleton")})
	step("description", domain.UpdateTemplate{Description: sptr("Changed")})
	step("titlePrefix", domain.UpdateTemplate{TitlePrefix: sptr("Defect:")})
	step("context", domain.UpdateTemplate{Context: sptr("Other context")})
	step("validationPlan", domain.UpdateTemplate{ValidationPlan: sptr("Other plan")})
	step("type", domain.UpdateTemplate{Type: sptr("task")})
	if got := step("projectId", domain.UpdateTemplate{ProjectID: sptr(p.ID)}); got.ProjectID == nil || *got.ProjectID != p.ID {
		t.Fatalf("%+v", got.ProjectID)
	}
	if got := step("projectId", domain.UpdateTemplate{ProjectID: sptr("")}); got.ProjectID != nil {
		t.Fatalf("an empty project should clear it: %+v", got.ProjectID)
	}
	risk := e.field(domain.CreateField{Label: "Risk", Type: "text"})
	if got := step("customFields", domain.UpdateTemplate{CustomFields: map[string]any{risk.ID: "high"}}); got.CustomFields[risk.ID] != "high" {
		t.Fatalf("%+v", got.CustomFields)
	}
}

func TestAWorkspaceHoldsAtMostOneHundredTemplatesArchivedOnesIncluded(t *testing.T) {
	e := newClaimEnv(t)
	for n := 0; n < domain.MaxTemplates; n++ {
		if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "T " + strings.Repeat("x", n%7) + string(rune('A'+n/26)) + string(rune('a'+n%26))}); err != nil {
			t.Fatalf("template %d: %v", n, err)
		}
	}
	if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "One too many"}); codeOf(t, err) != "limit_reached" {
		t.Fatalf("%v", err)
	}
	first, _ := e.s.ListTemplates(bg, e.person, domain.TemplateQuery{})
	if _, err := e.s.ArchiveTemplate(bg, e.person, domain.TemplateRef{OperationID: op(), ID: first[0].ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.CreateTemplate(bg, e.person, domain.CreateTemplate{OperationID: op(), Name: "Still too many"}); codeOf(t, err) != "limit_reached" {
		t.Fatalf("archived templates still count: %v", err)
	}
}

func TestAPrefixCannotPushATitleOverItsLimit(t *testing.T) {
	e := newClaimEnv(t)
	tp := bugTemplate(e)
	if _, err := e.fileFrom(e.person, domain.File{Title: strings.Repeat("t", 498), TemplateID: tp.ID}); err == nil {
		t.Fatal("a title over 500 bytes after the prefix was accepted")
	}
	if n := e.count("SELECT count(*) FROM issue"); n != 0 {
		t.Fatalf("a refused filing left %d issues", n)
	}
	if _, err := e.fileFrom(e.person, domain.File{Title: strings.Repeat("t", 400), TemplateID: tp.ID}); err != nil {
		t.Fatal(err)
	}
}
