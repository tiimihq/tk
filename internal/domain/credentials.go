package domain

import (
	"fmt"
	"sort"
	"strings"
)

// Agent credentials and scopes. Pure rules: which scopes exist, which scope each operation
// needs, and which operations only a person may perform however many scopes an agent holds.
// The hosted service must apply exactly the same table, so it lives here and not in a transport.

const (
	ScopeIssuesRead       = "issues:read"
	ScopeIssuesCreate     = "issues:create"
	ScopeIssuesUpdate     = "issues:update"
	ScopeIssuesTransition = "issues:transition"
	ScopeWorkClaim        = "work:claim"
	ScopeTeammatesRead    = "teammates:read"
)

// AllScopes lists every scope an agent credential can carry.
var AllScopes = []string{ScopeIssuesRead, ScopeIssuesCreate, ScopeIssuesUpdate, ScopeIssuesTransition, ScopeWorkClaim, ScopeTeammatesRead}

// DefaultAgentScopes are what a credential gets when none are named: enough to find, create
// and edit issues and to claim work, but not to move issues between statuses or see teammates.
var DefaultAgentScopes = []string{ScopeIssuesRead, ScopeIssuesCreate, ScopeIssuesUpdate, ScopeWorkClaim}

const (
	MaxCredentialsPerAgent = 5
	DefaultCredentialDays  = 90
	MaxCredentialDays      = 365
	MaxLabelLen            = 60

	CredentialPrefix = "tmi_"
)

// MethodAccess says what a method needs.
type MethodAccess struct {
	// HumanOnly methods can never be performed by an agent credential, whatever its scopes.
	HumanOnly bool
	// Scope is the scope an agent needs. Empty with HumanOnly=false means any authenticated caller.
	Scope string
}

var methodAccess = map[string]MethodAccess{
	"hello": {},

	"issues.search": {Scope: ScopeIssuesRead}, "issues.get": {Scope: ScopeIssuesRead}, "issues.readiness": {Scope: ScopeIssuesRead},
	"issues.claims": {Scope: ScopeIssuesRead}, "changes": {Scope: ScopeIssuesRead}, "changes.wait": {Scope: ScopeIssuesRead},
	"reviews.list": {Scope: ScopeIssuesRead}, "reviews.get": {Scope: ScopeIssuesRead},
	"attempts.list": {Scope: ScopeIssuesRead}, "attempts.get": {Scope: ScopeIssuesRead}, "attempts.context": {Scope: ScopeIssuesRead},
	"usage.summary": {Scope: ScopeIssuesRead}, "usage.cost": {Scope: ScopeIssuesRead}, "forecasts.get": {Scope: ScopeIssuesRead}, "budgets.list": {Scope: ScopeIssuesRead}, "budgets.alerts": {Scope: ScopeIssuesRead}, "pricing.rates": {Scope: ScopeIssuesRead}, "usage.events": {Scope: ScopeIssuesRead}, "usage.adjustments": {Scope: ScopeIssuesRead},

	"issues.create": {Scope: ScopeIssuesCreate}, "issues.file": {Scope: ScopeIssuesCreate},
	"issues.provenance": {Scope: ScopeIssuesRead}, "comments.list": {Scope: ScopeIssuesRead}, "fields.list": {Scope: ScopeIssuesRead}, "fields.events": {Scope: ScopeIssuesRead}, "schema.describe": {Scope: ScopeIssuesRead},

	// An actor's inbox is its own: it can read and mark only notices addressed to it. Preferences are a person's.
	"inbox.list": {Scope: ScopeIssuesRead}, "inbox.count": {Scope: ScopeIssuesRead}, "inbox.mark_read": {Scope: ScopeIssuesRead}, "inbox.mark_done": {Scope: ScopeIssuesRead},
	"inbox.preferences": {HumanOnly: true}, "inbox.set_preference": {HumanOnly: true},
	// An agent can read projects and link work to them; defining them is a planning decision for a person.
	// Sprints: an agent can read them, but only a person plans, commits, starts, changes, closes or cancels one.
	"sprints.list": {Scope: ScopeIssuesRead}, "sprints.get": {Scope: ScopeIssuesRead}, "sprints.events": {Scope: ScopeIssuesRead}, "sprints.report": {Scope: ScopeIssuesRead},
	"issues.decline": {HumanOnly: true}, "issues.defer": {HumanOnly: true}, "issues.split": {HumanOnly: true},
	"sprints.create": {HumanOnly: true}, "sprints.update": {HumanOnly: true}, "sprints.add_issues": {HumanOnly: true}, "sprints.remove_issues": {HumanOnly: true},
	"sprints.start": {HumanOnly: true}, "sprints.close": {HumanOnly: true}, "sprints.cancel": {HumanOnly: true},
	"projects.list": {Scope: ScopeIssuesRead}, "templates.list": {Scope: ScopeIssuesRead}, "templates.get": {Scope: ScopeIssuesRead}, "templates.events": {Scope: ScopeIssuesRead}, "projects.get": {Scope: ScopeIssuesRead}, "projects.events": {Scope: ScopeIssuesRead},
	"imports.sources": {HumanOnly: true}, "imports.preview": {HumanOnly: true}, "imports.apply": {HumanOnly: true}, "imports.runs": {HumanOnly: true},
	"workspace.get": {Scope: ScopeIssuesRead}, "search.status": {Scope: ScopeIssuesRead}, "attachments.list": {Scope: ScopeIssuesRead}, "attachments.get": {Scope: ScopeIssuesRead}, "attachments.add": {Scope: ScopeIssuesUpdate}, "attachments.detach": {HumanOnly: true}, "drafts.get": {HumanOnly: true}, "drafts.put": {HumanOnly: true}, "drafts.discard": {HumanOnly: true}, "views.list": {Scope: ScopeIssuesRead}, "search.rebuild": {HumanOnly: true}, "views.create": {HumanOnly: true}, "views.update": {HumanOnly: true}, "views.delete": {HumanOnly: true}, "workspace.rename": {HumanOnly: true},
	"metrics.query": {Scope: ScopeIssuesRead}, "metrics.records": {Scope: ScopeIssuesRead}, "metrics.definitions": {Scope: ScopeIssuesRead},
	"rules.list": {Scope: ScopeIssuesRead}, "rules.get": {Scope: ScopeIssuesRead}, "rules.events": {Scope: ScopeIssuesRead}, "rules.presets": {Scope: ScopeIssuesRead},
	"rules.create": {HumanOnly: true}, "rules.update": {HumanOnly: true}, "rules.archive": {HumanOnly: true}, "rules.restore": {HumanOnly: true}, "rules.adopt": {HumanOnly: true},
	"templates.create": {HumanOnly: true}, "templates.update": {HumanOnly: true}, "templates.archive": {HumanOnly: true}, "templates.restore": {HumanOnly: true},
	"projects.create": {HumanOnly: true}, "projects.update": {HumanOnly: true}, "projects.archive": {HumanOnly: true}, "projects.restore": {HumanOnly: true},
	"milestones.create": {HumanOnly: true}, "milestones.update": {HumanOnly: true}, "milestones.set_state": {HumanOnly: true},

	"issues.update": {Scope: ScopeIssuesUpdate}, "issues.link": {Scope: ScopeIssuesUpdate}, "issues.unlink": {Scope: ScopeIssuesUpdate},
	"issues.reorder": {Scope: ScopeIssuesUpdate}, "comments.add": {Scope: ScopeIssuesUpdate}, "issues.merge_duplicate": {Scope: ScopeIssuesUpdate}, "forecasts.set": {Scope: ScopeIssuesUpdate},

	"issues.transition": {Scope: ScopeIssuesTransition},

	"issues.claim": {Scope: ScopeWorkClaim}, "issues.claim_next": {Scope: ScopeWorkClaim},
	"issues.heartbeat": {Scope: ScopeWorkClaim}, "issues.release": {Scope: ScopeWorkClaim},
	"reviews.submit": {Scope: ScopeWorkClaim}, "handoffs.record": {Scope: ScopeWorkClaim},
	"attempts.start": {Scope: ScopeWorkClaim}, "attempts.record": {Scope: ScopeWorkClaim}, "attempts.attach_session": {Scope: ScopeWorkClaim},
	"attempts.end_session": {Scope: ScopeWorkClaim}, "attempts.finish": {Scope: ScopeWorkClaim},
	// An agent reports its own usage; the service forces its source to agent-report and its attempt to be its own.
	"usage.record": {Scope: ScopeWorkClaim}, "usage.record_batch": {Scope: ScopeWorkClaim},

	"teammates.list": {Scope: ScopeTeammatesRead}, "teammates.get": {Scope: ScopeTeammatesRead},
	"teammates.profiles": {Scope: ScopeTeammatesRead}, "teammates.events": {Scope: ScopeTeammatesRead},

	// Everything that changes who may do what, moves data in or out, or controls the service.
	"teammates.create_agent": {HumanOnly: true}, "teammates.update": {HumanOnly: true}, "teammates.set_profile": {HumanOnly: true},
	"teammates.deactivate": {HumanOnly: true}, "teammates.reactivate": {HumanOnly: true},
	// An agent may not cancel its own attempt or answer its own question: those are a person's calls.
	// Deciding on work is a person's call: an agent never accepts, returns or reopens, however many scopes it holds.
	"reviews.accept": {HumanOnly: true}, "reviews.return": {HumanOnly: true}, "reviews.reopen": {HumanOnly: true},
	"attempts.cancel": {HumanOnly: true}, "attempts.answer": {HumanOnly: true},
	"teammates.issue_credential": {HumanOnly: true}, "teammates.credentials": {HumanOnly: true}, "teammates.revoke_credential": {HumanOnly: true},
	"backup.create": {HumanOnly: true}, "backup.list": {HumanOnly: true}, "backup.verify": {HumanOnly: true}, "export.create": {HumanOnly: true},
	// Moving usage between issues and importing history are a person's calls.
	// An agent proposes a forecast; only a person adopts or dismisses one.
	"forecasts.adopt": {HumanOnly: true}, "forecasts.dismiss": {HumanOnly: true},
	// A budget is a person's decision about spending; an agent can read its limits but not set or silence them.
	"budgets.set": {HumanOnly: true}, "budgets.retire": {HumanOnly: true}, "budgets.ack": {HumanOnly: true},
	"pricing.set_rate": {HumanOnly: true}, "pricing.clear_rate": {HumanOnly: true},
	"usage.allocate": {HumanOnly: true}, "usage.normalize_legacy": {HumanOnly: true},
	// Reading a tool's logs is a permission only a person gives: no agent can add, enable, check, scan or remove a connection.
	"connections.list": {HumanOnly: true}, "connections.events": {HumanOnly: true}, "connections.add": {HumanOnly: true}, "connections.check": {HumanOnly: true},
	"connections.enable": {HumanOnly: true}, "connections.disable": {HumanOnly: true}, "connections.remove": {HumanOnly: true}, "connections.scan": {HumanOnly: true},
	// A credential for an outside service is a person's to give and take back. No agent can list, add, replace or remove one, and no method at all returns a secret.
	"themes.list": {HumanOnly: true}, "themes.inspect": {HumanOnly: true}, "themes.install": {HumanOnly: true}, "themes.compiled": {HumanOnly: true}, "themes.active": {HumanOnly: true}, "themes.activate": {HumanOnly: true}, "themes.reset": {HumanOnly: true}, "themes.remove": {HumanOnly: true}, "themes.events": {HumanOnly: true},
	"t3.status": {HumanOnly: true}, "t3.options": {HumanOnly: true}, "t3.set_launch": {HumanOnly: true}, "dispatch.launch": {HumanOnly: true}, "dispatch.cancel": {HumanOnly: true}, "dispatch.list": {HumanOnly: true}, "dispatch.get": {HumanOnly: true}, "dispatch.events": {HumanOnly: true}, "dispatch.reconcile": {HumanOnly: true}, "t3.events": {HumanOnly: true}, "t3.connect": {HumanOnly: true}, "t3.check": {HumanOnly: true}, "t3.disconnect": {HumanOnly: true},
	"secrets.list": {HumanOnly: true}, "secrets.events": {HumanOnly: true}, "secrets.add": {HumanOnly: true}, "secrets.replace": {HumanOnly: true}, "secrets.remove": {HumanOnly: true},
	// Defining what an issue can carry is a person's call; an agent can read the schema and set values the schema allows.
	"fields.create": {HumanOnly: true}, "fields.update": {HumanOnly: true}, "fields.archive": {HumanOnly: true}, "fields.restore": {HumanOnly: true},
	"legacy.preview": {HumanOnly: true}, "legacy.import": {HumanOnly: true}, "legacy.finalize": {HumanOnly: true},
	"service.status": {HumanOnly: true}, "service.shutdown": {HumanOnly: true},
}

// AccessFor returns what a method requires. known is false for a method with no entry, which
// callers must treat as "agents are denied": a new method is closed until someone decides.
func AccessFor(method string) (a MethodAccess, known bool) {
	a, known = methodAccess[method]
	return
}

// KnownMethods lists every method that has an access decision.
func KnownMethods() []string {
	out := make([]string, 0, len(methodAccess))
	for m := range methodAccess {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// Principal is who is calling and what they may do. A person has every scope and no
// credential; an agent has exactly the scopes of the credential it presented.
type Principal struct {
	Context      Context
	Human        bool
	Scopes       []string
	CredentialID string
}

func (p Principal) has(scope string) bool {
	for _, s := range p.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Allows decides whether the principal may call a method. People may call anything (the
// service still applies its own rules). An agent needs the method's scope, may never call a
// human-only method, and is denied any method nobody has classified.
func (p Principal) Allows(method string) error {
	if p.Human {
		return nil
	}
	a, known := AccessFor(method)
	switch {
	case !known:
		return Fail("permission_denied", "This operation is not available to agents", "method")
	case a.HumanOnly:
		return Fail("permission_denied", "This operation is only available to a person", "method")
	case a.Scope == "" || p.has(a.Scope):
		return nil
	}
	return FailWith("scope_denied", "This credential does not include the "+a.Scope+" scope", "method", map[string]any{"required": a.Scope, "granted": p.Scopes})
}

// VisibleMethods are the methods a principal may call, from a candidate list. An agent sees only
// what its scopes allow, so what it discovers is exactly what it can do.
func (p Principal) VisibleMethods(all []string) []string {
	out := []string{}
	for _, m := range all {
		if p.Allows(m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// ValidateScopes normalizes requested scopes: unknown names are refused, duplicates collapse,
// and none at all means the default set.
func ValidateScopes(requested []string) ([]string, error) {
	if len(requested) == 0 {
		return append([]string{}, DefaultAgentScopes...), nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range requested {
		if !in(AllScopes, s) {
			return nil, Fail("validation_failed", "Unknown scope "+s+"; valid scopes are "+strings.Join(AllScopes, ", "), "scopes")
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ---- shapes ----

// Credential is the public description of a credential. It never contains the secret.
type Credential struct {
	ID           string   `json:"id"`
	AgentID      string   `json:"agentId"`
	Label        string   `json:"label"`
	Prefix       string   `json:"prefix"` // the start of the token, to recognise it; not enough to use it
	Scopes       []string `json:"scopes"`
	CreatedAt    string   `json:"createdAt"`
	CreatedBy    string   `json:"createdBy"`
	ExpiresAt    string   `json:"expiresAt"`
	LastUsedAt   *string  `json:"lastUsedAt"`
	RevokedAt    *string  `json:"revokedAt"`
	RevokeReason string   `json:"revokeReason"`
	// Status is "active", "expired" or "revoked".
	Status string `json:"status"`
}

type IssueCredential struct {
	ID            string   `json:"id"` // the agent
	Label         string   `json:"label"`
	Scopes        []string `json:"scopes,omitempty"`
	ExpiresInDays int      `json:"expiresInDays,omitempty"`
}

// IssuedCredential is returned once, when a credential is created. Secret cannot be recovered
// later; lose it and issue another.
type IssuedCredential struct {
	Credential Credential `json:"credential"`
	Secret     string     `json:"secret"`
}

type RevokeCredential struct {
	OperationID  string `json:"operationId"`
	CredentialID string `json:"credentialId"`
	Reason       string `json:"reason,omitempty"`
}

func ValidateLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" || len([]rune(label)) > MaxLabelLen || hasControl(label) {
		return "", Fail("validation_failed", fmt.Sprintf("A label is 1–%d characters, for example the machine or tool that will use it", MaxLabelLen), "label")
	}
	return label, nil
}
