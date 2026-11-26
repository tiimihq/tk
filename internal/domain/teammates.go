package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Teammates (B023). Pure validation and shapes; persistence is the service's job.
//
// An agent's identity (ID, name, role, steward) is stable. Its execution profile (harness,
// environment, provider, model, supported policies, concurrency) is a series of immutable
// revisions: changing a model adds a revision, it never edits history, and each claim records
// the revision it ran under. A profile is *declared* configuration: nothing in it proves a
// harness is installed, authenticated or able to launch, and the UI must not imply otherwise.

// KnownHarnesses are the harness kinds a profile may declare. Declaring one is not a claim that
// Tiimi integrates with it; supported integrations are listed separately and only once verified.
var KnownHarnesses = []string{"claude-code", "codex", "gemini", "cursor", "t3", "other"}

const (
	MaxNameLen       = 60
	MaxRoleLen       = 80
	MaxProfileField  = 200
	MaxConcurrent    = 20
	DefaultMaxClaims = 1
)

type OpenWork struct {
	Executor     int `json:"executor"`
	Owner        int `json:"owner"`
	Reviewer     int `json:"reviewer"`
	ActiveClaims int `json:"activeClaims"`
}

type Profile struct {
	Revision        int      `json:"revision"`
	Harness         string   `json:"harness"`
	Environment     string   `json:"environment"`
	Provider        string   `json:"provider"`
	Model           string   `json:"model"`
	InstructionsRef string   `json:"instructionsRef"`
	Policies        []string `json:"policies"`
	MaxConcurrent   int      `json:"maxConcurrent"`
	Note            string   `json:"note"`
	CreatedAt       string   `json:"createdAt"`
	CreatedBy       string   `json:"createdBy"`
	// Verified is always false today: a profile records intent, not a tested integration.
	Verified bool `json:"verified"`
}

// ProfileInput is what a caller supplies; revision, time and author are set by the service.
type ProfileInput struct {
	Harness         string   `json:"harness"`
	Environment     string   `json:"environment,omitempty"`
	Provider        string   `json:"provider,omitempty"`
	Model           string   `json:"model,omitempty"`
	InstructionsRef string   `json:"instructionsRef,omitempty"`
	Policies        []string `json:"policies,omitempty"`      // default ["review-gated"]
	MaxConcurrent   int      `json:"maxConcurrent,omitempty"` // default 1
	Note            string   `json:"note,omitempty"`
}

type Teammate struct {
	ID                 string   `json:"id"`
	Kind               string   `json:"kind"` // human | agent
	Name               string   `json:"name"`
	Role               string   `json:"role"`
	Active             bool     `json:"active"`
	StewardID          *string  `json:"stewardId"`
	Origin             string   `json:"origin"` // native | import (an import is weaker attribution)
	DeactivatedAt      *string  `json:"deactivatedAt"`
	DeactivatedBy      *string  `json:"deactivatedBy"`
	DeactivationReason string   `json:"deactivationReason"`
	Profile            *Profile `json:"profile"` // current revision; nil for people and unprofiled agents
	OpenWork           OpenWork `json:"openWork"`
}

type CreateAgent struct {
	OperationID string       `json:"operationId"`
	Name        string       `json:"name"`
	Role        string       `json:"role,omitempty"`
	StewardID   string       `json:"stewardId,omitempty"` // default: the person making the request
	Profile     ProfileInput `json:"profile"`
}

type UpdateTeammate struct {
	OperationID string  `json:"operationId"`
	ID          string  `json:"id"`
	Name        *string `json:"name,omitempty"`
	Role        *string `json:"role,omitempty"`
	StewardID   *string `json:"stewardId,omitempty"` // agents only
}

type SetProfile struct {
	OperationID string       `json:"operationId"`
	ID          string       `json:"id"`
	Profile     ProfileInput `json:"profile"`
}

type Deactivate struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Reason      string `json:"reason,omitempty"`
}

type Reactivate struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
}

type AssignedIssue struct {
	ID         string   `json:"id"`
	Identifier string   `json:"identifier"`
	Title      string   `json:"title"`
	Status     string   `json:"status"`
	Roles      []string `json:"roles"` // executor, owner and/or reviewer
}

// DeactivationResult says what the deactivation did and what a person now has to deal with.
type DeactivationResult struct {
	Teammate       Teammate        `json:"teammate"`
	ReleasedClaims int             `json:"releasedClaims"`
	NeedsAttention []AssignedIssue `json:"needsAttention"` // open work still assigned to them
	NeedsTotal     int             `json:"needsTotal"`
}

type TeammateQuery struct {
	Kind            string `json:"kind,omitempty"` // human | agent
	IncludeInactive bool   `json:"includeInactive,omitempty"`
}

var harnessToken = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func clean(s string) string { return strings.TrimSpace(s) }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ValidateName checks a display name. Uniqueness among active teammates is the service's check.
func ValidateName(name string) (string, error) {
	name = clean(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameLen || hasControl(name) {
		return "", Fail("validation_failed", fmt.Sprintf("A name is 1–%d characters with no control characters", MaxNameLen), "name")
	}
	return name, nil
}

func ValidateRole(role string) (string, error) {
	role = clean(role)
	if utf8.RuneCountInString(role) > MaxRoleLen || hasControl(role) {
		return "", Fail("validation_failed", fmt.Sprintf("A role is at most %d characters with no control characters", MaxRoleLen), "role")
	}
	return role, nil
}

// ValidateProfile turns caller input into a normalized profile (revision and provenance are
// filled in by the service). Policies default to review-gated; concurrency defaults to one.
func ValidateProfile(input ProfileInput) (Profile, error) {
	p := Profile{Harness: clean(input.Harness), Environment: clean(input.Environment), Provider: clean(input.Provider), Model: clean(input.Model),
		InstructionsRef: clean(input.InstructionsRef), Note: clean(input.Note), MaxConcurrent: input.MaxConcurrent, Policies: input.Policies}
	if !harnessToken.MatchString(p.Harness) || !in(KnownHarnesses, p.Harness) {
		return p, Fail("validation_failed", "harness must be one of: "+strings.Join(KnownHarnesses, ", "), "profile.harness")
	}
	for _, f := range []struct{ v, name string }{{p.Environment, "environment"}, {p.Provider, "provider"}, {p.Model, "model"}, {p.InstructionsRef, "instructionsRef"}, {p.Note, "note"}} {
		if utf8.RuneCountInString(f.v) > MaxProfileField || hasControl(f.v) {
			return p, Fail("validation_failed", fmt.Sprintf("%s is at most %d characters with no control characters", f.name, MaxProfileField), "profile."+f.name)
		}
	}
	if p.MaxConcurrent == 0 {
		p.MaxConcurrent = DefaultMaxClaims
	}
	if p.MaxConcurrent < 1 || p.MaxConcurrent > MaxConcurrent {
		return p, Fail("validation_failed", fmt.Sprintf("maxConcurrent must be 1–%d", MaxConcurrent), "profile.maxConcurrent")
	}
	if len(p.Policies) == 0 {
		p.Policies = []string{"review-gated"}
	}
	seen := map[string]bool{}
	var policies []string
	for _, name := range p.Policies {
		if _, ok := ExecutionPolicies[name]; !ok {
			return p, Fail("validation_failed", "Unsupported execution policy "+name, "profile.policies")
		}
		if !seen[name] {
			seen[name] = true
			policies = append(policies, name)
		}
	}
	sort.Strings(policies)
	p.Policies = policies
	return p, nil
}

// SameProfile reports whether two profiles are identical in every configurable field, so an
// edit that changes nothing does not mint a revision.
func SameProfile(a, b Profile) bool {
	return a.Harness == b.Harness && a.Environment == b.Environment && a.Provider == b.Provider && a.Model == b.Model &&
		a.InstructionsRef == b.InstructionsRef && a.MaxConcurrent == b.MaxConcurrent && strings.Join(a.Policies, ",") == strings.Join(b.Policies, ",")
}

type TeammateEvent struct {
	ID     int64  `json:"id,string"`
	At     string `json:"at"`
	ByID   string `json:"byId"`
	Kind   string `json:"kind"`
	Detail any    `json:"detail"`
}
