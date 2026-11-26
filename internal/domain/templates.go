package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Task templates (B028).
//
// A template prefills the brief of a new issue. It is a starting point and nothing more:
//   - An issue made from a template is independent of it. Editing or archiving the template later never
//     changes an issue already made, and the issue keeps every value it was given.
//   - A template cannot hold anything that grants authority or commits resources: no owner, executor or
//     reviewer, no status, no execution policy, no story points, no forecast or budget, no claim, no
//     credential. The Template type below is the whole list of what it can hold, and a test pins it.
//   - What a caller writes always wins over what the template suggests.
//   - Only a person defines templates. Anyone who may file work may start from one, and the filing rules
//     (an agent's work goes to triage, an agent cannot change a field a person locked) still apply.

const (
	MaxTemplates          = 100
	MaxTemplateName       = 80
	MaxTemplateDesc       = 500
	MaxTemplatePrefix     = 100
	MaxTemplateBody       = 20000
	MaxTemplateEventsOut  = 200
	TemplateEventCreated  = "created"
	TemplateEventUpdated  = "updated"
	TemplateEventArchived = "archived"
	TemplateEventRestored = "restored"
)

// Template is a saved starting point for a kind of issue.
type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Type is the issue type new issues get. A template is for one type.
	Type string `json:"type"`
	// TitlePrefix is put in front of the title a caller gives ("Bug:"), unless the title already starts with it.
	TitlePrefix string `json:"titlePrefix"`
	// Body is the description skeleton, used when a caller gives no description.
	Body           string   `json:"body"`
	Priority       string   `json:"priority"`
	Acceptance     []string `json:"acceptance"`
	Context        string   `json:"context"`
	ValidationPlan string   `json:"validationPlan"`
	// CustomFields are values by stable field ID.
	CustomFields map[string]any `json:"customFields"`
	// ProjectID, when set, is the project new issues are linked to (a caller may name another).
	ProjectID *string `json:"projectId"`
	Archived  bool    `json:"archived"`
	Revision  int64   `json:"revision,string"`
	CreatedAt string  `json:"createdAt"`
	CreatedBy string  `json:"createdBy"`
	UpdatedAt string  `json:"updatedAt"`
}

type CreateTemplate struct {
	OperationID    string         `json:"operationId"`
	Name           string         `json:"name"`
	Description    string         `json:"description,omitempty"`
	Type           string         `json:"type,omitempty"` // default task
	TitlePrefix    string         `json:"titlePrefix,omitempty"`
	Body           string         `json:"body,omitempty"`
	Priority       string         `json:"priority,omitempty"`
	Acceptance     []string       `json:"acceptance,omitempty"`
	Context        string         `json:"context,omitempty"`
	ValidationPlan string         `json:"validationPlan,omitempty"`
	CustomFields   map[string]any `json:"customFields,omitempty"`
	ProjectID      string         `json:"projectId,omitempty"`
}

// UpdateTemplate changes the named fields. For ProjectID an empty string clears; a null custom field value
// removes that field from the template.
type UpdateTemplate struct {
	OperationID      string         `json:"operationId"`
	ID               string         `json:"id"`
	ExpectedRevision int64          `json:"expectedRevision,string"`
	Name             *string        `json:"name,omitempty"`
	Description      *string        `json:"description,omitempty"`
	Type             *string        `json:"type,omitempty"`
	TitlePrefix      *string        `json:"titlePrefix,omitempty"`
	Body             *string        `json:"body,omitempty"`
	Priority         *string        `json:"priority,omitempty"`
	Acceptance       *[]string      `json:"acceptance,omitempty"`
	Context          *string        `json:"context,omitempty"`
	ValidationPlan   *string        `json:"validationPlan,omitempty"`
	CustomFields     map[string]any `json:"customFields,omitempty"`
	ProjectID        *string        `json:"projectId,omitempty"`
}

type TemplateRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
}

type TemplateQuery struct {
	IncludeArchived bool   `json:"includeArchived,omitempty"`
	Type            string `json:"type,omitempty"`
	// ProjectID narrows to templates for that project plus the ones tied to no project.
	ProjectID string `json:"projectId,omitempty"`
}

type TemplateEvent struct {
	ID         int64          `json:"id,string"`
	TemplateID string         `json:"templateId"`
	At         string         `json:"at"`
	ByID       string         `json:"byId"`
	Kind       string         `json:"kind"`
	Revision   int64          `json:"revision,string"`
	Detail     map[string]any `json:"detail"`
}

// TemplateUse is the record on an issue of the template it started from. The template may have changed
// since; the issue has not.
type TemplateUse struct {
	TemplateID       string `json:"templateId"`
	TemplateName     string `json:"templateName"`
	TemplateRevision int64  `json:"templateRevision,string"`
	At               string `json:"at"`
}

// SchemaTemplate is what schema.describe tells an agent about a template, enough to choose one.
type SchemaTemplate struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Type        string  `json:"type"`
	ProjectID   *string `json:"projectId"`
}

func ValidTemplateName(s string) (string, error) {
	return cleanLine("name", s, MaxTemplateName, true)
}

func ValidTemplateDescription(s string) (string, error) {
	return cleanBlock("description", s, MaxTemplateDesc)
}

func ValidTemplatePrefix(s string) (string, error) {
	return cleanLine("titlePrefix", s, MaxTemplatePrefix, false)
}

func ValidTemplateBody(s string) (string, error) {
	return cleanBlock("body", s, MaxTemplateBody)
}

// ValidTemplateBrief checks the pieces a template shares with a new issue: type, priority, text limits and
// acceptance criteria, with the same limits an issue has. It returns every fault, not just the first.
func ValidTemplateBrief(typ, priority, context, plan string, acceptance []string) []Problem {
	var out []Problem
	bad := func(field, msg string) { out = append(out, Problem{Field: field, Code: "invalid", Message: msg}) }
	if !ValidType(typ) {
		bad("type", "Unknown issue type; one of "+strings.Join(IssueTypes, ", "))
	}
	if priority != "" && !ValidPriority(priority) {
		bad("priority", "Unknown priority; one of "+strings.Join(Priorities, ", "))
	}
	if len(context) > MaxTextField || !utf8.ValidString(context) {
		bad("context", fmt.Sprintf("context must be valid text of at most %d bytes", MaxTextField))
	}
	if len(plan) > MaxTextField || !utf8.ValidString(plan) {
		bad("validationPlan", fmt.Sprintf("validationPlan must be valid text of at most %d bytes", MaxTextField))
	}
	if len(acceptance) > MaxAcceptance {
		bad("acceptance", fmt.Sprintf("At most %d acceptance criteria", MaxAcceptance))
	}
	for _, a := range acceptance {
		if t := strings.TrimSpace(a); t == "" || len(t) > MaxCriterionLen || !utf8.ValidString(t) {
			bad("acceptance", fmt.Sprintf("Each acceptance criterion must contain 1–%d bytes", MaxCriterionLen))
			break
		}
	}
	return out
}

// CleanAcceptance trims each criterion; the caller has already validated them.
func CleanAcceptance(in []string) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		out = append(out, strings.TrimSpace(a))
	}
	return out
}

// ApplyTemplate fills what a caller left empty from the template. It returns the merged request and the
// faults that stop the template being used as asked. Nothing the caller wrote is overwritten, with one
// exception that is a fault rather than a change: asking for a different issue type than the template is for.
func ApplyTemplate(t Template, in File) (File, []Problem) {
	var problems []Problem
	out := in
	if t.Archived {
		problems = append(problems, Problem{Field: "templateId", Code: "template_archived", Message: "The template " + t.Name + " is archived; restore it or choose another"})
	}
	if in.Type != "" && in.Type != t.Type {
		problems = append(problems, Problem{Field: "type", Code: "template_type_mismatch", Message: "The template " + t.Name + " is for " + t.Type + " issues; leave type empty or choose another template"})
	}
	out.Type = t.Type
	if p := strings.TrimSpace(t.TitlePrefix); p != "" && strings.TrimSpace(in.Title) != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.Title)), strings.ToLower(p)) {
		out.Title = p + " " + strings.TrimSpace(in.Title)
	}
	if in.Description == "" {
		out.Description = t.Body
	}
	if in.Priority == "" {
		out.Priority = t.Priority
	}
	if len(in.Acceptance) == 0 {
		out.Acceptance = append([]string(nil), t.Acceptance...)
	}
	if in.Context == "" {
		out.Context = t.Context
	}
	if in.ValidationPlan == "" {
		out.ValidationPlan = t.ValidationPlan
	}
	if len(t.CustomFields) > 0 {
		merged := map[string]any{}
		for k, v := range t.CustomFields {
			merged[k] = v
		}
		for k, v := range in.CustomFields {
			merged[k] = v // the caller's value wins, including an explicit null that clears it
		}
		out.CustomFields = merged
	}
	if in.ProjectID == "" && t.ProjectID != nil {
		out.ProjectID = *t.ProjectID
	}
	return out, problems
}
