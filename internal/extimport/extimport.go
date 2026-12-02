// Package extimport turns what an external tracker returned into Tiimi's terms (B049).
//
// It is pure: bytes in, normalised records and decisions out. It opens no connection and reads no file; the
// caller hands it a JSON payload that a person exported (for GitHub, the REST API's issue list; for Linear, its
// GraphQL issue nodes). That is deliberate: the part of an import that decides what is true about the work
// (mapping, identity, dedupe, what is lost) does not depend on how the payload was fetched.
//
// Rules that hold throughout:
//   - Nothing is lost silently. A record that cannot be imported whole is skipped, with its reason; a field
//     with nowhere to go is listed as unmapped and kept in the record; nothing is truncated.
//   - Nothing is invented. People are never created from names, and an unmapped person is kept as text.
//   - Nothing is promoted. An import never produces Ready, In progress or In review work: those need
//     readiness, a claim or evidence, which an external tracker cannot supply.
package extimport

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tiimihq/tk/internal/domain"
)

// Sources.
const (
	GitHub = "github"
	Linear = "linear"
)

// Limits.
const (
	MaxPayloadBytes = 16 << 20
	MaxRecords      = 5000
	MaxRawBytes     = 256 << 10
	MaxTitleBytes   = 500
	MaxBodyBytes    = 100000
	MaxSourceIDLen  = 200
)

// Source describes what Tiimi can do with an external tracker, honestly.
type Source struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Supported bool     `json:"supported"`
	How       string   `json:"how"`
	Steps     []string `json:"steps,omitempty"`   // what a person does, in order, to bring work in
	Command   string   `json:"command,omitempty"` // the one command that saves the file, to copy as it is
	Limits    []string `json:"limits"`
}

// Sources lists every tracker Tiimi knows about, including the ones it cannot import, so a person is told so
// instead of finding a gap.
func Sources() []Source {
	return []Source{
		{ID: GitHub, Name: "GitHub Issues", Supported: true,
			How:     "From a file you save: the issue list the GitHub REST API returns. Tiimi reads the file; it does not connect to GitHub.",
			Command: `gh api "repos/OWNER/REPO/issues?state=all&per_page=100" --paginate --slurp > github-issues.json`,
			Steps: []string{
				"Install GitHub's command line (gh) and sign in with: gh auth login. Only you and GitHub are involved; Tiimi never sees the sign-in.",
				"Replace OWNER/REPO in the command below and run it in a terminal. state=all includes closed issues (GitHub lists only open ones otherwise), and --slurp makes the pages one valid file. Pull requests come along in GitHub's list; Tiimi skips them and says how many.",
				"Choose the saved file under \"Import a file\" below, and type OWNER/REPO if it asks.",
				"Read the preview. Nothing has been written yet. Say where each state lands and who owns an assignee's issues if you want to; the preview updates.",
				"Confirm. Open issues arrive in Triage and closed ones as Done or Canceled. To start work on one, open it and make it Ready; imported work is never claimable until you do.",
			},
			Limits: []string{"Pull requests in the list are skipped and counted.", "Comments, reactions, milestones, projects and timeline events are kept in the record but not imported.",
				"Labels are not imported as labels: they choose the type and priority, and are otherwise kept in the record.", "Assignees become owners only where you map them to a person; they are never created as people.",
				"Closed issues are imported as Done or Canceled history, never as work to do."}},
		{ID: Linear, Name: "Linear", Supported: true,
			How:     "From a file you save: the issues Linear's GraphQL API returns. Tiimi reads the file; it does not connect to Linear.",
			Command: `LINEAR_API_KEY=your-key python3 scripts/linear-export.py --out linear.json`,
			Steps: []string{
				"In Linear, open Settings, then Account, then Security & access, and create a personal API key. Read access is enough. Keep it to yourself; it is used only by the next step and Tiimi never sees it.",
				"Get scripts/linear-export.py from the Tiimi repository. It uses only Python 3, reads your issues from Linear, changes nothing there, and writes one file (readable by you only). Add --team KEY (the letters before the number, such as ENG) to save one team, or to split a workspace of more than 5,000 issues.",
				"Run the command below with your key. It saves linear.json.",
				"Choose that file under \"Import a file\" below and read the preview. Nothing has been written yet. Linear's In Progress issues arrive in Triage, not In progress; say who owns an assignee's issues if you want to.",
				"Confirm. Then open the issues you want worked on and make them Ready; imported work is never claimable until you do.",
			},
			Limits: []string{"Comments, attachments, cycles, estimates, relations and sub-issue ordering are kept in the record but not imported.", "A parent is linked when the parent is in the same file or was imported before.",
				"Assignees become owners only where you map them to a person.", "A state is imported as Triage (open), Done or Canceled; \"started\" is noted but never becomes In progress."}},
		{ID: "jira", Name: "Jira", Supported: false,
			How:    "The tk command line keeps working with Jira as it always did (tk mode jira); that path is unchanged.",
			Limits: []string{"No Jira field, status or sprint mapping exists in Tiimi, so nothing is guessed: an import would lose most of what Jira holds."}},
		{ID: "paperclip", Name: "Paperclip", Supported: false,
			How:    "The tk command line keeps working with a Paperclip server through its bridge plugin; that path is unchanged.",
			Limits: []string{"Paperclip's work model has no mapping in Tiimi, so nothing is guessed."}},
	}
}

// SourceByID finds a source.
func SourceByID(id string) (Source, bool) {
	for _, s := range Sources() {
		if s.ID == id {
			return s, true
		}
	}
	return Source{}, false
}

// Issue is one external issue in a normal form.
type Issue struct {
	Source   string
	SourceID string // globally unique: "github:owner/repo#12", "linear:<uuid>"
	Ref      string // what a person recognises: "owner/repo#12", "ENG-12"
	Alias    string // a Tiimi alias to register (Linear's identifier), or ""
	URL      string
	Title    string
	Body     string
	// State is the source's own word for the state ("open", "closed", "closed:not_planned", or a Linear state name).
	State string
	// Kind is what the state means: "open", "done" or "canceled".
	Kind string
	// StartedAtSource is true when the source calls the work started. It is recorded and never becomes In progress.
	StartedAtSource bool
	Labels          []string
	Assignees       []string // email where the source gives one, otherwise a login or name
	Creator         string
	// Priority is the source's own priority already in Tiimi's words, or "".
	Priority       string
	CreatedAt      string
	UpdatedAt      string
	ParentSourceID string
	Raw            json.RawMessage
	// Unmapped names the fields of the raw record that have no home in Tiimi.
	Unmapped []string
	// Problems are reasons the record cannot be imported whole. A record with any is skipped.
	Problems []string
}

// Skip is a record that was read but cannot be imported, with why.
type Skip struct {
	SourceID string `json:"sourceId"`
	Reason   string `json:"reason"`
}

// Parsed is what a payload held.
type Parsed struct {
	Issues   []Issue
	Skipped  []Skip
	Warnings []string
}

func tidy(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

// finish applies the limits every source shares. A record that breaks one is marked, never shortened.
func finish(it *Issue) {
	it.Title = tidy(it.Title)
	switch {
	case it.Title == "":
		it.Problems = append(it.Problems, "it has no title")
	case len(it.Title) > MaxTitleBytes:
		it.Problems = append(it.Problems, fmt.Sprintf("its title is %d bytes; Tiimi holds at most %d, and Tiimi will not shorten it", len(it.Title), MaxTitleBytes))
	}
	if !utf8.ValidString(it.Body) {
		it.Problems = append(it.Problems, "its text is not valid UTF-8")
	} else if len(it.Body) > MaxBodyBytes {
		it.Problems = append(it.Problems, fmt.Sprintf("its description is %d bytes; Tiimi holds at most %d, and Tiimi will not shorten it", len(it.Body), MaxBodyBytes))
	}
	if len(it.Raw) > MaxRawBytes {
		it.Problems = append(it.Problems, fmt.Sprintf("the record is %d bytes; at most %d can be kept", len(it.Raw), MaxRawBytes))
	}
	if len(it.SourceID) > MaxSourceIDLen {
		it.Problems = append(it.Problems, "its identity is too long")
	}
	if it.CreatedAt != "" && !validStamp(it.CreatedAt) {
		it.CreatedAt = ""
	}
	if it.UpdatedAt != "" && !validStamp(it.UpdatedAt) {
		it.UpdatedAt = ""
	}
	if it.URL != "" && !httpsURL(it.URL) {
		it.URL = ""
	}
	sort.Strings(it.Unmapped)
}

// ---- mapping ----

// Mapping is a person's choices for how external values land. Every part is optional.
type Mapping struct {
	// ProjectID links every imported issue to one project.
	ProjectID string `json:"projectId,omitempty"`
	// Statuses maps the source's state word (case-insensitive) to draft, triage, done or canceled.
	Statuses map[string]string `json:"statuses,omitempty"`
	// Identities maps an assignee's email, login or name (case-insensitive) to a person (a human actor id).
	Identities map[string]string `json:"identities,omitempty"`
	// Types maps a label (case-insensitive) to an issue type.
	Types map[string]string `json:"types,omitempty"`
	// Priorities maps a label (case-insensitive) to a priority.
	Priorities map[string]string `json:"priorities,omitempty"`
}

// allowedImportStatuses are the only statuses an import can produce: the others need a claim, readiness or evidence.
var allowedImportStatuses = []string{domain.StatusDraft, domain.StatusTriage, domain.StatusDone, domain.StatusCanceled}

// Validate checks a mapping's values and returns every fault.
func (m Mapping) Validate() []string {
	var out []string
	for k, v := range m.Statuses {
		if !contains(allowedImportStatuses, v) {
			out = append(out, fmt.Sprintf("status %q cannot map to %q: an import produces only %s (work becomes Ready, In progress or In review through readiness, a claim and review, not an import)", k, v, strings.Join(allowedImportStatuses, ", ")))
		}
	}
	for k, v := range m.Types {
		if !domain.ValidType(v) {
			out = append(out, fmt.Sprintf("label %q cannot map to the unknown type %q", k, v))
		}
	}
	for k, v := range m.Priorities {
		if !domain.ValidPriority(v) {
			out = append(out, fmt.Sprintf("label %q cannot map to the unknown priority %q", k, v))
		}
	}
	for k, v := range m.Identities {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			out = append(out, "an identity mapping needs both an external name and a person")
		}
	}
	if len(m.Statuses)+len(m.Identities)+len(m.Types)+len(m.Priorities) > 500 {
		out = append(out, "a mapping holds at most 500 entries")
	}
	sort.Strings(out)
	return out
}

func lower(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out
}

// Mapped is how one issue lands in Tiimi.
type Mapped struct {
	Status   string
	Type     string
	Priority string
	// StatusRule says where the status came from: "default" or "your mapping".
	StatusRule string
	// OwnerID is the person an assignee was mapped to ("" when none was); OwnedBy is which assignee.
	OwnerID string
	OwnedBy string
	// Unmapped are assignees that were not mapped to a person.
	UnmappedPeople []string
}

// Map applies the defaults and the person's mapping to one issue.
func Map(it Issue, m Mapping) Mapped {
	out := Mapped{StatusRule: "default"}
	switch it.Kind {
	case "done":
		out.Status = domain.StatusDone
	case "canceled":
		out.Status = domain.StatusCanceled
	default:
		out.Status = domain.StatusTriage
	}
	if v, ok := lower(m.Statuses)[strings.ToLower(it.State)]; ok && contains(allowedImportStatuses, v) {
		out.Status, out.StatusRule = v, "your mapping"
	}
	types, prios := lower(m.Types), lower(m.Priorities)
	out.Type, out.Priority = domain.TypeTask, it.Priority
	typeSet := false
	for _, l := range it.Labels {
		key := strings.ToLower(l)
		if v, ok := types[key]; ok && domain.ValidType(v) && !typeSet {
			out.Type, typeSet = v, true
		}
		if v, ok := prios[key]; ok && domain.ValidPriority(v) {
			out.Priority = v
		}
	}
	if !typeSet {
		out.Type = typeFromLabels(it.Labels)
	}
	if out.Priority == "" {
		out.Priority = domain.PriorityUnprioritized
	}
	ids := lower(m.Identities)
	for _, a := range it.Assignees {
		if actor, ok := ids[strings.ToLower(a)]; ok && actor != "" && out.OwnerID == "" {
			out.OwnerID, out.OwnedBy = actor, a
		} else {
			out.UnmappedPeople = append(out.UnmappedPeople, a)
		}
	}
	return out
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
}

// typeFromLabels is the default: a label that names a kind of work chooses it, otherwise the work is a task.
func typeFromLabels(labels []string) string {
	for _, l := range labels {
		for _, w := range words(l) {
			switch w {
			case "bug", "defect", "regression":
				return domain.TypeBug
			}
		}
	}
	for _, l := range labels {
		for _, w := range words(l) {
			switch w {
			case "spike", "research", "investigation":
				return domain.TypeSpike
			case "epic":
				return domain.TypeEpic
			case "feature", "enhancement", "story":
				return domain.TypeStory
			}
		}
	}
	return domain.TypeTask
}

// priorityFromLabel reads "priority: high", "priority/urgent" and the like. Anything else is not a priority.
func priorityFromLabel(l string) string {
	w := words(l)
	if len(w) == 2 && w[0] == "priority" {
		switch w[1] {
		case "urgent", "critical":
			return domain.PriorityUrgent
		case "high", "medium", "low":
			return w[1]
		}
	}
	return ""
}

// ---- decisions ----

// Action is what an import does with one record.
const (
	ActionCreate    = "create"
	ActionUpdate    = "update"
	ActionUnchanged = "unchanged"
	ActionConflict  = "conflict"
	ActionSkip      = "skip"
)

// Known is what the workspace already holds about a source record.
type Known struct {
	Hash             string
	IssueID          string
	ImportedRevision int64
	IssueRevision    int64
}

// Decide chooses the action for a record. The rules are the point of the feature:
//   - A repeat of the same payload changes nothing (unchanged).
//   - A record that changed at the source is applied only to an issue nobody has touched since it was imported
//     (its revision is still the one the import left). Otherwise it is a conflict: Tiimi's copy is kept, the
//     newer source copy is kept in the record, and the person is told. Local work is never overwritten.
//   - A record that cannot be imported whole is skipped, with its reason.
func Decide(it Issue, hash string, known *Known) (action, reason string) {
	if len(it.Problems) > 0 {
		return ActionSkip, strings.Join(it.Problems, "; ")
	}
	if known == nil {
		return ActionCreate, ""
	}
	if known.Hash == hash {
		return ActionUnchanged, ""
	}
	if known.IssueRevision == known.ImportedRevision {
		return ActionUpdate, "changed at the source; Tiimi's copy has not been edited since it was imported"
	}
	return ActionConflict, "changed at the source, but Tiimi's copy was edited after it was imported, so Tiimi's copy is kept"
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
