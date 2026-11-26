package app

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

var tokenShape = regexp.MustCompile(`^tmi_[0-9a-f]{16}_[0-9a-f]{64}$`)

func (e *claimEnv) issueCred(agent domain.Teammate, in domain.IssueCredential) domain.IssuedCredential {
	e.t.Helper()
	in.ID = agent.ID
	if in.Label == "" {
		in.Label = "test machine"
	}
	out, err := e.s.IssueCredential(context.Background(), e.person, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestIssuedCredentialAuthenticatesAsExactlyThatAgent(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	other, _ := e.newAgent("Other", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{Label: "  Sam's laptop  "})

	if !tokenShape.MatchString(issued.Secret) || !strings.HasPrefix(issued.Secret, issued.Credential.Prefix) || len(issued.Credential.Prefix) != 12 {
		t.Fatalf("token %q prefix %q", issued.Secret, issued.Credential.Prefix)
	}
	cr := issued.Credential
	if cr.AgentID != tm.ID || cr.Label != "Sam's laptop" || cr.Status != "active" || cr.CreatedBy != e.person.Actor.ID || cr.LastUsedAt != nil || cr.RevokedAt != nil {
		t.Fatalf("%+v", cr)
	}
	if strings.Join(cr.Scopes, ",") != strings.Join(domain.DefaultAgentScopes, ",") && len(cr.Scopes) != len(domain.DefaultAgentScopes) {
		t.Fatalf("default scopes: %v", cr.Scopes)
	}
	exp, _ := time.Parse(stampLayout, cr.ExpiresAt)
	if got := exp.Sub(e.clock.now()); got != 90*24*time.Hour {
		t.Fatalf("default lifetime %v", got)
	}

	p, err := e.s.Authenticate(ctx, issued.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if p.Human || p.Context.Actor.ID != tm.ID || p.Context.Actor.Kind != "agent" || p.Context.WorkspaceID != e.person.WorkspaceID || p.CredentialID != cr.ID {
		t.Fatalf("%+v", p)
	}
	if p.Context.Actor.ID == other.ID || p.Context.Actor.ID == e.person.Actor.ID {
		t.Fatal("authenticated as the wrong identity")
	}
	// What it does is attributed to it, and the body cannot say otherwise.
	i, err := e.s.Create(ctx, p.Context, domain.Create{OperationID: op(), Title: "found by Atlas"})
	if err != nil || i.CreatorID != tm.ID || i.Status != "triage" {
		t.Fatalf("%+v %v", i, err)
	}
}

// The secret must exist only in the one response that issued it.
func TestTheSecretIsNeverStored(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{})
	secret := strings.Split(issued.Secret, "_")[2]

	var dbFile string
	rows, _ := e.db.Query("PRAGMA database_list")
	for rows.Next() {
		var seq int
		var name, file string
		rows.Scan(&seq, &name, &file)
		if name == "main" {
			dbFile = file
		}
	}
	rows.Close()
	e.db.Exec("PRAGMA wal_checkpoint(FULL)")
	for _, f := range []string{dbFile, dbFile + "-wal"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), issued.Secret) {
			t.Fatalf("the secret appears in %s", f)
		}
	}
	// Only its hash is kept, and the hash cannot be used as a token.
	var hash string
	e.db.QueryRow("SELECT secret_hash FROM agent_credential WHERE id=?", issued.Credential.ID).Scan(&hash)
	if hash != hashSecret(secret) || hash == secret || len(hash) != 64 {
		t.Fatalf("%q", hash)
	}
	if _, err := e.s.Authenticate(ctx, "tmi_"+issued.Credential.ID+"_"+hash); err == nil {
		t.Fatal("the stored hash was accepted as a secret")
	}
	// Nothing the API returns later contains it either.
	list, _ := e.s.ListCredentials(ctx, e.person, tm.ID)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), hash) {
		t.Fatalf("the listing leaks credential material: %s", raw)
	}
	// And no receipt holds it (issuing is deliberately not receipted).
	if n := count(t, e.db, "SELECT count(*) FROM receipt WHERE result LIKE '%"+secret+"%'"); n != 0 {
		t.Fatal("a receipt stored the secret")
	}
}

func TestEveryWayOfFailingToMatchLooksTheSame(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{})
	parts := strings.Split(issued.Secret, "_")
	flipped := parts[2][:63] + map[bool]string{true: "1", false: "0"}[parts[2][63] == '0']
	bad := map[string]string{
		"empty":            "",
		"just a prefix":    "tmi_",
		"no prefix":        parts[1] + "_" + parts[2],
		"wrong prefix":     "key_" + parts[1] + "_" + parts[2],
		"unknown id":       "tmi_" + strings.Repeat("0", 16) + "_" + parts[2],
		"wrong secret":     "tmi_" + parts[1] + "_" + flipped,
		"truncated secret": issued.Secret[:len(issued.Secret)-1],
		"extra characters": issued.Secret + "00",
		"extra segment":    issued.Secret + "_00",
		"uppercase":        strings.ToUpper(issued.Secret),
		"whitespace":       " " + issued.Secret,
		"someone's hash":   "tmi_" + parts[1] + "_" + hashSecret(parts[2]),
	}
	var wantMessage string
	for name, token := range bad {
		p, err := e.s.Authenticate(ctx, token)
		if codeOf(t, err) != "unauthenticated" {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if p.Human || p.Context.Actor.ID != "" {
			t.Errorf("%s: a failed authentication produced an identity: %+v", name, p)
		}
		msg := err.(*domain.Error).Message
		if wantMessage == "" {
			wantMessage = msg
		} else if msg != wantMessage {
			t.Errorf("%s: a different message reveals which part was wrong: %q vs %q", name, msg, wantMessage)
		}
	}
	if _, err := e.s.Authenticate(ctx, issued.Secret); err != nil {
		t.Fatalf("the real token stopped working: %v", err)
	}
}

func TestRevocationIsImmediateAndExplains(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, ag := e.newAgent("Atlas", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{})
	keep := e.issueCred(tm, domain.IssueCredential{Label: "second"})

	revoked, err := e.s.RevokeCredential(ctx, e.person, domain.RevokeCredential{OperationID: op(), CredentialID: issued.Credential.ID, Reason: "laptop lost"})
	if err != nil || revoked.Status != "revoked" || revoked.RevokedAt == nil || revoked.RevokeReason != "laptop lost" {
		t.Fatalf("%+v %v", revoked, err)
	}
	_, err = e.s.Authenticate(ctx, issued.Secret)
	if codeOf(t, err) != "credential_revoked" || !strings.Contains(err.Error(), "laptop lost") {
		t.Fatalf("a revoked credential must be refused at once, and say why: %v", err)
	}
	if _, err = e.s.Authenticate(ctx, keep.Secret); err != nil {
		t.Fatalf("revoking one credential disturbed another: %v", err)
	}
	if _, err = e.s.RevokeCredential(ctx, e.person, domain.RevokeCredential{OperationID: op(), CredentialID: issued.Credential.ID}); codeOf(t, err) != "no_change" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.RevokeCredential(ctx, e.person, domain.RevokeCredential{OperationID: op(), CredentialID: "nope"}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	list, _ := e.s.ListCredentials(ctx, e.person, tm.ID)
	if len(list) != 2 || list[0].Status == list[1].Status {
		t.Fatalf("%+v", list)
	}
	// An agent can never manage credentials, its own included.
	if _, err = e.s.IssueCredential(ctx, ag, domain.IssueCredential{ID: tm.ID, Label: "self-issued"}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.RevokeCredential(ctx, ag, domain.RevokeCredential{OperationID: op(), CredentialID: keep.Credential.ID}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.ListCredentials(ctx, ag, tm.ID); codeOf(t, err) != "permission_denied" {
		t.Fatalf("%v", err)
	}
}

func TestExpiry(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	short := e.issueCred(tm, domain.IssueCredential{ExpiresInDays: 1})
	long := e.issueCred(tm, domain.IssueCredential{ExpiresInDays: 365})
	for _, days := range []int{-1, 366, 1000} {
		if _, err := e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "x", ExpiresInDays: days}); err == nil {
			t.Errorf("%d days accepted", days)
		}
	}
	e.clock.advance(23 * time.Hour)
	if _, err := e.s.Authenticate(ctx, short.Secret); err != nil {
		t.Fatal(err)
	}
	e.clock.advance(2 * time.Hour)
	if _, err := e.s.Authenticate(ctx, short.Secret); codeOf(t, err) != "credential_expired" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.Authenticate(ctx, long.Secret); err != nil {
		t.Fatalf("a different credential expired early: %v", err)
	}
	list, _ := e.s.ListCredentials(ctx, e.person, tm.ID)
	statuses := map[string]int{}
	for _, c := range list {
		statuses[c.Status]++
	}
	if statuses["expired"] != 1 || statuses["active"] != 1 {
		t.Fatalf("%v", statuses)
	}
}

func TestDeactivatingAnAgentRevokesItsCredentialsForGood(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	a, b := e.issueCred(tm, domain.IssueCredential{}), e.issueCred(tm, domain.IssueCredential{Label: "b"})
	if _, err := e.s.Deactivate(ctx, e.person, domain.Deactivate{OperationID: op(), ID: tm.ID, Reason: "retired"}); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{a.Secret, b.Secret} {
		_, err := e.s.Authenticate(ctx, token)
		if codeOf(t, err) != "credential_revoked" || !strings.Contains(err.Error(), "deactivated") {
			t.Fatalf("%v", err)
		}
	}
	// Reactivating the agent does not bring the old credentials back; new ones are needed.
	if _, err := e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "while inactive"}); codeOf(t, err) != "invalid_state" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.Reactivate(ctx, e.person, domain.Reactivate{OperationID: op(), ID: tm.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Authenticate(ctx, a.Secret); codeOf(t, err) != "credential_revoked" {
		t.Fatalf("a revoked credential came back to life: %v", err)
	}
	fresh := e.issueCred(tm, domain.IssueCredential{Label: "after reactivation"})
	if _, err := e.s.Authenticate(ctx, fresh.Secret); err != nil {
		t.Fatal(err)
	}
	// A credential whose agent was deactivated behind its back (not via Deactivate) is refused too.
	e.db.Exec("UPDATE actor SET active=0 WHERE id=?", tm.ID)
	if _, err := e.s.Authenticate(ctx, fresh.Secret); codeOf(t, err) != "actor_inactive" {
		t.Fatalf("%v", err)
	}
}

func TestIssuingRulesAndLimits(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	for name, in := range map[string]domain.IssueCredential{
		"person target":  {ID: e.person.Actor.ID, Label: "x"},
		"unknown target": {ID: "ghost", Label: "x"},
		"no label":       {ID: tm.ID},
		"unknown scope":  {ID: tm.ID, Label: "x", Scopes: []string{"admin"}},
	} {
		if _, err := e.s.IssueCredential(ctx, e.person, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var issued []domain.IssuedCredential
	for n := 0; n < domain.MaxCredentialsPerAgent; n++ {
		issued = append(issued, e.issueCred(tm, domain.IssueCredential{Label: "c"}))
	}
	if _, err := e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "one too many"}); codeOf(t, err) != "limit_reached" {
		t.Fatalf("%v", err)
	}
	// Revoked and expired credentials do not use up the allowance.
	e.s.RevokeCredential(ctx, e.person, domain.RevokeCredential{OperationID: op(), CredentialID: issued[0].Credential.ID})
	if _, err := e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "replacement"}); err != nil {
		t.Fatal(err)
	}
	// Two credentials are never the same token.
	if issued[1].Secret == issued[2].Secret || issued[1].Credential.ID == issued[2].Credential.ID {
		t.Fatal("two credentials share material")
	}
	// Explicit scopes are kept, de-duplicated and ordered; none means the default set.
	narrow, err := e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "x", Scopes: []string{"work:claim", "issues:read", "work:claim"}})
	if err == nil {
		t.Fatalf("the agent is already at its limit, so this must be refused: %+v", narrow)
	}
	e.s.RevokeCredential(ctx, e.person, domain.RevokeCredential{OperationID: op(), CredentialID: issued[1].Credential.ID})
	narrow, err = e.s.IssueCredential(ctx, e.person, domain.IssueCredential{ID: tm.ID, Label: "x", Scopes: []string{"work:claim", "issues:read", "work:claim"}})
	if err != nil || strings.Join(narrow.Credential.Scopes, ",") != "issues:read,work:claim" {
		t.Fatalf("explicit scopes are kept, de-duplicated and ordered: %+v %v", narrow.Credential.Scopes, err)
	}
	p, err := e.s.Authenticate(ctx, narrow.Secret)
	if err != nil || strings.Join(p.Scopes, ",") != "issues:read,work:claim" {
		t.Fatalf("a principal carries exactly its credential's scopes: %+v %v", p.Scopes, err)
	}
}

func TestLastUsedIsRecordedButNotOnEveryRequest(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{})
	lastUsed := func() int64 {
		var v *int64
		e.db.QueryRow("SELECT last_used_ms FROM agent_credential WHERE id=?", issued.Credential.ID).Scan(&v)
		if v == nil {
			return 0
		}
		return *v
	}
	if lastUsed() != 0 {
		t.Fatal("a never-used credential claims to have been used")
	}
	e.s.Authenticate(ctx, issued.Secret)
	first := lastUsed()
	if first == 0 {
		t.Fatal("use was not recorded")
	}
	e.clock.advance(10 * time.Second)
	e.s.Authenticate(ctx, issued.Secret)
	if lastUsed() != first {
		t.Fatal("authentication wrote on every request")
	}
	e.clock.advance(2 * time.Minute)
	e.s.Authenticate(ctx, issued.Secret)
	if lastUsed() <= first {
		t.Fatal("use was not recorded after the throttle window")
	}
}

func TestRestoreRevokesEveryCredential(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	a, b := e.issueCred(tm, domain.IssueCredential{}), e.issueCred(tm, domain.IssueCredential{Label: "b"})
	if err := FinalizeRestore(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{a.Secret, b.Secret} {
		_, err := e.s.Authenticate(ctx, token)
		if codeOf(t, err) != "credential_revoked" || !strings.Contains(err.Error(), "restored") {
			t.Fatalf("a restore must not leave credentials usable: %v", err)
		}
	}
}

func TestCredentialsAreNotExported(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	tm, _ := e.newAgent("Atlas", domain.ProfileInput{})
	issued := e.issueCred(tm, domain.IssueCredential{Label: "unique-label-xyz"})
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	text := string(raw)
	for _, leak := range []string{strings.Split(issued.Secret, "_")[2], hashSecret(strings.Split(issued.Secret, "_")[2]), issued.Credential.ID, "unique-label-xyz", "agent_credential", "secret_hash"} {
		if strings.Contains(text, leak) {
			t.Errorf("the export contains %q", leak)
		}
	}
	if !strings.Contains(strings.Join(res.Excluded, "\n"), "agent_credential") {
		t.Fatal("the exclusion of credentials should be reported")
	}
}
