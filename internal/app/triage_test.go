package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) decline(i domain.Issue, reason string) (domain.Issue, error) {
	return e.s.Decline(context.Background(), e.person, domain.Decline{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, Reason: reason})
}

func (e *claimEnv) deferTo(i domain.Issue, until string) (domain.Issue, error) {
	return e.s.Defer(context.Background(), e.person, domain.Defer{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, Until: until, Reason: "waiting on the vendor"})
}

func (e *claimEnv) day(offset int) string {
	return e.clock.now().AddDate(0, 0, offset).Format(time.DateOnly)
}

func (e *claimEnv) triageQueue(deferred string) []string {
	e.t.Helper()
	r, err := e.s.Search(context.Background(), e.person, domain.Query{Status: "triage", Deferred: deferred, Sort: "rank", Limit: 50})
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, i := range r.Issues {
		out = append(out, i.Title)
	}
	return out
}

func failCode(err error) string {
	var d *domain.Error
	if errors.As(err, &d) {
		return d.Code
	}
	return ""
}

func TestDecliningIncomingWorkKeepsTheReason(t *testing.T) {
	e := newClaimEnv(t)
	report := e.mustFile(e.a1, domain.File{Title: "Flaky login test"}).Issue
	if report.Status != domain.StatusTriage {
		t.Fatalf("an agent's report should arrive in triage, got %s", report.Status)
	}
	if _, err := e.decline(report, "  "); failCode(err) != "validation_failed" {
		t.Fatalf("declined without a reason: %v", err)
	}
	stale := report
	stale.Revision++
	if _, err := e.decline(stale, "x"); failCode(err) != "revision_conflict" {
		t.Fatalf("stale revision: %v", err)
	}
	in := domain.Decline{OperationID: op(), ID: report.ID, ExpectedRevision: report.Revision, Reason: "Expected behaviour: the test server restarts nightly"}
	got, err := e.s.Decline(context.Background(), e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusCanceled || got.Revision != report.Revision+1 {
		t.Fatalf("%+v", got)
	}
	// A retried request returns the same result and records nothing twice.
	again, err := e.s.Decline(context.Background(), e.person, in)
	if err != nil || again.Revision != got.Revision {
		t.Fatalf("retry: %+v %v", again, err)
	}
	pv := e.provenance(report.ID)
	if len(pv.Decisions) != 1 || pv.Decisions[0].Kind != domain.DecisionDeclined || pv.Decisions[0].Reason != "Expected behaviour: the test server restarts nightly" || pv.Decisions[0].ByID != e.person.Actor.ID || pv.Decisions[0].Until != nil {
		t.Fatalf("%+v", pv.Decisions)
	}
	// Work already in flight is canceled, not declined.
	ready := e.ready("Ship it", "high", e.a1)
	if _, err := e.decline(ready, "no"); failCode(err) != "validation_failed" {
		t.Fatalf("declined Ready work: %v", err)
	}
	// Decisions are records: the database refuses to change or remove them.
	if _, err := e.db.Exec("UPDATE triage_decision SET reason='edited'"); err == nil {
		t.Fatal("a decision was edited")
	}
	if _, err := e.db.Exec("DELETE FROM triage_decision"); err == nil {
		t.Fatal("a decision was deleted")
	}
}

func TestDeferredWorkLeavesTheTriageQueueUntilItsDate(t *testing.T) {
	e := newClaimEnv(t)
	later := e.mustFile(e.a1, domain.File{Title: "Upgrade the SDK when 3.0 ships"}).Issue
	now := e.mustFile(e.a1, domain.File{Title: "Crash on launch"}).Issue
	for name, until := range map[string]string{"today": e.day(0), "yesterday": e.day(-1), "not a date": "next week", "unpadded": "2027-1-5", "over a year": e.day(400)} {
		if _, err := e.deferTo(later, until); failCode(err) != "validation_failed" {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := e.deferTo(later, e.day(3))
	if err != nil {
		t.Fatal(err)
	}
	if got.DeferredUntil == nil || *got.DeferredUntil != e.day(3) || got.Status != domain.StatusTriage {
		t.Fatalf("%+v", got)
	}
	if q := e.triageQueue("hide"); len(q) != 1 || q[0] != "Crash on launch" {
		t.Fatalf("queue %v", q)
	}
	if q := e.triageQueue("only"); len(q) != 1 || q[0] != later.Title {
		t.Fatalf("deferred %v", q)
	}
	if q := e.triageQueue(""); len(q) != 2 {
		t.Fatalf("all %v", q)
	}
	// On its date it is back in the queue by itself.
	e.clock.advance(3 * 24 * time.Hour)
	if q := e.triageQueue("hide"); len(q) != 2 {
		t.Fatalf("not back on its date: %v", q)
	}
	if q := e.triageQueue("only"); len(q) != 0 {
		t.Fatalf("still deferred: %v", q)
	}
	// Bringing it back early is a decision too; there is nothing to bring back twice.
	again, err := e.deferTo(got, e.day(7))
	if err != nil {
		t.Fatal(err)
	}
	back, err := e.deferTo(again, "")
	if err != nil || back.DeferredUntil != nil {
		t.Fatalf("%+v %v", back, err)
	}
	if _, err := e.deferTo(back, ""); failCode(err) != "validation_failed" {
		t.Fatalf("undeferred twice: %v", err)
	}
	// Any status change ends a deferral.
	deferred, err := e.deferTo(back, e.day(5))
	if err != nil {
		t.Fatal(err)
	}
	moved, err := e.s.Transition(context.Background(), e.person, domain.Transition{OperationID: op(), ID: deferred.ID, ExpectedRevision: deferred.Revision, To: domain.StatusDraft})
	if err != nil || moved.DeferredUntil != nil {
		t.Fatalf("%+v %v", moved, err)
	}
	if reread, err := e.s.Get(context.Background(), e.person, moved.ID); err != nil || reread.DeferredUntil != nil {
		t.Fatalf("deferral survived a status change: %+v %v", reread.DeferredUntil, err)
	}
	// Only Triage work is deferred.
	if _, err := e.deferTo(moved, e.day(5)); failCode(err) != "validation_failed" {
		t.Fatalf("deferred a draft: %v", err)
	}
	kinds := []string{}
	for _, d := range e.provenance(later.ID).Decisions {
		kinds = append(kinds, d.Kind)
	}
	if len(kinds) != 4 || kinds[0] != "deferred" || kinds[1] != "deferred" || kinds[2] != "undeferred" || kinds[3] != "deferred" {
		t.Fatalf("decisions %v", kinds)
	}
	// Only Triage work counts as deferred, even if a date were ever left on other work.
	if _, err := e.db.Exec("UPDATE issue SET deferred_until=?,deferred_until_ms=? WHERE id=?", e.day(9), e.clock.now().AddDate(0, 0, 9).UnixMilli(), moved.ID); err != nil {
		t.Fatal(err)
	}
	r, err := e.s.Search(context.Background(), e.person, domain.Query{Deferred: "only", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range r.Issues {
		if i.ID == moved.ID {
			t.Fatal("a draft was listed as deferred")
		}
	}
	if r, err = e.s.Search(context.Background(), e.person, domain.Query{Deferred: "hide", Limit: 50}); err != nil || !hasIssue(r.Issues, moved.ID) {
		t.Fatalf("a draft was hidden as deferred: %v", err)
	}
	if _, err := e.s.Search(context.Background(), e.person, domain.Query{Deferred: "maybe", Limit: 5}); failCode(err) != "validation_failed" {
		t.Fatalf("bad filter accepted: %v", err)
	}
	_ = now
}

func hasIssue(list []domain.Issue, id string) bool {
	for _, i := range list {
		if i.ID == id {
			return true
		}
	}
	return false
}

func TestADeferralEndsAtTheSameMomentWhereverItIsRead(t *testing.T) {
	e := newClaimEnv(t)
	// The clock reads 2027-01-15 08:00 UTC: already the 15th's evening on Kiritimati (UTC+14), still the 14th in Pago Pago (UTC-11).
	if got := e.clock.now().UTC().Format(time.RFC3339); got != "2027-01-15T08:00:00Z" {
		t.Fatalf("clock %s", got)
	}
	east := e.mustFile(e.a1, domain.File{Title: "Seen in Kiritimati"}).Issue
	west := e.mustFile(e.a1, domain.File{Title: "Seen in Pago Pago"}).Issue
	deferIn := func(i domain.Issue, until, zone string) (domain.Issue, error) {
		return e.s.Defer(context.Background(), e.person, domain.Defer{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, Until: until, Timezone: zone})
	}
	// "Today" is read in the deferral's own zone.
	if _, err := deferIn(east, "2027-01-15", "Pacific/Kiritimati"); failCode(err) != "validation_failed" {
		t.Fatalf("deferred to today on Kiritimati: %v", err)
	}
	// The same date is still tomorrow in Pago Pago, so there it is allowed (whatever zone this machine is in).
	third := e.mustFile(e.a1, domain.File{Title: "Seen on the dateline"}).Issue
	if _, err := deferIn(third, "2027-01-15", "Pacific/Pago_Pago"); err != nil {
		t.Fatalf("tomorrow in Pago Pago refused: %v", err)
	}
	for _, zone := range []string{"Mars/Olympus_Mons", "Local", "../../etc/passwd"} {
		if _, err := deferIn(east, "2027-01-17", zone); failCode(err) != "validation_failed" {
			t.Errorf("zone %q: %v", zone, err)
		}
	}
	a, err := deferIn(east, "2027-01-17", "Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	b, err := deferIn(west, "2027-01-17", "Pacific/Pago_Pago")
	if err != nil {
		t.Fatal(err)
	}
	if a.DeferredTimezone == nil || *a.DeferredTimezone != "Pacific/Kiritimati" || *b.DeferredUntil != "2027-01-17" {
		t.Fatalf("%+v %+v", a, b)
	}
	// The same date ends 25 hours apart: 2027-01-16 10:00 UTC on Kiritimati, 2027-01-17 11:00 UTC in Pago Pago.
	e.clock.advance(26*time.Hour - time.Minute) // 2027-01-16 09:59 UTC; the dateline report came back at 2027-01-15 11:00 UTC
	if q := e.triageQueue("hide"); len(q) != 1 || q[0] != "Seen on the dateline" {
		t.Fatalf("back too early: %v", q)
	}
	e.clock.advance(2 * time.Minute) // 10:01 UTC
	if q := e.triageQueue("hide"); len(q) != 2 || q[1] != "Seen in Kiritimati" && q[0] != "Seen in Kiritimati" {
		t.Fatalf("queue %v", q)
	}
	e.clock.advance(25 * time.Hour) // 2027-01-17 11:01 UTC
	if q := e.triageQueue("hide"); len(q) != 3 {
		t.Fatalf("queue %v", q)
	}
	d := e.provenance(east.ID).Decisions
	if len(d) != 1 || d[0].Timezone == nil || *d[0].Timezone != "Pacific/Kiritimati" {
		t.Fatalf("%+v", d)
	}
}

func (e *claimEnv) split(parent domain.Issue, titles ...string) (domain.SplitResult, error) {
	in := domain.Split{OperationID: op(), ID: parent.ID, ExpectedRevision: parent.Revision}
	for _, t := range titles {
		in.Children = append(in.Children, domain.SplitChild{Title: t})
	}
	return e.s.Split(context.Background(), e.person, in)
}

func TestSplittingAnIssueMakesItsChildrenInOneStep(t *testing.T) {
	e := newClaimEnv(t)
	parent := mustPatch(t, e.s, e.person, newIssue(t, e.s, e.person, "Import from GitHub"), func(u *domain.Update) {
		u.Priority = sptr("high")
		u.Type = sptr("story")
	})
	issues := func() int { return e.count("SELECT count(*) FROM issue") }
	before := issues()
	// All or none: a bad line creates nothing, and the refusal names the line.
	_, err := e.split(parent, "Map labels", "  ", "Map users")
	var d *domain.Error
	if !errors.As(err, &d) || d.Code != "validation_failed" || d.Field != "children[1].title" {
		t.Fatalf("%v", err)
	}
	if issues() != before {
		t.Fatal("a refused split left issues behind")
	}
	if _, err = e.split(parent); failCode(err) != "validation_failed" {
		t.Fatalf("no children: %v", err)
	}
	many := make([]string, domain.MaxSplitChildren+1)
	for n := range many {
		many[n] = fmt.Sprintf("Part %d", n)
	}
	if _, err = e.split(parent, many...); failCode(err) != "validation_failed" {
		t.Fatalf("too many: %v", err)
	}
	in := domain.Split{OperationID: op(), ID: parent.ID, ExpectedRevision: parent.Revision, Children: []domain.SplitChild{{Title: "Map labels"}, {Title: "Map users"}, {Title: "Investigate rate limits", Type: "spike"}}}
	got, err := e.s.Split(context.Background(), e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Children) != 3 || got.Parent.Revision != parent.Revision+1 || got.Parent.Status != parent.Status {
		t.Fatalf("%+v", got)
	}
	for _, ch := range got.Children {
		if ch.ParentID == nil || *ch.ParentID != parent.ID || ch.Status != domain.StatusDraft || ch.Priority != "high" || ch.CreatorID != e.person.Actor.ID {
			t.Fatalf("%+v", ch)
		}
		if e.count("SELECT count(*) FROM history WHERE issue_id=?", ch.ID) != 1 {
			t.Fatalf("%s is not in the change feed", ch.Identifier)
		}
	}
	if got.Children[2].Type != "spike" {
		t.Fatalf("%+v", got.Children[2])
	}
	// A retried split is the same request: no second set of children.
	again, err := e.s.Split(context.Background(), e.person, in)
	if err != nil || again.Children[0].ID != got.Children[0].ID || issues() != before+3 {
		t.Fatalf("retry made more: %v %d", err, issues()-before)
	}
	// A stale revision, finished work, an epic as a child, and work too deep are refused.
	if _, err = e.split(parent, "x"); failCode(err) != "revision_conflict" {
		t.Fatalf("stale: %v", err)
	}
	if _, err = e.s.Split(context.Background(), e.person, domain.Split{OperationID: op(), ID: parent.ID, ExpectedRevision: got.Parent.Revision, Children: []domain.SplitChild{{Title: "Big", Type: "epic"}}}); failCode(err) != "validation_failed" {
		t.Fatalf("epic child: %v", err)
	}
	grandchild, err := e.split(got.Children[0], "Labels with colour")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.split(grandchild.Children[0], "Too deep"); failCode(err) != "validation_failed" {
		t.Fatalf("too deep: %v", err)
	}
	declined, err := e.decline(e.mustFile(e.a1, domain.File{Title: "Not ours"}).Issue, "out of scope")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.split(declined, "x"); failCode(err) != "validation_failed" {
		t.Fatalf("split canceled work: %v", err)
	}
}
