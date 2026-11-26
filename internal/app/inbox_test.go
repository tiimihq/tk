package app

import (
	"context"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

var bg = context.Background()

func (e *claimEnv) inbox(who domain.Context, q domain.InboxQuery) domain.InboxPage {
	e.t.Helper()
	p, err := e.s.InboxList(bg, who, q)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *claimEnv) kinds(who domain.Context) []string {
	var out []string
	for _, it := range e.inbox(who, domain.InboxQuery{State: "all", Limit: 100}).Items {
		out = append(out, it.Kind)
	}
	return out
}

func has(list []string, kind string) int {
	n := 0
	for _, k := range list {
		if k == kind {
			n++
		}
	}
	return n
}

// anotherPerson adds a second active person to the workspace.
func (e *claimEnv) anotherPerson(name string) domain.Context {
	e.t.Helper()
	id := newID()
	if _, err := e.db.Exec("INSERT INTO actor(id,workspace_id,kind,display_name) VALUES(?,?,'human',?)", id, e.person.WorkspaceID, name); err != nil {
		e.t.Fatal(err)
	}
	return domain.Context{WorkspaceID: e.person.WorkspaceID, Actor: domain.Actor{ID: id, Kind: "human"}}
}

func TestSubmittedWorkReachesAPersonOnceAndNeverTheSubmitter(t *testing.T) {
	e := newClaimEnv(t)
	ag, sub, r, _ := e.submitted("Atlas", "high")
	p := e.inbox(e.person, domain.InboxQuery{})
	var item domain.InboxItem
	for _, it := range p.Items {
		if it.Kind == "review_requested" {
			item = it
		}
	}
	if item.ID == "" || item.IssueID != r.Issue.ID || item.IssueKey != r.Issue.Identifier || item.SubjectKind != "submission" || item.SubjectID != sub.Submission.ID || item.Read || item.Done {
		t.Fatalf("%+v", item)
	}
	if !strings.Contains(item.Summary, r.Issue.Identifier) || !strings.Contains(item.Summary, "Atlas") || item.ByID != ag.Actor.ID {
		t.Fatalf("summary %q", item.Summary)
	}
	if item.Detail["submissionId"] != sub.Submission.ID || item.Detail["evidence"] != float64(1) {
		t.Fatalf("%v", item.Detail)
	}
	if p.Unread < 1 || p.Open < 1 {
		t.Fatalf("%+v", p)
	}
	if has(e.kinds(ag), "review_requested") != 0 {
		t.Fatal("the submitter was told about their own submission")
	}
	// Retrying the same change (a lost response) must not notify again.
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='review_requested'"); n != 1 {
		t.Fatalf("%d notices", n)
	}
	tx, _ := e.db.Begin()
	n, err := e.s.raise(bg, tx, e.person.WorkspaceID, notice{kind: "review_requested", recipients: []string{e.person.Actor.ID}, subjectKind: "submission", subjectID: sub.Submission.ID, dedupe: sub.Submission.ID, summary: "again"})
	tx.Rollback()
	if err != nil || n != 0 {
		t.Fatalf("a repeat notice was written: %d %v", n, err)
	}
}

func TestDecisionsAndAnswersReachTheAgentNotThePerson(t *testing.T) {
	e := newClaimEnv(t)
	ag, sub, _, _ := e.submitted("Atlas", "high")
	if _, err := e.s.ReturnWork(bg, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "Add a test for the timeout"}); err != nil {
		t.Fatal(err)
	}
	got := e.inbox(ag, domain.InboxQuery{Kind: "work_returned"})
	if len(got.Items) != 1 || got.Items[0].Detail["reason"] != "Add a test for the timeout" || !strings.Contains(got.Items[0].Summary, "returned") {
		t.Fatalf("%+v", got.Items)
	}
	if has(e.kinds(e.person), "work_returned") != 0 {
		t.Fatal("the person who returned the work was told")
	}

	ag2, sub2, _, _ := e.submitted("Birch", "high")
	if _, err := e.accept(sub2, "Looks right"); err != nil {
		t.Fatal(err)
	}
	if k := e.kinds(ag2); has(k, "work_accepted") != 1 {
		t.Fatalf("%v", k)
	}
	if acc := e.inbox(ag2, domain.InboxQuery{Kind: "work_accepted"}).Items[0]; acc.Detail["note"] != "Looks right" || acc.Detail["reason"] != nil {
		t.Fatalf("%v", acc.Detail)
	}
	if _, err := e.s.ReopenWork(bg, e.person, domain.ReopenWork{OperationID: op(), IssueID: sub2.Issue.ID, Reason: "Regressed in staging"}); err != nil {
		t.Fatal(err)
	}
	if k := e.kinds(ag2); has(k, "work_reopened") != 1 {
		t.Fatalf("%v", k)
	}
	// Notices to one agent never reach another.
	if has(e.kinds(ag), "work_accepted")+has(e.kinds(ag), "work_reopened") != 0 {
		t.Fatal("another agent's decision leaked")
	}
}

func TestAQuestionReachesAPersonAndTheAnswerReachesTheAsker(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	q, err := e.record(ag, d.Attempt.ID, "question", "Should the timeout be configurable?")
	if err != nil {
		t.Fatal(err)
	}
	got := e.inbox(e.person, domain.InboxQuery{Kind: "input_requested"})
	if len(got.Items) != 1 || got.Items[0].Detail["question"] != "Should the timeout be configurable?" || got.Items[0].IssueID != r.Issue.ID {
		t.Fatalf("%+v", got.Items)
	}
	// The same observation arriving again (same dedupe key) is one question and one notice.
	if _, err = e.s.RecordEvent(bg, ag, domain.RecordEvent{OperationID: op(), AttemptID: d.Attempt.ID, Kind: "question", Text: "Second?", DedupeKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.RecordEvent(bg, ag, domain.RecordEvent{OperationID: op(), AttemptID: d.Attempt.ID, Kind: "question", Text: "Second?", DedupeKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='input_requested'"); n != 2 {
		t.Fatalf("%d question notices", n)
	}
	// A progress note is not a question.
	if _, err = e.record(ag, d.Attempt.ID, "progress", "working"); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='input_requested'"); n != 2 {
		t.Fatalf("%d", n)
	}
	if _, err = e.s.AnswerQuestion(bg, e.person, domain.AnswerQuestion{OperationID: op(), AttemptID: d.Attempt.ID, QuestionID: q.ID, Text: "Yes, default 30s"}); err != nil {
		t.Fatal(err)
	}
	ans := e.inbox(ag, domain.InboxQuery{Kind: "input_answered"})
	if len(ans.Items) != 1 || ans.Items[0].Detail["answer"] != "Yes, default 30s" {
		t.Fatalf("%+v", ans.Items)
	}
	if has(e.kinds(e.person), "input_answered") != 0 {
		t.Fatal("the answerer was told")
	}
}

func TestAssignmentNotifiesTheNewAssigneeOnlyWhenItChanges(t *testing.T) {
	e := newClaimEnv(t)
	tm, ag := e.newAgent("Atlas", domain.ProfileInput{})
	_ = tm
	other := e.anotherPerson("Robin")
	i := newIssue(t, e.s, e.person, "Fix the thing")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.ExecutorID = sptr(ag.Actor.ID)
		u.OwnerID = sptr(other.Actor.ID)
		u.ReviewerID = sptr(e.person.Actor.ID)
	})
	if k := e.kinds(ag); has(k, "assigned") != 1 {
		t.Fatalf("agent: %v", k)
	}
	robin := e.inbox(other, domain.InboxQuery{Kind: "assigned"})
	if len(robin.Items) != 1 || robin.Items[0].Detail["role"] != "owner" || !strings.Contains(robin.Items[0].Summary, "owner of "+i.Identifier) {
		t.Fatalf("%+v", robin.Items)
	}
	if k := e.kinds(e.person); has(k, "assigned") != 0 {
		t.Fatalf("assigning yourself notified you: %v", k)
	}
	// An edit that leaves the assignees alone says nothing.
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.Title = sptr("Fix the other thing") })
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='assigned'"); n != 2 {
		t.Fatalf("%d assigned notices", n)
	}
	// Moving the executor to someone new tells them; the previous one is not told anything.
	_, ag2 := e.newAgent("Birch", domain.ProfileInput{})
	mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.ExecutorID = sptr(ag2.Actor.ID) })
	if has(e.kinds(ag2), "assigned") != 1 || has(e.kinds(ag), "assigned") != 1 {
		t.Fatal("reassignment notices wrong")
	}
}

func TestAnAgentsNewWorkInTriageReachesPeopleButAPersonsDoesNot(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	other := e.anotherPerson("Robin")
	f := e.mustFile(ag, domain.File{OperationID: op(), Title: "Flaky checkout test"})
	for _, who := range []domain.Context{e.person, other} {
		got := e.inbox(who, domain.InboxQuery{Kind: "triage_filed"})
		if len(got.Items) != 1 || got.Items[0].IssueID != f.Issue.ID || !strings.Contains(got.Items[0].Summary, "into triage") {
			t.Fatalf("%+v", got.Items)
		}
	}
	if has(e.kinds(ag), "triage_filed") != 0 {
		t.Fatal("the filer was told")
	}
	// issues.create by an agent also lands in triage and is announced; a person's create is not.
	if _, err := e.s.Create(bg, ag, domain.Create{OperationID: op(), Title: "Second finding"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Create(bg, e.person, domain.Create{OperationID: op(), Title: "My own draft"}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []domain.Context{e.person, other} {
		if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='triage_filed' AND recipient_id=?", who.Actor.ID); n != 2 {
			t.Fatalf("%d notices for %s: a person's own draft must not be announced", n, who.Actor.Kind)
		}
	}
	// A repeated filing with the same dedupe key is one issue and one notice.
	e.mustFile(ag, domain.File{OperationID: op(), Title: "Third", DedupeKey: "same"})
	e.mustFile(ag, domain.File{OperationID: op(), Title: "Third", DedupeKey: "same"})
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='triage_filed' AND recipient_id=?", e.person.Actor.ID); n != 3 {
		t.Fatalf("%d", n)
	}
}

func TestABudgetWarningReachesPeopleOncePerAlert(t *testing.T) {
	e := newClaimEnv(t)
	_, ag, r, d := e.working("Atlas")
	e.bind(ag, d.Attempt.ID, "claude-code", "s1", "")
	e.budget(domain.SetBudget{Scope: "issue", ScopeID: r.Issue.ID, Metric: "tokens", Window: "lifetime", Limit: "1000"})
	e.mustReport(ag, domain.RecordUsage{SourceEventID: "u1", Harness: "claude-code", SessionExternalID: "s1", OccurredAt: e.at(0), Shape: "canonical", Usage: map[string]any{"output": 950}})
	e.evaluate()
	e.evaluate()
	got := e.inbox(e.person, domain.InboxQuery{Kind: "budget_alert"})
	if len(got.Items) != 1 || !strings.Contains(got.Items[0].Summary, "approaching") || got.Items[0].SubjectKind != "budget_alert" {
		t.Fatalf("%+v", got.Items)
	}
	if has(e.kinds(ag), "budget_alert") != 0 {
		t.Fatal("an agent was shown a budget alert")
	}
	e.mustReport(ag, domain.RecordUsage{SourceEventID: "u2", Harness: "claude-code", SessionExternalID: "s1", OccurredAt: e.at(1), Shape: "canonical", Usage: map[string]any{"output": 500}})
	e.evaluate()
	got = e.inbox(e.person, domain.InboxQuery{Kind: "budget_alert"})
	if len(got.Items) != 2 || !strings.Contains(got.Items[0].Summary, "over its limit") {
		t.Fatalf("%+v", got.Items)
	}
}

func TestWhoHearsAboutSubmittedWorkFollowsTheIssuesPeople(t *testing.T) {
	e := newClaimEnv(t)
	robin := e.anotherPerson("Robin")
	// A reviewer, when one is set, is the one told.
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	i := e.ready("work", "high", ag)
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.ReviewerID = sptr(robin.Actor.ID) })
	r := e.mustClaim(ag, i)
	d := e.startFor(ag, r)
	if _, err := e.s.FinishAttempt(bg, ag, domain.FinishAttempt{OperationID: op(), AttemptID: d.Attempt.ID, Outcome: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.submitWith(ag, d.Attempt.ID); err != nil {
		t.Fatal(err)
	}
	if has(e.kinds(robin), "review_requested") != 1 || has(e.kinds(e.person), "review_requested") != 0 {
		t.Fatalf("robin %v person %v", e.kinds(robin), e.kinds(e.person))
	}
	// With no reviewer or owner and an agent as creator, every active person hears. Here the person created
	// the issue, so they are the audience unless they are also the one acting.
	e2 := newClaimEnv(t)
	robin2 := e2.anotherPerson("Robin")
	_, _, _, _ = e2.submitted("Birch", "high")
	if has(e2.kinds(e2.person), "review_requested") != 1 {
		t.Fatal("the owner was not told")
	}
	if has(e2.kinds(robin2), "review_requested") != 0 {
		t.Fatal("an unrelated person was told when the owner could be")
	}
	// An inactive reviewer is skipped.
	if _, err := e2.db.Exec("UPDATE actor SET active=0 WHERE id=?", robin2.Actor.ID); err != nil {
		t.Fatal(err)
	}
	people, err := func() ([]string, error) {
		tx, _ := e2.db.Begin()
		defer tx.Rollback()
		rid := robin2.Actor.ID
		return e2.s.personAudience(bg, tx, e2.person.WorkspaceID, "nobody", &rid)
	}()
	if err != nil || len(people) != 1 || people[0] != e2.person.Actor.ID {
		t.Fatalf("%v %v", people, err)
	}
}

func TestAPersonCanTurnAKindOffForThemselvesOnly(t *testing.T) {
	e := newClaimEnv(t)
	robin := e.anotherPerson("Robin")
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	prefs, err := e.s.InboxPreferences(bg, e.person)
	if err != nil || len(prefs) != len(domain.InboxKinds) {
		t.Fatalf("%v %v", prefs, err)
	}
	for _, p := range prefs {
		if !p.Enabled || p.Label == "" || p.Description == "" {
			t.Fatalf("%+v", p)
		}
	}
	if _, err = e.s.SetInboxPreference(bg, e.person, domain.SetInboxPreference{Kind: "triage_filed", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	e.mustFile(ag, domain.File{OperationID: op(), Title: "Quiet finding"})
	if has(e.kinds(e.person), "triage_filed") != 0 || has(e.kinds(robin), "triage_filed") != 1 {
		t.Fatal("the preference leaked or was ignored")
	}
	// The change itself is unaffected: the issue is in triage regardless.
	// Turning it back on resumes notices for new events only.
	if _, err = e.s.SetInboxPreference(bg, e.person, domain.SetInboxPreference{Kind: "triage_filed", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	e.mustFile(ag, domain.File{OperationID: op(), Title: "Loud finding"})
	if has(e.kinds(e.person), "triage_filed") != 1 {
		t.Fatal("did not resume")
	}
	if p, _ := e.s.InboxPreferences(bg, robin); !p[0].Enabled {
		t.Fatal("another person's preferences changed")
	}
	if _, err = e.s.SetInboxPreference(bg, e.person, domain.SetInboxPreference{Kind: "nope", Enabled: false}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	// Agents have no preferences.
	if _, err = e.s.SetInboxPreference(bg, ag, domain.SetInboxPreference{Kind: "assigned", Enabled: false}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if n := e.count("SELECT count(*) FROM inbox_preference WHERE actor_id=?", ag.Actor.ID); n != 0 {
		t.Fatalf("a preference was stored for an agent (%d)", n)
	}
	if _, err = e.s.InboxPreferences(bg, ag); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
}

func TestKindsNotMeantForAnActorAreNeverWrittenForThem(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	var sys string
	e.db.QueryRow("SELECT id FROM actor WHERE kind='system'").Scan(&sys)
	tx, _ := e.db.Begin()
	defer tx.Rollback()
	n, err := e.s.raise(bg, tx, e.person.WorkspaceID, notice{kind: "review_requested", recipients: []string{ag.Actor.ID}, subjectKind: "issue", subjectID: "x", dedupe: "x", summary: "s"})
	if err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	// The system actor and a deactivated person are never recipients.
	n, _ = e.s.raise(bg, tx, e.person.WorkspaceID, notice{kind: "budget_alert", recipients: []string{sys, "missing-actor", ""}, subjectKind: "budget_alert", subjectID: "1", dedupe: "1", summary: "s"})
	if n != 0 {
		t.Fatalf("%d", n)
	}
	if _, err = e.s.raise(bg, tx, e.person.WorkspaceID, notice{kind: "bogus"}); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
}

func TestListFiltersPagesAndCounts(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	for n := 0; n < 5; n++ {
		e.mustFile(ag, domain.File{OperationID: op(), Title: "Finding number " + string(rune('A'+n)) + "x"})
	}
	all := e.inbox(e.person, domain.InboxQuery{})
	if len(all.Items) != 5 || all.Open != 5 || all.Unread != 5 || all.HasMore || all.Next != 0 {
		t.Fatalf("%+v", all)
	}
	if all.Items[0].Cursor <= all.Items[4].Cursor {
		t.Fatal("not newest first")
	}
	p1 := e.inbox(e.person, domain.InboxQuery{Limit: 2})
	if len(p1.Items) != 2 || !p1.HasMore || p1.Next != p1.Items[1].Cursor {
		t.Fatalf("%+v", p1)
	}
	p2 := e.inbox(e.person, domain.InboxQuery{Limit: 2, Before: p1.Next})
	p3 := e.inbox(e.person, domain.InboxQuery{Limit: 2, Before: p2.Next})
	if len(p2.Items) != 2 || !p2.HasMore || len(p3.Items) != 1 || p3.HasMore || p3.Next != 0 {
		t.Fatalf("%+v %+v", p2, p3)
	}
	seen := map[string]bool{}
	for _, pg := range []domain.InboxPage{p1, p2, p3} {
		for _, it := range pg.Items {
			if seen[it.ID] {
				t.Fatal("an item appeared on two pages")
			}
			seen[it.ID] = true
		}
	}
	// Mark one read and one handled, and the states separate them.
	ids := []string{all.Items[0].ID, all.Items[1].ID}
	if r, err := e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: ids[:1]}); err != nil || r.Changed != 1 || r.Unread != 4 || r.Open != 5 {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := e.s.InboxMarkDone(bg, e.person, domain.InboxMark{IDs: ids[1:]}); err != nil || r.Changed != 1 || r.Unread != 3 || r.Open != 4 {
		t.Fatalf("%+v %v", r, err)
	}
	if n := len(e.inbox(e.person, domain.InboxQuery{State: "open"}).Items); n != 4 {
		t.Fatalf("open %d", n)
	}
	if n := len(e.inbox(e.person, domain.InboxQuery{State: "unread"}).Items); n != 3 {
		t.Fatalf("unread %d", n)
	}
	done := e.inbox(e.person, domain.InboxQuery{State: "done"})
	if len(done.Items) != 1 || !done.Items[0].Done || done.Items[0].DoneAt == "" {
		t.Fatalf("%+v", done.Items)
	}
	if n := len(e.inbox(e.person, domain.InboxQuery{State: "all"}).Items); n != 5 {
		t.Fatalf("all %d", n)
	}
	c, err := e.s.InboxCount(bg, e.person)
	if err != nil || c.Open != 4 || c.Unread != 3 {
		t.Fatalf("%+v %v", c, err)
	}
	if n := len(e.inbox(e.person, domain.InboxQuery{Kind: "review_requested"}).Items); n != 0 {
		t.Fatalf("kind filter %d", n)
	}
}

func TestMarkingIsIdempotentReversibleAndOnlyOnYourOwn(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	other := e.anotherPerson("Robin")
	e.mustFile(ag, domain.File{OperationID: op(), Title: "One finding"})
	mine := e.inbox(e.person, domain.InboxQuery{}).Items[0]
	theirs := e.inbox(other, domain.InboxQuery{}).Items[0]
	r, err := e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: []string{mine.ID, theirs.ID, "no-such-id"}})
	if err != nil || r.Changed != 1 {
		t.Fatalf("someone else's notice changed: %+v %v", r, err)
	}
	if e.inbox(other, domain.InboxQuery{}).Items[0].Read {
		t.Fatal("another person's notice was marked")
	}
	first := e.inbox(e.person, domain.InboxQuery{}).Items[0].ReadAt
	r, _ = e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: []string{mine.ID}})
	if r.Changed != 0 {
		t.Fatalf("marking twice changed something: %+v", r)
	}
	e.clock.advance(60_000_000_000)
	e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: []string{mine.ID}})
	if e.inbox(e.person, domain.InboxQuery{}).Items[0].ReadAt != first {
		t.Fatal("the first time it was read was overwritten")
	}
	f := false
	if r, _ = e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: []string{mine.ID}, Value: &f}); r.Changed != 1 || r.Unread != 1 {
		t.Fatalf("%+v", r)
	}
	e.s.InboxMarkDone(bg, e.person, domain.InboxMark{All: true})
	if c, _ := e.s.InboxCount(bg, e.person); c.Open != 0 {
		t.Fatalf("%+v", c)
	}
	if r, _ = e.s.InboxMarkDone(bg, e.person, domain.InboxMark{IDs: []string{mine.ID}, Value: &f}); r.Changed != 1 || r.Open != 1 {
		t.Fatalf("%+v", r)
	}
	// "all" can be narrowed by kind.
	if r, _ = e.s.InboxMarkRead(bg, e.person, domain.InboxMark{All: true, Kind: "budget_alert"}); r.Changed != 0 {
		t.Fatalf("%+v", r)
	}
	// Nothing about the work was touched by handling a notice.
	if e.count("SELECT count(*) FROM issue WHERE status='triage'") != 1 {
		t.Fatal("marking a notice changed an issue")
	}
}

func TestInboxRequestsAreValidated(t *testing.T) {
	e := newClaimEnv(t)
	for _, q := range []domain.InboxQuery{{State: "nope"}, {Kind: "nope"}, {Limit: 101}, {Limit: -1}, {Before: -5}} {
		if _, err := e.s.InboxList(bg, e.person, q); codeOf(t, err) != "validation_failed" {
			t.Errorf("%+v: %v", q, err)
		}
	}
	long := strings.Repeat("a", 65)
	many := make([]string, 101)
	for i := range many {
		many[i] = "x"
	}
	for _, m := range []domain.InboxMark{{}, {All: true, IDs: []string{"a"}}, {IDs: many}, {IDs: []string{""}}, {IDs: []string{long}}, {IDs: []string{"a"}, Kind: "assigned"}, {All: true, Kind: "nope"}} {
		if _, err := e.s.InboxMarkRead(bg, e.person, m); codeOf(t, err) != "validation_failed" {
			t.Errorf("%+v: %v", m, err)
		}
	}
	// 100 ids is the limit and is accepted.
	if _, err := e.s.InboxMarkRead(bg, e.person, domain.InboxMark{IDs: many[:100]}); err != nil {
		t.Errorf("%v", err)
	}
}

func TestNoticesAreNeverEditedOrDeleted(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	e.mustFile(ag, domain.File{OperationID: op(), Title: "A finding"})
	for _, q := range []string{
		"UPDATE inbox_item SET summary='rewritten'", "UPDATE inbox_item SET recipient_id=(SELECT id FROM actor WHERE kind='agent')",
		"UPDATE inbox_item SET kind='budget_alert'", `UPDATE inbox_item SET detail='{"x":1}'`, "UPDATE inbox_item SET created_ms=1", "UPDATE inbox_item SET dedupe_key='x'",
		"UPDATE inbox_item SET issue_id=NULL", "DELETE FROM inbox_item",
	} {
		if _, err := e.db.Exec(q); err == nil {
			t.Errorf("%s succeeded", q)
		}
	}
	if _, err := e.db.Exec("UPDATE inbox_item SET read_ms=5, done_ms=6"); err != nil {
		t.Fatalf("read and done marks must remain changeable: %v", err)
	}
}

func TestAnAgentSeesOnlyItsOwnInbox(t *testing.T) {
	e := newClaimEnv(t)
	ag, sub, _, _ := e.submitted("Atlas", "high")
	_, ag2 := e.newAgent("Birch", domain.ProfileInput{})
	e.s.ReturnWork(bg, e.person, domain.ReturnWork{OperationID: op(), SubmissionID: sub.Submission.ID, Reason: "again"})
	if len(e.inbox(ag, domain.InboxQuery{Kind: "work_returned"}).Items) != 1 || len(e.inbox(ag2, domain.InboxQuery{State: "all"}).Items) != 0 {
		t.Fatal("inboxes are not separate")
	}
	if r, _ := e.s.InboxMarkDone(bg, ag2, domain.InboxMark{All: true}); r.Changed != 0 {
		t.Fatal("an agent marked another's notices")
	}
	if len(e.inbox(ag, domain.InboxQuery{State: "open"}).Items) == 0 {
		t.Fatal("the owner's notices were affected")
	}
}

func TestRolledBackChangesLeaveNoNotice(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	// A filing refused for a problem raises nothing.
	if _, err := e.file(ag, domain.File{OperationID: op(), Title: ""}); err == nil {
		t.Fatal("expected a refusal")
	}
	if n := e.count("SELECT count(*) FROM inbox_item WHERE kind='triage_filed'"); n != 0 {
		t.Fatalf("%d notices for a refused change", n)
	}
}

func TestAudienceNeverIncludesTheActorOrInactivePeople(t *testing.T) {
	e := newClaimEnv(t)
	robin := e.anotherPerson("Robin")
	pick := func(exclude string, roles ...*string) []string {
		tx, _ := e.db.Begin()
		defer tx.Rollback()
		out, err := e.s.personAudience(bg, tx, e.person.WorkspaceID, exclude, roles...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	me, rid := e.person.Actor.ID, robin.Actor.ID
	// The first role is skipped when it is the actor; the next is used.
	if got := pick(me, &me, &rid); len(got) != 1 || got[0] != rid {
		t.Fatalf("%v", got)
	}
	// With no usable role, everyone but the actor hears: never the actor.
	if got := pick(me); len(got) != 1 || got[0] != rid {
		t.Fatalf("%v", got)
	}
	if got := pick(rid); len(got) != 1 || got[0] != me {
		t.Fatalf("%v", got)
	}
	if got := pick("nobody"); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// A deactivated person is neither a role holder nor part of everyone.
	if _, err := e.db.Exec("UPDATE actor SET active=0 WHERE id=?", rid); err != nil {
		t.Fatal(err)
	}
	if got := pick(me, &rid); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if got := pick("nobody", &rid); len(got) != 1 || got[0] != me {
		t.Fatalf("%v", got)
	}
	// And a notice addressed to them directly is not written.
	tx, _ := e.db.Begin()
	defer tx.Rollback()
	n, err := e.s.raise(bg, tx, e.person.WorkspaceID, notice{kind: "assigned", recipients: []string{rid}, subjectKind: "issue", subjectID: "x", dedupe: "x", summary: "s"})
	if err != nil || n != 0 {
		t.Fatalf("a deactivated person was notified: %d %v", n, err)
	}
}

func TestExactlyOnePageIsNotFollowedByAnotherOne(t *testing.T) {
	e := newClaimEnv(t)
	_, ag := e.newAgent("Atlas", domain.ProfileInput{})
	for n := 0; n < 3; n++ {
		e.mustFile(ag, domain.File{OperationID: op(), Title: "Distinct finding " + string(rune('A'+n)) + "q"})
	}
	if p := e.inbox(e.person, domain.InboxQuery{Limit: 3}); len(p.Items) != 3 || p.HasMore || p.Next != 0 {
		t.Fatalf("%+v", p)
	}
	if p := e.inbox(e.person, domain.InboxQuery{Limit: 2}); len(p.Items) != 2 || !p.HasMore {
		t.Fatalf("%+v", p)
	}
}
