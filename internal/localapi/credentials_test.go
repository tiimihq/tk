package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

// harness is a running service, the person's connection, and a helper to connect as an agent
// using nothing but a credential.
type harness struct {
	t      *testing.T
	dir    string
	person *Client
	hello  Hello
	ws     string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := shortDir(t)
	stop := startService(t, dir)
	t.Cleanup(stop)
	h := &harness{t: t, dir: dir, person: NewClient(dir)}
	rawCall(t, h.person, "", "hello", "", &h.hello)
	h.ws = h.hello.WorkspaceID
	return h
}

func (h *harness) asPerson(method, input string, out any) error {
	return rawCall(h.t, h.person, h.ws, method, input, out)
}

// asAgent sends a request carrying only a credential in the envelope.
func (h *harness) asAgent(token, method, input string, out any) error {
	h.t.Helper()
	var in json.RawMessage
	if input != "" {
		in = json.RawMessage(input)
	}
	raw, err := h.person.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.ws, Method: method, Input: in, Credential: token})
	if err == nil && out != nil {
		if e := json.Unmarshal(raw, out); e != nil {
			h.t.Fatal(e)
		}
	}
	return err
}

func (h *harness) newAgent(name string) domain.Teammate {
	h.t.Helper()
	var tm domain.Teammate
	if err := h.asPerson("teammates.create_agent", `{"operationId":"h-agent-`+name+`","name":"`+name+`","profile":{"harness":"claude-code"}}`, &tm); err != nil {
		h.t.Fatal(err)
	}
	return tm
}

func (h *harness) credential(agent domain.Teammate, scopes string) domain.IssuedCredential {
	h.t.Helper()
	var out domain.IssuedCredential
	input := `{"id":"` + agent.ID + `","label":"test"` + scopes + `}`
	if err := h.asPerson("teammates.issue_credential", input, &out); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func errCode(err error) string {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}

func TestAnAgentWorksThroughTheSocketWithOnlyItsCredential(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	cred := h.credential(atlas, "")

	// Discovery: it learns who it is and exactly what it may do.
	var hello Hello
	if err := h.asAgent(cred.Secret, "hello", "", &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Actor.ID != atlas.ID || hello.Actor.Kind != "agent" || hello.WorkspaceID != h.ws || len(hello.Scopes) != len(domain.DefaultAgentScopes) {
		t.Fatalf("%+v", hello)
	}
	allowed := map[string]bool{}
	for _, m := range hello.Capabilities {
		allowed[m] = true
	}
	for _, must := range []string{"issues.search", "issues.get", "issues.create", "issues.update", "issues.claim", "issues.claim_next", "issues.heartbeat", "issues.release", "changes.wait"} {
		if !allowed[must] {
			t.Errorf("an agent with the default scopes should see %s", must)
		}
	}
	for _, mustNot := range []string{"backup.create", "export.create", "service.shutdown", "legacy.import", "teammates.update", "teammates.issue_credential", "issues.transition", "teammates.list"} {
		if allowed[mustNot] {
			t.Errorf("an agent with the default scopes must not be offered %s", mustNot)
		}
	}

	// It creates and finds work, as itself.
	var created domain.Issue
	if err := h.asAgent(cred.Secret, "issues.create", `{"operationId":"agent-create-01","title":"Login times out after a minute","type":"bug","priority":"high"}`, &created); err != nil {
		t.Fatal(err)
	}
	if created.CreatorID != atlas.ID || created.Status != "triage" || created.CreatorID == h.hello.Actor.ID {
		t.Fatalf("an agent's issue must be attributed to the agent and land in triage: %+v", created)
	}
	var found domain.Results
	if err := h.asAgent(cred.Secret, "issues.search", `{"text":"login minute","limit":10,"offset":0}`, &found); err != nil || len(found.Issues) != 1 || found.Issues[0].ID != created.ID {
		t.Fatalf("%+v %v", found, err)
	}
	// The body can never say who is acting.
	if err := h.asAgent(cred.Secret, "issues.create", `{"operationId":"agent-create-02","title":"x","creatorId":"`+h.hello.Actor.ID+`"}`, nil); err == nil {
		t.Fatal("an agent named someone else as the creator")
	}
	// A person reads it and sees the agent as the author.
	var seen domain.Issue
	if err := h.asPerson("issues.get", `{"id":"`+created.ID+`"}`, &seen); err != nil || seen.CreatorID != atlas.ID {
		t.Fatalf("%+v %v", seen, err)
	}
}

// The payoff: the full claim cycle, driven by an agent under its own identity.
func TestAnAgentClaimsWorksAndReleasesOverTheSocket(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	rival := h.newAgent("Rival")
	cred, rivalCred := h.credential(atlas, ""), h.credential(rival, "")

	// A person plans the work and assigns it.
	var issue domain.Issue
	h.asPerson("issues.create", `{"operationId":"plan-create-01","title":"Fix the login timeout","priority":"high"}`, &issue)
	update := `{"operationId":"plan-edit-0001","id":"` + issue.ID + `","expectedRevision":"1","description":"Outcome","priority":"high","ownerId":"` + h.hello.Actor.ID +
		`","executorId":"` + atlas.ID + `","acceptance":["Fixed"],"context":"see docs","validationPlan":"run tests","executionPolicy":"review-gated"}`
	if err := h.asPerson("issues.update", update, &issue); err != nil {
		t.Fatal(err)
	}
	if err := h.asPerson("issues.transition", `{"operationId":"plan-ready-001","id":"`+issue.ID+`","expectedRevision":"`+itoa(issue.Revision)+`","to":"ready"}`, &issue); err != nil {
		t.Fatal(err)
	}

	// Another agent cannot take it; the assigned one claims the next eligible work in one call.
	if err := h.asAgent(rivalCred.Secret, "issues.claim", `{"operationId":"rival-claim-01","id":"`+issue.ID+`"}`, nil); errCode(err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if err := h.asAgent(rivalCred.Secret, "issues.claim_next", `{"operationId":"rival-next-001"}`, nil); errCode(err) != "no_eligible_work" {
		t.Fatalf("%v", err)
	}
	var claimed domain.ClaimResult
	if err := h.asAgent(cred.Secret, "issues.claim_next", `{"operationId":"atlas-next-001","leaseSeconds":300}`, &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.Issue.ID != issue.ID || claimed.Claim.HolderID != atlas.ID || claimed.Claim.ProfileRevision == nil || *claimed.Claim.ProfileRevision != 1 {
		t.Fatalf("%+v", claimed)
	}
	token := `"id":"` + issue.ID + `","claimId":"` + claimed.Claim.ID + `","generation":"` + itoa(claimed.Claim.Generation) + `"`
	if err := h.asAgent(cred.Secret, "issues.heartbeat", `{`+token+`}`, nil); err != nil {
		t.Fatal(err)
	}
	// The rival holds a valid credential, but not this claim.
	if err := h.asAgent(rivalCred.Secret, "issues.heartbeat", `{`+token+`}`, nil); errCode(err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	// A person sees the work running under the agent's name.
	var live []domain.Claim
	h.asPerson("issues.claims", `{"id":"`+issue.ID+`"}`, &live)
	if len(live) != 1 || live[0].HolderID != atlas.ID || live[0].State != "active" {
		t.Fatalf("%+v", live)
	}
	var back domain.Issue
	if err := h.asAgent(cred.Secret, "issues.release", `{"operationId":"atlas-rel-0001",`+token+`,"reason":"waiting on a decision"}`, &back); err != nil || back.Status != "ready" {
		t.Fatalf("%+v %v", back, err)
	}
	// The agent can also read what the change feed says it did, via its own scope.
	var feed domain.ChangeBatch
	if err := h.asAgent(cred.Secret, "changes.wait", `{"after":"0","timeoutMs":0}`, &feed); err != nil || len(feed.Changes) == 0 {
		t.Fatalf("%+v %v", feed, err)
	}
}

func TestScopesLimitWhatACredentialCanDo(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	reader := h.credential(atlas, `,"scopes":["issues:read"]`)

	var issue domain.Issue
	h.asPerson("issues.create", `{"operationId":"scope-create-01","title":"visible"}`, &issue)
	var found domain.Results
	if err := h.asAgent(reader.Secret, "issues.search", `{"text":"","limit":10,"offset":0}`, &found); err != nil || len(found.Issues) != 1 {
		t.Fatalf("%+v %v", found, err)
	}
	err := h.asAgent(reader.Secret, "issues.create", `{"operationId":"scope-create-02","title":"not allowed"}`, nil)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "scope_denied" {
		t.Fatalf("%v", err)
	}
	if d, _ := de.Details.(map[string]any); d["required"] != "issues:create" {
		t.Fatalf("%#v", de.Details)
	}
	for _, m := range []string{"issues.update", "issues.transition", "issues.claim", "teammates.list"} {
		if errCode(h.asAgent(reader.Secret, m, `{}`, nil)) != "scope_denied" {
			t.Errorf("%s was not refused by scope", m)
		}
	}
	if err := h.asPerson("issues.search", `{"text":"not allowed","limit":10,"offset":0}`, &found); err != nil || len(found.Issues) != 0 {
		t.Fatal("a refused create left an issue behind")
	}
}

// Even a credential holding every scope cannot administrate: those operations are a person's.
func TestAnAgentCannotAdministrateWhateverItHolds(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	var all string
	b, _ := json.Marshal(domain.AllScopes)
	all = `,"scopes":` + string(b)
	root := h.credential(atlas, all)

	for method, input := range map[string]string{
		"backup.create":               `{}`,
		"backup.list":                 `{}`,
		"export.create":               `{}`,
		"service.status":              `{}`,
		"service.shutdown":            `{}`,
		"legacy.preview":              `{"sourceHome":"/tmp"}`,
		"teammates.create_agent":      `{"operationId":"x-create-0001","name":"Clone","profile":{"harness":"codex"}}`,
		"teammates.update":            `{"operationId":"x-update-0001","id":"` + atlas.ID + `","role":"admin"}`,
		"teammates.set_profile":       `{"operationId":"x-prof-00001","id":"` + atlas.ID + `","profile":{"harness":"codex","maxConcurrent":20}}`,
		"teammates.deactivate":        `{"operationId":"x-deact-0001","id":"` + atlas.ID + `"}`,
		"teammates.issue_credential":  `{"id":"` + atlas.ID + `","label":"self issued"}`,
		"teammates.credentials":       `{"id":"` + atlas.ID + `"}`,
		"teammates.revoke_credential": `{"operationId":"x-revoke-001","credentialId":"` + root.Credential.ID + `"}`,
	} {
		if code := errCode(h.asAgent(root.Secret, method, input, nil)); code != "permission_denied" {
			t.Errorf("%s: %q", method, code)
		}
	}
	// And a method that nobody classified is closed, not open.
	if code := errCode(h.asAgent(root.Secret, "issues.delete_everything", `{}`, nil)); code != "permission_denied" {
		t.Errorf("an unclassified method: %q", code)
	}
	// Nothing changed behind the refusals.
	var self domain.Teammate
	h.asPerson("teammates.get", `{"id":"`+atlas.ID+`"}`, &self)
	if self.Role != "" || self.Profile.MaxConcurrent != 1 || !self.Active {
		t.Fatalf("%+v", self)
	}
	var list []domain.Credential
	h.asPerson("teammates.credentials", `{"id":"`+atlas.ID+`"}`, &list)
	if len(list) != 1 || list[0].Status != "active" {
		t.Fatalf("%+v", list)
	}
}

// A credential that does not authenticate must never be quietly replaced by the person's access.
func TestAFailedCredentialNeverFallsBackToTheirAccess(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	cred := h.credential(atlas, "")
	var issue domain.Issue
	h.asPerson("issues.create", `{"operationId":"fb-create-0001","title":"private to the person's view"}`, &issue)

	// Control: with no credential the same call works, as the person.
	var control domain.Results
	if err := h.asPerson("issues.search", `{"text":"","limit":10,"offset":0}`, &control); err != nil || len(control.Issues) != 1 {
		t.Fatalf("%+v %v", control, err)
	}
	parts := strings.Split(cred.Secret, "_")
	for name, bad := range map[string]string{
		"garbage":      "not-a-token",
		"wrong secret": "tmi_" + parts[1] + "_" + strings.Repeat("0", 64),
		"unknown id":   "tmi_" + strings.Repeat("a", 16) + "_" + parts[2],
	} {
		var out domain.Results
		err := h.asAgent(bad, "issues.search", `{"text":"","limit":10,"offset":0}`, &out)
		if errCode(err) != "unauthenticated" || len(out.Issues) != 0 {
			t.Errorf("%s: code %q, %d issues leaked", name, errCode(err), len(out.Issues))
		}
		// Even hello, which reveals identity, is not answered as the person.
		var hello Hello
		if err := h.asAgent(bad, "hello", "", &hello); errCode(err) != "unauthenticated" || hello.Actor.ID != "" {
			t.Errorf("%s: hello %+v %v", name, hello, err)
		}
	}
}

func TestRevocationAndDeactivationTakeEffectOnTheNextRequest(t *testing.T) {
	h := newHarness(t)
	atlas, other := h.newAgent("Atlas"), h.newAgent("Other")
	a, b := h.credential(atlas, ""), h.credential(other, "")
	search := `{"text":"","limit":5,"offset":0}`
	for _, c := range []domain.IssuedCredential{a, b} {
		if err := h.asAgent(c.Secret, "issues.search", search, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.asPerson("teammates.revoke_credential", `{"operationId":"rv-revoke-0001","credentialId":"`+a.Credential.ID+`","reason":"leaked in a log"}`, nil); err != nil {
		t.Fatal(err)
	}
	err := h.asAgent(a.Secret, "issues.search", search, nil)
	if errCode(err) != "credential_revoked" || !strings.Contains(err.Error(), "leaked in a log") {
		t.Fatalf("%v", err)
	}
	if err := h.asAgent(b.Secret, "issues.search", search, nil); err != nil {
		t.Fatalf("revoking one agent's credential disturbed another's: %v", err)
	}
	if err := h.asPerson("teammates.deactivate", `{"operationId":"rv-deact-00001","id":"`+other.ID+`"}`, nil); err != nil {
		t.Fatal(err)
	}
	if code := errCode(h.asAgent(b.Secret, "issues.search", search, nil)); code != "credential_revoked" {
		t.Fatalf("a deactivated agent's credential: %q", code)
	}
}

// Every method the service advertises has an access decision, so none can be added without one.
func TestEveryCapabilityHasAnAccessDecision(t *testing.T) {
	for _, m := range Capabilities {
		if _, known := domain.AccessFor(m); !known {
			t.Errorf("%s is advertised but has no access decision: agents would be refused it silently, or a future change might open it", m)
		}
	}
	advertised := map[string]bool{}
	for _, m := range Capabilities {
		advertised[m] = true
	}
	for _, m := range domain.KnownMethods() {
		if !advertised[m] {
			t.Errorf("%s has an access decision but is not a capability: a stale entry", m)
		}
	}
}

// The whole execution record over the real socket, by an agent holding only its credential.
func TestAnAgentRecordsItsExecutionOverTheSocket(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	next := h.newAgent("Next")
	cred, nextCred := h.credential(atlas, ""), h.credential(next, "")

	var issue domain.Issue
	h.asPerson("issues.create", `{"operationId":"ex-create-0001","title":"Fix the login timeout"}`, &issue)
	edit := `{"operationId":"ex-edit-000001","id":"` + issue.ID + `","expectedRevision":"1","description":"Outcome","priority":"high","ownerId":"` + h.hello.Actor.ID +
		`","executorId":"` + atlas.ID + `","acceptance":["Fixed"],"context":"see docs","validationPlan":"run tests","executionPolicy":"review-gated"}`
	if err := h.asPerson("issues.update", edit, &issue); err != nil {
		t.Fatal(err)
	}
	h.asPerson("issues.transition", `{"operationId":"ex-ready-000001","id":"`+issue.ID+`","expectedRevision":"`+itoa(issue.Revision)+`","to":"ready"}`, &issue)

	var claimed domain.ClaimResult
	if err := h.asAgent(cred.Secret, "issues.claim_next", `{"operationId":"ex-next-000001"}`, &claimed); err != nil {
		t.Fatal(err)
	}
	var d domain.AttemptDetail
	start := `{"operationId":"ex-start-00001","issueId":"` + issue.ID + `","claimId":"` + claimed.Claim.ID + `","generation":"` + itoa(claimed.Claim.Generation) +
		`","sessions":[{"harness":"claude-code","externalId":"sess-42","externalUrl":"https://example.com/s/42"}]}`
	if err := h.asAgent(cred.Secret, "attempts.start", start, &d); err != nil {
		t.Fatal(err)
	}
	if d.Attempt.State != "running" || d.Profile == nil || d.Brief.Title != "Fix the login timeout" || len(d.Sessions) != 1 || d.Attempt.ActorID != atlas.ID {
		t.Fatalf("%+v", d)
	}
	aid := `"attemptId":"` + d.Attempt.ID + `"`
	var q domain.AttemptEvent
	if err := h.asAgent(cred.Secret, "attempts.record", `{"operationId":"ex-q-00000001",`+aid+`,"kind":"question","text":"Make the timeout configurable?"}`, &q); err != nil {
		t.Fatal(err)
	}
	// Waiting is visible to a person, who answers; an agent cannot answer or cancel.
	var seen domain.AttemptDetail
	h.asPerson("attempts.get", `{"id":"`+d.Attempt.ID+`"}`, &seen)
	if seen.Attempt.State != "waiting" {
		t.Fatalf("%s", seen.Attempt.State)
	}
	for method, input := range map[string]string{
		"attempts.answer": `{"operationId":"ex-self-ans-01",` + aid + `,"questionId":"` + itoa(q.ID) + `","text":"yes"}`,
		"attempts.cancel": `{"operationId":"ex-self-can-01",` + aid + `}`,
	} {
		if errCode(h.asAgent(cred.Secret, method, input, nil)) != "permission_denied" {
			t.Errorf("an agent called %s", method)
		}
	}
	if err := h.asPerson("attempts.answer", `{"operationId":"ex-answer-0001",`+aid+`,"questionId":"`+itoa(q.ID)+`","text":"Yes"}`, nil); err != nil {
		t.Fatal(err)
	}
	var fin domain.Attempt
	if err := h.asAgent(cred.Secret, "attempts.finish", `{"operationId":"ex-finish-0001",`+aid+`,"outcome":"succeeded","summary":"Timeout is now configurable"}`, &fin); err != nil || fin.State != "succeeded" {
		t.Fatalf("%+v %v", fin, err)
	}
	// Succeeded is not accepted: the issue is still in progress and still claimed.
	h.asPerson("issues.get", `{"id":"`+issue.ID+`"}`, &issue)
	if issue.Status != "in_progress" {
		t.Fatalf("a finished attempt moved the issue: %s", issue.Status)
	}
	// A late report from the same worker is kept, flagged.
	var late domain.AttemptEvent
	if err := h.asAgent(cred.Secret, "attempts.record", `{"operationId":"ex-late-000001",`+aid+`,"kind":"note","text":"one more thing","dedupeKey":"obs-1"}`, &late); err != nil || !late.Late {
		t.Fatalf("%+v %v", late, err)
	}
	// Another agent can read the attempts only with read scope (default includes it), and sees the history.
	var list []domain.Attempt
	if err := h.asAgent(nextCred.Secret, "attempts.list", `{"id":"`+issue.ID+`"}`, &list); err != nil || len(list) != 1 || list[0].State != "succeeded" {
		t.Fatalf("%+v %v", list, err)
	}
	var pack domain.AttemptContext
	if err := h.asAgent(nextCred.Secret, "attempts.context", `{"id":"`+issue.ID+`"}`, &pack); err != nil || len(pack.Previous) != 1 || len(pack.Previous[0].LastEvents) == 0 {
		t.Fatalf("%+v %v", pack, err)
	}
	// ...but cannot write to an attempt that is not its own.
	if errCode(h.asAgent(nextCred.Secret, "attempts.record", `{"operationId":"ex-forge-00001",`+aid+`,"kind":"note","text":"forged"}`, nil)) != "permission_denied" {
		t.Fatal("an agent wrote to another agent's attempt")
	}
	// The wire carries ids and revisions as strings, like everywhere else.
	raw, _ := h.person.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.ws, Method: "attempts.get", Input: json.RawMessage(`{"id":"` + d.Attempt.ID + `","limit":"2"}`)})
	_ = raw
}

// From claim to done over the real socket: the agent does everything it is allowed to, and the
// decision stays with the person.
func TestAnAgentSubmitsAndAPersonDecidesOverTheSocket(t *testing.T) {
	h := newHarness(t)
	atlas := h.newAgent("Atlas")
	cred := h.credential(atlas, "")

	var issue domain.Issue
	h.asPerson("issues.create", `{"operationId":"rv-create-0001","title":"Fix the login timeout"}`, &issue)
	h.asPerson("issues.update", `{"operationId":"rv-edit-000001","id":"`+issue.ID+`","expectedRevision":"1","description":"Outcome","priority":"high","ownerId":"`+h.hello.Actor.ID+
		`","executorId":"`+atlas.ID+`","acceptance":["Fixed"],"context":"see docs","validationPlan":"run tests","executionPolicy":"review-gated"}`, &issue)
	h.asPerson("issues.transition", `{"operationId":"rv-ready-000001","id":"`+issue.ID+`","expectedRevision":"`+itoa(issue.Revision)+`","to":"ready"}`, &issue)

	var claimed domain.ClaimResult
	if err := h.asAgent(cred.Secret, "issues.claim_next", `{"operationId":"rv-claim-000001"}`, &claimed); err != nil {
		t.Fatal(err)
	}
	var d domain.AttemptDetail
	if err := h.asAgent(cred.Secret, "attempts.start", `{"operationId":"rv-start-000001","issueId":"`+issue.ID+`","claimId":"`+claimed.Claim.ID+`","generation":"`+itoa(claimed.Claim.Generation)+`"}`, &d); err != nil {
		t.Fatal(err)
	}
	aid := `"attemptId":"` + d.Attempt.ID + `"`
	// Finishing the process is not submitting, and submitting is not accepted: the issue is still in progress.
	if err := h.asAgent(cred.Secret, "attempts.finish", `{"operationId":"rv-finish-00001",`+aid+`,"outcome":"succeeded"}`, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.asAgent(cred.Secret, "reviews.submit", `{"operationId":"rv-nosub-00001",`+aid+`,"evidence":[]}`, nil); errCode(err) != "evidence_required" {
		t.Fatalf("%v", err)
	}
	var sub domain.SubmissionDetail
	submit := `{"operationId":"rv-submit-00001",` + aid + `,"summary":"Timeout configurable","handoff":{"done":"Added the setting","next":"Document it"},` +
		`"evidence":[{"kind":"check","label":"unit tests","result":"pass","command":"go test ./..."},{"kind":"link","label":"PR","url":"https://github.com/acme/app/pull/9"}]}`
	if err := h.asAgent(cred.Secret, "reviews.submit", submit, &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Submission.State != "pending" || sub.Issue.Status != "in_review" || len(sub.Submission.ReviewToken) != 64 {
		t.Fatalf("%+v", sub.Submission)
	}
	// The person's inbox shows it, ordered, with the evidence attached.
	var inbox []domain.Submission
	if err := h.asPerson("reviews.list", `{"state":"pending"}`, &inbox); err != nil || len(inbox) != 1 || inbox[0].IssueTitle != "Fix the login timeout" || inbox[0].EvidenceCount != 2 {
		t.Fatalf("%+v %v", inbox, err)
	}
	var detail domain.SubmissionDetail
	if err := h.asPerson("reviews.get", `{"id":"`+sub.Submission.ID+`"}`, &detail); err != nil || detail.Handoff == nil || len(detail.Evidence) != 2 {
		t.Fatalf("%+v %v", detail, err)
	}
	// The agent can read it (read scope) but never decide, whatever it tries.
	if err := h.asAgent(cred.Secret, "reviews.get", `{"id":"`+sub.Submission.ID+`"}`, nil); err != nil {
		t.Fatal(err)
	}
	for method, input := range map[string]string{
		"reviews.accept": `{"operationId":"rv-self-acc-01","submissionId":"` + sub.Submission.ID + `","reviewToken":"` + sub.Submission.ReviewToken + `"}`,
		"reviews.return": `{"operationId":"rv-self-ret-01","submissionId":"` + sub.Submission.ID + `","reason":"x"}`,
		"reviews.reopen": `{"operationId":"rv-self-reo-01","issueId":"` + issue.ID + `","reason":"x"}`,
	} {
		if errCode(h.asAgent(cred.Secret, method, input, nil)) != "permission_denied" {
			t.Errorf("an agent called %s", method)
		}
	}
	// The person decides, on exactly what they were shown.
	if err := h.asPerson("reviews.accept", `{"operationId":"rv-bad-token-01","submissionId":"`+sub.Submission.ID+`","reviewToken":"`+strings.Repeat("0", 64)+`"}`, nil); errCode(err) != "stale_submission" {
		t.Fatalf("%v", err)
	}
	var done domain.SubmissionDetail
	if err := h.asPerson("reviews.accept", `{"operationId":"rv-accept-00001","submissionId":"`+sub.Submission.ID+`","reviewToken":"`+sub.Submission.ReviewToken+`","note":"Thanks"}`, &done); err != nil {
		t.Fatal(err)
	}
	if done.Issue.Status != "done" || done.Submission.State != "accepted" || done.Submission.DecidedBy == nil || *done.Submission.DecidedBy != h.hello.Actor.ID {
		t.Fatalf("%+v", done.Submission)
	}
	// The change is visible to subscribers like any other issue change.
	var feed domain.ChangeBatch
	h.asPerson("changes.wait", `{"after":"0","timeoutMs":0}`, &feed)
	if last := feed.Changes[len(feed.Changes)-1]; last.IssueID != issue.ID || last.Revision != done.Issue.Revision {
		t.Fatalf("%+v", last)
	}
}
