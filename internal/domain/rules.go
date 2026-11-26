package domain

import (
	"fmt"
	"sort"
	"strings"
)

// Readiness rules and rule templates (B028). The design is in docs/tiimi-readiness-rules.md; the short form:
//   - A rule adds requirements for entering Ready. It can never remove or relax a built-in one, and it grants nothing.
//   - A rule is data: a name, a predicate (when), a list of required fields, and an optional message. No script.
//   - Readiness is computed in one function from one set of facts, so every client gets the same answer.
//   - A rule template (preset) is a ready-made rule definition. Adopting one creates an independent rule.

const (
	MaxRules          = 100
	MaxRuleName       = 80
	MaxRuleDesc       = 500
	MaxRuleMessage    = 200
	MaxRuleRequires   = 10
	MaxRuleProjects   = 20
	MaxRuleEventsOut  = 200
	MaxImpactExamples = 5
	RuleEventCreated  = "created"
	RuleEventUpdated  = "updated"
	RuleEventArchived = "archived"
	RuleEventRestored = "restored"
	RuleEventAdopted  = "adopted"
)

// RuleTarget is a built-in field a rule can require.
type RuleTarget struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// RuleCoreTargets are the built-in fields a rule may require. Priority, owner and executor are not here: the
// built-in rules already require them of every executable issue.
var RuleCoreTargets = []RuleTarget{
	{"description", "Description"}, {"acceptance", "Acceptance criteria"}, {"context", "Context"}, {"validationPlan", "Validation plan"},
	{"repository", "Repository"}, {"baseRef", "Base revision"}, {"storyPoints", "Story points"}, {"projectId", "Project"},
	{"milestoneId", "Milestone"}, {"reviewerId", "Reviewer"},
}

func coreTarget(id string) (RuleTarget, bool) {
	for _, t := range RuleCoreTargets {
		if t.ID == id {
			return t, true
		}
	}
	return RuleTarget{}, false
}

// RuleWhen is the predicate. Clauses are and-ed, values within a clause are or-ed, an empty clause matches anything.
type RuleWhen struct {
	IssueTypes    []string `json:"issueTypes"`
	ExecutorKinds []string `json:"executorKinds"`
	WorkKinds     []string `json:"workKinds"`
	Priorities    []string `json:"priorities"`
	ProjectIDs    []string `json:"projectIds"`
}

// Normalized returns the predicate with every clause non-nil, deduplicated and sorted.
func (w RuleWhen) Normalized() RuleWhen {
	n := func(v []string) []string {
		seen := map[string]bool{}
		out := []string{}
		for _, x := range v {
			x = strings.TrimSpace(x)
			if x != "" && !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
		sort.Strings(out)
		return out
	}
	return RuleWhen{IssueTypes: n(w.IssueTypes), ExecutorKinds: n(w.ExecutorKinds), WorkKinds: n(w.WorkKinds), Priorities: n(w.Priorities), ProjectIDs: n(w.ProjectIDs)}
}

// Matches reports whether a rule's predicate holds for an issue. executorKind is "" when no executor is chosen:
// a rule limited to one kind of executor does not apply until there is one.
func (w RuleWhen) Matches(i Issue, executorKind string) bool {
	any := func(set []string, v string) bool { return len(set) == 0 || in(set, v) }
	if !any(w.IssueTypes, i.Type) || !any(w.Priorities, i.Priority) {
		return false
	}
	if len(w.ExecutorKinds) > 0 && !in(w.ExecutorKinds, executorKind) {
		return false
	}
	if len(w.WorkKinds) > 0 {
		kind := i.WorkKind
		if kind == "" {
			kind = WorkOther
		}
		if !in(w.WorkKinds, kind) {
			return false
		}
	}
	if len(w.ProjectIDs) > 0 && (i.ProjectID == nil || !in(w.ProjectIDs, *i.ProjectID)) {
		return false
	}
	return true
}

// Describe writes the predicate as a sentence fragment for a person ("an agent's coding task").
func (w RuleWhen) Describe() string {
	var parts []string
	if len(w.Priorities) > 0 {
		parts = append(parts, strings.Join(w.Priorities, " or ")+"-priority")
	}
	who := ""
	switch {
	case len(w.ExecutorKinds) == 1 && w.ExecutorKinds[0] == "agent":
		who = "agent-executed"
	case len(w.ExecutorKinds) == 1 && w.ExecutorKinds[0] == "human":
		who = "person-executed"
	}
	if who != "" {
		parts = append(parts, who)
	}
	if len(w.WorkKinds) > 0 {
		parts = append(parts, strings.Join(w.WorkKinds, " or "))
	}
	noun := "work"
	if len(w.IssueTypes) > 0 {
		noun = strings.Join(w.IssueTypes, " or ")
	}
	s := strings.Join(append(parts, noun), " ")
	if len(w.ProjectIDs) > 0 {
		s += " in " + fmt.Sprint(len(w.ProjectIDs)) + " chosen project(s)"
	}
	return s
}

// PresetRef says which preset a rule was adopted from. A rule is independent of it afterwards.
type PresetRef struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type Rule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	When        RuleWhen `json:"when"`
	// Requires lists built-in field ids and customFields.<id> entries.
	Requires []string `json:"requires"`
	Message  string   `json:"message"`
	// Stale lists targets that no longer exist or were archived. The rule still applies to the rest.
	Stale       []string   `json:"stale"`
	AdoptedFrom *PresetRef `json:"adoptedFrom"`
	Archived    bool       `json:"archived"`
	Revision    int64      `json:"revision,string"`
	CreatedAt   string     `json:"createdAt"`
	CreatedBy   string     `json:"createdBy"`
	UpdatedAt   string     `json:"updatedAt"`
}

// RuleImpact is what saving a rule means for work that is already Ready.
type RuleImpact struct {
	// ReadyIssues is how many Ready issues would no longer pass. They stay Ready until edited, but a claim
	// is refused for each until it passes.
	ReadyIssues int      `json:"readyIssues"`
	Examples    []string `json:"examples"`
}

type RuleResult struct {
	Rule   Rule       `json:"rule"`
	Impact RuleImpact `json:"impact"`
}

type CreateRule struct {
	OperationID string   `json:"operationId"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	When        RuleWhen `json:"when"`
	Requires    []string `json:"requires"`
	Message     string   `json:"message,omitempty"`
}

type UpdateRule struct {
	OperationID      string    `json:"operationId"`
	ID               string    `json:"id"`
	ExpectedRevision int64     `json:"expectedRevision,string"`
	Name             *string   `json:"name,omitempty"`
	Description      *string   `json:"description,omitempty"`
	When             *RuleWhen `json:"when,omitempty"`
	Requires         *[]string `json:"requires,omitempty"`
	Message          *string   `json:"message,omitempty"`
}

type AdoptRule struct {
	OperationID string `json:"operationId"`
	PresetID    string `json:"presetId"`
	// Name replaces the preset's own name, for when an active rule already has it.
	Name string `json:"name,omitempty"`
}

type RuleRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
}

type RuleQuery struct {
	IncludeArchived bool `json:"includeArchived,omitempty"`
}

type RuleEvent struct {
	ID       int64  `json:"id,string"`
	RuleID   string `json:"ruleId"`
	At       string `json:"at"`
	ActorID  string `json:"actorId"`
	Kind     string `json:"kind"`
	Revision int64  `json:"revision,string"`
	Detail   any    `json:"detail"`
}

// SchemaRule is a rule as an agent discovers it.
type SchemaRule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	When        RuleWhen `json:"when"`
	Requires    []string `json:"requires"`
	Message     string   `json:"message"`
}

// ---- validation ----

func cleanOneLine(field, s string, max int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "" && required:
		return "", Fail("validation_failed", field+" is required", field)
	case len(s) > max || hasControl(s):
		return "", Fail("validation_failed", fmt.Sprintf("%s is plain text of at most %d characters", field, max), field)
	}
	return s, nil
}

func ValidRuleName(s string) (string, error) { return cleanOneLine("name", s, MaxRuleName, true) }
func ValidRuleDesc(s string) (string, error) {
	return cleanOneLine("description", s, MaxRuleDesc, false)
}
func ValidRuleMessage(s string) (string, error) {
	return cleanOneLine("message", s, MaxRuleMessage, false)
}

// ValidateWhen checks every value of a predicate against what exists, and returns it normalised. Project ids
// are checked for existence by the service, which can see them.
func ValidateWhen(w RuleWhen) (RuleWhen, []Problem) {
	w = w.Normalized()
	var out []Problem
	check := func(field string, vals, allowed []string) {
		for _, v := range vals {
			if !in(allowed, v) {
				out = append(out, Problem{Field: "when." + field, Code: "invalid", Message: fmt.Sprintf("%q is not one of: %s", v, strings.Join(allowed, ", "))})
			}
		}
	}
	check("issueTypes", w.IssueTypes, IssueTypes)
	check("executorKinds", w.ExecutorKinds, []string{"human", "agent"})
	check("workKinds", w.WorkKinds, []string{WorkCoding, WorkOther})
	check("priorities", w.Priorities, []string{PriorityUrgent, PriorityHigh, PriorityMedium, PriorityLow})
	if len(w.ProjectIDs) > MaxRuleProjects {
		out = append(out, Problem{Field: "when.projectIds", Code: "invalid", Message: fmt.Sprintf("at most %d projects", MaxRuleProjects)})
	}
	for _, id := range w.ProjectIDs {
		if len(id) > 80 || hasControl(id) {
			out = append(out, Problem{Field: "when.projectIds", Code: "invalid", Message: "a project id is a short plain identifier"})
		}
	}
	return w, out
}

// ValidateRequires checks the shape of the target list: one to ten, no duplicates, each a built-in field or a
// customFields.<id> entry. That a custom field exists and is active is checked by the service.
func ValidateRequires(requires []string) ([]string, []Problem) {
	var out []Problem
	seen := map[string]bool{}
	clean := []string{}
	for _, r := range requires {
		r = strings.TrimSpace(r)
		if seen[r] {
			continue
		}
		seen[r] = true
		_, core := coreTarget(r)
		custom := strings.HasPrefix(r, CustomRequirementPrefix) && len(r) > len(CustomRequirementPrefix) && len(r) <= 100 && !hasControl(r)
		if !core && !custom {
			out = append(out, Problem{Field: "requires", Code: "invalid", Message: fmt.Sprintf("%q is not a field a rule can require. Use one of: %s, or customFields.<id>", r, targetIDs())})
			continue
		}
		clean = append(clean, r)
	}
	switch {
	case len(clean)+len(out) == 0:
		out = append(out, Problem{Field: "requires", Code: "required", Message: "A rule must require at least one field"})
	case len(clean) > MaxRuleRequires:
		out = append(out, Problem{Field: "requires", Code: "invalid", Message: fmt.Sprintf("A rule requires at most %d fields", MaxRuleRequires)})
	}
	return clean, out
}

func targetIDs() string {
	ids := make([]string, 0, len(RuleCoreTargets))
	for _, t := range RuleCoreTargets {
		ids = append(ids, t.ID)
	}
	return strings.Join(ids, ", ")
}

// ---- evaluation ----

func targetFilled(i Issue, id string) bool {
	switch id {
	case "description":
		return !blank(i.Description)
	case "acceptance":
		return len(i.Acceptance) > 0
	case "context":
		return !blank(i.Context)
	case "validationPlan":
		return !blank(i.ValidationPlan)
	case "repository":
		return !blank(i.Repository)
	case "baseRef":
		return !blank(i.BaseRef)
	case "storyPoints":
		return i.StoryPoints != nil
	case "projectId":
		return i.ProjectID != nil
	case "milestoneId":
		return i.MilestoneID != nil
	case "reviewerId":
		return i.ReviewerID != nil
	}
	if strings.HasPrefix(id, CustomRequirementPrefix) {
		return !IsEmptyValue(i.CustomFields[strings.TrimPrefix(id, CustomRequirementPrefix)])
	}
	return true
}

// RuleRequirements lists what the matching rules still need from an issue. already is what the built-in rules
// reported: a target they already report is not repeated, so a rule only ever adds. Rules apply in name order
// so a thing two rules both require is reported once, from the first.
func RuleRequirements(rules []Rule, defs []FieldDef, i Issue, executorKind string, already []Requirement) []Requirement {
	sorted := append([]Rule{}, rules...)
	sort.SliceStable(sorted, func(a, b int) bool {
		x, y := strings.ToLower(sorted[a].Name), strings.ToLower(sorted[b].Name)
		if x != y {
			return x < y
		}
		return sorted[a].ID < sorted[b].ID
	})
	reported := map[string]bool{}
	for _, r := range already {
		reported[r.Field] = true
	}
	var out []Requirement
	for _, rule := range sorted {
		if rule.Archived || !rule.When.Matches(i, executorKind) {
			continue
		}
		for _, target := range rule.Requires {
			if reported[target] || targetFilled(i, target) {
				continue
			}
			label := target
			if t, ok := coreTarget(target); ok {
				label = t.Label
			} else if strings.HasPrefix(target, CustomRequirementPrefix) {
				id := strings.TrimPrefix(target, CustomRequirementPrefix)
				found := false
				for _, d := range defs {
					if d.ID == id && !d.Archived {
						label, found = d.Label, true
					}
				}
				if !found {
					continue // the field is gone or archived: nothing to ask for (the rule is reported as stale)
				}
			}
			msg := fmt.Sprintf("Rule %q requires %s", rule.Name, label)
			if rule.Message != "" {
				msg += ": " + rule.Message
			}
			out = append(out, Requirement{Field: target, Code: "required", Rule: rule.ID, Message: msg, Suggestion: "Set " + target})
			reported[target] = true
		}
	}
	return out
}

// ---- rule templates ----

// RulePreset is a ready-made rule definition. Version changes when the definition does, so a rule can say
// what it was adopted from; a rule already adopted is never changed by a new version.
type RulePreset struct {
	ID          string   `json:"id"`
	Version     int      `json:"version"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Why         string   `json:"why"`
	When        RuleWhen `json:"when"`
	Requires    []string `json:"requires"`
	Message     string   `json:"message"`
}

// RulePresets are the app's rule templates. They use built-in fields only, so adopting one cannot fail for a
// field the workspace does not have.
var RulePresets = []RulePreset{
	{ID: "estimate-agent-work", Version: 1, Name: "Estimate agent work too", Description: "Agent-executed work needs story points before it can be Ready.",
		Why:  "The built-in rules ask for points only when a person executes. Teams that plan capacity from points need an estimate on every executable issue.",
		When: RuleWhen{ExecutorKinds: []string{"agent"}}, Requires: []string{"storyPoints"}},
	{ID: "agent-work-has-reviewer", Version: 1, Name: "Agent work names a reviewer", Description: "Agent-executed work needs a named reviewer before it can be Ready.",
		Why:  "Review is a person's decision. Naming who will make it before work starts keeps finished work from waiting for someone to notice it.",
		When: RuleWhen{ExecutorKinds: []string{"agent"}}, Requires: []string{"reviewerId"}},
	{ID: "bugs-say-how-to-reproduce", Version: 1, Name: "Bugs say how to reproduce", Description: "A bug needs its context filled in before it can be Ready.",
		Why:  "A bug nobody can reproduce cannot be verified as fixed.",
		When: RuleWhen{IssueTypes: []string{TypeBug}}, Requires: []string{"context"}, Message: "Say how to reproduce it, what you expected and what happened."},
	{ID: "work-belongs-to-a-project", Version: 1, Name: "Work belongs to a project", Description: "Executable work must be linked to a project before it can be Ready.",
		Why:  "Project health and progress count only the work linked to a project.",
		When: RuleWhen{}, Requires: []string{"projectId"}},
	{ID: "human-coding-names-its-repository", Version: 1, Name: "A person's coding work names its repository", Description: "Coding work a person executes needs its repository and base revision.",
		Why:  "The built-in rules ask for these only when an agent executes coding work.",
		When: RuleWhen{ExecutorKinds: []string{"human"}, WorkKinds: []string{WorkCoding}}, Requires: []string{"repository", "baseRef"}},
	{ID: "urgent-work-has-a-plan", Version: 1, Name: "Urgent work has a plan", Description: "Urgent work needs context and a validation plan before it can be Ready.",
		Why:  "Urgent work is where skipped thinking costs most.",
		When: RuleWhen{Priorities: []string{PriorityUrgent}}, Requires: []string{"context", "validationPlan"}},
}

// PresetByID finds a preset.
func PresetByID(id string) (RulePreset, bool) {
	for _, p := range RulePresets {
		if p.ID == id {
			return p, true
		}
	}
	return RulePreset{}, false
}
