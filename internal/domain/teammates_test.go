package domain

import (
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	for in, want := range map[string]string{"  Atlas  ": "Atlas", "Review bot 2": "Review bot 2", strings.Repeat("é", 60): strings.Repeat("é", 60), strings.Repeat("日", 60): strings.Repeat("日", 60)} {
		if got, err := ValidateName(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	// The limit is characters, not bytes: a 60-character name in any script is fine, 61 is not.
	for _, bad := range []string{"", "   ", strings.Repeat("a", 61), strings.Repeat("日", 61), "line\nbreak", "tab\there", "nul\x00"} {
		if _, err := ValidateName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := ValidateRole(strings.Repeat("r", 81)); err == nil {
		t.Error("an over-long role was accepted")
	}
	if got, err := ValidateRole("  Backend engineer "); err != nil || got != "Backend engineer" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := ValidateRole(""); err != nil || got != "" {
		t.Error("a role is optional")
	}
}

func TestValidateProfileDefaultsAndBounds(t *testing.T) {
	p, err := ValidateProfile(ProfileInput{Harness: "claude-code", Model: " opus "})
	if err != nil || p.MaxConcurrent != 1 || len(p.Policies) != 1 || p.Policies[0] != "review-gated" || p.Model != "opus" || p.Verified {
		t.Fatalf("%+v %v", p, err)
	}
	// Declared configuration is never presented as verified.
	if p.Verified {
		t.Fatal("a freshly declared profile must not claim to be verified")
	}
	cases := map[string]ProfileInput{
		"missing harness":     {},
		"unknown harness":     {Harness: "skynet"},
		"harness upper case":  {Harness: "Claude-Code"},
		"zero is the default": {Harness: "codex", MaxConcurrent: 21},
		"negative":            {Harness: "codex", MaxConcurrent: -1},
		"unsupported policy":  {Harness: "codex", Policies: []string{"auto-merge"}},
		"long model":          {Harness: "codex", Model: strings.Repeat("m", 201)},
		"control characters":  {Harness: "codex", Environment: "a\x07b"},
	}
	for name, in := range cases {
		if _, err := ValidateProfile(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, h := range KnownHarnesses {
		if _, err := ValidateProfile(ProfileInput{Harness: h}); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	// Policies are de-duplicated and sorted, so two spellings of one profile compare equal.
	ExecutionPolicies["propose-only"] = "test"
	defer delete(ExecutionPolicies, "propose-only")
	a, _ := ValidateProfile(ProfileInput{Harness: "t3", Policies: []string{"review-gated", "propose-only", "review-gated"}})
	b, _ := ValidateProfile(ProfileInput{Harness: "t3", Policies: []string{"propose-only", "review-gated"}})
	if strings.Join(a.Policies, ",") != "propose-only,review-gated" || !SameProfile(a, b) {
		t.Fatalf("%v %v", a.Policies, b.Policies)
	}
	b.Model = "other"
	if SameProfile(a, b) {
		t.Fatal("a model change must count as a different profile")
	}
	// A note is commentary, not configuration: changing only it is not a new revision.
	c, d := a, a
	d.Note = "just a note"
	if !SameProfile(c, d) {
		t.Fatal("a note alone must not mint a revision")
	}
}

func TestExecutorProfileRestrictsExecutionPolicy(t *testing.T) {
	ExecutionPolicies["propose-only"] = "test"
	defer delete(ExecutionPolicies, "propose-only")
	i := base()
	i.Context, i.ValidationPlan, i.ExecutionPolicy = "ctx", "plan", "review-gated"
	f := ReadinessFacts{ExecutorKind: "agent", OwnerKind: "human"}
	if r := EvaluateReady(i, f); !r.Ready {
		t.Fatalf("an agent with no profile is bound only by the global registry: %+v", r)
	}
	f.ExecutorPolicies = []string{"review-gated"}
	if r := EvaluateReady(i, f); !r.Ready {
		t.Fatalf("%+v", r)
	}
	f.ExecutorPolicies = []string{"propose-only"}
	r := EvaluateReady(i, f)
	if r.Ready || len(r.Missing) != 1 || r.Missing[0].Field != "executionPolicy" || r.Missing[0].Code != "invalid" || !strings.Contains(r.Missing[0].Suggestion, "propose-only") {
		t.Fatalf("%+v", r)
	}
	// The restriction applies to agents; a person is not bound by an agent's profile.
	i.StoryPoints = ip(3)
	if r = EvaluateReady(i, ReadinessFacts{ExecutorKind: "human", OwnerKind: "human", ExecutorPolicies: []string{"propose-only"}}); !r.Ready {
		t.Fatalf("%+v", r)
	}
}
