package extimport

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

const ghIssue = `{"id":1,"node_id":"I_1","number":12,"html_url":"https://github.com/acme/web/issues/12","repository_url":"https://api.github.com/repos/acme/web","title":"Crash on save","body":"Steps:\n1. open","state":"open","state_reason":null,
 "labels":[{"name":"bug"},{"name":"priority: high"}],"assignees":[{"login":"alice"},{"login":"bob"}],"user":{"login":"carol"},"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-02-03T04:05:06Z",
 "milestone":{"title":"v1"},"comments":4,"reactions":{"+1":2},"locked":false}`

func gh(t *testing.T, payload string) Parsed {
	t.Helper()
	p, err := ParseGitHub(json.RawMessage(payload), "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAGitHubIssueIsReadAndEverythingUnusedIsNamed(t *testing.T) {
	p := gh(t, "["+ghIssue+"]")
	if len(p.Issues) != 1 || len(p.Skipped) != 0 {
		t.Fatalf("%+v", p)
	}
	it := p.Issues[0]
	if it.SourceID != "github:acme/web#12" || it.Ref != "acme/web#12" || it.Title != "Crash on save" || it.Body != "Steps:\n1. open" || it.State != "open" || it.Kind != "open" ||
		it.Priority != "high" || it.Creator != "carol" || strings.Join(it.Assignees, ",") != "alice,bob" || strings.Join(it.Labels, ",") != "bug,priority: high" ||
		it.URL != "https://github.com/acme/web/issues/12" || it.CreatedAt != "2026-01-02T03:04:05Z" || len(it.Problems) != 0 {
		t.Fatalf("%+v", it)
	}
	// What has no home in Tiimi is named, so nothing is lost without anyone knowing.
	got := strings.Join(it.Unmapped, "|")
	for _, want := range []string{"comments", "locked", "milestone", "reactions", "labels (kept in the record"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not listed as unmapped: %s", want, got)
		}
	}
	for _, not := range []string{"title|", "state|", "number"} {
		if strings.Contains(got, not) {
			t.Errorf("%q was reported unmapped but is mapped", not)
		}
	}
	// The raw record is kept verbatim.
	var m map[string]any
	if json.Unmarshal(it.Raw, &m) != nil || m["comments"].(float64) != 4 {
		t.Fatalf("%s", it.Raw)
	}
}

func TestGitHubStatesAndWhereTheyLand(t *testing.T) {
	cases := map[string][2]string{
		`"state":"open"`:   {"open", "open"},
		`"state":"closed"`: {"closed", "done"},
		`"state":"closed","state_reason":"completed"`:   {"closed", "done"},
		`"state":"closed","state_reason":"not_planned"`: {"closed:not_planned", "canceled"},
		`"state":"OPEN"`: {"open", "open"},
	}
	for body, want := range cases {
		p := gh(t, `[{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":"t",`+body+`}]`)
		if p.Issues[0].State != want[0] || p.Issues[0].Kind != want[1] {
			t.Errorf("%s: %+v", body, p.Issues[0])
		}
	}
	p := gh(t, `[{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":"t","state":"merged"}]`)
	if len(p.Issues[0].Problems) == 0 {
		t.Fatal("an unknown state must be a problem, not a guess")
	}
}

func TestPullRequestsDuplicatesAndRecordsWithoutAnIdentityAreSkippedWithAReason(t *testing.T) {
	pr := `{"number":5,"repository_url":"https://api.github.com/repos/a/b","title":"A PR","state":"open","pull_request":{"url":"x"}}`
	dup := `{"number":7,"repository_url":"https://api.github.com/repos/a/b","title":"Twice","state":"open"}`
	noRepo := `{"number":8,"title":"No repo","state":"open"}`
	p := gh(t, "["+pr+","+dup+","+dup+","+noRepo+",7,\"x\"]")
	if len(p.Issues) != 1 || len(p.Skipped) != 5 {
		t.Fatalf("%+v", p)
	}
	reasons := ""
	for _, s := range p.Skipped {
		reasons += s.SourceID + ": " + s.Reason + "\n"
	}
	for _, want := range []string{"pull request", "twice", "which repository", "not an object"} {
		if !strings.Contains(strings.ToLower(reasons), want) {
			t.Errorf("no skip says %q:\n%s", want, reasons)
		}
	}
	// A repository named at import time covers a record that does not say.
	got, err := ParseGitHub(json.RawMessage("["+noRepo+"]"), "acme/web")
	if err != nil || len(got.Issues) != 1 || got.Issues[0].SourceID != "github:acme/web#8" {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestPagedOutputFromTheCLIIsFlattened(t *testing.T) {
	a := `{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":"a","state":"open"}`
	b := `{"number":2,"repository_url":"https://api.github.com/repos/a/b","title":"b","state":"open"}`
	p := gh(t, "[["+a+"],["+b+"]]")
	if len(p.Issues) != 2 {
		t.Fatalf("%+v", p)
	}
}

func TestNothingIsShortenedAndARecordThatDoesNotFitIsSkippedWithItsSize(t *testing.T) {
	long := strings.Repeat("x", MaxTitleBytes+1)
	body := strings.Repeat("y", MaxBodyBytes+1)
	p := gh(t, fmt.Sprintf(`[{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":%q,"body":"ok","state":"open"},{"number":2,"repository_url":"https://api.github.com/repos/a/b","title":"fine","body":%q,"state":"open"},{"number":3,"repository_url":"https://api.github.com/repos/a/b","title":"  ","state":"open"}]`, long, body))
	for i, want := range []string{"title is 501 bytes", "description is 100001 bytes", "no title"} {
		if len(p.Issues[i].Problems) != 1 || !strings.Contains(p.Issues[i].Problems[0], want) {
			t.Errorf("record %d: %v", i, p.Issues[i].Problems)
		}
		if a, _ := Decide(p.Issues[i], "h", nil); a != ActionSkip {
			t.Errorf("record %d would be %s", i, a)
		}
	}
	if len(p.Issues[0].Title) != MaxTitleBytes+1 || len(p.Issues[1].Body) != MaxBodyBytes+1 {
		t.Fatal("the parser must never shorten what it read")
	}
	big := gh(t, fmt.Sprintf(`[{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":"t","state":"open","extra":%q}]`, strings.Repeat("z", MaxRawBytes)))
	if len(big.Issues[0].Problems) == 0 || !strings.Contains(big.Issues[0].Problems[0], "at most") {
		t.Fatalf("%v", big.Issues[0].Problems)
	}
}

func TestTitlesAreCleanedOfControlsAndLinksOfAnythingButHTTPS(t *testing.T) {
	p := gh(t, `[{"number":1,"repository_url":"https://api.github.com/repos/a/b","title":"Line one\nline\ttwo\u0007 end","state":"open","html_url":"javascript:alert(1)","created_at":"not a date"}]`)
	it := p.Issues[0]
	if it.Title != "Line one line two end" || it.URL != "" || it.CreatedAt != "" {
		t.Fatalf("%+v", it)
	}
}

func TestThePayloadShapeIsCheckedBeforeAnythingIsRead(t *testing.T) {
	for name, payload := range map[string]string{"empty": "", "text": "hello", "a number": "5", "bad json": "[{", "an object with no list": `{"a":1}`} {
		if _, err := ParseGitHub(json.RawMessage(payload), ""); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	many := "[" + strings.Repeat(`{"number":1},`, MaxRecords) + `{"number":1}]`
	if _, err := ParseGitHub(json.RawMessage(many), "a/b"); err == nil || !strings.Contains(err.Error(), "split it") {
		t.Fatalf("%v", err)
	}
}

const linIssue = `{"id":"u-1","identifier":"ENG-12","title":"Fix login","description":"Body","priority":2,"url":"https://linear.app/acme/issue/ENG-12","createdAt":"2026-01-02T03:04:05.000Z","updatedAt":"2026-02-03T04:05:06.000Z",
 "state":{"name":"In Review","type":"started"},"labels":{"nodes":[{"name":"Bug"}]},"assignee":{"name":"Alice A","email":"alice@example.com"},"creator":{"name":"Carol"},"parent":{"id":"u-0"},
 "team":{"key":"ENG"},"estimate":3,"cycle":{"number":4},"relations":{"nodes":[]}}`

func TestALinearIssueIsReadFromAnyOfTheThreeShapes(t *testing.T) {
	for name, payload := range map[string]string{
		"a list":           "[" + linIssue + "]",
		"nodes":            `{"nodes":[` + linIssue + `]}`,
		"a graphql answer": `{"data":{"issues":{"nodes":[` + linIssue + `]}}}`,
		"issues nodes":     `{"issues":{"nodes":[` + linIssue + `]}}`,
	} {
		p, err := ParseLinear(json.RawMessage(payload))
		if err != nil || len(p.Issues) != 1 {
			t.Fatalf("%s: %v %+v", name, err, p)
		}
		it := p.Issues[0]
		if it.SourceID != "linear:u-1" || it.Ref != "ENG-12" || it.Alias != "ENG-12" || it.Title != "Fix login" || it.State != "In Review" || it.Kind != "open" || !it.StartedAtSource ||
			it.Priority != "high" || strings.Join(it.Assignees, ",") != "alice@example.com" || it.Creator != "Carol" || it.ParentSourceID != "linear:u-0" || strings.Join(it.Labels, ",") != "Bug" {
			t.Fatalf("%s: %+v", name, it)
		}
		got := strings.Join(it.Unmapped, "|")
		for _, want := range []string{"estimate", "cycle", "relations"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q is not listed as unmapped: %s", name, want, got)
			}
		}
	}
}

func TestLinearStatesPrioritiesAndLabelShapes(t *testing.T) {
	cases := map[string]string{"triage": "open", "backlog": "open", "unstarted": "open", "started": "open", "completed": "done", "canceled": "canceled"}
	for typ, kind := range cases {
		p, _ := ParseLinear(json.RawMessage(fmt.Sprintf(`[{"id":"x","title":"t","state":{"name":"S","type":%q}}]`, typ)))
		if p.Issues[0].Kind != kind {
			t.Errorf("%s -> %s", typ, p.Issues[0].Kind)
		}
	}
	p, _ := ParseLinear(json.RawMessage(`[{"id":"x","title":"t","state":{"name":"S","type":"weird"}}]`))
	if len(p.Issues[0].Problems) == 0 {
		t.Fatal("an unknown state type must be a problem")
	}
	for n, want := range map[int]string{0: "", 1: domain.PriorityUrgent, 2: domain.PriorityHigh, 3: domain.PriorityMedium, 4: domain.PriorityLow, 9: ""} {
		p, _ := ParseLinear(json.RawMessage(fmt.Sprintf(`[{"id":"x","title":"t","priority":%d,"state":{"type":"backlog"}}]`, n)))
		if p.Issues[0].Priority != want {
			t.Errorf("priority %d -> %q", n, p.Issues[0].Priority)
		}
	}
	plain, _ := ParseLinear(json.RawMessage(`[{"id":"x","title":"t","state":{"type":"backlog"},"labels":[{"name":"Feature"}]}]`))
	if strings.Join(plain.Issues[0].Labels, ",") != "Feature" {
		t.Fatalf("%+v", plain.Issues[0].Labels)
	}
	noID, _ := ParseLinear(json.RawMessage(`[{"title":"t"}]`))
	if len(noID.Issues) != 0 || len(noID.Skipped) != 1 {
		t.Fatalf("%+v", noID)
	}
}

func TestMappingDefaultsNeverProduceWorkInProgressOrReady(t *testing.T) {
	cases := map[string]string{"open": domain.StatusTriage, "done": domain.StatusDone, "canceled": domain.StatusCanceled}
	for kind, want := range cases {
		if got := Map(Issue{Kind: kind}, Mapping{}); got.Status != want || got.StatusRule != "default" {
			t.Errorf("%s -> %+v", kind, got)
		}
	}
	// Work the source calls started is still only Triage here: In progress needs a claim.
	if got := Map(Issue{Kind: "open", StartedAtSource: true}, Mapping{}); got.Status != domain.StatusTriage {
		t.Fatalf("%+v", got)
	}
	m := Mapping{Statuses: map[string]string{"in review": "draft", "closed": "canceled"}}
	if got := Map(Issue{Kind: "open", State: "In Review"}, m); got.Status != domain.StatusDraft || got.StatusRule != "your mapping" {
		t.Fatalf("%+v", got)
	}
	if got := Map(Issue{Kind: "done", State: "closed"}, m); got.Status != domain.StatusCanceled {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{domain.StatusReady, domain.StatusInProgress, domain.StatusInReview, "bogus", ""} {
		if p := (Mapping{Statuses: map[string]string{"open": bad}}).Validate(); len(p) != 1 || !strings.Contains(p[0], "cannot map to") {
			t.Errorf("%q: %v", bad, p)
		}
	}
	if got := Map(Issue{Kind: "open", State: "open"}, Mapping{Statuses: map[string]string{"open": domain.StatusReady}}); got.Status != domain.StatusTriage {
		t.Fatalf("an invalid mapping must not be applied even if validation was skipped: %+v", got)
	}
}

func TestTypesAndPrioritiesComeFromLabelsByRuleAndAreOverridable(t *testing.T) {
	cases := []struct {
		labels []string
		want   string
	}{
		{nil, domain.TypeTask}, {[]string{"Bug"}, domain.TypeBug}, {[]string{"type: bug"}, domain.TypeBug}, {[]string{"regression"}, domain.TypeBug},
		{[]string{"enhancement"}, domain.TypeStory}, {[]string{"feature", "bug"}, domain.TypeBug}, {[]string{"spike"}, domain.TypeSpike}, {[]string{"research"}, domain.TypeSpike},
		{[]string{"epic"}, domain.TypeEpic}, {[]string{"debugging"}, domain.TypeTask}, {[]string{"good first issue"}, domain.TypeTask},
	}
	for _, c := range cases {
		if got := Map(Issue{Labels: c.labels}, Mapping{}).Type; got != c.want {
			t.Errorf("%v -> %s, want %s", c.labels, got, c.want)
		}
	}
	m := Mapping{Types: map[string]string{"Customer": "story"}, Priorities: map[string]string{"P0": "urgent", "later": "low"}}
	got := Map(Issue{Labels: []string{"customer", "p0"}, Priority: "medium"}, m)
	if got.Type != domain.TypeStory || got.Priority != domain.PriorityUrgent {
		t.Fatalf("%+v", got)
	}
	if got = Map(Issue{Priority: ""}, Mapping{}); got.Priority != domain.PriorityUnprioritized {
		t.Fatalf("%+v", got)
	}
	if p := (Mapping{Types: map[string]string{"x": "saga"}, Priorities: map[string]string{"y": "asap"}}).Validate(); len(p) != 2 {
		t.Fatalf("%v", p)
	}
	for in, want := range map[string]string{"priority: high": "high", "Priority/Urgent": "urgent", "priority - critical": "urgent", "priority: sometime": "", "high": "", "priority": "", "reprioritize: high": ""} {
		if got := priorityFromLabel(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

func TestPeopleAreNeverInventedAndOnlyMappedOnesBecomeOwners(t *testing.T) {
	it := Issue{Assignees: []string{"Alice@Example.com", "bob"}}
	if got := Map(it, Mapping{}); got.OwnerID != "" || strings.Join(got.UnmappedPeople, ",") != "Alice@Example.com,bob" {
		t.Fatalf("%+v", got)
	}
	got := Map(it, Mapping{Identities: map[string]string{"alice@example.com": "actor-1"}})
	if got.OwnerID != "actor-1" || got.OwnedBy != "Alice@Example.com" || strings.Join(got.UnmappedPeople, ",") != "bob" {
		t.Fatalf("%+v", got)
	}
	if p := (Mapping{Identities: map[string]string{"": "a", "b": " "}}).Validate(); len(p) != 2 {
		t.Fatalf("%v", p)
	}
}

func TestEachDecisionAndWhyThereIsNoSilentLoss(t *testing.T) {
	ok := Issue{Title: "t"}
	if a, _ := Decide(ok, "h1", nil); a != ActionCreate {
		t.Fatal(a)
	}
	if a, _ := Decide(ok, "h1", &Known{Hash: "h1", ImportedRevision: 1, IssueRevision: 1}); a != ActionUnchanged {
		t.Fatal(a)
	}
	// The same payload is unchanged even when Tiimi's copy was edited: a repeat changes nothing and warns nothing.
	if a, _ := Decide(ok, "h1", &Known{Hash: "h1", ImportedRevision: 1, IssueRevision: 5}); a != ActionUnchanged {
		t.Fatal(a)
	}
	a, why := Decide(ok, "h2", &Known{Hash: "h1", ImportedRevision: 1, IssueRevision: 1})
	if a != ActionUpdate || !strings.Contains(why, "has not been edited") {
		t.Fatal(a, why)
	}
	a, why = Decide(ok, "h2", &Known{Hash: "h1", ImportedRevision: 1, IssueRevision: 2})
	if a != ActionConflict || !strings.Contains(why, "Tiimi's copy is kept") {
		t.Fatal(a, why)
	}
	if a, why = Decide(Issue{Problems: []string{"p1", "p2"}}, "h", &Known{Hash: "h"}); a != ActionSkip || why != "p1; p2" {
		t.Fatal(a, why)
	}
}

func TestEveryTrackerTiimiKnowsIsListedWithWhatItCanAndCannotDo(t *testing.T) {
	supported := map[string]bool{}
	for _, s := range Sources() {
		supported[s.ID] = s.Supported
		if s.Name == "" || s.How == "" || len(s.Limits) == 0 {
			t.Errorf("%s is described incompletely", s.ID)
		}
	}
	if !supported["github"] || !supported["linear"] || supported["jira"] || supported["paperclip"] {
		t.Fatalf("%v", supported)
	}
	jira, _ := SourceByID("jira")
	if !strings.Contains(jira.How, "unchanged") || !strings.Contains(jira.How, "tk mode jira") {
		t.Fatalf("a source Tiimi cannot import must say the existing path is unchanged: %s", jira.How)
	}
	if _, err := Parse("jira", json.RawMessage("[]"), ""); err == nil {
		t.Fatal("jira was parsed")
	}
	if _, ok := SourceByID("nope"); ok {
		t.Fatal("an unknown source was found")
	}
}

// A person is told how to bring work in, step by step, and the command given is the one that produces a file Tiimi can
// read (GitHub lists only open issues unless asked for all, and its pages are not one JSON document without --slurp).
func TestSourcesTellAPersonHowToExport(t *testing.T) {
	for _, s := range Sources() {
		if s.Supported {
			if len(s.Steps) < 4 || s.Command == "" {
				t.Errorf("%s: steps %d, command %q", s.ID, len(s.Steps), s.Command)
			}
			if !strings.Contains(s.How, "does not connect") {
				t.Errorf("%s must say it never connects: %q", s.ID, s.How)
			}
		} else if len(s.Steps) != 0 || s.Command != "" {
			t.Errorf("%s cannot be imported and must not offer steps", s.ID)
		}
	}
	gh, _ := SourceByID(GitHub)
	for _, want := range []string{"state=all", "--paginate", "--slurp", "OWNER/REPO"} {
		if !strings.Contains(gh.Command, want) {
			t.Errorf("the GitHub command lacks %s: %s", want, gh.Command)
		}
	}
	li, _ := SourceByID(Linear)
	if !strings.Contains(li.Command, "linear-export.py") || strings.Contains(strings.Join(li.Steps, " "), "lin_api_") {
		t.Errorf("the Linear command: %s", li.Command)
	}
}
