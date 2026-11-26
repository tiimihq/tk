package domain

import "sort"

// Schema is what a caller needs to know to construct valid requests without trial and error. It is
// computed from the same rules the service enforces, never written out separately, so it cannot drift.
type Schema struct {
	Protocol          int               `json:"protocol"`
	Actor             Actor             `json:"actor"`
	IssueTypes        []string          `json:"issueTypes"`
	Priorities        []string          `json:"priorities"`
	Statuses          []string          `json:"statuses"`
	Transitions       []TransitionRule  `json:"transitions"`
	LinkKinds         []string          `json:"linkKinds"`
	ExecutionPolicies map[string]string `json:"executionPolicies"`
	WorkKinds         []string          `json:"workKinds"`
	Limits            Limits            `json:"limits"`
	Readiness         []ReadinessRule   `json:"readiness"`
	Filing            []string          `json:"filing"`
	// CustomFields are the workspace's active custom fields; SchemaRevision changes whenever any definition does.
	CustomFields   []FieldDef `json:"customFields"`
	SchemaRevision int64      `json:"schemaRevision,string"`
	// Projects are the open projects work can be linked to (projectId, milestoneId), with their open milestones.
	Projects []SchemaProject `json:"projects"`
	// Templates are the active task templates; pass one's ID as templateId to issues.file to start from it.
	Templates []SchemaTemplate `json:"templates"`
	// Rules are the workspace's active readiness rules: what work needs, beyond the built-in rules, to be Ready.
	Rules []SchemaRule `json:"rules"`
	// Methods are the calls this caller may make.
	Methods []string `json:"methods"`
}

type SchemaProject struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Milestones []SchemaMilestone `json:"milestones"`
}

type SchemaMilestone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TransitionRule says whether this caller may ask for a status change through issues.transition. A status
// reached some other way (a claim, a review) is not listed as allowed here, and Why says which way.
type TransitionRule struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Allowed bool   `json:"allowed"`
	Why     string `json:"why,omitempty"`
}

type Limits struct {
	TitleBytes            int `json:"titleBytes"`
	DescriptionBytes      int `json:"descriptionBytes"`
	TextFieldBytes        int `json:"textFieldBytes"`
	RefFieldBytes         int `json:"refFieldBytes"`
	AcceptanceItems       int `json:"acceptanceItems"`
	AcceptanceItemBytes   int `json:"acceptanceItemBytes"`
	StoryPointsMin        int `json:"storyPointsMin"`
	StoryPointsMax        int `json:"storyPointsMax"`
	DedupeKeyBytes        int `json:"dedupeKeyBytes"`
	HierarchyLevels       int `json:"hierarchyLevels"`
	SearchResultsMax      int `json:"searchResultsMax"`
	MergeReasonBytes      int `json:"mergeReasonBytes"`
	SimilarSuggestionsMax int `json:"similarSuggestionsMax"`
}

// ReadinessRule lists the fields an issue needs before it can enter Ready in one situation.
type ReadinessRule struct {
	When     string   `json:"when"`
	Requires []string `json:"requires"`
}

// DescribeSchema builds the schema for a caller. Methods is filled in by the transport, which knows its own methods.
func DescribeSchema(actor Actor) Schema {
	sc := Schema{CustomFields: []FieldDef{}, Projects: []SchemaProject{}, Templates: []SchemaTemplate{}, Rules: []SchemaRule{}, Protocol: Protocol, Actor: actor, IssueTypes: append([]string{}, IssueTypes...), Priorities: append([]string{}, Priorities...),
		LinkKinds: []string{"blocks", "relates", "duplicates"}, ExecutionPolicies: map[string]string{}, WorkKinds: []string{WorkCoding, WorkOther},
		Statuses: []string{StatusDraft, StatusTriage, StatusReady, StatusInProgress, StatusInReview, StatusDone, StatusCanceled}}
	for k, v := range ExecutionPolicies {
		sc.ExecutionPolicies[k] = v
	}
	for _, from := range sc.Statuses {
		for _, to := range sc.Statuses {
			if from == to {
				continue
			}
			r := TransitionRule{From: from, To: to, Allowed: true}
			if err := TransitionAllowed(from, to, actor.Kind); err != nil {
				r.Allowed, r.Why = false, err.Error()
			}
			sc.Transitions = append(sc.Transitions, r)
		}
	}
	sc.Limits = Limits{TitleBytes: 500, DescriptionBytes: 100000, TextFieldBytes: MaxTextField, RefFieldBytes: MaxRefField, AcceptanceItems: MaxAcceptance,
		AcceptanceItemBytes: MaxCriterionLen, StoryPointsMin: MinPoints, StoryPointsMax: MaxPoints, DedupeKeyBytes: MaxDedupeKey, HierarchyLevels: MaxAncestors + 1,
		SearchResultsMax: 100, MergeReasonBytes: MaxMergeReason, SimilarSuggestionsMax: MaxSimilar}
	sc.Readiness = readinessRules()
	sc.Filing = []string{
		"A person's new issue starts in draft; an agent's starts in triage.",
		"An agent may file a child only under work it holds a claim on or filed itself.",
		"sourceAttemptId must be the filer's own run; it records where the work was found.",
		"The same filer sending the same dedupeKey again gets the issue it already filed.",
		"Filing returns existing issues that share title words. They are suggestions: search before filing, then link or file.",
		"Custom field values are set by stable field ID in customFields, under the same rules in update and filing; a required field is part of readiness as customFields.<id>.",
		"Link work to a project with projectId, and to one of that project's open milestones with milestoneId, in update and filing; see the projects list. Only a person creates or changes projects and milestones.",
		"A duplicate is folded in with issues.merge_duplicate; an agent may do that only for an unclaimed draft or triage issue it filed itself.",
		"Declining incoming work (with a reason) and deferring it to a date are a person's decisions; read them in issues.provenance under decisions. A deferred triage issue has deferredUntil and deferredTimezone set and returns to the queue at the start of that day in that zone. A person splits work into children with issues.split; an agent files children with issues.file.",
	}
	return sc
}

// readinessRules derives the readiness table by running the real evaluation on a bare issue in each situation.
func readinessRules() []ReadinessRule {
	fields := func(i Issue, f ReadinessFacts) []string {
		var out []string
		for _, m := range EvaluateReady(i, f).Missing {
			out = append(out, m.Field)
		}
		sort.Strings(out)
		return out
	}
	human, agent := "x", "y"
	return []ReadinessRule{
		{When: "any executable work, no executor chosen yet", Requires: fields(Issue{Type: TypeTask}, ReadinessFacts{})},
		{When: "executed by a person", Requires: fields(Issue{Type: TypeTask, ExecutorID: &human}, ReadinessFacts{ExecutorKind: "human"})},
		{When: "executed by an agent", Requires: fields(Issue{Type: TypeTask, ExecutorID: &agent}, ReadinessFacts{ExecutorKind: "agent"})},
		{When: "executed by an agent, coding work", Requires: fields(Issue{Type: TypeTask, ExecutorID: &agent, WorkKind: WorkCoding}, ReadinessFacts{ExecutorKind: "agent"})},
		{When: "an epic, or an issue with children (a container)", Requires: fields(Issue{Type: TypeEpic}, ReadinessFacts{})},
	}
}
