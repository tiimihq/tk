package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func ghRec(n int, o map[string]any) map[string]any {
	m := map[string]any{"number": n, "repository_url": "https://api.github.com/repos/acme/web", "html_url": fmt.Sprintf("https://github.com/acme/web/issues/%d", n),
		"title": fmt.Sprintf("Issue %d", n), "body": fmt.Sprintf("Body of %d", n), "state": "open", "labels": []map[string]string{}, "assignees": []map[string]string{{"login": "alice"}},
		"user": map[string]string{"login": "carol"}, "created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-02-03T04:05:06Z", "comments": 2}
	for k, v := range o {
		m[k] = v
	}
	return m
}

func payload(t *testing.T, recs ...map[string]any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(recs)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *claimEnv) preview(source string, p json.RawMessage, m domain.ImportMapping) (domain.ImportPreview, error) {
	return e.s.PreviewImport(context.Background(), e.person, domain.ImportRequest{Source: source, Payload: p, Mapping: m})
}

func (e *claimEnv) apply(source string, p json.RawMessage, m domain.ImportMapping) (domain.ImportRun, error) {
	e.t.Helper()
	pv, err := e.preview(source, p, m)
	if err != nil {
		return domain.ImportRun{}, err
	}
	return e.s.ApplyImport(context.Background(), e.person, domain.ImportRequest{OperationID: op(), Source: source, Payload: p, Mapping: m, ExpectedDigest: pv.Digest})
}

func (e *claimEnv) mustApply(source string, p json.RawMessage, m domain.ImportMapping) domain.ImportRun {
	e.t.Helper()
	r, err := e.apply(source, p, m)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *claimEnv) importedIssue(sourceID string) domain.Issue {
	e.t.Helper()
	var id string
	if err := e.db.QueryRow("SELECT issue_id FROM external_record WHERE source_id=?", sourceID).Scan(&id); err != nil {
		e.t.Fatalf("%s: %v", sourceID, err)
	}
	i, err := e.s.Get(context.Background(), e.person, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return i
}

func (e *claimEnv) rows(q string, args ...any) int {
	var n int
	e.db.QueryRow(q, args...).Scan(&n)
	return n
}

func TestAPreviewSaysWhatWouldHappenAndWritesNothing(t *testing.T) {
	e := newClaimEnv(t)
	p := payload(t,
		ghRec(1, map[string]any{"labels": []map[string]string{{"name": "bug"}, {"name": "priority: high"}}}),
		ghRec(2, map[string]any{"state": "closed"}),
		ghRec(3, map[string]any{"state": "closed", "state_reason": "not_planned", "assignees": []map[string]string{}}),
		ghRec(4, map[string]any{"pull_request": map[string]string{"url": "x"}}))
	pv, err := e.preview("github", p, domain.ImportMapping{})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Total != 4 || pv.Create != 3 || pv.Skipped != 1 || pv.Update != 0 || pv.Unchanged != 0 || pv.Conflict != 0 || len(pv.Digest) != 64 || pv.AlreadyApplied != nil {
		t.Fatalf("%+v", pv)
	}
	if len(pv.Skips) != 1 || !strings.Contains(pv.Skips[0].Reason, "pull request") {
		t.Fatalf("%+v", pv.Skips)
	}
	rows := map[string]string{}
	for _, r := range pv.Statuses {
		rows[r.State] = fmt.Sprintf("%s/%s/%d", r.MapsTo, r.Rule, r.Count)
	}
	if rows["open"] != "triage/default/1" || rows["closed"] != "done/default/1" || rows["closed:not_planned"] != "canceled/default/1" {
		t.Fatalf("%v", rows)
	}
	if len(pv.People) != 1 || pv.People[0].Name != "alice" || pv.People[0].Count != 2 || pv.People[0].Mapped {
		t.Fatalf("%+v", pv.People)
	}
	if pv.Unmapped["comments"] != 3 || pv.Unmapped["labels (kept in the record; only type and priority are read from them)"] != 1 {
		t.Fatalf("%+v", pv.Unmapped)
	}
	joined := strings.Join(pv.Warnings, "\n")
	if !strings.Contains(joined, "not mapped to a person") || !strings.Contains(joined, "no home in Tiimi") {
		t.Fatalf("%s", joined)
	}
	if len(pv.Samples) != 3 || pv.Samples[0].Action != "create" || pv.Samples[0].Type != "bug" || pv.Samples[0].Priority != "high" || pv.Samples[0].Status != "triage" {
		t.Fatalf("%+v", pv.Samples)
	}
	// Nothing was written, not even a run.
	if e.rows("SELECT count(*) FROM issue WHERE origin='import'")+e.rows("SELECT count(*) FROM external_record")+e.rows("SELECT count(*) FROM external_import_run") != 0 {
		t.Fatal("a preview wrote something")
	}
	again, _ := e.preview("github", p, domain.ImportMapping{})
	if again.Digest != pv.Digest {
		t.Fatal("the same file and mapping must have the same digest")
	}
	other, _ := e.preview("github", p, domain.ImportMapping{Statuses: map[string]string{"open": "draft"}})
	if other.Digest == pv.Digest {
		t.Fatal("a different mapping is a different import")
	}
}

func TestTrackersTiimiCannotImportSayWhyAndPeopleOnlyMayImport(t *testing.T) {
	e := newClaimEnv(t)
	for _, src := range []string{"jira", "paperclip"} {
		_, err := e.preview(src, json.RawMessage("[]"), domain.ImportMapping{})
		var de *domain.Error
		if !asDomain(err, &de) || de.Code != "source_unsupported" || !strings.Contains(de.Message, "unchanged") {
			t.Fatalf("%s: %v", src, err)
		}
	}
	if _, err := e.preview("trello", json.RawMessage("[]"), domain.ImportMapping{}); err == nil {
		t.Fatal("an unknown source")
	}
	src, err := e.s.ImportSources(context.Background(), e.person)
	if err != nil || len(src) != 4 {
		t.Fatalf("%v %+v", err, src)
	}
	ctx := context.Background()
	if _, err = e.s.PreviewImport(ctx, e.a1, domain.ImportRequest{Source: "github", Payload: payload(t, ghRec(1, nil))}); err == nil {
		t.Fatal("an agent previewed an import")
	}
	if _, err = e.s.ApplyImport(ctx, e.a1, domain.ImportRequest{OperationID: op(), Source: "github", Payload: payload(t, ghRec(1, nil))}); err == nil {
		t.Fatal("an agent applied an import")
	}
	if _, err = e.s.ImportSources(ctx, e.a1); err == nil {
		t.Fatal("an agent listed sources")
	}
	if _, err = e.s.ImportRuns(ctx, e.a1); err == nil {
		t.Fatal("an agent listed imports")
	}
	for _, m := range []string{"imports.sources", "imports.preview", "imports.apply", "imports.runs"} {
		if a, known := domain.AccessFor(m); !known || !a.HumanOnly {
			t.Errorf("%s must be person-only", m)
		}
	}
	for name, p := range map[string]string{"empty": "", "text": "hello", "an object with no list": `{"a":1}`} {
		if _, err := e.preview("github", json.RawMessage(p), domain.ImportMapping{}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestApplyOnlyWritesWhatWasPreviewed(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	p := payload(t, ghRec(1, nil))
	pv, _ := e.preview("github", p, domain.ImportMapping{})
	if _, err := e.s.ApplyImport(ctx, e.person, domain.ImportRequest{OperationID: op(), Source: "github", Payload: p}); !isCode(err, "preview_required") {
		t.Fatalf("%v", err)
	}
	changed := payload(t, ghRec(1, map[string]any{"title": "Changed after the preview"}))
	if _, err := e.s.ApplyImport(ctx, e.person, domain.ImportRequest{OperationID: op(), Source: "github", Payload: changed, ExpectedDigest: pv.Digest}); !isCode(err, "stale_preview") {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.ApplyImport(ctx, e.person, domain.ImportRequest{OperationID: op(), Source: "github", Payload: p, Mapping: domain.ImportMapping{Statuses: map[string]string{"open": "draft"}}, ExpectedDigest: pv.Digest}); !isCode(err, "stale_preview") {
		t.Fatalf("a different mapping is not what was previewed: %v", err)
	}
	if _, err := e.s.ApplyImport(ctx, e.person, domain.ImportRequest{OperationID: "x", Source: "github", Payload: p, ExpectedDigest: pv.Digest}); err == nil {
		t.Fatal("a short operation id")
	}
	if e.rows("SELECT count(*) FROM issue WHERE origin='import'") != 0 {
		t.Fatal("a refused apply wrote issues")
	}
}

func TestAnImportCreatesTheIssuesTheMappingSaidAndNeverReadyOrInProgress(t *testing.T) {
	e := newClaimEnv(t)
	proj, err := e.s.CreateProject(context.Background(), e.person, domain.CreateProject{OperationID: op(), Name: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	p := payload(t,
		ghRec(1, map[string]any{"labels": []map[string]string{{"name": "bug"}, {"name": "priority: urgent"}}}),
		ghRec(2, map[string]any{"state": "closed"}),
		ghRec(3, map[string]any{"state": "closed", "state_reason": "not_planned"}),
		ghRec(4, map[string]any{"labels": []map[string]string{{"name": "enhancement"}}}))
	run := e.mustApply("github", p, domain.ImportMapping{ProjectID: proj.ID})
	if run.State != "completed" || run.Created != 4 || run.Updated != 0 || run.Unchanged != 0 || run.Conflicts != 0 || run.Skipped != 0 || run.Total != 4 || run.Finished == nil || run.StartedBy != e.person.Actor.ID {
		t.Fatalf("%+v", run)
	}
	want := map[string][4]string{ // status, type, priority, title
		"github:acme/web#1": {"triage", "bug", "urgent", "Issue 1"},
		"github:acme/web#2": {"done", "task", "unprioritized", "Issue 2"},
		"github:acme/web#3": {"canceled", "task", "unprioritized", "Issue 3"},
		"github:acme/web#4": {"triage", "story", "unprioritized", "Issue 4"},
	}
	for id, w := range want {
		i := e.importedIssue(id)
		if i.Status != w[0] || i.Type != w[1] || i.Priority != w[2] || i.Title != w[3] || i.Description != "Body of "+strings.TrimPrefix(w[3], "Issue ") || i.Revision != 1 || i.CreatorID != e.person.Actor.ID ||
			i.ProjectID == nil || *i.ProjectID != proj.ID || i.OwnerID != nil || i.ExecutorID != nil || i.CreatedAt[:10] != "2026-01-02" {
			t.Errorf("%s: %+v", id, i)
		}
		if i.Status == domain.StatusReady || i.Status == domain.StatusInProgress || i.Status == domain.StatusInReview {
			t.Errorf("%s: an import produced %s", id, i.Status)
		}
		if e.rows("SELECT count(*) FROM issue WHERE id=? AND origin='import'", i.ID) != 1 || e.rows("SELECT count(*) FROM history WHERE issue_id=?", i.ID) != 1 {
			t.Errorf("%s: not marked as imported or no history", id)
		}
	}
	// The source's whole record is kept verbatim, and so is what it called the work.
	var raw, status, labels string
	e.db.QueryRow("SELECT raw,external_status,labels FROM external_record WHERE source_id='github:acme/web#1'").Scan(&raw, &status, &labels)
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil || m["comments"].(float64) != 2 || status != "open" || !strings.Contains(labels, "priority: urgent") {
		t.Fatalf("%s %s %s", raw, status, labels)
	}
	if e.rows("SELECT count(*) FROM external_record_event WHERE kind='created'") != 4 {
		t.Fatal("each creation is on the record")
	}
	// Nothing was invented: no person or agent was made from a name.
	if e.rows("SELECT count(*) FROM actor WHERE display_name IN ('alice','carol')") != 0 {
		t.Fatal("an external name became a person")
	}
}

func TestRepeatingAnImportChangesNothingAndSaysSo(t *testing.T) {
	e := newClaimEnv(t)
	p := payload(t, ghRec(1, nil), ghRec(2, nil))
	first := e.mustApply("github", p, domain.ImportMapping{})
	issues, events, hist := e.rows("SELECT count(*) FROM issue WHERE origin='import'"), e.rows("SELECT count(*) FROM external_record_event"), e.rows("SELECT count(*) FROM history")
	again := e.mustApply("github", p, domain.ImportMapping{})
	if again.ID != first.ID || again.Created != 2 || again.State != "completed" {
		t.Fatalf("repeating returns the same run: %+v", again)
	}
	if e.rows("SELECT count(*) FROM issue WHERE origin='import'") != issues || e.rows("SELECT count(*) FROM external_record_event") != events || e.rows("SELECT count(*) FROM history") != hist || e.rows("SELECT count(*) FROM external_import_run") != 1 {
		t.Fatal("a repeat wrote something")
	}
	pv, _ := e.preview("github", p, domain.ImportMapping{})
	if pv.AlreadyApplied == nil || pv.AlreadyApplied.ID != first.ID || pv.Unchanged != 2 || pv.Create != 0 {
		t.Fatalf("%+v", pv)
	}
	// The same issues in a different file (another export of the same list) are still the same issues.
	reordered := payload(t, ghRec(2, nil), ghRec(1, nil))
	run := e.mustApply("github", reordered, domain.ImportMapping{})
	if run.Unchanged != 2 || run.Created != 0 || e.rows("SELECT count(*) FROM issue WHERE origin='import'") != issues {
		t.Fatalf("%+v", run)
	}
	runs, _ := e.s.ImportRuns(context.Background(), e.person)
	if len(runs) != 2 || runs[0].ID == "" {
		t.Fatalf("%+v", runs)
	}
}

func TestASourceChangeIsAppliedToUntouchedWorkAndNeverOverEditedWork(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	e.mustApply("github", payload(t, ghRec(1, nil), ghRec(2, nil), ghRec(3, nil)), domain.ImportMapping{})
	// Someone edits issue 2 in Tiimi.
	two := e.importedIssue("github:acme/web#2")
	mustPatch(t, e.s, e.person, two, func(u *domain.Update) { u.Description = sptr("My own notes, written here") })
	// All three change at the source.
	changed := payload(t,
		ghRec(1, map[string]any{"title": "Issue 1, renamed", "state": "closed", "labels": []map[string]string{{"name": "bug"}}}),
		ghRec(2, map[string]any{"title": "Issue 2, renamed"}),
		ghRec(3, nil))
	pv, _ := e.preview("github", changed, domain.ImportMapping{})
	if pv.Update != 1 || pv.Conflict != 1 || pv.Unchanged != 1 || !strings.Contains(strings.Join(pv.Warnings, " "), "Tiimi's copy is kept") {
		t.Fatalf("%+v", pv)
	}
	run := e.mustApply("github", changed, domain.ImportMapping{})
	if run.Updated != 1 || run.Conflicts != 1 || run.Unchanged != 1 || run.Created != 0 {
		t.Fatalf("%+v", run)
	}
	one := e.importedIssue("github:acme/web#1")
	if one.Title != "Issue 1, renamed" || one.Status != "done" || one.Type != "bug" || one.Revision != 2 {
		t.Fatalf("untouched work follows the source: %+v", one)
	}
	var oneDiverged int
	e.db.QueryRow("SELECT diverged FROM external_record WHERE source_id='github:acme/web#1'").Scan(&oneDiverged)
	if oneDiverged != 0 {
		t.Fatal("work that followed the source has not diverged from it")
	}
	two = e.importedIssue("github:acme/web#2")
	if two.Title != "Issue 2" || two.Description != "My own notes, written here" {
		t.Fatalf("edited work is never overwritten: %+v", two)
	}
	// What the source now says is kept in the record, and the issue is shown as having diverged.
	var raw string
	var diverged int
	e.db.QueryRow("SELECT raw,diverged FROM external_record WHERE source_id='github:acme/web#2'").Scan(&raw, &diverged)
	if !strings.Contains(raw, "Issue 2, renamed") || diverged != 1 {
		t.Fatalf("%s %d", raw, diverged)
	}
	prov, err := e.s.IssueProvenance(ctx, e.person, two.ID)
	if err != nil || prov.External == nil || !prov.External.Diverged || prov.External.Ref != "acme/web#2" {
		t.Fatalf("%v %+v", err, prov.External)
	}
	// The same file again: nothing more to say.
	again, _ := e.preview("github", changed, domain.ImportMapping{})
	if again.Update != 0 || again.Conflict != 0 || again.Unchanged != 3 {
		t.Fatalf("a conflict is reported once: %+v", again)
	}
	// And each step is on the record.
	if e.rows("SELECT count(*) FROM external_record_event WHERE kind='updated'") != 1 || e.rows("SELECT count(*) FROM external_record_event WHERE kind='conflict'") != 1 {
		t.Fatal("events")
	}
}

func TestAClaimedImportedIssueCountsAsTouchedSoTheSourceCannotMoveItBackwards(t *testing.T) {
	e := newClaimEnv(t)
	e.mustApply("github", payload(t, ghRec(1, nil)), domain.ImportMapping{})
	i := e.importedIssue("github:acme/web#1")
	// Any edit by a person counts: here a priority change.
	mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.Priority = sptr("low") })
	run := e.mustApply("github", payload(t, ghRec(1, map[string]any{"state": "closed"})), domain.ImportMapping{})
	if run.Conflicts != 1 || run.Updated != 0 {
		t.Fatalf("%+v", run)
	}
	if got := e.importedIssue("github:acme/web#1"); got.Status != "triage" || got.Priority != "low" {
		t.Fatalf("%+v", got)
	}
}

func TestAMappingChoosesStatusesAndOwnersButNeverGrantsWorkInProgress(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	p := payload(t, ghRec(1, nil), ghRec(2, map[string]any{"state": "closed"}))
	for name, m := range map[string]domain.ImportMapping{
		"ready":               {Statuses: map[string]string{"open": "ready"}},
		"in progress":         {Statuses: map[string]string{"open": "in_progress"}},
		"in review":           {Statuses: map[string]string{"open": "in_review"}},
		"a type that is not":  {Types: map[string]string{"bug": "saga"}},
		"an unknown project":  {ProjectID: "proj-nope"},
		"an agent as owner":   {Identities: map[string]string{"alice": e.a1.Actor.ID}},
		"a person who is not": {Identities: map[string]string{"alice": "nobody"}},
	} {
		if _, err := e.preview("github", p, m); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	m := domain.ImportMapping{Statuses: map[string]string{"open": "draft", "Closed": "canceled"}, Identities: map[string]string{"ALICE": e.person.Actor.ID}, Priorities: map[string]string{"x": "low"}}
	run := e.mustApply("github", p, m)
	if run.Created != 2 || run.Mapping.Statuses["open"] != "draft" {
		t.Fatalf("%+v", run)
	}
	one, two := e.importedIssue("github:acme/web#1"), e.importedIssue("github:acme/web#2")
	if one.Status != "draft" || two.Status != "canceled" {
		t.Fatalf("%s %s", one.Status, two.Status)
	}
	if one.OwnerID == nil || *one.OwnerID != e.person.Actor.ID || one.ExecutorID != nil {
		t.Fatalf("a mapped assignee is the owner, never the executor: %+v", one)
	}
	pv, _ := e.preview("github", p, m)
	if len(pv.People) != 1 || !pv.People[0].Mapped {
		t.Fatalf("%+v", pv.People)
	}
	_ = ctx
}

func TestARecordThatDoesNotFitIsSkippedWithItsReasonAndNothingIsShortened(t *testing.T) {
	e := newClaimEnv(t)
	long := strings.Repeat("t", 501)
	body := strings.Repeat("b", 100001)
	p := payload(t, ghRec(1, nil), ghRec(2, map[string]any{"title": long}), ghRec(3, map[string]any{"body": body}), ghRec(4, map[string]any{"title": "  "}), ghRec(5, map[string]any{"state": "weird"}))
	pv, _ := e.preview("github", p, domain.ImportMapping{})
	if pv.Create != 1 || pv.Skipped != 4 {
		t.Fatalf("%+v", pv)
	}
	run := e.mustApply("github", p, domain.ImportMapping{})
	if run.Created != 1 || run.Skipped != 4 || len(run.Skips) != 4 {
		t.Fatalf("%+v", run)
	}
	for _, s := range run.Skips {
		if s.Reason == "" || s.SourceID == "" {
			t.Fatalf("%+v", s)
		}
	}
	if e.rows("SELECT count(*) FROM external_record") != 1 || e.rows("SELECT count(*) FROM issue WHERE origin='import'") != 1 {
		t.Fatal("a skipped record was imported anyway")
	}
}

func TestAnInterruptedRunResumesFromWhereItStoppedAndNothingIsDuplicated(t *testing.T) {
	e := newClaimEnv(t)
	var recs []map[string]any
	for i := 1; i <= 450; i++ {
		recs = append(recs, ghRec(i, nil))
	}
	recs[250]["title"] = "BOOM"
	p := payload(t, recs...)
	// The second chunk (records 201–400) fails at one record: that whole chunk must not appear.
	if _, err := e.db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON issue WHEN new.title='BOOM' BEGIN SELECT RAISE(ABORT,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.apply("github", p, domain.ImportMapping{}); err == nil {
		t.Fatal("the run was expected to fail")
	}
	if n := e.rows("SELECT count(*) FROM issue WHERE origin='import'"); n != 200 {
		t.Fatalf("the first chunk committed whole and the failed one not at all: %d issues", n)
	}
	runs, _ := e.s.ImportRuns(context.Background(), e.person)
	if len(runs) != 1 || runs[0].State != "failed" || runs[0].Done != 200 || runs[0].Created != 200 || !strings.Contains(runs[0].Error, "disk full") {
		t.Fatalf("%+v", runs)
	}
	// The cause goes away; repeating the same apply resumes.
	if _, err := e.db.Exec("DROP TRIGGER boom"); err != nil {
		t.Fatal(err)
	}
	run := e.mustApply("github", p, domain.ImportMapping{})
	if run.State != "completed" || run.Created != 450 || run.Done != 450 || run.ID != runs[0].ID {
		t.Fatalf("%+v", run)
	}
	if n := e.rows("SELECT count(*) FROM issue WHERE origin='import'"); n != 450 {
		t.Fatalf("%d issues", n)
	}
	if e.rows("SELECT count(DISTINCT source_id) FROM external_record") != 450 || e.rows("SELECT count(*) FROM external_import_run") != 1 || e.rows("SELECT count(*) FROM external_record_event WHERE kind='created'") != 450 {
		t.Fatal("something was duplicated")
	}
}

func lin(id, ident, title string, o map[string]any) map[string]any {
	m := map[string]any{"id": id, "identifier": ident, "title": title, "description": "About " + title, "priority": 2, "url": "https://linear.app/acme/issue/" + ident,
		"createdAt": "2026-01-02T03:04:05.000Z", "updatedAt": "2026-02-03T04:05:06.000Z", "state": map[string]string{"name": "Backlog", "type": "backlog"},
		"labels": map[string]any{"nodes": []map[string]string{}}, "assignee": map[string]string{"name": "Alice A", "email": "alice@example.com"}, "estimate": 3}
	for k, v := range o {
		m[k] = v
	}
	return m
}

func TestLinearIssuesImportWithTheirIdentifiersParentsAndNoPromotion(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	// The child comes before its parent in the file.
	p := payload(t,
		lin("u-child", "ENG-2", "Child", map[string]any{"parent": map[string]string{"id": "u-parent"}, "state": map[string]string{"name": "In Review", "type": "started"}, "labels": map[string]any{"nodes": []map[string]string{{"name": "Bug"}}}}),
		lin("u-parent", "ENG-1", "Parent", map[string]any{"type": "x"}),
		lin("u-orphan", "ENG-3", "Orphan", map[string]any{"parent": map[string]string{"id": "u-missing"}, "state": map[string]string{"name": "Done", "type": "completed"}}))
	pv, err := e.preview("linear", p, domain.ImportMapping{})
	if err != nil || pv.Create != 3 {
		t.Fatalf("%v %+v", err, pv)
	}
	joined := strings.Join(pv.Warnings, "\n")
	if !strings.Contains(joined, "started at the source") || !strings.Contains(joined, "parent that is not in this file") {
		t.Fatalf("%s", joined)
	}
	run := e.mustApply("linear", p, domain.ImportMapping{})
	if run.Created != 3 || run.State != "completed" {
		t.Fatalf("%+v", run)
	}
	child, parent, orphan := e.importedIssue("linear:u-child"), e.importedIssue("linear:u-parent"), e.importedIssue("linear:u-orphan")
	if child.ParentID == nil || *child.ParentID != parent.ID || parent.ParentID != nil || orphan.ParentID != nil {
		t.Fatalf("parents: %v %v %v", child.ParentID, parent.ParentID, orphan.ParentID)
	}
	if child.Status != "triage" || child.Type != "bug" || child.Priority != "high" || orphan.Status != "done" {
		t.Fatalf("%+v %+v", child, orphan)
	}
	// The identifier works as an alias, and the estimate is kept but not turned into points.
	byAlias, err := e.s.Get(ctx, e.person, "ENG-2")
	if err != nil || byAlias.ID != child.ID {
		t.Fatalf("%v", err)
	}
	if child.StoryPoints != nil {
		t.Fatal("an external estimate was turned into story points")
	}
	// Linking the parent kept the child "untouched": a later source change still applies.
	again := payload(t, lin("u-child", "ENG-2", "Child renamed", map[string]any{"parent": map[string]string{"id": "u-parent"}, "state": map[string]string{"name": "In Review", "type": "started"}, "labels": map[string]any{"nodes": []map[string]string{{"name": "Bug"}}}}))
	run = e.mustApply("linear", again, domain.ImportMapping{})
	if run.Updated != 1 || run.Conflicts != 0 || e.importedIssue("linear:u-child").Title != "Child renamed" {
		t.Fatalf("%+v", run)
	}
	prov, _ := e.s.IssueProvenance(ctx, e.person, child.ID)
	o := prov.External
	if o == nil || o.Source != "linear" || o.Ref != "ENG-2" || o.ExternalStatus != "In Review" || !o.StartedAtSrc || strings.Join(o.Assignees, ",") != "alice@example.com" || o.URL != "https://linear.app/acme/issue/ENG-2" || len(o.Unmapped) == 0 {
		t.Fatalf("%+v", o)
	}
}

func TestAHierarchyThatCannotBeLinkedIsImportedFlatWithAWarning(t *testing.T) {
	e := newClaimEnv(t)
	// A cycle, and an epic under something.
	p := payload(t,
		lin("a", "ENG-1", "A", map[string]any{"parent": map[string]string{"id": "b"}}),
		lin("b", "ENG-2", "B", map[string]any{"parent": map[string]string{"id": "a"}}),
		lin("e", "ENG-3", "Epic child", map[string]any{"labels": map[string]any{"nodes": []map[string]string{{"name": "epic"}}}, "parent": map[string]string{"id": "a"}}))
	run := e.mustApply("linear", p, domain.ImportMapping{})
	if run.Created != 3 {
		t.Fatalf("%+v", run)
	}
	linked := 0
	for _, id := range []string{"linear:a", "linear:b", "linear:e"} {
		if e.importedIssue(id).ParentID != nil {
			linked++
		}
	}
	if linked != 1 {
		t.Fatalf("one of a cycle can be linked, the other not; and an epic never has a parent: %d linked", linked)
	}
	if len(run.Warnings) < 2 {
		t.Fatalf("%v", run.Warnings)
	}
	joined := strings.Join(run.Warnings, "\n")
	if !strings.Contains(joined, "loop") || !strings.Contains(joined, "epic") {
		t.Fatalf("%s", joined)
	}
}

func TestAnIdentifierAlreadyTakenIsWarnedAboutAndTheIssueStillImports(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Existing")
	if _, err := e.db.Exec("INSERT INTO issue_alias(workspace_id,alias,issue_id,source) VALUES(?,?,?,?)", e.person.WorkspaceID, "ENG-1", i.ID, "legacy"); err != nil {
		t.Fatal(err)
	}
	p := payload(t, lin("u1", "ENG-1", "Clash", nil))
	pv, _ := e.preview("linear", p, domain.ImportMapping{})
	if !strings.Contains(strings.Join(pv.Warnings, " "), "already belongs to a different Tiimi issue") {
		t.Fatalf("%v", pv.Warnings)
	}
	e.mustApply("linear", p, domain.ImportMapping{})
	got, _ := e.s.Get(context.Background(), e.person, "ENG-1")
	if got.ID != i.ID {
		t.Fatal("the alias was taken from the issue that had it")
	}
	if e.importedIssue("linear:u1").Title != "Clash" {
		t.Fatal("the issue was not imported")
	}
}

func TestAnImportedIssueIsNotPartOfRunningWorkUntilAPersonReadiesIt(t *testing.T) {
	e := newClaimEnv(t)
	e.mustApply("github", payload(t, ghRec(1, nil)), domain.ImportMapping{})
	i := e.importedIssue("github:acme/web#1")
	rd, err := e.s.Readiness(context.Background(), e.person, i.ID)
	if err != nil || rd.Ready || len(rd.Missing) == 0 {
		t.Fatalf("imported work has not passed readiness: %v %+v", err, rd)
	}
	if _, err = e.claim(e.a1, i, 0); err == nil {
		t.Fatal("imported work was claimed")
	}
}

func TestImportHistoryIsAppendOnlyRecordsAreKeptAndTheExportCarriesThem(t *testing.T) {
	e := newClaimEnv(t)
	e.mustApply("github", payload(t, ghRec(1, nil)), domain.ImportMapping{})
	for _, q := range []string{"UPDATE external_record_event SET kind='updated'", "DELETE FROM external_record_event", "DELETE FROM external_record"} {
		if _, err := e.db.Exec(q); err == nil {
			t.Errorf("allowed: %s", q)
		}
	}
	e.s.SetDataDir(t.TempDir())
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	var doc map[string]json.RawMessage
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"externalImportRuns", "externalRecords", "externalRecordEvents"} {
		if len(doc[k]) < 5 {
			t.Errorf("%s is missing from the export", k)
		}
	}
	if !strings.Contains(string(doc["externalRecords"]), "Body of 1") {
		t.Fatal("the source's record must be exported: it is the only copy of what was not mapped")
	}
}
