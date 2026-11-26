package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

var opCounter atomic.Int64

func op() string { return fmt.Sprintf("op-%08d", opCounter.Add(1)) }

func sptr(s string) *string { return &s }
func iptr(i int) *int       { return &i }

func addActor(t *testing.T, db *sql.DB, workspace, id, kind string) domain.Context {
	t.Helper()
	if _, err := db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES(?,?,?)", id, workspace, kind); err != nil {
		t.Fatal(err)
	}
	return domain.Context{WorkspaceID: workspace, Actor: domain.Actor{ID: id, Kind: kind}}
}

func newIssue(t *testing.T, s *Service, c domain.Context, title string) domain.Issue {
	t.Helper()
	i, err := s.Create(context.Background(), c, domain.Create{OperationID: op(), Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func patch(t *testing.T, s *Service, c domain.Context, i domain.Issue, f func(*domain.Update)) (domain.Issue, error) {
	t.Helper()
	u := domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision}
	f(&u)
	return s.Update(context.Background(), c, u)
}

func mustPatch(t *testing.T, s *Service, c domain.Context, i domain.Issue, f func(*domain.Update)) domain.Issue {
	t.Helper()
	out, err := patch(t, s, c, i, f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func details(t *testing.T, err error) domain.Readiness {
	t.Helper()
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "readiness_failed" {
		t.Fatalf("want readiness_failed, got %v", err)
	}
	r, ok := de.Details.(domain.Readiness)
	if !ok {
		t.Fatalf("details not structured: %T", de.Details)
	}
	return r
}

func missing(r domain.Readiness) string {
	var out []string
	for _, m := range r.Missing {
		out = append(out, m.Field)
	}
	return strings.Join(out, ",")
}

func TestCreateDefaultsAndValidation(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	a := newIssue(t, s, c, "first")
	b := newIssue(t, s, c, "second")
	if a.Type != "task" || a.Priority != "unprioritized" || a.WorkKind != "other" || a.Status != "draft" || a.Acceptance == nil || len(a.Acceptance) != 0 {
		t.Fatalf("%+v", a)
	}
	if a.Rank != 1024 || b.Rank != 2048 {
		t.Fatalf("new issues go to the bottom of their group with gaps: %d %d", a.Rank, b.Rank)
	}
	got, err := s.Create(ctx, c, domain.Create{OperationID: op(), Title: "urgent bug", Type: "bug", Priority: "urgent"})
	if err != nil || got.Type != "bug" || got.Priority != "urgent" || got.Rank != 1024 {
		t.Fatalf("each priority group ranks on its own: %+v %v", got, err)
	}
	_, err = s.Create(ctx, c, domain.Create{OperationID: op(), Title: "x", Type: "subtask"})
	code(t, err, "validation_failed")
	_, err = s.Create(ctx, c, domain.Create{OperationID: op(), Title: "x", Priority: "none"})
	code(t, err, "validation_failed")
	// Draft capture needs nothing but a title: no estimate, owner, priority or type.
	if a.StoryPoints != nil || a.OwnerID != nil || a.ExecutorID != nil {
		t.Fatal("capture must not require or invent assignments")
	}
}

func TestRolesAreIndependentAndTyped(t *testing.T) {
	s, c, db := setup(t)
	agent := addActor(t, db, c.WorkspaceID, "agent-1", "agent")
	i := newIssue(t, s, c, "roles")

	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr(agent.Actor.ID) })
	if i.ExecutorID == nil || *i.ExecutorID != "agent-1" || i.OwnerID != nil || i.ReviewerID != nil || i.CreatorID != c.Actor.ID {
		t.Fatalf("%+v", i)
	}
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.OwnerID = sptr(c.Actor.ID); u.ReviewerID = sptr(c.Actor.ID) })
	if *i.ExecutorID != "agent-1" || *i.OwnerID != c.Actor.ID || *i.ReviewerID != c.Actor.ID {
		t.Fatalf("setting one role changed another: %+v", i)
	}
	// An agent can execute, but accountability and review stay with people.
	_, err := patch(t, s, c, i, func(u *domain.Update) { u.OwnerID = sptr("agent-1") })
	code(t, err, "validation_failed")
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.ReviewerID = sptr("agent-1") })
	code(t, err, "validation_failed")
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr("ghost") })
	code(t, err, "validation_failed")
	// An actor from another workspace is invisible.
	if _, err = db.Exec("INSERT INTO workspace(id) VALUES('other')"); err != nil {
		t.Fatal(err)
	}
	addActor(t, db, "other", "outsider", "human")
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.OwnerID = sptr("outsider") })
	code(t, err, "validation_failed")
	// "" clears; the creator is never editable.
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr(""); u.ReviewerID = sptr("") })
	if i.ExecutorID != nil || i.ReviewerID != nil || i.OwnerID == nil {
		t.Fatalf("%+v", i)
	}
	if _, err = s.Update(context.Background(), c, domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision}); err == nil {
		t.Fatal("an empty patch was accepted")
	}
}

func TestEstimateAndBriefBounds(t *testing.T) {
	s, c, _ := setup(t)
	i := newIssue(t, s, c, "bounds")
	for name, f := range map[string]func(*domain.Update){
		"points too high": func(u *domain.Update) { u.StoryPoints = iptr(101) },
		"points negative": func(u *domain.Update) { u.StoryPoints = iptr(-2) },
		"blank criterion": func(u *domain.Update) { u.Acceptance = &[]string{"ok", "   "} },
		"long criterion":  func(u *domain.Update) { u.Acceptance = &[]string{strings.Repeat("x", 501)} },
		"too many criteria": func(u *domain.Update) {
			l := make([]string, 51)
			for n := range l {
				l[n] = "c"
			}
			u.Acceptance = &l
		},
		"unsupported policy": func(u *domain.Update) { u.ExecutionPolicy = sptr("auto-merge") },
		"bad work kind":      func(u *domain.Update) { u.WorkKind = sptr("magic") },
		"oversized context":  func(u *domain.Update) { u.Context = sptr(strings.Repeat("c", domain.MaxTextField+1)) },
		"unknown type":       func(u *domain.Update) { u.Type = sptr("subtask") },
		"unknown priority":   func(u *domain.Update) { u.Priority = sptr("none") },
	} {
		if _, err := patch(t, s, c, i, f); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.StoryPoints = iptr(5); u.Acceptance = &[]string{"  works offline  "} })
	if i.StoryPoints == nil || *i.StoryPoints != 5 || len(i.Acceptance) != 1 || i.Acceptance[0] != "works offline" {
		t.Fatalf("%+v", i)
	}
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.StoryPoints = iptr(0) })
	if i.StoryPoints != nil {
		t.Fatal("0 must clear the estimate")
	}
	// Estimation is never demanded at capture or edit time, only at Ready.
	if i.Status != "draft" {
		t.Fatal(i.Status)
	}
}

func TestHierarchyRules(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	epic := newIssue(t, s, c, "epic")
	epic = mustPatch(t, s, c, epic, func(u *domain.Update) { u.Type = sptr("epic") })
	story := newIssue(t, s, c, "story")
	story = mustPatch(t, s, c, story, func(u *domain.Update) { u.Type = sptr("story"); u.ParentID = sptr(epic.Identifier) })
	task := newIssue(t, s, c, "task")
	task = mustPatch(t, s, c, task, func(u *domain.Update) { u.ParentID = sptr(story.ID) })
	if story.ParentID == nil || *story.ParentID != epic.ID || task.ParentID == nil || *task.ParentID != story.ID {
		t.Fatalf("%+v %+v", story, task)
	}
	// epic → story → task is the limit; a fourth level, a parent cycle, a self-parent and an
	// epic with a parent are all refused, and a refused edit changes nothing.
	deep := newIssue(t, s, c, "deep")
	_, err := patch(t, s, c, deep, func(u *domain.Update) { u.ParentID = sptr(task.ID) })
	code(t, err, "validation_failed")
	_, err = patch(t, s, c, story, func(u *domain.Update) { u.ParentID = sptr(task.ID) })
	code(t, err, "validation_failed") // its own descendant
	_, err = patch(t, s, c, task, func(u *domain.Update) { u.ParentID = sptr(task.ID) })
	code(t, err, "validation_failed")
	_, err = patch(t, s, c, story, func(u *domain.Update) { u.Type = sptr("epic") })
	code(t, err, "validation_failed") // an epic cannot sit under an epic
	_, err = patch(t, s, c, deep, func(u *domain.Update) { u.ParentID = sptr("TI-999") })
	code(t, err, "validation_failed")
	// Moving a subtree that would become too deep is refused as a whole.
	other := newIssue(t, s, c, "other story")
	other = mustPatch(t, s, c, other, func(u *domain.Update) { u.ParentID = sptr(epic.ID) })
	_, err = patch(t, s, c, story, func(u *domain.Update) { u.ParentID = sptr(other.ID) })
	code(t, err, "validation_failed")
	if got, _ := s.Get(ctx, c, story.ID); got.ParentID == nil || *got.ParentID != epic.ID {
		t.Fatal("a refused move changed the issue")
	}
	// Clearing a parent works; the epic can then hold the work directly.
	task = mustPatch(t, s, c, task, func(u *domain.Update) { u.ParentID = sptr("") })
	if task.ParentID != nil {
		t.Fatal("parent not cleared")
	}
	task = mustPatch(t, s, c, task, func(u *domain.Update) { u.ParentID = sptr(epic.ID) })
	// Children are queryable by the parent's identifier.
	res, err := s.Search(ctx, c, domain.Query{ParentID: epic.Identifier, Limit: 10})
	if err != nil || len(res.Issues) != 3 {
		t.Fatalf("%d %v", len(res.Issues), err)
	}
	if res, _ = s.Search(ctx, c, domain.Query{Type: "epic", Limit: 10}); len(res.Issues) != 1 {
		t.Fatalf("type filter: %d", len(res.Issues))
	}
	_, err = s.Search(ctx, c, domain.Query{Type: "nope", Limit: 10})
	code(t, err, "validation_failed")
	_, err = s.Search(ctx, c, domain.Query{Priority: "nope", Limit: 10})
	code(t, err, "validation_failed")
	_, err = s.Search(ctx, c, domain.Query{Sort: "nope", Limit: 10})
	code(t, err, "validation_failed")
}

func TestLinksAreAcyclicTypedAndVisible(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	a, b, d, e := newIssue(t, s, c, "a"), newIssue(t, s, c, "b"), newIssue(t, s, c, "c"), newIssue(t, s, c, "e")
	link := func(from, to domain.Issue, kind string) (domain.Issue, error) {
		return s.Link(ctx, c, domain.Link{OperationID: op(), FromID: from.ID, ToID: to.ID, Kind: kind})
	}
	if _, err := link(a, b, "blocks"); err != nil {
		t.Fatal(err)
	}
	if _, err := link(b, d, "blocks"); err != nil {
		t.Fatal(err)
	}
	_, err := link(d, a, "blocks") // a→b→c→a
	code(t, err, "validation_failed")
	if err == nil || !strings.Contains(err.Error(), "circular") {
		t.Fatalf("%v", err)
	}
	_, err = link(a, a, "blocks")
	code(t, err, "validation_failed")
	_, err = link(a, b, "blocks")
	code(t, err, "already_exists")
	_, err = link(a, b, "sibling")
	code(t, err, "validation_failed")
	_, err = s.Link(ctx, c, domain.Link{OperationID: op(), FromID: "TI-404", ToID: a.ID, Kind: "blocks"})
	code(t, err, "not_found")
	// Duplicates: one direction only. Relates: symmetric, stored once.
	if _, err = link(e, a, "duplicates"); err != nil {
		t.Fatal(err)
	}
	_, err = link(a, e, "duplicates")
	code(t, err, "validation_failed")
	if _, err = link(b, e, "relates"); err != nil {
		t.Fatal(err)
	}
	_, err = link(e, b, "relates")
	code(t, err, "already_exists")

	// Both ends advance a revision and appear in the change feed.
	cur, _ := s.Get(ctx, c, a.ID)
	if cur.Revision != 3 { // created, blocks b, duplicate-of by e
		t.Fatalf("a revision %d", cur.Revision)
	}
	if feed, _ := s.Changes(ctx, c, 0); len(feed) < 8 {
		t.Fatalf("link changes missing from the feed: %d", len(feed))
	}
	// Open blockers surface in readiness; resolving the blocker removes them.
	r, err := s.Readiness(ctx, c, b.ID)
	if err != nil || !r.Blocked || len(r.BlockedBy) != 1 || r.BlockedBy[0] != a.Identifier {
		t.Fatalf("%+v %v", r, err)
	}
	// Unlink, and unlinking something absent.
	if _, err = s.Unlink(ctx, c, domain.Link{OperationID: op(), FromID: a.ID, ToID: b.ID, Kind: "blocks"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Unlink(ctx, c, domain.Link{OperationID: op(), FromID: a.ID, ToID: b.ID, Kind: "blocks"})
	code(t, err, "not_found")
	if r, _ = s.Readiness(ctx, c, b.ID); r.Blocked {
		t.Fatal("still blocked after unlink")
	}
	// Retrying one operation returns its original result without a second revision bump.
	in := domain.Link{OperationID: "retry-link-001", FromID: a.ID, ToID: b.ID, Kind: "relates"}
	first, err := s.Link(ctx, c, in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Link(ctx, c, in)
	if err != nil || again.Revision != first.Revision {
		t.Fatalf("%v %+v %+v", err, first, again)
	}
}

func TestReadinessGatesTransitionToReady(t *testing.T) {
	s, c, db := setup(t)
	ctx := context.Background()
	agent := addActor(t, db, c.WorkspaceID, "agent-1", "agent")
	i := newIssue(t, s, c, "Keep sessions alive")
	transition := func(who domain.Context, i domain.Issue, to string) (domain.Issue, error) {
		return s.Transition(ctx, who, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: to})
	}
	var err error
	if i, err = transition(c, i, "triage"); err != nil || i.Status != "triage" {
		t.Fatalf("%+v %v", i, err)
	}

	// Nothing is ready yet; the refusal is structured and names every field.
	_, err = transition(c, i, "ready")
	r := details(t, err)
	if missing(r) != "description,priority,ownerId,acceptance,executorId" {
		t.Fatalf("missing=%s", missing(r))
	}
	before, _ := s.Get(ctx, c, i.ID)
	if before.Status != "triage" || before.Revision != i.Revision {
		t.Fatal("a refused transition changed the issue")
	}

	// A person executes: story points become required.
	i = mustPatch(t, s, c, i, func(u *domain.Update) {
		u.Description = sptr("Users stay signed in for a week")
		u.Priority = sptr("high")
		u.OwnerID = sptr(c.Actor.ID)
		u.Acceptance = &[]string{"Session survives restart"}
		u.ExecutorID = sptr(c.Actor.ID)
	})
	_, err = transition(c, i, "ready")
	if r = details(t, err); missing(r) != "storyPoints" {
		t.Fatalf("missing=%s", missing(r))
	}
	if rd, _ := s.Readiness(ctx, c, i.ID); rd.Ready || missing(rd) != "storyPoints" {
		t.Fatalf("readiness endpoint disagrees with the transition: %+v", rd)
	}
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.StoryPoints = iptr(3) })
	if i, err = transition(c, i, "ready"); err != nil || i.Status != "ready" {
		t.Fatalf("%+v %v", i, err)
	}

	// A Ready issue stays ready: an edit that would break it is refused with the reason.
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.Acceptance = &[]string{} })
	if r = details(t, err); missing(r) != "acceptance" {
		t.Fatalf("missing=%s", missing(r))
	}
	// Reassigning to an agent re-evaluates readiness against the new executor...
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr(agent.Actor.ID) })
	if r = details(t, err); missing(r) != "context,validationPlan,executionPolicy" {
		t.Fatalf("missing=%s", missing(r))
	}
	// ...and succeeds when the brief is supplied in the same edit. The human owner stays,
	// and no estimate is demanded for the agent's work.
	i = mustPatch(t, s, c, i, func(u *domain.Update) {
		u.ExecutorID = sptr(agent.Actor.ID)
		u.Context = sptr("See docs/auth.md")
		u.ValidationPlan = sptr("Run the auth suite")
		u.ExecutionPolicy = sptr("review-gated")
		u.StoryPoints = iptr(0)
	})
	if i.Status != "ready" || i.OwnerID == nil || *i.OwnerID != c.Actor.ID {
		t.Fatalf("%+v", i)
	}
	// Back to a person: the estimate must be given again before they can hold it as Ready.
	_, err = patch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr(c.Actor.ID) })
	if r = details(t, err); missing(r) != "storyPoints" {
		t.Fatalf("missing=%s", missing(r))
	}
	// Moving out of Ready first is always possible, and nothing was lost meanwhile.
	if i, err = transition(c, i, "triage"); err != nil {
		t.Fatal(err)
	}
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.ExecutorID = sptr(c.Actor.ID) })
	if i.Context != "See docs/auth.md" || i.ExecutionPolicy != "review-gated" {
		t.Fatal("the agent brief was discarded by reassignment")
	}

	// Starting and finishing are not available through a status change.
	for _, to := range []string{"in_progress", "in_review", "done"} {
		_, err = transition(c, i, to)
		code(t, err, "capability_unavailable")
	}
	_, err = transition(c, i, "limbo")
	code(t, err, "validation_failed")
	_, err = s.Transition(ctx, c, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision - 1, To: "draft"})
	code(t, err, "revision_conflict")
}

func TestAgentTransitionsAreConservative(t *testing.T) {
	s, c, db := setup(t)
	ctx := context.Background()
	agent := addActor(t, db, c.WorkspaceID, "agent-1", "agent")
	i, err := s.Create(ctx, agent, domain.Create{OperationID: op(), Title: "found a bug while working"})
	if err != nil || i.Status != "triage" || i.CreatorID != "agent-1" {
		t.Fatalf("%+v %v", i, err)
	}
	// It may request Ready, but only readiness decides (and a person must be accountable).
	_, err = s.Transition(ctx, agent, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	details(t, err)
	// It may not cancel, or reopen finished work.
	_, err = s.Transition(ctx, agent, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "canceled"})
	code(t, err, "permission_denied")
	cancelled, err := s.Transition(ctx, c, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "canceled"})
	if err != nil || cancelled.Status != "canceled" {
		t.Fatal(cancelled, err)
	}
	_, err = s.Transition(ctx, agent, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: cancelled.Revision, To: "triage"})
	code(t, err, "permission_denied")
	// An ordinary edit still cannot change status.
	if _, err = s.Update(ctx, c, domain.Update{OperationID: op(), ID: i.ID, ExpectedRevision: cancelled.Revision}); err == nil {
		t.Fatal("empty patch accepted")
	}
}

func TestContainersAndBlockersInReadiness(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	epic := newIssue(t, s, c, "Epic")
	epic = mustPatch(t, s, c, epic, func(u *domain.Update) {
		u.Type = sptr("epic")
		u.Description = sptr("Ship offline mode")
		u.Priority = sptr("high")
		u.OwnerID = sptr(c.Actor.ID)
		u.Acceptance = &[]string{"Works without a network"}
	})
	// An epic is ready through its children: no executor and no estimate are asked of it.
	ready, err := s.Transition(ctx, c, domain.Transition{OperationID: op(), ID: epic.ID, ExpectedRevision: epic.Revision, To: "ready"})
	if err != nil || ready.Status != "ready" {
		t.Fatalf("%+v %v", ready, err)
	}
	if r, _ := s.Readiness(ctx, c, epic.ID); r.Executable {
		t.Fatal("an epic is not executable")
	}
	// A story that gains a child stops being executable too.
	story := newIssue(t, s, c, "Story")
	story = mustPatch(t, s, c, story, func(u *domain.Update) { u.Type = sptr("story") })
	if r, _ := s.Readiness(ctx, c, story.ID); !r.Executable {
		t.Fatal("a leaf story is executable")
	}
	child := newIssue(t, s, c, "Child")
	mustPatch(t, s, c, child, func(u *domain.Update) { u.ParentID = sptr(story.ID) })
	if r, _ := s.Readiness(ctx, c, story.ID); r.Executable || missing(r) == "" || strings.Contains(missing(r), "executorId") {
		t.Fatalf("%+v", r)
	}
}

func orderOf(t *testing.T, s *Service, c domain.Context, q domain.Query) []string {
	t.Helper()
	q.Sort, q.Limit = "rank", 100
	res, err := s.Search(context.Background(), c, q)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, i := range res.Issues {
		titles = append(titles, i.Title)
	}
	return titles
}

func TestReorderWithinPriorityGroup(t *testing.T) {
	s, c, db := setup(t)
	ctx := context.Background()
	var in []domain.Issue
	for _, name := range []string{"A", "B", "C", "D"} {
		in = append(in, mustPatch(t, s, c, newIssue(t, s, c, name), func(u *domain.Update) { u.Priority = sptr("medium") }))
	}
	urgent := mustPatch(t, s, c, newIssue(t, s, c, "U"), func(u *domain.Update) { u.Priority = sptr("urgent") })
	fresh := func(i domain.Issue) domain.Issue { g, _ := s.Get(ctx, c, i.ID); return g }
	move := func(i domain.Issue, f func(*domain.Reorder)) (domain.Issue, error) {
		r := domain.Reorder{OperationID: op(), ID: i.ID, ExpectedRevision: fresh(i).Revision}
		f(&r)
		return s.Reorder(ctx, c, r)
	}
	eq := func(want string) {
		t.Helper()
		if got := strings.Join(orderOf(t, s, c, domain.Query{}), ""); got != want {
			t.Fatalf("order %s, want %s", got, want)
		}
	}
	eq("UABCD") // urgent group first, then medium in rank order

	if _, err := move(in[3], func(r *domain.Reorder) { r.Top = true }); err != nil {
		t.Fatal(err)
	}
	eq("UDABC")
	if _, err := move(in[0], func(r *domain.Reorder) { r.AfterID = in[2].ID }); err != nil {
		t.Fatal(err)
	}
	eq("UDBCA")
	if _, err := move(in[2], func(r *domain.Reorder) { r.BeforeID = in[3].Identifier }); err != nil {
		t.Fatal(err)
	}
	eq("UCDBA")
	if _, err := move(in[2], func(r *domain.Reorder) { r.Bottom = true }); err != nil {
		t.Fatal(err)
	}
	eq("UDBAC")

	// Policy: a move that changes nothing, a vanished or foreign neighbor, a stale view and an
	// ambiguous request are all refused without touching the order.
	_, err := move(in[2], func(r *domain.Reorder) { r.Bottom = true })
	code(t, err, "no_change")
	_, err = move(in[0], func(r *domain.Reorder) { r.AfterID = urgent.ID })
	code(t, err, "rank_conflict")
	_, err = move(in[0], func(r *domain.Reorder) { r.AfterID = "TI-404" })
	code(t, err, "rank_conflict")
	_, err = move(in[0], func(r *domain.Reorder) { r.AfterID = in[0].ID })
	code(t, err, "rank_conflict")
	_, err = move(in[0], func(r *domain.Reorder) { r.Top = true; r.Bottom = true })
	code(t, err, "validation_failed")
	_, err = move(in[0], func(r *domain.Reorder) {})
	code(t, err, "validation_failed")
	_, err = s.Reorder(ctx, c, domain.Reorder{OperationID: op(), ID: in[0].ID, ExpectedRevision: 1, Top: true})
	code(t, err, "revision_conflict")
	eq("UDBAC")

	// Changing priority moves the issue to the bottom of its new group.
	mustPatch(t, s, c, fresh(in[1]), func(u *domain.Update) { u.Priority = sptr("urgent") })
	eq("UBDAC")

	// No room between neighbors: the group is renumbered (order kept, every renumbered issue
	// announced in the change feed) and the move still lands where asked.
	var ids []string
	rows, _ := db.Query("SELECT id FROM issue WHERE priority='medium' ORDER BY rank")
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 3 {
		t.Fatalf("expected three medium issues, got %d", len(ids))
	}
	for n, id := range ids { // consecutive integers: nothing fits between neighbors
		if _, err = db.Exec("UPDATE issue SET rank=? WHERE id=?", 101+n, id); err != nil {
			t.Fatal(err)
		}
	}
	headBefore, _ := s.WaitChanges(ctx, c, 0, "", 0)
	last, _ := s.Get(ctx, c, ids[2])
	if _, err = s.Reorder(ctx, c, domain.Reorder{OperationID: op(), ID: last.ID, ExpectedRevision: last.Revision, AfterID: ids[0]}); err != nil {
		t.Fatal(err)
	}
	var gotIDs []string
	var ranks []int64
	rows, _ = db.Query("SELECT id,rank FROM issue WHERE priority='medium' ORDER BY rank")
	for rows.Next() {
		var id string
		var r int64
		rows.Scan(&id, &r)
		gotIDs, ranks = append(gotIDs, id), append(ranks, r)
	}
	rows.Close()
	if strings.Join(gotIDs, ",") != strings.Join([]string{ids[0], ids[2], ids[1]}, ",") {
		t.Fatalf("order after renumbering: %v", gotIDs)
	}
	if ranks[0] != 1024 || ranks[2] != 2048 || !(ranks[0] < ranks[1] && ranks[1] < ranks[2]) {
		t.Fatalf("group was not renumbered with room to spare: %v", ranks)
	}
	after, _ := s.WaitChanges(ctx, c, headBefore.Head, "", 0)
	if len(after.Changes) != 4 { // all three members renumbered (the mover included), then the move itself
		t.Fatalf("renumbering must be announced for every issue it touched: %d", len(after.Changes))
	}
}

func TestHistoryKeepsPriorBriefs(t *testing.T) {
	s, c, db := setup(t)
	i := newIssue(t, s, c, "history")
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.Acceptance = &[]string{"first criterion"}; u.StoryPoints = iptr(8) })
	i = mustPatch(t, s, c, i, func(u *domain.Update) { u.Acceptance = &[]string{"second criterion"}; u.StoryPoints = iptr(0) })
	var snap string
	if err := db.QueryRow("SELECT snapshot FROM history WHERE issue_id=? AND revision=2", i.ID).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	var old domain.Issue
	if err := json.Unmarshal([]byte(snap), &old); err != nil {
		t.Fatal(err)
	}
	if len(old.Acceptance) != 1 || old.Acceptance[0] != "first criterion" || old.StoryPoints == nil || *old.StoryPoints != 8 {
		t.Fatalf("revision 2 must still show the brief and estimate that were current then: %+v", old)
	}
	if i.StoryPoints != nil || i.Acceptance[0] != "second criterion" {
		t.Fatalf("%+v", i)
	}
}

func TestImportMapsPriorityAndRank(t *testing.T) {
	s, c, _, _ := importSetup(t)
	f := newFixture(t)
	if _, err := s.ImportLegacy(context.Background(), c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	// LOC-1 high, LOC-2 medium, LOC-3 low, LOC-4 none → unprioritized; ranked inside each group.
	for alias, want := range map[string]string{"LOC-1": "high", "LOC-2": "medium", "LOC-3": "low", "LOC-4": "unprioritized"} {
		i, err := s.Get(context.Background(), c, alias)
		if err != nil || i.Priority != want || i.Rank != 1024 || i.Type != "task" || i.Acceptance == nil {
			t.Fatalf("%s: %+v %v", alias, i, err)
		}
	}
	if got := strings.Join(orderOf(t, s, c, domain.Query{}), "|"); got != "Fix login expiry|Ship it|Working now|Odd status" {
		t.Fatal(got)
	}
	// Imported work is not Ready: that needs the same checks as everything else.
	i, _ := s.Get(context.Background(), c, "LOC-1")
	if r, _ := s.Readiness(context.Background(), c, i.ID); r.Ready {
		t.Fatal("imported work must not be ready by default")
	}
}
