package app

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

const tokenA = "ghp_AAAA1111bbbb2222CCCC3333dddd"
const tokenB = "ghp_ZZZZ9999yyyy8888XXXX7777wwww"

func secretEnv(t *testing.T) (*claimEnv, *secrets.Memory) {
	e := newClaimEnv(t)
	m := secrets.NewMemory()
	e.s.SetSecretStore(m)
	return e, m
}

func (e *claimEnv) addSecret(label, secret string) (domain.ServiceSecret, error) {
	return e.s.AddSecret(context.Background(), e.person, domain.AddSecret{OperationID: op(), Service: "github", Label: label, DeclaredScopes: []string{"repo:read"}, Secret: secret})
}

// everything the database holds, as one string, so a test can prove a secret is nowhere in it.
func dumpAll(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	var b strings.Builder
	for _, n := range names {
		r, err := db.Query("SELECT * FROM " + n)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := r.Columns()
		for r.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			r.Scan(ptrs...)
			fmt.Fprintf(&b, "%s: %v\n", n, vals)
			for _, v := range vals {
				if bs, ok := v.([]byte); ok {
					b.WriteString(string(bs))
				}
			}
		}
		r.Close()
	}
	return b.String()
}

func mustNotContain(t *testing.T, what, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) || strings.Contains(text, hex.EncodeToString([]byte(s))) {
			t.Fatalf("%s contains a secret", what)
		}
	}
}

func TestSecretAddStoresOnlyInTheVault(t *testing.T) {
	e, m := secretEnv(t)
	got, err := e.addSecret("work token", tokenA)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "stored" || got.Store != "memory" || got.Service != "github" || len(got.DeclaredScopes) != 1 {
		t.Fatalf("%+v", got)
	}
	if v, _ := m.Get(secretRef(e.person.WorkspaceID, got.ID)); v != tokenA {
		t.Fatal("the vault does not hold the secret")
	}
	mustNotContain(t, "the database", dumpAll(t, e.db), tokenA)
	list, err := e.s.SecretsList(context.Background(), e.person)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	mustNotContain(t, "the list", fmt.Sprintf("%+v", list), tokenA)
	ev, _ := e.s.SecretEvents(context.Background(), e.person, got.ID)
	if len(ev) != 1 || ev[0].Kind != "added" {
		t.Fatalf("%+v", ev)
	}
	mustNotContain(t, "the history", fmt.Sprintf("%+v", ev), tokenA)
}

func TestSecretAddRefusals(t *testing.T) {
	e, m := secretEnv(t)
	ctx := context.Background()
	if _, err := e.addSecret("one", tokenA); err != nil {
		t.Fatal(err)
	}
	refs := len(m.Refs())
	cases := map[string]domain.AddSecret{
		"duplicate label": {Service: "github", Label: "one", Secret: tokenB},
		"bad service":     {Service: "slack", Label: "x", Secret: tokenB},
		"no label":        {Service: "github", Label: " ", Secret: tokenB},
		"empty secret":    {Service: "github", Label: "x", Secret: ""},
		"newline secret":  {Service: "github", Label: "x", Secret: "abc\ndef"},
		"long label":      {Service: "github", Label: strings.Repeat("l", 81), Secret: tokenB},
		"scope control":   {Service: "github", Label: "x", DeclaredScopes: []string{"a\nb"}, Secret: tokenB},
	}
	for name, in := range cases {
		in.OperationID = op()
		_, err := e.s.AddSecret(ctx, e.person, in)
		if err == nil {
			t.Errorf("%s accepted", name)
			continue
		}
		if name == "duplicate label" {
			var d *domain.Error
			if !errors.As(err, &d) || d.Code != "already_exists" {
				t.Errorf("a duplicate must be refused as already_exists, not %v", err)
			}
		}
		mustNotContain(t, name+" error", err.Error(), tokenB)
	}
	if len(m.Refs()) != refs {
		t.Fatal("a refused add left something in the vault")
	}
	// the same label under another service is fine
	if _, err := e.s.AddSecret(ctx, e.person, domain.AddSecret{OperationID: op(), Service: "linear", Label: "one", Secret: tokenB}); err != nil {
		t.Fatal(err)
	}
}

func TestSecretAddWithNoUsableStoreFailsAndSaysSo(t *testing.T) {
	e := newClaimEnv(t) // no store configured
	_, err := e.addSecret("x", tokenA)
	var d *domain.Error
	if !errors.As(err, &d) || d.Code != "secrets_unavailable" {
		t.Fatalf("%v", err)
	}
	mustNotContain(t, "the database", dumpAll(t, e.db), tokenA)
	if l, _ := e.s.SecretsList(context.Background(), e.person); len(l) != 0 {
		t.Fatal("a record was kept with no store to hold the secret")
	}
	// a store that fails, and whose own error echoes the secret, must not leak it
	e2, m := secretEnv(t)
	m.Fail = fmt.Errorf("write failed for value %s", tokenA)
	_, err = e2.addSecret("x", tokenA)
	if !errors.As(err, &d) || d.Code != "secrets_unavailable" {
		t.Fatalf("%v", err)
	}
	mustNotContain(t, "the error", err.Error(), tokenA)
	if l, _ := e2.s.SecretsList(context.Background(), e2.person); len(l) != 0 {
		t.Fatal("a record was kept although the store refused")
	}
}

func TestSecretAddIsIdempotentAndLeavesNoSecretInTheReceipt(t *testing.T) {
	e, m := secretEnv(t)
	ctx := context.Background()
	in := domain.AddSecret{OperationID: "op-secret-1", Service: "github", Label: "a", Secret: tokenA}
	first, err := e.s.AddSecret(ctx, e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.s.AddSecret(ctx, e.person, in)
	if err != nil || again.ID != first.ID || len(m.Refs()) != 1 {
		t.Fatalf("retry created another: %+v %v refs=%d", again, err, len(m.Refs()))
	}
	// a retry carrying a different secret under the same operation id is the same operation: it returns
	// the first result and does not touch the vault (the secret is not part of what identifies a request)
	in.Secret = tokenB
	if r2, err := e.s.AddSecret(ctx, e.person, in); err != nil || r2.ID != first.ID {
		t.Fatalf("%+v %v", r2, err)
	}
	if v, _ := m.Get(secretRef(e.person.WorkspaceID, first.ID)); v != tokenA {
		t.Fatal("a replayed operation changed the stored secret")
	}
	// the same operation id with a different label is a conflict
	in.Label = "b"
	if _, err = e.s.AddSecret(ctx, e.person, in); err == nil {
		t.Fatal("operation id reused with different input was accepted")
	}
	var res string
	if err = e.db.QueryRow("SELECT group_concat(input_hash||result) FROM receipt WHERE operation_id='op-secret-1'").Scan(&res); err != nil {
		t.Fatal(err)
	}
	mustNotContain(t, "the receipt", res, tokenA)
}

func TestSecretMissingThenReconnect(t *testing.T) {
	e, m := secretEnv(t)
	ctx := context.Background()
	rec, _ := e.addSecret("a", tokenA)
	m.Delete(secretRef(e.person.WorkspaceID, rec.ID)) // deleted in Keychain Access, or data restored on another Mac
	list, _ := e.s.SecretsList(ctx, e.person)
	if list[0].Status != "missing" || !strings.Contains(list[0].Detail, "Reconnect") {
		t.Fatalf("%+v", list[0])
	}
	err := e.s.UseSecret(ctx, e.person, rec.ID, func(string) error { t.Fatal("used a missing secret"); return nil })
	var d *domain.Error
	if !errors.As(err, &d) || d.Code != "secret_missing" {
		t.Fatalf("%v", err)
	}
	// replacing with an invalid value changes nothing; a valid one reconnects
	if _, err = e.s.ReplaceSecret(ctx, e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: "bad\nvalue"}); err == nil {
		t.Fatal("invalid replacement accepted")
	}
	got, err := e.s.ReplaceSecret(ctx, e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: tokenB})
	if err != nil || got.Status != "stored" || got.ReplacedAt == nil || got.ID != rec.ID {
		t.Fatalf("%+v %v", got, err)
	}
	var used string
	if err = e.s.UseSecret(ctx, e.person, rec.ID, func(s string) error { used = s; return nil }); err != nil || used != tokenB {
		t.Fatalf("%q %v", used, err)
	}
	mustNotContain(t, "the database", dumpAll(t, e.db), tokenA, tokenB)
	ev, _ := e.s.SecretEvents(ctx, e.person, rec.ID)
	if len(ev) != 2 || ev[0].Kind != "replaced" {
		t.Fatalf("%+v", ev)
	}
}

func TestSecretReplaceKeepsTheOldValueWhenTheStoreFails(t *testing.T) {
	e, m := secretEnv(t)
	rec, _ := e.addSecret("a", tokenA)
	m.Fail = errors.New("locked")
	if _, err := e.s.ReplaceSecret(context.Background(), e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: tokenB}); err == nil {
		t.Fatal("replace succeeded with a failing store")
	}
	m.Fail = nil
	if v, _ := m.Get(secretRef(e.person.WorkspaceID, rec.ID)); v != tokenA {
		t.Fatal("the old secret was lost")
	}
	if l, _ := e.s.SecretsList(context.Background(), e.person); l[0].ReplacedAt != nil {
		t.Fatal("a failed replace was recorded")
	}
}

func TestSecretRemoveDeletesFromTheVaultFirst(t *testing.T) {
	e, m := secretEnv(t)
	ctx := context.Background()
	rec, _ := e.addSecret("a", tokenA)
	ref := secretRef(e.person.WorkspaceID, rec.ID)
	// the store cannot be reached: the record must stay so the removal can be retried
	m.Fail = errors.New("keychain locked")
	if _, err := e.s.RemoveSecret(ctx, e.person, domain.SecretRef{OperationID: op(), ID: rec.ID}); err == nil {
		t.Fatal("removal reported success with a failing store")
	}
	m.Fail = nil
	if l, _ := e.s.SecretsList(ctx, e.person); len(l) != 1 {
		t.Fatal("the record was forgotten while the secret still exists")
	}
	got, err := e.s.RemoveSecret(ctx, e.person, domain.SecretRef{OperationID: op(), ID: rec.ID})
	if err != nil || got.Status != "removed" {
		t.Fatalf("%+v %v", got, err)
	}
	if ok, _ := m.Exists(ref); ok {
		t.Fatal("the secret is still in the vault")
	}
	if l, _ := e.s.SecretsList(ctx, e.person); len(l) != 0 {
		t.Fatal("record not removed")
	}
	ev, _ := e.s.SecretEvents(ctx, e.person, rec.ID)
	if len(ev) != 2 || ev[0].Kind != "removed" {
		t.Fatalf("history must outlive the record: %+v", ev)
	}
	if _, err = e.s.RemoveSecret(ctx, e.person, domain.SecretRef{OperationID: op(), ID: rec.ID}); err == nil {
		t.Fatal("removing a record that is gone should say not found")
	}
	// removing a record whose secret is already gone (missing) works
	rec2, _ := e.addSecret("b", tokenB)
	m.Delete(secretRef(e.person.WorkspaceID, rec2.ID))
	if _, err = e.s.RemoveSecret(ctx, e.person, domain.SecretRef{OperationID: op(), ID: rec2.ID}); err != nil {
		t.Fatalf("removing a missing secret: %v", err)
	}
}

func TestSecretAddCleansTheVaultWhenTheDatabaseStepFails(t *testing.T) {
	e, m := secretEnv(t)
	if _, err := e.db.Exec("DROP TABLE service_secret_event"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.addSecret("a", tokenA); err == nil {
		t.Fatal("expected a failure")
	}
	if len(m.Refs()) != 0 {
		t.Fatalf("a secret nobody can see was left in the vault: %v", m.Refs())
	}
}

func TestSecretAddCleansTheVaultWhenTheInsertFails(t *testing.T) {
	e, m := secretEnv(t)
	if _, err := e.db.Exec("CREATE TRIGGER refuse_secret BEFORE INSERT ON service_secret BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.addSecret("a", tokenA); err == nil {
		t.Fatal("expected a failure")
	}
	if len(m.Refs()) != 0 {
		t.Fatalf("a secret nobody can see was left in the vault: %v", m.Refs())
	}
}

func TestUseSecretRefusesAgentsAndUnknownIDs(t *testing.T) {
	e, _ := secretEnv(t)
	ctx := context.Background()
	rec, _ := e.addSecret("a", tokenA)
	called := false
	fn := func(string) error { called = true; return nil }
	if err := e.s.UseSecret(ctx, e.a1, rec.ID, fn); err == nil || called {
		t.Fatalf("an agent used a stored secret: %v", err)
	}
	if err := e.s.UseSecret(ctx, e.person, "no-such-id", fn); err == nil || called {
		t.Fatal("unknown id")
	}
	// another workspace's person cannot reach it either: the record is looked up within the caller's workspace
	other := domain.Context{WorkspaceID: "someone-else", Actor: e.person.Actor}
	if err := e.s.UseSecret(ctx, other, rec.ID, fn); err == nil || called {
		t.Fatal("cross-workspace use")
	}
	want := errors.New("connector failed")
	if err := e.s.UseSecret(ctx, e.person, rec.ID, func(string) error { return want }); !errors.Is(err, want) {
		t.Fatal("the caller's error must pass through")
	}
}

func TestSecretMethodsAreForPeopleOnly(t *testing.T) {
	for _, m := range []string{"secrets.list", "secrets.events", "secrets.add", "secrets.replace", "secrets.remove"} {
		a, known := domain.AccessFor(m)
		if !known || !a.HumanOnly {
			t.Errorf("%s must be person-only", m)
		}
	}
}

func TestSecretEventsAreAppendOnly(t *testing.T) {
	e, _ := secretEnv(t)
	rec, _ := e.addSecret("a", tokenA)
	if _, err := e.db.Exec("UPDATE service_secret_event SET kind='removed' WHERE secret_id=?", rec.ID); err == nil {
		t.Fatal("history was edited")
	}
	if _, err := e.db.Exec("DELETE FROM service_secret_event WHERE secret_id=?", rec.ID); err == nil {
		t.Fatal("history was deleted")
	}
}

func TestExportAndBackupCarryNoCredentialInformation(t *testing.T) {
	e, _ := secretEnv(t)
	e.s.SetDataDir(t.TempDir())
	if _, err := e.addSecret("my personal label", tokenA); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(res.Path)
	mustNotContain(t, "the export", string(raw), tokenA)
	if strings.Contains(string(raw), "my personal label") || strings.Contains(string(raw), "service_secret") && !strings.Contains(strings.Join(res.Excluded, ","), "service_secret") {
		t.Fatal("the export describes the person's credentials")
	}
	found := 0
	for _, x := range res.Excluded {
		if strings.HasPrefix(x, "service_secret") {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("both credential tables must be listed as excluded: %v", res.Excluded)
	}
}
