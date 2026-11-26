package extimport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func validStamp(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func httpsURL(s string) bool {
	if len(s) > 500 || strings.ContainsAny(s, " \\\x00\r\n") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// objects reads a payload as a list of JSON objects. A payload that is one array, an array of arrays (what
// `gh api --paginate --slurp` writes) or an object holding the list under one of keys is accepted.
func objects(payload json.RawMessage, keys ...[]string) ([]json.RawMessage, error) {
	p := bytes.TrimSpace(payload)
	if len(p) > MaxPayloadBytes {
		return nil, fmt.Errorf("the file is %d bytes; at most %d can be read", len(p), MaxPayloadBytes)
	}
	if len(p) == 0 {
		return nil, fmt.Errorf("the file is empty")
	}
	var out []json.RawMessage
	switch p[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(p, &items); err != nil {
			return nil, fmt.Errorf("the file is not valid JSON: %v", err)
		}
		for _, it := range items {
			t := bytes.TrimSpace(it)
			if len(t) > 0 && t[0] == '[' { // one level of paging
				var inner []json.RawMessage
				if err := json.Unmarshal(t, &inner); err != nil {
					return nil, fmt.Errorf("the file is not valid JSON: %v", err)
				}
				out = append(out, inner...)
			} else {
				out = append(out, it)
			}
		}
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(p, &obj); err != nil {
			return nil, fmt.Errorf("the file is not valid JSON: %v", err)
		}
		for _, path := range keys {
			cur := obj
			var found json.RawMessage
			ok := true
			for i, k := range path {
				v, has := cur[k]
				if !has {
					ok = false
					break
				}
				if i == len(path)-1 {
					found = v
				} else if err := json.Unmarshal(v, &cur); err != nil {
					ok = false
					break
				}
			}
			if ok {
				return objects(found)
			}
		}
		return nil, fmt.Errorf("the file is an object with no list of issues in it")
	default:
		return nil, fmt.Errorf("the file is not a list of issues")
	}
	if len(out) > MaxRecords {
		return nil, fmt.Errorf("the file holds %d records; at most %d are imported at once, so split it", len(out), MaxRecords)
	}
	return out, nil
}

func str(m map[string]json.RawMessage, k string) string {
	var s string
	if raw, ok := m[k]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func unmappedFrom(m map[string]json.RawMessage, mapped ...string) []string {
	set := map[string]bool{}
	for _, k := range mapped {
		set[k] = true
	}
	var out []string
	for k, v := range m {
		if set[k] || string(bytes.TrimSpace(v)) == "null" {
			continue
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- GitHub ----

var repoFromURL = regexp.MustCompile(`^https://(?:api\.github\.com/repos|github\.com)/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)(?:/|$)`)

// ParseGitHub reads the issue list the REST API returns. ref ("owner/name") is used only for a record that does
// not say which repository it is from.
func ParseGitHub(payload json.RawMessage, ref string) (Parsed, error) {
	items, err := objects(payload)
	if err != nil {
		return Parsed{}, err
	}
	var p Parsed
	seen := map[string]bool{}
	for n, raw := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			p.Skipped = append(p.Skipped, Skip{SourceID: fmt.Sprintf("record %d", n+1), Reason: "it is not an object"})
			continue
		}
		var number int64
		_ = json.Unmarshal(m["number"], &number)
		repo := ""
		for _, k := range []string{"repository_url", "html_url"} {
			if mm := repoFromURL.FindStringSubmatch(str(m, k)); mm != nil {
				repo = mm[1] + "/" + mm[2]
				break
			}
		}
		if repo == "" {
			repo = ref
		}
		if repo == "" || number <= 0 {
			p.Skipped = append(p.Skipped, Skip{SourceID: fmt.Sprintf("record %d", n+1), Reason: "it does not say which repository and issue number it is; name the repository when you import"})
			continue
		}
		id := fmt.Sprintf("%s:%s#%d", GitHub, repo, number)
		if _, pr := m["pull_request"]; pr {
			p.Skipped = append(p.Skipped, Skip{SourceID: id, Reason: "it is a pull request, not an issue"})
			continue
		}
		if seen[id] {
			p.Skipped = append(p.Skipped, Skip{SourceID: id, Reason: "it appears twice in the file"})
			continue
		}
		seen[id] = true
		it := Issue{Source: GitHub, SourceID: id, Ref: fmt.Sprintf("%s#%d", repo, number), URL: str(m, "html_url"), Title: str(m, "title"), Body: str(m, "body"),
			CreatedAt: str(m, "created_at"), UpdatedAt: str(m, "updated_at"), Raw: append(json.RawMessage{}, raw...)}
		switch strings.ToLower(str(m, "state")) {
		case "open":
			it.State, it.Kind = "open", "open"
		case "closed":
			if strings.EqualFold(str(m, "state_reason"), "not_planned") {
				it.State, it.Kind = "closed:not_planned", "canceled"
			} else {
				it.State, it.Kind = "closed", "done"
			}
		default:
			it.Problems = append(it.Problems, fmt.Sprintf("its state %q is not open or closed", str(m, "state")))
		}
		var labels []json.RawMessage
		_ = json.Unmarshal(m["labels"], &labels)
		for _, l := range labels {
			var s string
			if json.Unmarshal(l, &s) == nil && s != "" {
				it.Labels = append(it.Labels, s)
				continue
			}
			var o struct{ Name string }
			if json.Unmarshal(l, &o) == nil && o.Name != "" {
				it.Labels = append(it.Labels, o.Name)
			}
		}
		for _, l := range it.Labels {
			if pr := priorityFromLabel(l); pr != "" && it.Priority == "" {
				it.Priority = pr
			}
		}
		var as []struct{ Login string }
		_ = json.Unmarshal(m["assignees"], &as)
		for _, a := range as {
			if a.Login != "" {
				it.Assignees = append(it.Assignees, a.Login)
			}
		}
		if len(it.Assignees) == 0 {
			var one struct{ Login string }
			if json.Unmarshal(m["assignee"], &one) == nil && one.Login != "" {
				it.Assignees = append(it.Assignees, one.Login)
			}
		}
		var user struct{ Login string }
		_ = json.Unmarshal(m["user"], &user)
		it.Creator = user.Login
		it.Unmapped = unmappedFrom(m, "number", "html_url", "repository_url", "title", "body", "state", "state_reason", "labels", "assignees", "assignee", "user", "created_at", "updated_at")
		it.Unmapped = withoutNoise(it.Unmapped, "id", "node_id", "url", "labels_url", "comments_url", "events_url", "author_association", "closed_at", "timeline_url")
		if len(it.Labels) > 0 {
			it.Unmapped = append(it.Unmapped, "labels (kept in the record; only type and priority are read from them)")
		}
		finish(&it)
		p.Issues = append(p.Issues, it)
	}
	return p, nil
}

// withoutNoise drops fields that are bookkeeping of the source's own, not information about the work.
func withoutNoise(list []string, noise ...string) []string {
	drop := map[string]bool{}
	for _, n := range noise {
		drop[n] = true
	}
	out := list[:0]
	for _, x := range list {
		if !drop[x] {
			out = append(out, x)
		}
	}
	return out
}

// ---- Linear ----

type linearPerson struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (p linearPerson) key() string {
	if p.Email != "" {
		return p.Email
	}
	return p.Name
}

// ParseLinear reads Linear's issue nodes, as a list, as {"nodes": [...]}, or as a whole GraphQL answer.
func ParseLinear(payload json.RawMessage) (Parsed, error) {
	items, err := objects(payload, []string{"data", "issues", "nodes"}, []string{"issues", "nodes"}, []string{"nodes"})
	if err != nil {
		return Parsed{}, err
	}
	var p Parsed
	seen := map[string]bool{}
	for n, raw := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			p.Skipped = append(p.Skipped, Skip{SourceID: fmt.Sprintf("record %d", n+1), Reason: "it is not an object"})
			continue
		}
		uid := str(m, "id")
		if uid == "" {
			p.Skipped = append(p.Skipped, Skip{SourceID: fmt.Sprintf("record %d", n+1), Reason: "it has no id"})
			continue
		}
		id := Linear + ":" + uid
		if seen[id] {
			p.Skipped = append(p.Skipped, Skip{SourceID: id, Reason: "it appears twice in the file"})
			continue
		}
		seen[id] = true
		ident := str(m, "identifier")
		ref := ident
		if ref == "" {
			ref = uid
		}
		it := Issue{Source: Linear, SourceID: id, Ref: ref, Alias: strings.ToUpper(ident), URL: str(m, "url"), Title: str(m, "title"), Body: str(m, "description"),
			CreatedAt: str(m, "createdAt"), UpdatedAt: str(m, "updatedAt"), Raw: append(json.RawMessage{}, raw...)}
		var state struct{ Name, Type string }
		_ = json.Unmarshal(m["state"], &state)
		it.State = state.Name
		if it.State == "" {
			it.State = state.Type
		}
		switch strings.ToLower(state.Type) {
		case "completed":
			it.Kind = "done"
		case "canceled", "cancelled":
			it.Kind = "canceled"
		case "triage", "backlog", "unstarted", "started":
			it.Kind, it.StartedAtSource = "open", strings.EqualFold(state.Type, "started")
		default:
			it.Problems = append(it.Problems, fmt.Sprintf("its state type %q is not one Linear defines", state.Type))
		}
		var prio float64
		if json.Unmarshal(m["priority"], &prio) == nil {
			it.Priority = map[int]string{1: domain.PriorityUrgent, 2: domain.PriorityHigh, 3: domain.PriorityMedium, 4: domain.PriorityLow}[int(prio)]
		}
		var labels struct{ Nodes []struct{ Name string } }
		if json.Unmarshal(m["labels"], &labels) == nil {
			for _, l := range labels.Nodes {
				if l.Name != "" {
					it.Labels = append(it.Labels, l.Name)
				}
			}
		} else {
			var plain []struct{ Name string }
			if json.Unmarshal(m["labels"], &plain) == nil {
				for _, l := range plain {
					if l.Name != "" {
						it.Labels = append(it.Labels, l.Name)
					}
				}
			}
		}
		var assignee, creator linearPerson
		_ = json.Unmarshal(m["assignee"], &assignee)
		_ = json.Unmarshal(m["creator"], &creator)
		if k := assignee.key(); k != "" {
			it.Assignees = append(it.Assignees, k)
		}
		it.Creator = creator.key()
		var parent struct{ ID string }
		_ = json.Unmarshal(m["parent"], &parent)
		if parent.ID != "" {
			it.ParentSourceID = Linear + ":" + parent.ID
		}
		it.Unmapped = unmappedFrom(m, "id", "identifier", "url", "title", "description", "state", "priority", "labels", "assignee", "creator", "parent", "createdAt", "updatedAt")
		it.Unmapped = withoutNoise(it.Unmapped, "team", "number", "priorityLabel", "archivedAt", "completedAt", "canceledAt", "startedAt")
		if len(it.Labels) > 0 {
			it.Unmapped = append(it.Unmapped, "labels (kept in the record; only type and priority are read from them)")
		}
		finish(&it)
		p.Issues = append(p.Issues, it)
	}
	return p, nil
}

// Parse reads a payload for a source.
func Parse(source string, payload json.RawMessage, ref string) (Parsed, error) {
	switch source {
	case GitHub:
		return ParseGitHub(payload, ref)
	case Linear:
		return ParseLinear(payload)
	}
	return Parsed{}, fmt.Errorf("Tiimi cannot import from %q", source)
}
