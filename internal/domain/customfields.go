package domain

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Typed custom fields (B028). Pure rules: what a definition is, what a value of each type may be, and when a
// field is required. A custom field extends an issue; it never replaces a core field, and nothing in a custom
// value can grant access, approval or budget (permissions come from the core model, never from a field).

const (
	FieldText        = "text"
	FieldNumber      = "number"
	FieldBoolean     = "boolean"
	FieldDate        = "date"
	FieldSelect      = "select"
	FieldMultiSelect = "multi_select"
	FieldURL         = "url"
)

var FieldTypes = []string{FieldText, FieldNumber, FieldBoolean, FieldDate, FieldSelect, FieldMultiSelect, FieldURL}

const (
	MaxFieldsPerWorkspace = 100
	MaxFieldLabel         = 60
	MaxFieldDescription   = 500
	MaxFieldOptions       = 100
	MaxOptionLabel        = 60
	MaxTextValue          = 2000
	MaxURLValue           = 2000
	MaxMultiValues        = 50
	MaxNumberValue        = 1e12
	// CustomRequirementPrefix names a custom field in readiness output: customFields.<field id>.
	CustomRequirementPrefix = "customFields."
)

func ValidFieldType(t string) bool { return in(FieldTypes, t) }

type FieldOption struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Archived bool   `json:"archived"`
}

// RequiredWhen is the whole rule language: a field can be required when an issue enters Ready, optionally only
// for work executed by a person or by an agent. There are no expressions and no scripts.
type RequiredWhen struct {
	OnReady      bool   `json:"onReady"`
	ExecutorKind string `json:"executorKind,omitempty"` // "", "human" or "agent"
}

type FieldDef struct {
	ID          string        `json:"id"`
	Label       string        `json:"label"`
	Description string        `json:"description"`
	Type        string        `json:"type"`
	Options     []FieldOption `json:"options"`
	Default     any           `json:"default"`
	// IssueTypes limits which issue types carry the field; empty means all.
	IssueTypes []string      `json:"issueTypes"`
	Required   *RequiredWhen `json:"required"`
	// AgentEditable false means agents can read the field but not change it.
	AgentEditable bool   `json:"agentEditable"`
	Archived      bool   `json:"archived"`
	Revision      int64  `json:"revision,string"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// AppliesTo says whether an issue of this type carries the field.
func (d FieldDef) AppliesTo(issueType string) bool {
	return len(d.IssueTypes) == 0 || in(d.IssueTypes, issueType)
}

func (d FieldDef) Option(id string) (FieldOption, bool) {
	for _, o := range d.Options {
		if o.ID == id {
			return o, true
		}
	}
	return FieldOption{}, false
}

type OptionInput struct {
	Label string `json:"label"`
}

type CreateField struct {
	OperationID   string        `json:"operationId"`
	Label         string        `json:"label"`
	Description   string        `json:"description,omitempty"`
	Type          string        `json:"type"`
	Options       []OptionInput `json:"options,omitempty"`
	Default       any           `json:"default,omitempty"`
	IssueTypes    []string      `json:"issueTypes,omitempty"`
	Required      *RequiredWhen `json:"required,omitempty"`
	AgentEditable *bool         `json:"agentEditable,omitempty"` // default true
}

// UpdateField changes a definition. The type is fixed at creation: changing it would reinterpret stored
// values, so a field whose type was wrong is archived and replaced instead.
type UpdateField struct {
	OperationID      string  `json:"operationId"`
	ID               string  `json:"id"`
	ExpectedRevision int64   `json:"expectedRevision,string"`
	Label            *string `json:"label,omitempty"`
	Description      *string `json:"description,omitempty"`
	// Default sets the default; ClearDefault removes it.
	Default       any           `json:"default,omitempty"`
	ClearDefault  bool          `json:"clearDefault,omitempty"`
	IssueTypes    *[]string     `json:"issueTypes,omitempty"`
	Required      *RequiredWhen `json:"required,omitempty"`
	ClearRequired bool          `json:"clearRequired,omitempty"`
	AgentEditable *bool         `json:"agentEditable,omitempty"`
	// Option changes: new options by label, renames and archive/restore by stable option ID.
	AddOptions     []OptionInput     `json:"addOptions,omitempty"`
	RenameOptions  map[string]string `json:"renameOptions,omitempty"`
	ArchiveOptions []string          `json:"archiveOptions,omitempty"`
	RestoreOptions []string          `json:"restoreOptions,omitempty"`
}

type FieldRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
}

type FieldEvent struct {
	ID      int64  `json:"id,string"`
	FieldID string `json:"fieldId"`
	At      string `json:"at"`
	ActorID string `json:"actorId"`
	Kind    string `json:"kind"`
	Detail  any    `json:"detail"`
}

func fieldProblem(field, msg string) error { return Fail("validation_failed", msg, field) }

// ValidateFieldText checks a label or description.
func ValidateFieldText(label, description string) error {
	l := strings.TrimSpace(label)
	switch {
	case l == "" || len(l) > MaxFieldLabel || hasControl(l):
		return fieldProblem("label", fmt.Sprintf("label is required, at most %d characters", MaxFieldLabel))
	case len(description) > MaxFieldDescription || strings.ContainsRune(description, 0):
		return fieldProblem("description", fmt.Sprintf("description is at most %d characters", MaxFieldDescription))
	}
	return nil
}

func ValidateOptionLabel(label string) error {
	l := strings.TrimSpace(label)
	if l == "" || len(l) > MaxOptionLabel || hasControl(l) {
		return fieldProblem("options", fmt.Sprintf("an option label is required, at most %d characters", MaxOptionLabel))
	}
	return nil
}

// ValidateRequired checks a requirement rule.
func ValidateRequired(r *RequiredWhen) error {
	if r == nil {
		return nil
	}
	if !r.OnReady {
		return fieldProblem("required", "a requirement must apply when an issue enters Ready (onReady: true)")
	}
	if r.ExecutorKind != "" && r.ExecutorKind != "human" && r.ExecutorKind != "agent" {
		return fieldProblem("required", "executorKind must be human or agent, or omitted for any executor")
	}
	return nil
}

// ValidateFieldIssueTypes checks and normalizes the issue types a field applies to.
func ValidateFieldIssueTypes(types []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range types {
		if !ValidType(t) {
			return nil, fieldProblem("issueTypes", "unknown issue type "+t)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, nil
}

// IsEmptyValue is whether a stored value counts as "not filled in". A boolean false is a real answer.
func IsEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case []string:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

// NormalizeValue checks a value against its definition and returns the form that is stored. A nil result
// means "cleared". Only active options can be chosen.
func NormalizeValue(d FieldDef, v any) (any, error) {
	field := CustomRequirementPrefix + d.ID
	bad := func(msg string) (any, error) { return nil, Fail("validation_failed", d.Label+": "+msg, field) }
	if IsEmptyValue(v) {
		return nil, nil
	}
	switch d.Type {
	case FieldText:
		s, ok := v.(string)
		if !ok {
			return bad("expected text")
		}
		if len(s) > MaxTextValue || strings.ContainsRune(s, 0) {
			return bad(fmt.Sprintf("text is at most %d characters", MaxTextValue))
		}
		return s, nil
	case FieldNumber:
		f, ok := v.(float64)
		if !ok {
			if n, isInt := v.(int); isInt {
				f, ok = float64(n), true
			}
		}
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return bad("expected a number")
		}
		if math.Abs(f) > MaxNumberValue {
			return bad("number is too large")
		}
		return f, nil
	case FieldBoolean:
		b, ok := v.(bool)
		if !ok {
			return bad("expected true or false")
		}
		return b, nil
	case FieldDate:
		s, ok := v.(string)
		if !ok {
			return bad("expected a date as YYYY-MM-DD")
		}
		t, err := time.Parse("2006-01-02", s)
		if err != nil || t.Format("2006-01-02") != s {
			return bad("expected a real date as YYYY-MM-DD")
		}
		return s, nil
	case FieldURL:
		s, ok := v.(string)
		if !ok {
			return bad("expected a web address")
		}
		u, err := url.Parse(s)
		if err != nil || len(s) > MaxURLValue || strings.ContainsAny(s, " \t\r\n") || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("expected an http or https address")
		}
		return s, nil
	case FieldSelect:
		s, ok := v.(string)
		if !ok {
			return bad("expected one option ID")
		}
		o, found := d.Option(s)
		if !found || o.Archived {
			return bad("not an available option; choose one of " + activeOptionIDs(d))
		}
		return s, nil
	case FieldMultiSelect:
		list, ok := toStrings(v)
		if !ok {
			return bad("expected a list of option IDs")
		}
		if len(list) > MaxMultiValues {
			return bad(fmt.Sprintf("at most %d options", MaxMultiValues))
		}
		out := []string{}
		seen := map[string]bool{}
		for _, s := range list {
			o, found := d.Option(s)
			if !found || o.Archived {
				return bad("not an available option: " + s + "; choose from " + activeOptionIDs(d))
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		sort.Strings(out)
		return out, nil
	}
	return bad("unsupported field type")
}

func toStrings(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

func activeOptionIDs(d FieldDef) string {
	var ids []string
	for _, o := range d.Options {
		if !o.Archived {
			ids = append(ids, o.ID)
		}
	}
	return strings.Join(ids, ", ")
}

// CustomRequirements lists the custom fields an issue is missing for entering Ready. executorKind is "" when
// no executor is chosen; a rule limited to one kind of executor does not apply until there is one.
func CustomRequirements(defs []FieldDef, i Issue, executorKind string) []Requirement {
	var out []Requirement
	for _, d := range defs {
		if d.Archived || d.Required == nil || !d.Required.OnReady || !d.AppliesTo(i.Type) {
			continue
		}
		if d.Required.ExecutorKind != "" && d.Required.ExecutorKind != executorKind {
			continue
		}
		if !IsEmptyValue(i.CustomFields[d.ID]) {
			continue
		}
		who := ""
		if d.Required.ExecutorKind != "" {
			who = " when " + map[string]string{"human": "a person", "agent": "an agent"}[d.Required.ExecutorKind] + " executes it"
		}
		out = append(out, Requirement{Field: CustomRequirementPrefix + d.ID, Code: "required",
			Message:    d.Label + " is required before this can be Ready" + who,
			Suggestion: "Set customFields." + d.ID + " (" + d.Label + ", " + d.Type + ")"})
	}
	return out
}

// FieldList is the workspace's definitions with a revision that increases whenever any definition changes, so
// an agent can tell whether the schema it learned is still current.
type FieldList struct {
	Fields         []FieldDef `json:"fields"`
	SchemaRevision int64      `json:"schemaRevision,string"`
}
