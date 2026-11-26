package domain

import (
	"errors"
	"strings"
	"testing"
)

func agent(scopes ...string) Principal {
	return Principal{Context: Context{WorkspaceID: "w", Actor: Actor{ID: "agent-1", Kind: "agent"}}, Scopes: scopes, CredentialID: "cred"}
}

var person = Principal{Context: Context{WorkspaceID: "w", Actor: Actor{ID: "p", Kind: "human"}}, Human: true}

func code(err error) string {
	var de *Error
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}

func TestTheMethodTableIsInternallyConsistent(t *testing.T) {
	for _, m := range KnownMethods() {
		a, _ := AccessFor(m)
		if a.HumanOnly && a.Scope != "" {
			t.Errorf("%s is human-only yet names scope %s", m, a.Scope)
		}
		if a.Scope != "" && !in(AllScopes, a.Scope) {
			t.Errorf("%s needs scope %q, which does not exist: nobody could ever be granted it", m, a.Scope)
		}
	}
	// Every scope is used by at least one method, or it grants nothing.
	used := map[string]bool{}
	for _, m := range KnownMethods() {
		a, _ := AccessFor(m)
		used[a.Scope] = true
	}
	for _, s := range AllScopes {
		if !used[s] {
			t.Errorf("scope %s is granted but no method requires it", s)
		}
	}
	for _, s := range DefaultAgentScopes {
		if !in(AllScopes, s) {
			t.Errorf("default scope %s is not a scope", s)
		}
	}
}

// Whatever an agent is granted, the operations that decide who may do what stay with people.
func TestAnAgentWithEveryScopeStillCannotAdministrate(t *testing.T) {
	root := agent(AllScopes...)
	for _, m := range []string{
		"teammates.create_agent", "teammates.update", "teammates.set_profile", "teammates.deactivate", "teammates.reactivate",
		"teammates.issue_credential", "teammates.credentials", "teammates.revoke_credential",
		"attempts.cancel", "attempts.answer", "usage.allocate", "usage.normalize_legacy", "pricing.set_rate", "pricing.clear_rate", "forecasts.adopt", "forecasts.dismiss", "budgets.set", "budgets.retire", "budgets.ack", "connections.list", "connections.events", "connections.add", "connections.check", "connections.enable", "connections.disable", "connections.remove", "connections.scan", "reviews.accept", "reviews.return", "reviews.reopen",
		"backup.create", "backup.list", "backup.verify", "export.create", "fields.create", "fields.update", "fields.archive", "fields.restore",
		"legacy.preview", "legacy.import", "legacy.finalize", "service.status", "service.shutdown",
		"issues.decline", "issues.defer", "issues.split", // triage decisions on others' reports are a person's call (F09)
	} {
		if err := root.Allows(m); code(err) != "permission_denied" {
			t.Errorf("%s: %v", m, err)
		}
		if err := person.Allows(m); err != nil {
			t.Errorf("a person must be allowed %s: %v", m, err)
		}
	}
}

func TestScopesGateExactlyTheirMethods(t *testing.T) {
	cases := []struct {
		scope   string
		allowed []string
	}{
		{ScopeIssuesRead, []string{"issues.search", "issues.get", "issues.readiness", "issues.claims", "changes", "changes.wait", "attempts.list", "attempts.get", "attempts.context", "reviews.list", "reviews.get", "usage.summary", "usage.events", "usage.adjustments", "usage.cost", "pricing.rates", "forecasts.get", "budgets.list", "budgets.alerts", "issues.provenance", "schema.describe", "fields.list", "fields.events", "inbox.list", "inbox.count", "inbox.mark_read", "inbox.mark_done", "projects.list", "projects.get", "projects.events", "templates.list", "templates.get", "templates.events", "rules.list", "rules.get", "rules.events", "rules.presets", "sprints.list", "sprints.get", "sprints.events", "sprints.report", "metrics.query", "metrics.records", "metrics.definitions", "workspace.get", "search.status", "views.list", "attachments.list", "attachments.get", "comments.list"}},
		{ScopeIssuesCreate, []string{"issues.create", "issues.file"}},
		{ScopeIssuesUpdate, []string{"issues.update", "issues.link", "issues.unlink", "issues.reorder", "forecasts.set", "issues.merge_duplicate", "attachments.add", "comments.add"}},
		{ScopeIssuesTransition, []string{"issues.transition"}},
		{ScopeWorkClaim, []string{"issues.claim", "issues.claim_next", "issues.heartbeat", "issues.release", "attempts.start", "attempts.record", "attempts.attach_session", "attempts.end_session", "attempts.finish", "reviews.submit", "handoffs.record", "usage.record", "usage.record_batch"}},
		{ScopeTeammatesRead, []string{"teammates.list", "teammates.get", "teammates.profiles", "teammates.events"}},
	}
	for _, c := range cases {
		p := agent(c.scope)
		got := map[string]bool{}
		for _, m := range p.VisibleMethods(KnownMethods()) {
			got[m] = true
		}
		for _, m := range c.allowed {
			if !got[m] {
				t.Errorf("%s should allow %s", c.scope, m)
			}
			delete(got, m)
		}
		delete(got, "hello") // everyone may say hello
		if len(got) != 0 {
			t.Errorf("%s also allows %v", c.scope, got)
		}
	}
	// The refusal says which scope is missing and which were granted.
	err := agent(ScopeIssuesRead).Allows("issues.create")
	var de *Error
	if !errors.As(err, &de) || de.Code != "scope_denied" {
		t.Fatalf("%v", err)
	}
	d, _ := de.Details.(map[string]any)
	if d["required"] != ScopeIssuesCreate {
		t.Fatalf("%#v", de.Details)
	}
}

// A method nobody classified is closed to agents, so a forgotten method cannot become an
// accidental back door.
func TestUnclassifiedMethodsAreDeniedToAgents(t *testing.T) {
	if err := agent(AllScopes...).Allows("issues.delete_everything"); code(err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if err := person.Allows("issues.delete_everything"); err != nil {
		t.Fatal("people are not bound by the agent table")
	}
	if _, known := AccessFor("issues.delete_everything"); known {
		t.Fatal("test method is classified")
	}
	if err := agent().Allows("hello"); err != nil {
		t.Fatalf("every authenticated caller may say hello: %v", err)
	}
}

func TestVisibleMethodsMatchWhatTheAgentMayCall(t *testing.T) {
	p := agent(DefaultAgentScopes...)
	visible := p.VisibleMethods(KnownMethods())
	for _, m := range KnownMethods() {
		listed := false
		for _, v := range visible {
			listed = listed || v == m
		}
		if listed != (p.Allows(m) == nil) {
			t.Errorf("%s: discovery and enforcement disagree", m)
		}
	}
	for _, m := range visible {
		if strings.HasPrefix(m, "backup.") || strings.HasPrefix(m, "service.") || m == "issues.transition" {
			t.Errorf("a default credential can see %s", m)
		}
	}
}

func TestValidateScopesAndLabels(t *testing.T) {
	got, err := ValidateScopes(nil)
	if err != nil || strings.Join(got, ",") != strings.Join(DefaultAgentScopes, ",") {
		t.Fatalf("%v %v", got, err)
	}
	got, err = ValidateScopes([]string{ScopeWorkClaim, ScopeIssuesRead, ScopeWorkClaim})
	if err != nil || strings.Join(got, ",") != "issues:read,work:claim" {
		t.Fatalf("scopes are de-duplicated and ordered: %v %v", got, err)
	}
	for _, bad := range [][]string{{"admin"}, {"issues:read", "root"}, {"issues:*"}, {""}} {
		if _, err := ValidateScopes(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	// A defaults slice handed back must not alias the shared default.
	a, _ := ValidateScopes(nil)
	a[0] = "tampered"
	if DefaultAgentScopes[0] == "tampered" {
		t.Fatal("the default scopes were modified through a returned slice")
	}
	for _, l := range []string{"", "  ", strings.Repeat("x", 61), "bad\nlabel"} {
		if _, err := ValidateLabel(l); err == nil {
			t.Errorf("%q accepted", l)
		}
	}
	if got, err := ValidateLabel("  Sam's MacBook / T3  "); err != nil || got != "Sam's MacBook / T3" {
		t.Fatalf("%q %v", got, err)
	}
}
