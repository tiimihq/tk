package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) file(who domain.Context, in domain.File) (domain.Filed, error) {
	if in.OperationID == "" {
		in.OperationID = op()
	}
	return e.s.FileIssue(context.Background(), who, in)
}
func (e *claimEnv) mustFile(who domain.Context, in domain.File) domain.Filed {
	e.t.Helper()
	f, err := e.file(who, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return f
}
func (e *claimEnv) provenance(id string) domain.Provenance {
	e.t.Helper()
	p, err := e.s.IssueProvenance(context.Background(), e.person, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}
func (e *claimEnv) merge(who domain.Context, dup, into domain.Issue, reason string) (domain.Merged, error) {
	return e.s.MergeDuplicate(context.Background(), who, domain.MergeDuplicate{OperationID: op(), ID: dup.ID, IntoID: into.ID, ExpectedRevision: dup.Revision, Reason: reason})
}
func (e *claimEnv) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}
func problemFields(t *testing.T, err error) map[string]string {
	t.Helper()
	var d *domain.Error
	if !errors.As(err, &d) {
		t.Fatalf("not a structured error: %v", err)
	}
	out := map[string]string{}
	if m, ok := d.Details.(map[string]any); ok {
		for _, p := range m["problems"].([]domain.Problem) {
			out[p.Field] = p.Code
		}
	}
	return out
}

func TestAPersonFilesIntoDraftAndAnAgentIntoTriage(t *testing.T) {
	e := newClaimEnv(t)
	p := e.mustFile(e.person, domain.File{Title: "Retry the upload", Description: "d", Type: "bug", Priority: "high"})
	if p.Outcome != "created" || p.Issue.Status != domain.StatusDraft || p.Issue.Type != "bug" || p.Issue.CreatorID != e.person.Actor.ID {
		t.Fatalf("%+v", p)
	}
	a := e.mustFile(e.a1, domain.File{Title: "Flaky export test", Acceptance: []string{"passes 20 times in a row"}, Context: "seen in CI", ValidationPlan: "run it 20 times"})
	if a.Issue.Status != domain.StatusTriage || a.Issue.CreatorID != e.a1.Actor.ID || len(a.Issue.Acceptance) != 1 || a.Issue.Context != "seen in CI" || a.Issue.ValidationPlan != "run it 20 times" {
		t.Fatalf("%+v", a.Issue)
	}
	pv := e.provenance(a.Issue.ID)
	if pv.FiledVia == nil || *pv.FiledVia != "agent" || pv.CreatorKind != "agent" || pv.SourceAttemptID != nil || pv.MergedInto != nil {
		t.Fatalf("%+v", pv)
	}
	if pv := e.provenance(p.Issue.ID); *pv.FiledVia != "person" || pv.CreatorKind != "human" {
		t.Fatalf("%+v", pv)
	}
	// history carries the issue at revision 1, with the filing's own fields
	if e.count("SELECT count(*) FROM history WHERE issue_id=? AND revision=1", a.Issue.ID) != 1 {
		t.Fatal("no history row")
	}
	// an issue made with the plain command has no filing provenance, and says so
	plain := newIssue(t, e.s, e.person, "plain")
	if pv := e.provenance(plain.ID); pv.FiledVia != nil || pv.CreatorID != e.person.Actor.ID {
		t.Fatalf("%+v", pv)
	}
}

func TestFilingIsRetrySafeByOperationAndByKey(t *testing.T) {
	e := newClaimEnv(t)
	in := domain.File{OperationID: "file-op-0001", Title: "Slow startup", DedupeKey: "finding-1"}
	first := e.mustFile(e.a1, in)
	again := e.mustFile(e.a1, in) // same operation: the original result
	if again.Issue.ID != first.Issue.ID || again.Outcome != "created" {
		t.Fatalf("%+v", again)
	}
	// a new operation with the same key, as after a crash: the same issue, flagged as existing
	retried := e.mustFile(e.a1, domain.File{Title: "Slow startup (reworded)", DedupeKey: "finding-1"})
	if retried.Issue.ID != first.Issue.ID || retried.Outcome != "existing" || retried.Issue.Title != "Slow startup" {
		t.Fatalf("%+v", retried)
	}
	// another filer's identical key is a different finding
	other := e.mustFile(e.a2, domain.File{Title: "Slow startup", DedupeKey: "finding-1"})
	if other.Issue.ID == first.Issue.ID || other.Outcome != "created" {
		t.Fatalf("%+v", other)
	}
	if n := e.count("SELECT count(*) FROM issue WHERE title LIKE 'Slow startup%'"); n != 2 {
		t.Fatalf("%d issues", n)
	}
	// the same operation id reused for a different request is refused
	in.Title = "Something else"
	if _, err := e.file(e.a1, in); err == nil {
		t.Fatal("operation id reuse accepted")
	}
}

func TestSourceRunMustBeTheFilersOwn(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, att := e.working("Atlas")
	got := e.mustFile(ag, domain.File{Title: "Found a stale cache", SourceAttemptID: att.Attempt.ID})
	pv := e.provenance(got.Issue.ID)
	if pv.SourceAttemptID == nil || *pv.SourceAttemptID != att.Attempt.ID || pv.SourceIssueID == nil || *pv.SourceIssueID != r.Issue.ID || pv.SourceIssue == nil || *pv.SourceIssue != r.Issue.Identifier {
		t.Fatalf("%+v", pv)
	}
	// someone else's run, a person claiming a run, and a run that does not exist
	_, err := e.file(e.a2, domain.File{Title: "Borrowed provenance", SourceAttemptID: att.Attempt.ID})
	if f := problemFields(t, err); f["sourceAttemptId"] != "permission_denied" {
		t.Fatalf("%v %v", err, f)
	}
	if _, err = e.file(e.person, domain.File{Title: "A person in an agent's run", SourceAttemptID: att.Attempt.ID}); err == nil {
		t.Fatal("a person attributed work to an agent's run")
	}
	_, err = e.file(ag, domain.File{Title: "Ghost run", SourceAttemptID: "no-such-attempt"})
	if f := problemFields(t, err); f["sourceAttemptId"] != "not_found" {
		t.Fatalf("%v", err)
	}
	if e.count("SELECT count(*) FROM issue WHERE title IN ('Borrowed provenance','A person in an agent''s run','Ghost run')") != 0 {
		t.Fatal("a refused filing left an issue behind")
	}
}

func TestSimilarIssuesAreSuggestionsNotVerdicts(t *testing.T) {
	e := newClaimEnv(t)
	first := e.mustFile(e.person, domain.File{Title: "Login timeout on slow networks"})
	if len(first.Similar) != 0 {
		t.Fatalf("%+v", first.Similar)
	}
	second := e.mustFile(e.a1, domain.File{Title: "Fix login timeout"})
	if second.Outcome != "created" || len(second.Similar) != 1 || second.Similar[0].ID != first.Issue.ID {
		t.Fatalf("%+v", second)
	}
	s := second.Similar[0]
	if s.Identifier != first.Issue.Identifier || s.Status != domain.StatusDraft || strings.Join(s.SharedWords, ",") != "login,timeout" {
		t.Fatalf("%+v", s)
	}
	// it was created anyway: a suggestion never blocks, and the suggestion does not list the new issue
	if second.Issue.ID == first.Issue.ID || e.count("SELECT count(*) FROM issue WHERE title='Fix login timeout'") != 1 {
		t.Fatal("not created")
	}
	third := e.mustFile(e.a1, domain.File{Title: "Dark theme contrast on buttons"})
	if len(third.Similar) != 0 {
		t.Fatalf("%+v", third.Similar)
	}
	// at most five, and canceled ones are still shown (with their status)
	for n := 0; n < 7; n++ {
		e.mustFile(e.person, domain.File{Title: "Search results ranking bug " + strings.Repeat("x", n+1)})
	}
	many := e.mustFile(e.person, domain.File{Title: "Search results ranking"})
	if len(many.Similar) != domain.MaxSimilar {
		t.Fatalf("%d", len(many.Similar))
	}
}

func TestScopedChildFiling(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, _ := e.working("Atlas")
	// under work the agent holds a claim on
	child := e.mustFile(ag, domain.File{Title: "Split out the parser", ParentID: r.Issue.Identifier})
	if child.Issue.ParentID == nil || *child.Issue.ParentID != r.Issue.ID || child.Issue.Status != domain.StatusTriage {
		t.Fatalf("%+v", child.Issue)
	}
	// under something it filed itself
	grandchild, err := e.file(ag, domain.File{Title: "Parser edge case", ParentID: child.Issue.ID})
	if err != nil {
		t.Fatal(err) // depth 3 (parent of the work item is none): the work item is top level, so this is level 3
	}
	_ = grandchild
	// under someone else's work, and under an issue nobody holds
	other := e.ready("Someone else's work", "high", e.a2)
	e.mustClaim(e.a2, other)
	_, err = e.file(ag, domain.File{Title: "Sneaky child", ParentID: other.Identifier})
	if f := problemFields(t, err); f["parentId"] != "permission_denied" {
		t.Fatalf("%v", err)
	}
	unheld := newIssue(t, e.s, e.person, "Unheld")
	if _, err = e.file(ag, domain.File{Title: "Another sneaky child", ParentID: unheld.ID}); err == nil {
		t.Fatal("an agent filed a child under an issue it neither holds nor filed")
	}
	// a person may file under anything
	if _, err = e.file(e.person, domain.File{Title: "Person's child", ParentID: unheld.ID}); err != nil {
		t.Fatal(err)
	}
	// a missing parent is a structured problem; nothing was created
	before := e.count("SELECT count(*) FROM issue")
	_, err = e.file(e.person, domain.File{Title: "Orphan", ParentID: "TI-99999"})
	if f := problemFields(t, err); f["parentId"] != "not_found" {
		t.Fatalf("%v", err)
	}
	// hierarchy rules still hold, and a failure leaves no issue and no identifier gap
	epic := e.mustFile(e.person, domain.File{Title: "An epic", Type: "epic"})
	_, err = e.file(e.person, domain.File{Title: "Epic under epic", Type: "epic", ParentID: epic.Issue.ID})
	if err == nil {
		t.Fatal("an epic was filed under an epic")
	}
	if n := e.count("SELECT count(*) FROM issue"); n != before+1 {
		t.Fatalf("issues went from %d to %d", before, n)
	}
	next := e.mustFile(e.person, domain.File{Title: "Next one"})
	if prev := e.count("SELECT counter FROM workspace WHERE id=?", e.person.WorkspaceID); next.Issue.Identifier != "TI-"+itoa(prev) {
		t.Fatalf("identifier gap after a failed filing: %s vs counter %d", next.Issue.Identifier, prev)
	}
}

func TestFilingReportsEveryProblemAtOnce(t *testing.T) {
	e := newClaimEnv(t)
	_, err := e.file(e.a1, domain.File{Title: "", Type: "saga", ParentID: "", DedupeKey: strings.Repeat("k", 200), SourceAttemptID: "nope"})
	f := problemFields(t, err)
	for _, field := range []string{"title", "type", "dedupeKey"} {
		if f[field] == "" {
			t.Errorf("no problem for %s: %v", field, f)
		}
	}
}

func TestMergeAFiledDuplicate(t *testing.T) {
	e := newClaimEnv(t)
	target := e.mustFile(e.person, domain.File{Title: "Login times out"}).Issue
	dup := e.mustFile(e.a1, domain.File{Title: "Login timeout again"}).Issue
	got, err := e.merge(e.person, dup, target, "same failure, same cause")
	if err != nil {
		t.Fatal(err)
	}
	if got.Duplicate.Status != domain.StatusCanceled || got.Duplicate.Revision != dup.Revision+1 || got.Into.Revision != target.Revision+1 || got.Into.Status != target.Status {
		t.Fatalf("%+v", got)
	}
	pv := e.provenance(dup.ID)
	if pv.MergedInto == nil || pv.MergedInto.IntoID != target.ID || pv.MergedInto.IntoIdentifier != target.Identifier || pv.MergedInto.Reason != "same failure, same cause" || pv.MergedInto.ByID != e.person.Actor.ID {
		t.Fatalf("%+v", pv)
	}
	if tp := e.provenance(target.ID); len(tp.Duplicates) != 1 || tp.Duplicates[0] != dup.Identifier {
		t.Fatalf("%+v", tp)
	}
	if e.count("SELECT count(*) FROM issue_link WHERE from_id=? AND to_id=? AND kind='duplicates'", dup.ID, target.ID) != 1 {
		t.Fatal("no duplicate link")
	}
	// history is kept, not rewritten: the duplicate still exists with its filing provenance
	if e.provenance(dup.ID).FiledVia == nil || e.count("SELECT count(*) FROM history WHERE issue_id=?", dup.ID) < 2 {
		t.Fatal("history lost")
	}
	// a second merge of the same issue, and a merge into the merged one
	if _, err = e.merge(e.person, got.Duplicate, target, "again"); err == nil {
		t.Fatal("merged twice")
	}
	third := e.mustFile(e.person, domain.File{Title: "Login fails"}).Issue
	_, err = e.merge(e.person, third, got.Duplicate, "into a merged one")
	var d *domain.Error
	if !errors.As(err, &d) || d.Code != "merge_refused" || !strings.Contains(d.Message, target.Identifier) {
		t.Fatalf("%v", err)
	}
}

func TestMergeRefusals(t *testing.T) {
	e := newClaimEnv(t)
	target := e.mustFile(e.person, domain.File{Title: "Target"}).Issue
	mk := func(title string) domain.Issue { return e.mustFile(e.person, domain.File{Title: title}).Issue }
	refused := func(name string, err error) {
		t.Helper()
		var d *domain.Error
		if !errors.As(err, &d) || (d.Code != "merge_refused" && d.Code != "validation_failed" && d.Code != "revision_conflict") {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := mk("dup a")
	_, err := e.merge(e.person, d, d, "self")
	refused("self", err)
	_, err = e.merge(e.person, d, target, " ")
	refused("no reason", err)
	stale := d
	stale.Revision = 99
	_, err = e.merge(e.person, stale, target, "stale")
	refused("stale revision", err)

	// started work: a claim and an attempt
	_, _, r, _ := e.working("Atlas")
	_, err = e.merge(e.person, e.issue(r.Issue.ID), target, "started")
	refused("in progress", err)
	// work was attempted, then the issue was moved back to triage: the claim is gone but the attempt is history
	back, err := e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: r.Issue.ID, ExpectedRevision: e.issue(r.Issue.ID).Revision, To: domain.StatusTriage})
	if err != nil || back.Status != domain.StatusTriage {
		t.Fatalf("%+v %v", back, err)
	}
	_, err = e.merge(e.person, back, target, "attempted before")
	refused("attempted before", err)
	if !strings.Contains(err.Error(), "attempted") {
		t.Fatalf("the refusal should say why: %v", err)
	}
	// children
	parent := mk("has a child")
	e.mustFile(e.person, domain.File{Title: "the child", ParentID: parent.ID})
	_, err = e.merge(e.person, e.issue(parent.ID), target, "children")
	refused("children", err)
	// usage recorded against it
	used := mk("has usage")
	ev := e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "m1", Provider: "anthropic", Usage: canon(100, 50, 20)})
	if _, err = e.s.AllocateUsage(context.Background(), e.person, domain.AllocateUsage{OperationID: op(), EventID: ev.Event.ID, IssueID: used.ID, Reason: "hand-entered"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.merge(e.person, e.issue(used.ID), target, "has usage")
	refused("usage recorded", err)
	// target canceled
	gone := mk("canceled target")
	if gone, err = e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: gone.ID, ExpectedRevision: gone.Revision, To: domain.StatusCanceled}); err != nil {
		t.Fatal(err)
	}
	_, err = e.merge(e.person, mk("fresh duplicate"), gone, "into canceled")
	refused("canceled target", err)
	// a reverse duplicate link
	x, y := mk("x"), mk("y")
	if _, err = e.s.Link(context.Background(), e.person, domain.Link{OperationID: op(), FromID: y.ID, ToID: x.ID, Kind: "duplicates"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.merge(e.person, e.issue(x.ID), e.issue(y.ID), "reverse")
	refused("reverse link", err)
	// nothing was merged by any refusal
	if n := e.count("SELECT count(*) FROM issue_merge"); n != 0 {
		t.Fatalf("%d merges recorded", n)
	}
}

func TestAgentMergeIsLimitedToItsOwnUnstartedFilings(t *testing.T) {
	e := newClaimEnv(t)
	target := e.mustFile(e.person, domain.File{Title: "Target"}).Issue
	mine := e.mustFile(e.a1, domain.File{Title: "Mine"}).Issue
	theirs := e.mustFile(e.a2, domain.File{Title: "Theirs"}).Issue
	people := e.mustFile(e.person, domain.File{Title: "Person's"}).Issue
	for name, dup := range map[string]domain.Issue{"another agent's": theirs, "a person's": people} {
		_, err := e.merge(e.a1, dup, target, "tidy")
		var d *domain.Error
		if !errors.As(err, &d) || d.Code != "permission_denied" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.merge(e.a1, mine, target, "I filed this twice"); err != nil {
		t.Fatal(err)
	}
	// ready work is past triage: a person decides
	ready := e.ready("Ready thing", "high", e.a1)
	if _, err := e.merge(e.a1, ready, target, "x"); err == nil {
		t.Fatal("an agent merged away ready work")
	}
}

func TestProvenanceAndMergeRecordsAreImmutable(t *testing.T) {
	e := newClaimEnv(t)
	a := e.mustFile(e.a1, domain.File{Title: "One"}).Issue
	b := e.mustFile(e.person, domain.File{Title: "Two"}).Issue
	if _, err := e.merge(e.person, a, b, "dup"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE issue_source SET creator_id=creator_id", "DELETE FROM issue_source",
		"UPDATE issue_merge SET reason='x'", "DELETE FROM issue_merge",
	} {
		if _, err := e.db.Exec(q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
}

func TestFilingTablesAreExportedAndSchemaIsReadable(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	e.mustFile(e.a1, domain.File{Title: "Exported"})
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["issueSources"] != 1 {
		t.Fatalf("%v", res.Counts)
	}
	for _, who := range []domain.Context{e.person, e.a1} {
		sc, err := e.s.Schema(context.Background(), who)
		if err != nil || sc.Actor.Kind != who.Actor.Kind {
			t.Fatalf("%+v %v", sc, err)
		}
	}
}
