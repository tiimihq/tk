package domain

import (
	"strings"
	"testing"
)

func check(label, result string) EvidenceInput {
	return EvidenceInput{Kind: EvidenceCheck, Label: label, Result: result, Command: "go test ./..."}
}

func commit() EvidenceInput {
	return EvidenceInput{Kind: EvidenceCommit, Label: "Fix the timeout", Repository: "github.com/acme/app", SHA: "ABCDEF1234567"}
}

func TestEvidenceKindsTakeOnlyTheirOwnFields(t *testing.T) {
	good := []EvidenceInput{
		check("unit tests", "pass"), check("lint", "fail"), check("e2e", "skipped"), check("flaky", "unknown"),
		commit(),
		{Kind: EvidenceLink, Label: "PR", URL: "https://github.com/acme/app/pull/9"},
		{Kind: EvidenceArtifact, Label: "build", Path: "dist/app.zip", SHA256: strings.Repeat("A", 64)},
		{Kind: EvidenceArtifact, Label: "report", URL: "http://localhost:8080/report.html"},
		{Kind: EvidenceNote, Label: "manual check", Text: "I clicked through the login flow and it held for 2 minutes."},
	}
	for _, e := range good {
		if _, err := ValidateEvidence(e); err != nil {
			t.Errorf("%+v: %v", e, err)
		}
	}
	v, _ := ValidateEvidence(commit())
	if v.SHA != "abcdef1234567" {
		t.Fatalf("a commit sha is normalized to lower case: %q", v.SHA)
	}
	bad := map[string]EvidenceInput{
		"no label":                    {Kind: EvidenceNote, Text: "x"},
		"unknown kind":                {Kind: "screenshot", Label: "x"},
		"check without a result":      {Kind: EvidenceCheck, Label: "tests", Command: "go test"},
		"check with a vague result":   {Kind: EvidenceCheck, Label: "tests", Result: "ok"},
		"check carrying a sha":        {Kind: EvidenceCheck, Label: "tests", Result: "pass", SHA: "abcdef1"},
		"commit with a bad sha":       {Kind: EvidenceCommit, Label: "c", SHA: "not-a-sha"},
		"commit with a short sha":     {Kind: EvidenceCommit, Label: "c", SHA: "abc"},
		"commit carrying a result":    {Kind: EvidenceCommit, Label: "c", SHA: "abcdef1", Result: "pass"},
		"link without a url":          {Kind: EvidenceLink, Label: "PR"},
		"link with javascript":        {Kind: EvidenceLink, Label: "PR", URL: "javascript:alert(1)"},
		"link with plain remote http": {Kind: EvidenceLink, Label: "PR", URL: "http://example.com/x"},
		"artifact with nothing":       {Kind: EvidenceArtifact, Label: "a"},
		"artifact with a bad sum":     {Kind: EvidenceArtifact, Label: "a", Path: "x", SHA256: "abc"},
		"note without text":           {Kind: EvidenceNote, Label: "n"},
		"note carrying a url":         {Kind: EvidenceNote, Label: "n", Text: "x", URL: "https://example.com"},
		"oversized output":            {Kind: EvidenceCheck, Label: "t", Result: "pass", Output: strings.Repeat("x", MaxEvidenceText+1)},
		"control characters":          {Kind: EvidenceNote, Label: "n", Text: "a\x00b"},
	}
	for name, e := range bad {
		if _, err := ValidateEvidence(e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Newlines in an output excerpt are fine; they are text.
	if _, err := ValidateEvidence(EvidenceInput{Kind: EvidenceCheck, Label: "t", Result: "fail", Output: "line1\nline2\n\tindented"}); err != nil {
		t.Fatalf("%v", err)
	}
}

func TestWhatASubmissionMustContain(t *testing.T) {
	// Evidence is required; an empty submission is refused with a code a caller can act on.
	if _, err := ValidateEvidenceSet("agent", WorkOther, nil); code(err) != "evidence_required" {
		t.Fatalf("%v", err)
	}
	// An agent must show a check it ran, and for coding work the commit it produced.
	if _, err := ValidateEvidenceSet("agent", WorkOther, []EvidenceInput{{Kind: EvidenceNote, Label: "n", Text: "trust me"}}); code(err) != "evidence_required" {
		t.Fatalf("an agent's note alone is not evidence: %v", err)
	}
	if _, err := ValidateEvidenceSet("agent", WorkOther, []EvidenceInput{check("tests", "pass")}); err != nil {
		t.Fatal(err)
	}
	err := func() error {
		_, e := ValidateEvidenceSet("agent", WorkCoding, []EvidenceInput{check("tests", "pass")})
		return e
	}()
	if code(err) != "evidence_required" || !strings.Contains(err.Error(), "commit") {
		t.Fatalf("coding work must show its commit: %v", err)
	}
	if _, err := ValidateEvidenceSet("agent", WorkCoding, []EvidenceInput{check("tests", "pass"), commit()}); err != nil {
		t.Fatal(err)
	}
	// Honest failure is allowed: a failing check is evidence, hiding it is not.
	if _, err := ValidateEvidenceSet("agent", WorkOther, []EvidenceInput{check("tests", "fail")}); err != nil {
		t.Fatalf("%v", err)
	}
	// A person may submit whatever shows the work was verified, including a note.
	if _, err := ValidateEvidenceSet("human", WorkCoding, []EvidenceInput{{Kind: EvidenceNote, Label: "manual", Text: "verified by hand"}}); err != nil {
		t.Fatalf("%v", err)
	}
	many := make([]EvidenceInput, MaxEvidenceItems+1)
	for i := range many {
		many[i] = check("c", "pass")
	}
	if _, err := ValidateEvidenceSet("human", WorkOther, many); err == nil {
		t.Fatal("an unbounded evidence list was accepted")
	}
	// The requirements are machine readable.
	e := func() *Error {
		_, err := ValidateEvidenceSet("agent", WorkCoding, []EvidenceInput{{Kind: EvidenceNote, Label: "n", Text: "x"}})
		return err.(*Error)
	}()
	reqs, _ := e.Details.([]Requirement)
	if len(reqs) != 2 || reqs[0].Field != "evidence" || reqs[0].Suggestion == "" {
		t.Fatalf("%+v", e.Details)
	}
}

// An approval is of one brief and one body of evidence. Anything else must change the token.
func TestTheReviewTokenIdentifiesExactlyWhatWasJudged(t *testing.T) {
	brief := BriefOf(issueForBrief()).Hash()
	base := []EvidenceInput{check("tests", "pass"), commit()}
	tok := ReviewToken(brief, base)
	if len(tok) != 64 || tok != ReviewToken(brief, []EvidenceInput{check("tests", "pass"), commit()}) {
		t.Fatal("the token must be deterministic")
	}
	variants := map[string]string{
		"a different brief":        ReviewToken(BriefOf(Issue{Title: "other"}).Hash(), base),
		"evidence reordered":       ReviewToken(brief, []EvidenceInput{commit(), check("tests", "pass")}),
		"a check that now fails":   ReviewToken(brief, []EvidenceInput{check("tests", "fail"), commit()}),
		"a changed commit":         ReviewToken(brief, []EvidenceInput{check("tests", "pass"), {Kind: EvidenceCommit, Label: "Fix the timeout", Repository: "github.com/acme/app", SHA: "abcdef1234568"}}),
		"an item added":            ReviewToken(brief, append(append([]EvidenceInput{}, base...), EvidenceInput{Kind: EvidenceNote, Label: "n", Text: "x"})),
		"an item removed":          ReviewToken(brief, base[:1]),
		"a different label":        ReviewToken(brief, []EvidenceInput{check("TESTS", "pass"), commit()}),
		"a changed output excerpt": ReviewToken(brief, []EvidenceInput{{Kind: EvidenceCheck, Label: "tests", Result: "pass", Command: "go test ./...", Output: "ok"}, commit()}),
	}
	for name, v := range variants {
		if v == tok {
			t.Errorf("%s did not change the token", name)
		}
	}
}

func TestWhoMayDecide(t *testing.T) {
	person := func(id string) Actor { return Actor{ID: id, Kind: "human"} }
	agentActor := Actor{ID: "agent", Kind: "agent"}
	reviewer, owner := "reviewer", "owner"
	cases := []struct {
		name  string
		issue Issue
		who   Actor
		want  bool
	}{
		{"the designated reviewer", Issue{ReviewerID: &reviewer, OwnerID: &owner}, person("reviewer"), true},
		{"the owner when a reviewer is designated", Issue{ReviewerID: &reviewer, OwnerID: &owner}, person("owner"), false},
		{"the owner when there is no reviewer", Issue{OwnerID: &owner}, person("owner"), true},
		{"someone else when there is no reviewer", Issue{OwnerID: &owner}, person("stranger"), false},
		{"anyone when neither is set", Issue{}, person("anyone"), true},
		{"an agent, always", Issue{}, agentActor, false},
		{"an agent named as reviewer", Issue{ReviewerID: &agentActor.ID}, agentActor, false},
	}
	for _, c := range cases {
		if got := CanDecide(c.issue, c.who); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestHandoffSheets(t *testing.T) {
	h, err := ValidateHandoff(HandoffInput{Done: "  reproduced it ", Next: "add the config", FailedApproaches: []string{" retry loop "}, Questions: []string{"default?"}})
	if err != nil || h.Done != "reproduced it" || h.FailedApproaches[0] != "retry loop" || h.Empty() {
		t.Fatalf("%+v %v", h, err)
	}
	if !(HandoffInput{Done: "  "}).Empty() || (HandoffInput{Questions: []string{"x"}}).Empty() {
		t.Fatal("Empty")
	}
	for name, in := range map[string]HandoffInput{
		"oversized done":  {Done: strings.Repeat("d", MaxHandoffText+1)},
		"blank approach":  {FailedApproaches: []string{"ok", "  "}},
		"too many":        {Questions: make([]string, MaxHandoffItems+1)},
		"oversized entry": {Questions: []string{strings.Repeat("q", MaxEvidenceText+1)}},
	} {
		if _, err := ValidateHandoff(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ValidDecisionReason("   ", true); err == nil {
		t.Fatal("a required reason was satisfied by whitespace")
	}
	if r, err := ValidDecisionReason("  needs a test ", true); err != nil || r != "needs a test" {
		t.Fatalf("%q %v", r, err)
	}
	if r, err := ValidDecisionReason("", false); err != nil || r != "" {
		t.Fatalf("%q %v", r, err)
	}
}
