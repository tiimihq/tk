package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) find(who domain.Context, q domain.Query) domain.Results {
	e.t.Helper()
	r, err := e.s.Search(context.Background(), who, q)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func titles(r domain.Results) string {
	var out []string
	for _, i := range r.Issues {
		out = append(out, i.Title)
	}
	return strings.Join(out, "|")
}

func queryProblems(t *testing.T, err error) string {
	t.Helper()
	var de *domain.Error
	if !errors.As(err, &de) {
		t.Fatalf("not a domain error: %v", err)
	}
	raw, _ := json.Marshal(de)
	return string(raw)
}

func TestSearchFiltersByWhoAndCombinesThemAndMeMeansTheCaller(t *testing.T) {
	e := newClaimEnv(t)
	mine := newIssue(t, e.s, e.person, "Owned and done by me")
	mustPatch(t, e.s, e.person, mine, func(u *domain.Update) {
		u.OwnerID, u.ExecutorID = sptr(e.person.Actor.ID), sptr(e.person.Actor.ID)
	})
	agentWork := newIssue(t, e.s, e.person, "An agent does this")
	mustPatch(t, e.s, e.person, agentWork, func(u *domain.Update) {
		u.OwnerID, u.ExecutorID, u.ReviewerID = sptr(e.person.Actor.ID), sptr(e.a1.Actor.ID), sptr(e.person.Actor.ID)
	})
	newIssue(t, e.s, e.person, "Nobody yet")
	gone := newIssue(t, e.s, e.person, "Canceled work")
	e.s.Transition(bg, e.person, domain.Transition{OperationID: op(), ID: gone.ID, ExpectedRevision: gone.Revision, To: "canceled"})

	cases := []struct {
		q    domain.Query
		want string
	}{
		{domain.Query{OwnerID: "me", Sort: "rank"}, "An agent does this|Owned and done by me"},
		{domain.Query{ExecutorID: "me"}, "Owned and done by me"},
		{domain.Query{ReviewerID: "me"}, "An agent does this"},
		{domain.Query{ExecutorKind: "agent"}, "An agent does this"},
		{domain.Query{ExecutorKind: "human"}, "Owned and done by me"},
		{domain.Query{ExecutorKind: "none", Sort: "rank"}, "Canceled work|Nobody yet"},
		{domain.Query{ExecutorKind: "none", Open: true}, "Nobody yet"},
		{domain.Query{OwnerID: "me", ExecutorKind: "human"}, "Owned and done by me"},
		{domain.Query{ExecutorID: e.a1.Actor.ID}, "An agent does this"},
		{domain.Query{CreatorID: "me", Open: true, Sort: "rank"}, "An agent does this|Nobody yet|Owned and done by me"},
	}
	for _, c := range cases {
		got := e.find(e.person, c.q)
		// rank order within a priority group is creation order; sort the names for comparison
		names := strings.Split(titles(got), "|")
		want := strings.Split(c.want, "|")
		if strings.Join(sortStrings(names), "|") != strings.Join(sortStrings(want), "|") || got.Total != len(want) {
			t.Errorf("%+v: got %q (total %d), want %q", c.q, titles(got), got.Total, c.want)
		}
	}
	// "me" is whoever searches: for the agent, its own work.
	if got := titles(e.find(e.a1, domain.Query{ExecutorID: "me"})); got != "An agent does this" {
		t.Fatalf("%q", got)
	}
}

func sortStrings(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestEveryFaultInAQueryIsReportedTogether(t *testing.T) {
	e := newClaimEnv(t)
	_, err := e.s.Search(bg, e.person, domain.Query{Status: "open", Type: "saga", ExecutorKind: "robot", Limit: 101, Offset: -1, Sort: "random"})
	got := queryProblems(t, err)
	for _, f := range []string{`"status"`, `"type"`, `"executorKind"`, `"limit"`, `"offset"`, `"sort"`} {
		if !strings.Contains(got, f) {
			t.Errorf("%s missing from %s", f, got)
		}
	}
	if _, err = e.s.Search(bg, e.person, domain.Query{Status: "done", Open: true}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a filter that can match nothing is said, not run: %v", err)
	}
	if _, err = e.s.Search(bg, e.person, domain.Query{ExecutorKind: "none", ExecutorID: "me"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.Search(bg, e.person, domain.Query{Text: strings.Repeat("x", 501)}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
}

func TestTextSearchFollowsTypingAndSaysWhyEachIssueMatched(t *testing.T) {
	e := newClaimEnv(t)
	drafts := newIssue(t, e.s, e.person, "Persist drafts between launches")
	mustPatch(t, e.s, e.person, drafts, func(u *domain.Update) {
		u.Description = sptr("When the window closes, the draft is written to disk so nothing typed is lost.")
	})
	login := newIssue(t, e.s, e.person, "Handle expired sessions")
	mustPatch(t, e.s, e.person, login, func(u *domain.Update) { u.Description = sptr("Users are logged out and lose their draft.") })
	newIssue(t, e.s, e.person, "<b>Bold</b> & markup in a title")

	// The last word may be the start of a word, so results follow the typing.
	if got := titles(e.find(e.person, domain.Query{Text: "Persi"})); got != "Persist drafts between launches" {
		t.Fatalf("%q", got)
	}
	// A space after it means the word is finished.
	if got := titles(e.find(e.person, domain.Query{Text: "Persi "})); got != "" {
		t.Fatalf("%q", got)
	}
	// Every word must appear, in title or context.
	r := e.find(e.person, domain.Query{Text: "draft lost"})
	if titles(r) != "Persist drafts between launches" || r.Total != 1 {
		t.Fatalf("%q %d", titles(r), r.Total)
	}
	m := r.Matches[0]
	if m.IssueID != drafts.ID || m.Reason != domain.ReasonText || strings.Join(m.Fields, ",") != "description" {
		t.Fatalf("%+v", m)
	}
	var hits []string
	for _, s := range m.Snippet {
		if s.Hit {
			hits = append(hits, s.Text)
		}
		if strings.ContainsAny(s.Text, "\x01\x02") {
			t.Fatalf("a marker leaked: %q", s.Text)
		}
	}
	if strings.Join(hits, ",") != "draft,lost" {
		t.Fatalf("%v", hits)
	}
	// Words in the title are marked in the title.
	r = e.find(e.person, domain.Query{Text: "draft"})
	if r.Total != 2 {
		t.Fatalf("%d", r.Total)
	}
	for _, m := range r.Matches {
		if m.IssueID == drafts.ID && (strings.Join(m.Fields, ",") != "title,description" || len(m.Title) < 2 || !m.Title[1].Hit || m.Title[1].Text != "drafts") {
			t.Fatalf("%+v", m)
		}
	}
	// A match in the title alone does not claim the context matched.
	r = e.find(e.person, domain.Query{Text: "launches"})
	if len(r.Matches) != 1 || strings.Join(r.Matches[0].Fields, ",") != "title" || r.Matches[0].Snippet != nil {
		t.Fatalf("%+v", r.Matches)
	}
	// Text is text: markup in a title comes back as characters, never as markup the service made.
	r = e.find(e.person, domain.Query{Text: "Bold"})
	if len(r.Matches) != 1 || !strings.Contains(r.Matches[0].Title[0].Text+r.Matches[0].Title[1].Text, "<b>") {
		t.Fatalf("%+v", r.Matches)
	}
	// Quotes and FTS syntax in the input are literal words, never a query language.
	for _, odd := range []string{`"`, `OR`, `draft OR lost`, `*`, `NEAR(draft lost)`, `title:draft`, `-draft`} {
		if _, err := e.s.Search(bg, e.person, domain.Query{Text: odd}); err != nil {
			t.Fatalf("%q: %v", odd, err)
		}
	}
	// An identifier is looked up exactly, and the match says so.
	r = e.find(e.person, domain.Query{Text: strings.ToLower(login.Identifier)})
	if titles(r) != "Handle expired sessions" || r.Matches[0].Reason != domain.ReasonID || r.Matches[0].Fields[0] != "identifier" {
		t.Fatalf("%+v", r)
	}
	// With no text, the filters chose them.
	r = e.find(e.person, domain.Query{Limit: 2})
	if len(r.Issues) != 2 || r.Total != 3 || !r.HasMore || len(r.Matches) != 2 || r.Matches[0].Reason != domain.ReasonFilter {
		t.Fatalf("%+v", r)
	}
}

func TestTheTotalIsBoundedAndSaysWhenItIs(t *testing.T) {
	e := newClaimEnv(t)
	tx, _ := e.db.Begin()
	for n := 0; n <= domain.MaxCounted; n++ {
		id := newID()
		if _, err := tx.Exec("INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,revision,created_at,updated_at) VALUES(?,?,?,?,?,'draft',?,1,'2027-01-01T00:00:00Z','2027-01-01T00:00:00Z')",
			id, "BULK-"+id[:8], e.person.WorkspaceID, "Bulk", "", e.person.Actor.ID); err != nil {
			t.Fatal(err)
		}
	}
	tx.Commit()
	r := e.find(e.person, domain.Query{Limit: 5})
	if r.Total != domain.MaxCounted || !r.TotalCapped || len(r.Issues) != 5 {
		t.Fatalf("%d %v", r.Total, r.TotalCapped)
	}
	r = e.find(e.person, domain.Query{Text: "nothing-like-this"})
	if r.Total != 0 || r.TotalCapped {
		t.Fatalf("%+v", r)
	}
}

func TestTheIndexIsCheckedAndRebuiltFromTheIssuesThemselves(t *testing.T) {
	e := newClaimEnv(t)
	a := newIssue(t, e.s, e.person, "Alpha index entry")
	b := newIssue(t, e.s, e.person, "Beta index entry")
	st, err := e.s.SearchStatus(bg, e.a1)
	if err != nil || !st.Current || st.Issues != 2 || st.Indexed != 2 {
		t.Fatalf("an agent can read freshness: %+v %v", st, err)
	}
	// Damage it the way only an edit around Tiimi could.
	e.db.Exec("DELETE FROM issue_fts WHERE id=?", a.ID)
	e.db.Exec("UPDATE issue_fts SET title='Stale words' WHERE id=?", b.ID)
	c := newIssue(t, e.s, e.person, "Gamma index entry")
	e.db.Exec("UPDATE issue_fts SET description='old context' WHERE id=?", c.ID)
	e.db.Exec("INSERT INTO issue_fts(id,title,description) VALUES('ghost','Ghost','')")
	st, _ = e.s.SearchStatus(bg, e.person)
	if st.Current || st.Missing != 1 || st.Outdated != 2 || st.Orphaned != 1 || st.Indexed != 2 {
		t.Fatalf("%+v", st)
	}
	if got := titles(e.find(e.person, domain.Query{Text: "Alpha"})); got != "" {
		t.Fatalf("the damage is real: %q", got)
	}
	if _, err = e.s.SearchRebuild(bg, e.a1); codeOf(t, err) != "permission_denied" {
		t.Fatalf("only a person rebuilds: %v", err)
	}
	st, err = e.s.SearchRebuild(bg, e.person)
	if err != nil || !st.Current || st.Indexed != 3 || st.Missing+st.Outdated+st.Orphaned != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if got := titles(e.find(e.person, domain.Query{Text: "Alpha"})); got != "Alpha index entry" {
		t.Fatalf("%q", got)
	}
	if got := titles(e.find(e.person, domain.Query{Text: "Stale"})); got != "" {
		t.Fatalf("%q", got)
	}
	// A duplicated entry is not current either.
	e.db.Exec("INSERT INTO issue_fts(id,title,description) SELECT id,title,description FROM issue WHERE id=?", a.ID)
	if st, _ = e.s.SearchStatus(bg, e.person); st.Current || st.Outdated != 1 {
		t.Fatalf("%+v", st)
	}
	// A leftover entry alone is enough to say so.
	e.s.SearchRebuild(bg, e.person)
	e.db.Exec("INSERT INTO issue_fts(id,title,description) VALUES('ghost2','Ghost','')")
	if st, _ = e.s.SearchStatus(bg, e.person); st.Current || st.Orphaned != 1 || st.Missing+st.Outdated != 0 {
		t.Fatalf("%+v", st)
	}
	// And edits keep it current on their own.
	e.s.SearchRebuild(bg, e.person)
	mustPatch(t, e.s, e.person, e.issue(a.ID), func(u *domain.Update) { u.Title = sptr("Gamma now") })
	if st, _ = e.s.SearchStatus(bg, e.person); !st.Current {
		t.Fatalf("%+v", st)
	}
}

func TestSavedViewsKeepTheQueryNotTheResultsAndMeMeansWhoeverOpensIt(t *testing.T) {
	e := newClaimEnv(t)
	work := newIssue(t, e.s, e.person, "For the agent")
	mustPatch(t, e.s, e.person, work, func(u *domain.Update) { u.ExecutorID = sptr(e.a1.Actor.ID) })
	newIssue(t, e.s, e.person, "Unassigned")
	create := func(name string, q domain.Query) (domain.SavedView, error) {
		return e.s.CreateView(bg, e.person, domain.CreateView{OperationID: op(), Name: name, Query: q})
	}
	v, err := create("  My work  ", domain.Query{ExecutorID: "me", Open: true, Text: " for ", Limit: 7, Offset: 20})
	if err != nil || v.Name != "My work" || v.Query.Limit != 0 || v.Query.Offset != 0 || v.Query.Text != "for" || v.Revision != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err = create("my WORK", domain.Query{}); codeOf(t, err) != "name_taken" {
		t.Fatalf("%v", err)
	}
	if _, err = create("Broken", domain.Query{Status: "open", ExecutorKind: "robot"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("a view is checked like a search: %v", err)
	}
	if _, err = create("", domain.Query{}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.CreateView(bg, e.a1, domain.CreateView{OperationID: op(), Name: "Agent's", Query: domain.Query{}}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	// Everyone can use it, and "me" is the one using it.
	list, err := e.s.Views(bg, e.a1)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	q := list[0].Query
	if got := titles(e.find(e.a1, q)); got != "For the agent" {
		t.Fatalf("%q", got)
	}
	if got := titles(e.find(e.person, q)); got != "" {
		t.Fatalf("%q", got)
	}
	// It shows the work as it is now.
	mustPatch(t, e.s, e.person, e.issue(work.ID), func(u *domain.Update) { u.Title = sptr("Renamed, for the agent") })
	if got := titles(e.find(e.a1, q)); got != "Renamed, for the agent" {
		t.Fatalf("%q", got)
	}
	// Changes are revision-checked; deleting needs the current revision too.
	newName := "Agent work"
	if _, err = e.s.UpdateView(bg, e.person, domain.UpdateView{OperationID: op(), ID: v.ID, ExpectedRevision: 9, Name: &newName}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	u, err := e.s.UpdateView(bg, e.person, domain.UpdateView{OperationID: op(), ID: v.ID, ExpectedRevision: 1, Name: &newName})
	if err != nil || u.Name != "Agent work" || u.Revision != 2 || u.Query.ExecutorID != "me" {
		t.Fatalf("%+v %v", u, err)
	}
	// Its query can change too, and is checked again.
	newQ := domain.Query{ExecutorKind: "agent", Open: true}
	u, err = e.s.UpdateView(bg, e.person, domain.UpdateView{OperationID: op(), ID: v.ID, ExpectedRevision: 2, Query: &newQ})
	if err != nil || u.Query.ExecutorKind != "agent" || u.Query.ExecutorID != "" || u.Name != "Agent work" || u.Revision != 3 {
		t.Fatalf("%+v %v", u, err)
	}
	badQ := domain.Query{Status: "nonsense"}
	if _, err = e.s.UpdateView(bg, e.person, domain.UpdateView{OperationID: op(), ID: v.ID, ExpectedRevision: 3, Query: &badQ}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	other, _ := create("Other", domain.Query{})
	taken := "other"
	if _, err = e.s.UpdateView(bg, e.person, domain.UpdateView{OperationID: op(), ID: v.ID, ExpectedRevision: 3, Name: &taken}); codeOf(t, err) != "name_taken" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.DeleteView(bg, e.person, domain.ViewRef{OperationID: op(), ID: other.ID, ExpectedRevision: 5}); codeOf(t, err) != "revision_conflict" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.DeleteView(bg, e.person, domain.ViewRef{OperationID: op(), ID: other.ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if list, _ = e.s.Views(bg, e.person); len(list) != 1 || list[0].Name != "Agent work" {
		t.Fatalf("%+v", list)
	}
	// The export carries them.
	e.s.SetDataDir(t.TempDir())
	res, err := e.s.Export(bg, e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	if !strings.Contains(string(raw), `"savedViews"`) || !strings.Contains(string(raw), "Agent work") || res.Counts["savedViews"] != 1 {
		t.Fatalf("%v %s", res.Counts, string(raw)[:200])
	}
	// At most 100.
	e.db.Exec("DELETE FROM saved_view")
	for n := 0; n < domain.MaxViews; n++ {
		if _, err = create("View "+newID()[:8], domain.Query{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = create("One more", domain.Query{}); codeOf(t, err) != "too_many_views" {
		t.Fatalf("%v", err)
	}
}
