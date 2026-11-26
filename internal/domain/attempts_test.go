package domain

import (
	"strings"
	"testing"
)

func issueForBrief() Issue {
	return Issue{Identifier: "TI-7", Title: "Fix login", Type: "bug", Description: "It times out", Acceptance: []string{"Fixed", "Tested"},
		Context: "see docs", ValidationPlan: "run tests", ExecutionPolicy: "review-gated", WorkKind: "coding", Repository: "github.com/acme/app", BaseRef: "main",
		// Not part of the brief: changing them does not change the task.
		Priority: "high", Rank: 1024, Revision: 3, StoryPoints: ip(5)}
}

func TestBriefIsStableAndIgnoresWhatDoesNotChangeTheTask(t *testing.T) {
	a := BriefOf(issueForBrief())
	b := BriefOf(issueForBrief())
	if a.Hash() != b.Hash() || len(a.Hash()) != 64 {
		t.Fatal("equal briefs must hash equally")
	}
	i := issueForBrief()
	i.Priority, i.Rank, i.Revision, i.StoryPoints, i.OwnerID, i.ReviewerID = "low", 9, 99, nil, sp("x"), sp("y")
	if BriefOf(i).Hash() != a.Hash() {
		t.Fatal("priority, rank, estimate and people are not part of what the executor is told")
	}
	// Every field of the brief changes the hash, and DiffBrief names it.
	changes := map[string]func(*Issue){
		"title":           func(i *Issue) { i.Title = "x" },
		"type":            func(i *Issue) { i.Type = "task" },
		"description":     func(i *Issue) { i.Description = "x" },
		"acceptance":      func(i *Issue) { i.Acceptance = []string{"Fixed"} },
		"context":         func(i *Issue) { i.Context = "x" },
		"validationPlan":  func(i *Issue) { i.ValidationPlan = "x" },
		"executionPolicy": func(i *Issue) { i.ExecutionPolicy = "x" },
		"workKind":        func(i *Issue) { i.WorkKind = "other" },
		"repository":      func(i *Issue) { i.Repository = "x" },
		"baseRef":         func(i *Issue) { i.BaseRef = "x" },
	}
	for name, mutate := range changes {
		i := issueForBrief()
		mutate(&i)
		b := BriefOf(i)
		if b.Hash() == a.Hash() {
			t.Errorf("%s: the hash did not change", name)
		}
		if d := DiffBrief(a, b); len(d) != 1 || d[0] != name {
			t.Errorf("%s: diff %v", name, d)
		}
	}
	if d := DiffBrief(a, b); len(d) != 0 {
		t.Fatalf("%v", d)
	}
	// Reordering acceptance criteria is a change; a nil list and an empty one are the same.
	i = issueForBrief()
	i.Acceptance = []string{"Tested", "Fixed"}
	if BriefOf(i).Hash() == a.Hash() {
		t.Fatal("order of acceptance criteria matters")
	}
	x, y := issueForBrief(), issueForBrief()
	x.Acceptance, y.Acceptance = nil, []string{}
	if BriefOf(x).Hash() != BriefOf(y).Hash() {
		t.Fatal("nil and empty acceptance must freeze identically")
	}
}

// Links supplied by an agent are shown as clickable, so only safe ones are stored.
func TestExternalURLsAreOnlyEverSafeToShow(t *testing.T) {
	// Surrounding whitespace is trimmed, never stored.
	if got, err := ValidateExternalURL(" https://example.com/x \n"); err != nil || got != "https://example.com/x" {
		t.Fatalf("%q %v", got, err)
	}
	ok := []string{"", "https://example.com/thread/1", "https://t3.example/run?id=9#x", "http://localhost:3773/thread/1", "http://127.0.0.1:8080/x", "http://[::1]:9/x"}
	for _, u := range ok {
		if got, err := ValidateExternalURL(u); err != nil || got != strings.TrimSpace(u) {
			t.Errorf("%q: %q %v", u, got, err)
		}
	}
	bad := []string{
		"javascript:alert(1)", "JAVASCRIPT:alert(1)", "data:text/html,<script>1</script>", "file:///etc/passwd", "vbscript:x", "ftp://example.com/x",
		"claude-code://open?session=1", "t3://thread/1", "http://example.com/plain", "http://evil.localhost.example.com/x", "//example.com/x", "example.com/x", "https://",
		"https://user:pass@example.com/x", "https://exa mple.com", "https://example.com/a\nb", "https://example.com/\x00x", `https://example.com\@evil.com`,
		"https://example.com/" + strings.Repeat("a", 500),
	}
	for _, u := range bad {
		if _, err := ValidateExternalURL(u); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
}

func TestSessionBindings(t *testing.T) {
	got, err := ValidateSession(SessionInput{Harness: "claude-code", ExternalID: "  sess-123  ", ExternalURL: "https://x.example/s/1", Label: "main"})
	if err != nil || got.Kind != "session" || got.ExternalID != "sess-123" || got.Harness != "claude-code" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = ValidateSession(SessionInput{Kind: "child", Harness: "t3", ExternalID: "run-9", ParentSessionID: "parent"}); err != nil || got.Kind != "child" {
		t.Fatalf("%+v %v", got, err)
	}
	for name, in := range map[string]SessionInput{
		"unknown harness":      {Harness: "skynet", ExternalID: "x"},
		"no external id":       {Harness: "codex"},
		"blank external id":    {Harness: "codex", ExternalID: "   "},
		"long external id":     {Harness: "codex", ExternalID: strings.Repeat("x", 201)},
		"control in id":        {Harness: "codex", ExternalID: "a\x07b"},
		"unknown kind":         {Kind: "thread", Harness: "codex", ExternalID: "x"},
		"child without parent": {Kind: "child", Harness: "codex", ExternalID: "x"},
		"session with parent":  {Harness: "codex", ExternalID: "x", ParentSessionID: "p"},
		"unsafe link":          {Harness: "codex", ExternalID: "x", ExternalURL: "javascript:1"},
		"long label":           {Harness: "codex", ExternalID: "x", Label: strings.Repeat("l", 61)},
	} {
		if _, err := ValidateSession(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEventAndOutcomeRules(t *testing.T) {
	for _, k := range AgentEventKinds {
		if err := ValidateRecordKind(k, AttemptRunning); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	// An agent cannot record the kinds that belong to the system or to people.
	for _, k := range []string{EventAnswer, EventInterrupted, EventFinished, EventCanceled, EventBriefChanged, EventStarted, "", "approval"} {
		if err := ValidateRecordKind(k, AttemptRunning); err == nil {
			t.Errorf("%q was accepted as an agent event", k)
		}
	}
	// After the attempt ended, progress and notes are kept (late); a question has nobody to answer it.
	for _, s := range []string{AttemptSucceeded, AttemptFailed, AttemptInterrupted, AttemptCanceled} {
		if ValidateRecordKind(EventProgress, s) != nil || ValidateRecordKind(EventNote, s) != nil {
			t.Errorf("a late progress note must be retained for %s", s)
		}
		if ValidateRecordKind(EventQuestion, s) == nil {
			t.Errorf("a question after %s was accepted", s)
		}
	}
	for _, o := range []string{AttemptSucceeded, AttemptFailed, AttemptInterrupted} {
		if ValidateOutcome(o) != nil {
			t.Errorf("%s", o)
		}
	}
	// A process cannot report itself canceled, running, or accepted.
	for _, o := range []string{AttemptCanceled, AttemptRunning, AttemptWaiting, "accepted", "done", ""} {
		if ValidateOutcome(o) == nil {
			t.Errorf("%q accepted as an outcome", o)
		}
	}
	if !AttemptActive(AttemptRunning) || !AttemptActive(AttemptWaiting) || AttemptActive(AttemptSucceeded) || AttemptActive(AttemptInterrupted) {
		t.Fatal("active states")
	}
	if _, err := ValidateEventText("   "); err == nil {
		t.Fatal("empty event text")
	}
	if _, err := ValidateEventText(strings.Repeat("x", MaxEventText+1)); err == nil {
		t.Fatal("oversized event text")
	}
	if _, err := ValidateDedupeKey(strings.Repeat("k", 129)); err == nil {
		t.Fatal("oversized dedupe key")
	}
	if k, err := ValidateDedupeKey("  usage-42  "); err != nil || k != "usage-42" {
		t.Fatalf("%q %v", k, err)
	}
}
