package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func agentCtx(tm domain.Teammate, workspace string) domain.Context {
	return domain.Context{WorkspaceID: workspace, Actor: domain.Actor{ID: tm.ID, Kind: "agent"}}
}

func (e *claimEnv) newAgent(name string, profile domain.ProfileInput) (domain.Teammate, domain.Context) {
	e.t.Helper()
	if profile.Harness == "" {
		profile.Harness = "claude-code"
	}
	tm, err := e.s.CreateAgent(context.Background(), e.person, domain.CreateAgent{OperationID: op(), Name: name, Role: "Engineer", Profile: profile})
	if err != nil {
		e.t.Fatal(err)
	}
	return tm, agentCtx(tm, e.person.WorkspaceID)
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var de *domain.Error
	if !errors.As(err, &de) {
		t.Fatalf("not a domain error: %v", err)
	}
	return de.Code
}

func TestCreateAgentHasAStewardAndADeclaredProfile(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, err := e.s.CreateAgent(ctx, e.person, domain.CreateAgent{OperationID: op(), Name: "Atlas", Role: "Backend engineer",
		Profile: domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet", Environment: "local worktree"}})
	if err != nil {
		t.Fatal(err)
	}
	if tm.Kind != "agent" || tm.Name != "Atlas" || tm.Role != "Backend engineer" || !tm.Active || tm.Origin != "native" || len(tm.ID) < 30 {
		t.Fatalf("%+v", tm)
	}
	if tm.StewardID == nil || *tm.StewardID != e.person.Actor.ID {
		t.Fatalf("the steward defaults to the person who set the agent up: %+v", tm.StewardID)
	}
	if p := tm.Profile; p == nil || p.Revision != 1 || p.Harness != "claude-code" || p.MaxConcurrent != 1 || p.Verified || len(p.Policies) != 1 {
		t.Fatalf("%+v", tm.Profile)
	}
	events, _ := e.s.TeammateEvents(ctx, e.person, tm.ID)
	if len(events) != 1 || events[0].Kind != "created" || events[0].ByID != e.person.Actor.ID {
		t.Fatalf("%+v", events)
	}

	// Names are unique among active teammates, case-insensitively; steward must be an active person.
	_, err = e.s.CreateAgent(ctx, e.person, domain.CreateAgent{OperationID: op(), Name: "ATLAS", Profile: domain.ProfileInput{Harness: "codex"}})
	if codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	_, err = e.s.CreateAgent(ctx, e.person, domain.CreateAgent{OperationID: op(), Name: "You", Profile: domain.ProfileInput{Harness: "codex"}})
	if codeOf(t, err) != "already_exists" {
		t.Fatalf("an agent cannot take a person's name: %v", err)
	}
	for name, in := range map[string]domain.CreateAgent{
		"steward is an agent": {Name: "B1", StewardID: tm.ID, Profile: domain.ProfileInput{Harness: "codex"}},
		"steward is unknown":  {Name: "B2", StewardID: "ghost", Profile: domain.ProfileInput{Harness: "codex"}},
		"bad harness":         {Name: "B3", Profile: domain.ProfileInput{Harness: "skynet"}},
		"no name":             {Name: " ", Profile: domain.ProfileInput{Harness: "codex"}},
	} {
		in.OperationID = op()
		if _, err := e.s.CreateAgent(ctx, e.person, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Retrying one operation is one agent; reusing its id with different input is refused.
	in := domain.CreateAgent{OperationID: "create-agent-retry", Name: "Retry", Profile: domain.ProfileInput{Harness: "codex"}}
	a, err := e.s.CreateAgent(ctx, e.person, in)
	b, err2 := e.s.CreateAgent(ctx, e.person, in)
	if err != nil || err2 != nil || a.ID != b.ID {
		t.Fatalf("%v %v", err, err2)
	}
	in.Name = "Different"
	_, err = e.s.CreateAgent(ctx, e.person, in)
	if codeOf(t, err) != "operation_conflict" {
		t.Fatalf("%v", err)
	}
	if n := count(t, e.db, "SELECT count(*) FROM actor WHERE kind='agent' AND display_name='Retry'"); n != 1 {
		t.Fatalf("%d", n)
	}
}

// Only people configure teammates: an agent that could would be able to widen its own limits.
func TestOnlyPeopleManageTeammates(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, ag := e.newAgent("Atlas", domain.ProfileInput{})
	other, _ := e.newAgent("Other", domain.ProfileInput{})
	name := "Hijacked"
	calls := map[string]func() error{
		"create": func() error {
			_, err := e.s.CreateAgent(ctx, ag, domain.CreateAgent{OperationID: op(), Name: "Spawn", Profile: domain.ProfileInput{Harness: "codex"}})
			return err
		},
		"update": func() error {
			_, err := e.s.UpdateTeammate(ctx, ag, domain.UpdateTeammate{OperationID: op(), ID: tm.ID, Name: &name})
			return err
		},
		"profile": func() error {
			_, err := e.s.SetProfile(ctx, ag, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: domain.ProfileInput{Harness: "codex", MaxConcurrent: 20}})
			return err
		},
		"deactivate": func() error {
			_, err := e.s.Deactivate(ctx, ag, domain.Deactivate{OperationID: op(), ID: other.ID})
			return err
		},
		"reactivate": func() error {
			_, err := e.s.Reactivate(ctx, ag, domain.Reactivate{OperationID: op(), ID: other.ID})
			return err
		},
	}
	for what, call := range calls {
		if codeOf(t, call()) != "permission_denied" {
			t.Errorf("%s: an agent managed a teammate", what)
		}
	}
	if got, _ := e.s.GetTeammate(ctx, e.person, tm.ID); got.Name != "Atlas" || got.Profile.MaxConcurrent != 1 {
		t.Fatalf("%+v", got)
	}
}

// The acceptance case: changing a model preserves identity and history.
func TestChangingTheModelKeepsIdentityAndHistory(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, ag := e.newAgent("Atlas", domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-sonnet"})

	// Work done under revision 1.
	first := e.ready("done under the first model", "high", ag)
	r1 := e.mustClaim(ag, first)
	if r1.Claim.ProfileRevision == nil || *r1.Claim.ProfileRevision != 1 {
		t.Fatalf("a claim must record the profile revision in effect: %+v", r1.Claim)
	}
	authored, err := e.s.Create(ctx, ag, domain.Create{OperationID: op(), Title: "found by Atlas"})
	if err != nil || authored.CreatorID != tm.ID {
		t.Fatalf("%+v %v", authored, err)
	}

	// The model changes. A profile that is exactly the same mints nothing.
	next := domain.ProfileInput{Harness: "claude-code", Provider: "anthropic", Model: "claude-opus", MaxConcurrent: 2}
	updated, err := e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: next})
	if err != nil || updated.ID != tm.ID || updated.Profile.Revision != 2 || updated.Profile.Model != "claude-opus" {
		t.Fatalf("%+v %v", updated, err)
	}
	_, err = e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: next})
	if codeOf(t, err) != "no_change" {
		t.Fatalf("%v", err)
	}
	// Identity is the same actor: same ID, same authorship, same steward; the earlier revision is intact.
	revs, err := e.s.Profiles(ctx, e.person, tm.ID)
	if err != nil || len(revs) != 2 || revs[0].Revision != 2 || revs[1].Revision != 1 || revs[1].Model != "claude-sonnet" || revs[1].MaxConcurrent != 1 {
		t.Fatalf("%+v %v", revs, err)
	}
	if got, _ := e.s.Get(ctx, e.person, authored.ID); got.CreatorID != tm.ID {
		t.Fatal("authorship changed with the model")
	}
	// The old claim still says what it ran under; new work records the new revision.
	if cs, _ := e.s.Claims(ctx, e.person, first.ID); len(cs) != 1 || *cs[0].ProfileRevision != 1 {
		t.Fatalf("%+v", cs)
	}
	if _, err = e.s.Release(ctx, ag, domain.Release{OperationID: op(), ID: first.ID, ClaimID: r1.Claim.ID, Generation: r1.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	second := e.ready("done under the second model", "high", ag)
	if r2 := e.mustClaim(ag, second); *r2.Claim.ProfileRevision != 2 {
		t.Fatalf("%+v", r2.Claim)
	}
	// Renaming does not change the ID either, and the trail says what happened, in order.
	newName := "Atlas Prime"
	renamed, err := e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: tm.ID, Name: &newName})
	if err != nil || renamed.ID != tm.ID || renamed.Name != "Atlas Prime" {
		t.Fatalf("%+v %v", renamed, err)
	}
	events, _ := e.s.TeammateEvents(ctx, e.person, tm.ID)
	var kinds []string
	for _, ev := range events {
		kinds = append(kinds, ev.Kind)
	}
	if strings.Join(kinds, ",") != "renamed,profile_revised,created" {
		t.Fatalf("%v", kinds)
	}
}

func TestProfilePolicyDecidesWhatAnAgentMayBeAssigned(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	domain.ExecutionPolicies["propose-only"] = "test policy"
	t.Cleanup(func() { delete(domain.ExecutionPolicies, "propose-only") })
	tm, ag := e.newAgent("Narrow", domain.ProfileInput{Harness: "codex", Policies: []string{"propose-only"}})

	// The helper assigns review-gated work, which this agent's profile does not support.
	i := newIssue(t, e.s, e.person, "needs a policy")
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) {
		u.Description = sptr("Outcome")
		u.Priority = sptr("high")
		u.OwnerID = sptr(e.person.Actor.ID)
		u.Acceptance = &[]string{"Done"}
		u.ExecutorID = sptr(tm.ID)
		u.Context = sptr("ctx")
		u.ValidationPlan = sptr("plan")
		u.ExecutionPolicy = sptr("review-gated")
	})
	_, err := e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"})
	if r := details(t, err); missing(r) != "executionPolicy" || !strings.Contains(r.Missing[0].Message, "profile") {
		t.Fatalf("%+v", r)
	}
	i = mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.ExecutionPolicy = sptr("propose-only") })
	if i, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	// A profile change that would strand that Ready issue is refused, and names it.
	_, err = e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: domain.ProfileInput{Harness: "codex", Policies: []string{"review-gated"}}})
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "profile_conflict" || !strings.Contains(de.Message, i.Identifier) {
		t.Fatalf("%v", err)
	}
	if got, _ := e.s.GetTeammate(ctx, e.person, tm.ID); got.Profile.Revision != 1 {
		t.Fatal("a refused profile change was applied")
	}
	// Move the issue out of Ready and the change goes through.
	if _, err = e.s.Transition(ctx, e.person, domain.Transition{OperationID: op(), ID: i.ID, ExpectedRevision: i.Revision, To: "triage"}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: domain.ProfileInput{Harness: "codex", Policies: []string{"review-gated"}}}); err != nil {
		t.Fatal(err)
	}
	_ = ag
}

func TestProfileLimitsHowMuchAnAgentHolds(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, one := e.newAgent("Solo", domain.ProfileInput{})
	_, two := e.newAgent("Pair", domain.ProfileInput{MaxConcurrent: 2})

	a, b := e.ready("a", "high", one), e.ready("b", "high", one)
	ra := e.mustClaim(one, a)
	_, err := e.claim(one, b, 0)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "concurrency_limit" {
		t.Fatalf("%v", err)
	}
	if d, _ := de.Details.(map[string]any); d["limit"] != 1 || d["active"] != 1 {
		t.Fatalf("%#v", de.Details)
	}
	if got := e.issue(b.ID); got.Status != "ready" || e.active(b.ID) != 0 {
		t.Fatal("a refused claim changed the issue")
	}
	// claim_next stops at the limit instead of looking for something else to take.
	_, err = e.s.ClaimNext(ctx, one, domain.ClaimNext{OperationID: op()})
	if codeOf(t, err) != "concurrency_limit" {
		t.Fatalf("%v", err)
	}
	// Releasing frees a slot.
	if _, err = e.s.Release(ctx, one, domain.Release{OperationID: op(), ID: a.ID, ClaimID: ra.Claim.ID, Generation: ra.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.claim(one, b, 0); err != nil {
		t.Fatal(err)
	}
	// A limit of two allows two, not three.
	for _, title := range []string{"c", "d"} {
		e.mustClaim(two, e.ready(title, "low", two))
	}
	if _, err = e.claim(two, e.ready("e", "low", two), 0); codeOf(t, err) != "concurrency_limit" {
		t.Fatalf("%v", err)
	}
	e.checkInvariant()
}

func TestDeactivationRetiresWithoutDeleting(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, ag := e.newAgent("Retiring", domain.ProfileInput{})
	authored, _ := e.s.Create(ctx, ag, domain.Create{OperationID: op(), Title: "written before retiring"})
	running := e.ready("running", "high", ag)
	e.mustClaim(ag, running)
	waiting := e.ready("waiting", "low", ag)
	mine := newIssue(t, e.s, e.person, "reviewed by nobody yet")
	mustPatch(t, e.s, e.person, mine, func(u *domain.Update) { u.ExecutorID = sptr(tm.ID) })

	res, err := e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: tm.ID, Reason: "moved to another harness"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Teammate.Active || res.Teammate.DeactivatedBy == nil || *res.Teammate.DeactivatedBy != e.person.Actor.ID || res.Teammate.DeactivationReason != "moved to another harness" || res.Teammate.ID != tm.ID {
		t.Fatalf("%+v", res.Teammate)
	}
	// Its claim ended safely and the work went back, instead of staying stuck in progress.
	if res.ReleasedClaims != 1 || e.active(running.ID) != 0 || e.issue(running.ID).Status != "ready" {
		t.Fatalf("%+v", res)
	}
	var reason string
	e.db.QueryRow("SELECT end_reason FROM claim WHERE issue_id=?", running.ID).Scan(&reason)
	if reason != "holder deactivated" {
		t.Fatalf("%q", reason)
	}
	// The work that now needs a person is returned, with the role each issue is held in.
	if res.NeedsTotal != 3 || len(res.NeedsAttention) != 3 {
		t.Fatalf("%+v", res.NeedsAttention)
	}
	for _, a := range res.NeedsAttention {
		if len(a.Roles) != 1 || a.Roles[0] != "executor" {
			t.Errorf("%+v", a)
		}
	}
	// Nothing was deleted: authorship and history are intact.
	if got, _ := e.s.Get(ctx, e.person, authored.ID); got.CreatorID != tm.ID {
		t.Fatal("authorship lost")
	}
	if n := count(t, e.db, "SELECT count(*) FROM actor WHERE id='"+tm.ID+"'"); n != 1 {
		t.Fatal("the actor row was deleted")
	}

	// A deactivated teammate cannot act, claim or be handed work.
	if _, err = e.s.Create(ctx, ag, domain.Create{OperationID: op(), Title: "still typing"}); codeOf(t, err) != "actor_inactive" {
		t.Fatalf("%v", err)
	}
	if _, err = e.claim(ag, waiting, 0); codeOf(t, err) != "actor_inactive" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ClaimNext(ctx, ag, domain.ClaimNext{OperationID: op()}); codeOf(t, err) != "actor_inactive" {
		t.Fatalf("%v", err)
	}
	fresh := newIssue(t, e.s, e.person, "new work")
	for _, f := range []func(*domain.Update){
		func(u *domain.Update) { u.ExecutorID = sptr(tm.ID) },
		func(u *domain.Update) { u.OwnerID = sptr(tm.ID) },
		func(u *domain.Update) { u.ReviewerID = sptr(tm.ID) },
	} {
		if _, err = patch(t, e.s, e.person, fresh, f); err == nil {
			t.Fatal("work was assigned to a deactivated teammate")
		}
	}
	// It disappears from the default roster but remains findable, marked inactive.
	active, _ := e.s.ListTeammates(ctx, e.person, domain.TeammateQuery{Kind: "agent"})
	all, _ := e.s.ListTeammates(ctx, e.person, domain.TeammateQuery{Kind: "agent", IncludeInactive: true})
	for _, a := range active {
		if a.ID == tm.ID {
			t.Fatal("a deactivated teammate is in the default roster")
		}
	}
	var listed *domain.Teammate
	for n := range all {
		if all[n].ID == tm.ID {
			listed = &all[n]
		}
	}
	if listed == nil || listed.Active || len(all) != len(active)+1 {
		t.Fatalf("%d active, %d total, %+v", len(active), len(all), listed)
	}
	if _, err = e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: tm.ID}); codeOf(t, err) != "no_change" {
		t.Fatalf("%v", err)
	}
	// Reassigning the surfaced work to another agent restores service.
	_, other := e.newAgent("Successor", domain.ProfileInput{})
	moved := mustPatch(t, e.s, e.person, e.issue(waiting.ID), func(u *domain.Update) { u.ExecutorID = sptr(other.Actor.ID) })
	if moved.Status != "ready" {
		t.Fatalf("%+v", moved)
	}
	e.mustClaim(other, moved)

	// Reactivation brings the teammate back without giving back its claims.
	back, err := e.s.Reactivate(ctx, e.person, domain.Reactivate{OperationID: op(), ID: tm.ID})
	if err != nil || !back.Active || back.DeactivatedAt != nil || back.DeactivationReason != "" {
		t.Fatalf("%+v %v", back, err)
	}
	if e.active(running.ID) != 0 {
		t.Fatal("reactivation resurrected a claim")
	}
	if _, err = e.s.Create(ctx, ag, domain.Create{OperationID: op(), Title: "back at work"}); err != nil {
		t.Fatal(err)
	}
	events, _ := e.s.TeammateEvents(ctx, e.person, tm.ID)
	var kinds []string
	for _, ev := range events {
		kinds = append(kinds, ev.Kind)
	}
	if strings.Join(kinds, ",") != "reactivated,deactivated,created" {
		t.Fatalf("%v", kinds)
	}
	e.checkInvariant()
}

func TestDeactivationGuards(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	if _, err := e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: e.person.Actor.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	// A second person (local setups have one; this is how a shared workspace will look).
	boss := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	e.db.Exec("UPDATE actor SET display_name='Sam' WHERE id='person-2'")
	tm, err := e.s.CreateAgent(ctx, boss, domain.CreateAgent{OperationID: op(), Name: "Sam's agent", Profile: domain.ProfileInput{Harness: "codex"}})
	if err != nil || *tm.StewardID != "person-2" {
		t.Fatalf("%+v %v", tm, err)
	}
	// A steward cannot be retired while agents depend on them.
	_, err = e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: "person-2"})
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "has_dependents" || !strings.Contains(de.Message, "Sam's agent") {
		t.Fatalf("%v", err)
	}
	// Give the agent another steward, and a deactivated person cannot steward anything.
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: tm.ID, StewardID: sptr(e.person.Actor.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: "person-2"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: tm.ID, StewardID: sptr("person-2")})
	if codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.CreateAgent(ctx, e.person, domain.CreateAgent{OperationID: op(), Name: "Orphan", StewardID: "person-2", Profile: domain.ProfileInput{Harness: "codex"}}); err == nil {
		t.Fatal("an agent was given a deactivated steward")
	}
	// The system actor is not a teammate at all.
	var sys string
	e.db.QueryRow("SELECT id FROM actor WHERE kind='system'").Scan(&sys)
	if _, err = e.s.GetTeammate(ctx, e.person, sys); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: sys}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	// Reactivating a teammate whose steward is gone, or whose name is now taken, is refused.
	if _, err = e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: tm.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.CreateAgent(ctx, e.person, domain.CreateAgent{OperationID: op(), Name: "Sam's agent", Profile: domain.ProfileInput{Harness: "codex"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.Reactivate(ctx, e.person, domain.Reactivate{OperationID: op(), ID: tm.ID}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
}

func TestUpdateAndRosterOrdering(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	zed, _ := e.newAgent("zed", domain.ProfileInput{})
	alpha, _ := e.newAgent("Alpha", domain.ProfileInput{})
	// People first, then agents by name regardless of case.
	all, err := e.s.ListTeammates(ctx, e.person, domain.TeammateQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, t := range all {
		names = append(names, t.Name)
	}
	// The two raw fixture agents have no name: unnamed teammates sort last, never first.
	if strings.Join(names, ",") != "You,Alpha,zed,," {
		t.Fatalf("%q", names)
	}
	if only, _ := e.s.ListTeammates(ctx, e.person, domain.TeammateQuery{Kind: "human"}); len(only) != 1 {
		t.Fatal("kind filter")
	}
	if _, err = e.s.ListTeammates(ctx, e.person, domain.TeammateQuery{Kind: "robot"}); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
	// A person can rename themself and take a role; the ID stays.
	me, err := e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: e.person.Actor.ID, Name: sptr("Pat"), Role: sptr("Founder")})
	if err != nil || me.ID != e.person.Actor.ID || me.Name != "Pat" || me.Role != "Founder" {
		t.Fatalf("%+v %v", me, err)
	}
	// Only an agent has a steward or a profile.
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: me.ID, StewardID: sptr(me.ID)}); err == nil {
		t.Fatal("a person was given a steward")
	}
	if _, err = e.s.SetProfile(ctx, e.person, domain.SetProfile{OperationID: op(), ID: me.ID, Profile: domain.ProfileInput{Harness: "codex"}}); err == nil {
		t.Fatal("a person was given an execution profile")
	}
	if _, err = e.s.Profiles(ctx, e.person, me.ID); err == nil {
		t.Fatal("profiles of a person")
	}
	// Edits that change nothing, or nothing at all, are refused rather than silently accepted.
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: alpha.ID, Name: sptr("Alpha")}); codeOf(t, err) != "no_change" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: alpha.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: alpha.ID, Name: sptr("zed")}); codeOf(t, err) != "already_exists" {
		t.Fatalf("%v", err)
	}
	e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: zed.ID})
	if _, err = e.s.UpdateTeammate(ctx, e.person, domain.UpdateTeammate{OperationID: op(), ID: zed.ID, Role: sptr("x")}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	// Open work is counted per role so a roster can show what each teammate is carrying.
	i := newIssue(t, e.s, e.person, "carried")
	mustPatch(t, e.s, e.person, i, func(u *domain.Update) { u.OwnerID = sptr(e.person.Actor.ID); u.ReviewerID = sptr(e.person.Actor.ID) })
	if got, _ := e.s.GetTeammate(ctx, e.person, e.person.Actor.ID); got.OpenWork.Owner != 1 || got.OpenWork.Reviewer != 1 || got.OpenWork.Executor != 0 {
		t.Fatalf("%+v", got.OpenWork)
	}
}

// Agents imported from a legacy tk store are teammates too, with visibly weaker attribution.
func TestImportedAgentsCanBeManagedAsTeammates(t *testing.T) {
	s, c, _, _ := importSetup(t)
	f := newFixture(t)
	ctx := context.Background()
	if _, err := s.ImportLegacy(ctx, c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	agents, err := s.ListTeammates(ctx, c, domain.TeammateQuery{Kind: "agent"})
	if err != nil || len(agents) != 2 {
		t.Fatalf("%+v %v", agents, err)
	}
	for _, a := range agents {
		if a.Origin != "import" || a.Profile != nil || a.StewardID != nil || !a.Active {
			t.Errorf("an imported agent must be marked as imported and carry no invented profile or steward: %+v", a)
		}
	}
	// A person can adopt one: give it a steward and a declared profile.
	tm := agents[0]
	if _, err = s.UpdateTeammate(ctx, c, domain.UpdateTeammate{OperationID: op(), ID: tm.ID, StewardID: sptr(c.Actor.ID), Role: sptr("Imported helper")}); err != nil {
		t.Fatal(err)
	}
	adopted, err := s.SetProfile(ctx, c, domain.SetProfile{OperationID: op(), ID: tm.ID, Profile: domain.ProfileInput{Harness: "claude-code"}})
	if err != nil || adopted.Profile.Revision != 1 || adopted.Origin != "import" {
		t.Fatalf("%+v %v", adopted, err)
	}
}

func TestTeammateChangesWakeSubscribersAndLeaveTheFeedConsistent(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	got := make(chan error, 1)
	go func() {
		_, err := e.s.WaitChanges(ctx, e.person, 0, "", 400*time.Millisecond)
		got <- err
	}()
	time.Sleep(50 * time.Millisecond)
	e.newAgent("Quiet", domain.ProfileInput{})
	if err := <-got; err != nil {
		t.Fatalf("%v", err)
	}
	// Teammate edits are not issue history: they do not invent change-feed rows.
	if feed, _ := e.s.Changes(ctx, e.person, 0); len(feed) != 0 {
		t.Fatalf("%+v", feed)
	}
}
