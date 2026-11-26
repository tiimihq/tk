package domain

import (
	"errors"
	"strings"
	"testing"
)

func sp(s string) *string { return &s }
func ip(i int) *int       { return &i }

func fields(r Readiness) string {
	var out []string
	for _, m := range r.Missing {
		out = append(out, m.Field)
	}
	return strings.Join(out, ",")
}

// A leaf that satisfies everything common to every executor.
func base() Issue {
	return Issue{Type: TypeTask, Priority: PriorityMedium, Description: "Users stay signed in for a week", OwnerID: sp("owner"),
		Acceptance: []string{"Session survives restart"}, ExecutorID: sp("exec")}
}

func TestHumanExecutorNeedsStoryPointsAtReady(t *testing.T) {
	i := base()
	f := ReadinessFacts{ExecutorKind: "human", OwnerKind: "human"}
	r := EvaluateReady(i, f)
	if r.Ready || fields(r) != "storyPoints" {
		t.Fatalf("%+v", r)
	}
	i.StoryPoints = ip(3)
	if r = EvaluateReady(i, f); !r.Ready || !r.Executable {
		t.Fatalf("%+v", r)
	}
	// A human executor does not need an agent's context package.
	if i.Context != "" || i.ValidationPlan != "" || i.ExecutionPolicy != "" {
		t.Fatal("fixture drifted")
	}
}

// The accountable human on agent-executed work must not be asked for story points.
func TestHumanOwnerOnAgentWorkDoesNotTriggerPoints(t *testing.T) {
	i := base()
	f := ReadinessFacts{ExecutorKind: "agent", OwnerKind: "human"}
	r := EvaluateReady(i, f)
	if r.Ready {
		t.Fatal("agent work without a brief must not be ready")
	}
	if got := fields(r); got != "context,validationPlan,executionPolicy" {
		t.Fatalf("missing=%s", got)
	}
	i.Context, i.ValidationPlan, i.ExecutionPolicy = "See docs/auth.md", "Run the auth test suite", "review-gated"
	if r = EvaluateReady(i, f); !r.Ready {
		t.Fatalf("%+v", r)
	}
	if i.StoryPoints != nil {
		t.Fatal("fixture drifted")
	}
}

func TestCodingAgentWorkNeedsRepositoryAndBase(t *testing.T) {
	i := base()
	i.Context, i.ValidationPlan, i.ExecutionPolicy, i.WorkKind = "ctx", "plan", "review-gated", WorkCoding
	f := ReadinessFacts{ExecutorKind: "agent", OwnerKind: "human"}
	if got := fields(EvaluateReady(i, f)); got != "repository,baseRef" {
		t.Fatalf("%s", got)
	}
	i.Repository, i.BaseRef = "github.com/acme/app", "main"
	if r := EvaluateReady(i, f); !r.Ready {
		t.Fatalf("%+v", r)
	}
	i.WorkKind = WorkOther
	i.Repository, i.BaseRef = "", ""
	if r := EvaluateReady(i, f); !r.Ready {
		t.Fatalf("non-coding work uses its context package instead of a repository: %+v", r)
	}
}

func TestUnsupportedExecutionPolicyIsInvalidNotMissing(t *testing.T) {
	i := base()
	i.Context, i.ValidationPlan, i.ExecutionPolicy = "ctx", "plan", "auto-merge"
	r := EvaluateReady(i, ReadinessFacts{ExecutorKind: "agent", OwnerKind: "human"})
	if r.Ready || len(r.Missing) != 1 || r.Missing[0].Code != "invalid" || r.Missing[0].Field != "executionPolicy" || !strings.Contains(r.Missing[0].Suggestion, "review-gated") {
		t.Fatalf("%+v", r)
	}
}

func TestCommonRequirements(t *testing.T) {
	f := ReadinessFacts{ExecutorKind: "human", OwnerKind: "human"}
	cases := map[string]func(*Issue){
		"description": func(i *Issue) { i.Description = "  \n" },
		"priority":    func(i *Issue) { i.Priority = PriorityUnprioritized },
		"ownerId":     func(i *Issue) { i.OwnerID = nil },
		"acceptance":  func(i *Issue) { i.Acceptance = nil },
		"executorId":  func(i *Issue) { i.ExecutorID = nil },
	}
	for want, mutate := range cases {
		i := base()
		i.StoryPoints = ip(2)
		mutate(&i)
		g := f
		if want == "executorId" {
			g.ExecutorKind = ""
		}
		r := EvaluateReady(i, g)
		if r.Ready || !strings.Contains(fields(r), want) {
			t.Errorf("%s: %+v", want, r)
		}
	}
	// An agent cannot be the accountable owner.
	i := base()
	i.StoryPoints = ip(2)
	r := EvaluateReady(i, ReadinessFacts{ExecutorKind: "human", OwnerKind: "agent"})
	if r.Ready || r.Missing[0].Field != "ownerId" || r.Missing[0].Code != "invalid" {
		t.Fatalf("%+v", r)
	}
}

func TestContainersAreReadyThroughTheirChildren(t *testing.T) {
	epic := base()
	epic.Type, epic.ExecutorID = TypeEpic, nil
	r := EvaluateReady(epic, ReadinessFacts{OwnerKind: "human"})
	if !r.Ready || r.Executable {
		t.Fatalf("an epic carries no executor requirements: %+v", r)
	}
	story := base()
	story.Type, story.ExecutorID = TypeStory, nil
	if r = EvaluateReady(story, ReadinessFacts{OwnerKind: "human", HasChildren: true}); !r.Ready || r.Executable {
		t.Fatalf("a story with children is a container: %+v", r)
	}
	// Containers still need an outcome, priority, owner and acceptance.
	epic.Description = ""
	if r = EvaluateReady(epic, ReadinessFacts{OwnerKind: "human"}); r.Ready {
		t.Fatal("container without an outcome was ready")
	}
	// Once it has no children it is executable again and needs an executor.
	if r = EvaluateReady(story, ReadinessFacts{OwnerKind: "human"}); r.Ready || fields(r) != "executorId" {
		t.Fatalf("%+v", r)
	}
}

func TestBlockersAreInformationNotAFailure(t *testing.T) {
	i := base()
	i.StoryPoints = ip(5)
	r := EvaluateReady(i, ReadinessFacts{ExecutorKind: "human", OwnerKind: "human", OpenBlockers: []string{"TI-9", "TI-2"}})
	if !r.Ready || !r.Blocked || strings.Join(r.BlockedBy, ",") != "TI-2,TI-9" {
		t.Fatalf("%+v", r)
	}
	if r = EvaluateReady(i, ReadinessFacts{ExecutorKind: "human", OwnerKind: "human"}); r.Blocked || len(r.BlockedBy) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestReadinessHasMachineReadableFixes(t *testing.T) {
	r := EvaluateReady(Issue{Type: TypeTask}, ReadinessFacts{})
	if r.Ready || len(r.Missing) < 4 {
		t.Fatalf("%+v", r)
	}
	for _, m := range r.Missing {
		if m.Field == "" || m.Code == "" || m.Message == "" || m.Suggestion == "" {
			t.Errorf("a requirement must name a field, code, message and fix: %+v", m)
		}
	}
	if !strings.Contains(r.Summary(), "description:") {
		t.Fatalf("%s", r.Summary())
	}
	if r.Missing == nil || EvaluateReady(base(), ReadinessFacts{ExecutorKind: "human", OwnerKind: "human"}).Missing == nil {
		t.Fatal("Missing must serialize as [] never null")
	}
}

func TestHierarchyIsBounded(t *testing.T) {
	cases := []struct {
		name                         string
		child, parent                string
		parentAncestors, subtreeSize int
		ok                           bool
	}{
		{"task under epic", TypeTask, TypeEpic, 0, 0, true},
		{"child under story under epic", TypeTask, TypeStory, 1, 0, true},
		{"fourth level", TypeTask, TypeTask, 2, 0, false},
		{"story with children under epic", TypeStory, TypeEpic, 0, 1, true},
		{"story with grandchildren under epic", TypeStory, TypeEpic, 0, 2, false},
		{"epic under anything", TypeEpic, TypeEpic, 0, 0, false},
		{"task with children under a child", TypeTask, TypeStory, 1, 1, false},
	}
	for _, c := range cases {
		err := ValidateHierarchy(c.child, c.parent, c.parentAncestors, c.subtreeSize)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		var de *Error
		if err != nil && (!errors.As(err, &de) || de.Field != "parentId") {
			t.Errorf("%s: error should name parentId: %v", c.name, err)
		}
	}
}

func TestTransitionsCannotFakeExecutionOrAcceptance(t *testing.T) {
	for _, to := range []string{StatusInProgress, StatusInReview, StatusDone} {
		for _, kind := range []string{"human", "agent"} {
			err := TransitionAllowed(StatusReady, to, kind)
			var de *Error
			if !errors.As(err, &de) || de.Code != "capability_unavailable" {
				t.Errorf("%s by %s: %v", to, kind, err)
			}
		}
	}
	allowed := [][2]string{{StatusDraft, StatusTriage}, {StatusTriage, StatusReady}, {StatusReady, StatusTriage}, {StatusTriage, StatusCanceled}, {StatusCanceled, StatusTriage}, {StatusDone, StatusTriage}}
	for _, p := range allowed {
		if err := TransitionAllowed(p[0], p[1], "human"); err != nil {
			t.Errorf("human %v: %v", p, err)
		}
	}
	for _, p := range [][2]string{{StatusDraft, StatusTriage}, {StatusTriage, StatusReady}, {StatusReady, StatusDraft}} {
		if err := TransitionAllowed(p[0], p[1], "agent"); err != nil {
			t.Errorf("agent %v: %v", p, err)
		}
	}
	for _, p := range [][2]string{{StatusTriage, StatusCanceled}, {StatusDone, StatusTriage}, {StatusCanceled, StatusTriage}} {
		var de *Error
		if err := TransitionAllowed(p[0], p[1], "agent"); !errors.As(err, &de) || de.Code != "permission_denied" {
			t.Errorf("agent %v: %v", p, err)
		}
	}
	if TransitionAllowed(StatusTriage, StatusTriage, "human") == nil || TransitionAllowed(StatusTriage, "limbo", "human") == nil {
		t.Fatal("no-op and unknown targets must be rejected")
	}
}

func TestPriorityOrder(t *testing.T) {
	if !(PriorityOrder("urgent") < PriorityOrder("high") && PriorityOrder("low") < PriorityOrder("unprioritized") && PriorityOrder("nonsense") > PriorityOrder("unprioritized")) {
		t.Fatal("order")
	}
	if !ValidType("epic") || ValidType("subtask") || !ValidPriority("low") || ValidPriority("none") {
		t.Fatal("enum validation")
	}
	if !Terminal(StatusDone) || !Terminal(StatusCanceled) || Terminal(StatusTriage) {
		t.Fatal("terminal")
	}
}
