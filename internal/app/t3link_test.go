package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

const t3Token = "t3tok_SECRET_0123456789abcdefghijkl"
const t3Token2 = "t3tok_SECOND_9876543210zyxwvutsrqpon"

const fakeT3Tools = `{"tools":[
{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_launch","inputSchema":{"type":"object","properties":{"title":{},"clientRequestId":{}},"required":["title"]},"annotations":{"destructiveHint":true}},
{"name":"t3_thread_wait","inputSchema":{"type":"object","properties":{"threadId":{}}},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_interrupt","inputSchema":{"type":"object","properties":{"threadId":{},"clientRequestId":{}}},"annotations":{"destructiveHint":true}}]}`

const fakeT3Caps = `{"structuredContent":{"features":{"cancellation":true,"asyncPolling":true,"scheduledTasks":false},"providers":[{"displayName":"Claude","models":[{"id":"m1"},{"id":"m2"}]},{"displayName":"Codex","models":[{"id":"m3"}]}]},"content":[]}`

// fakeServer is a stand-in for a T3 Code server: it accepts one token, lists tools, answers the
// capabilities tool, and records every method and tool it is asked for.
type fakeServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	valid string
	tools string
	notT3 bool
	gate  chan struct{} // when set, an authenticated request waits for it
	// hook answers tool calls first when set; caps replaces the capabilities answer.
	hook    func(name string, args map[string]any) (string, bool)
	caps    string
	methods []string
	tooled  []string
	hits    atomic.Int64
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{valid: t3Token, tools: fakeT3Tools}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	f.mu.Lock()
	valid, tools, notT3, gate, hook, caps := f.valid, f.tools, f.notT3, f.gate, f.hook, f.caps
	f.mu.Unlock()
	if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+valid {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if gate != nil {
		<-gate
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	f.methods = append(f.methods, req.Method)
	if req.Method == "tools/call" {
		f.tooled = append(f.tooled, req.Params.Name)
	}
	f.mu.Unlock()
	reply := func(result string) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}
	switch req.Method {
	case "initialize":
		if notT3 {
			reply(`{"protocolVersion":"2025-06-18"}`)
			return
		}
		w.Header().Set("Mcp-Session-Id", "sess-0123456789")
		reply(`{"protocolVersion":"2025-06-18","serverInfo":{"name":"T3 Code","version":"0.1.9"}}`)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		reply(tools)
	case "tools/call":
		if hook != nil {
			if res, ok := hook(req.Params.Name, req.Params.Arguments); ok {
				reply(res)
				return
			}
		}
		if caps != "" {
			reply(caps)
			return
		}
		reply(fakeT3Caps)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (f *fakeServer) set(fn func(*fakeServer)) { f.mu.Lock(); fn(f); f.mu.Unlock() }
func (f *fakeServer) seen() (methods, tools string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.methods, ","), strings.Join(f.tooled, ",")
}

func (e *claimEnv) t3Secret(label, token string) domain.ServiceSecret {
	e.t.Helper()
	rec, err := e.s.AddSecret(context.Background(), e.person, domain.AddSecret{OperationID: op(), Service: "t3-code", Label: label, DeclaredScopes: []string{domain.T3ScopeRead}, Secret: token})
	if err != nil {
		e.t.Fatal(err)
	}
	return rec
}

func (e *claimEnv) connectT3(f *fakeServer, secretID string, expires *int) (domain.T3Status, error) {
	return e.s.ConnectT3(context.Background(), e.person, domain.ConnectT3{OperationID: op(), Address: f.srv.URL, SecretID: secretID, GrantedScope: domain.T3ScopeRead, ExpiresInSeconds: expires})
}

func t3Env(t *testing.T) (*claimEnv, *secrets.Memory, *fakeServer) {
	e, m := secretEnv(t)
	return e, m, newFakeServer(t)
}

func TestConnectingRecordsALinkOnlyAfterTheServerAcceptsTheSignIn(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	thirty := 30 * 24 * 3600
	st, err := e.connectT3(f, rec.ID, &thirty)
	if err != nil {
		t.Fatal(err)
	}
	l := st.Link
	if !st.Linked || l == nil || l.Status != domain.T3Connected || l.ServerName != "T3 Code" || l.ServerVersion != "0.1.9" || l.Providers != 2 || l.Models != 3 || l.Tools != 4 {
		t.Fatalf("%+v", st)
	}
	if !l.Features["cancellation"] || l.Features["scheduledTasks"] || !l.Launch.Offered || !l.Launch.RetryKey || l.Refreshable {
		t.Fatalf("%+v", l)
	}
	if l.GrantedScope != domain.T3ScopeRead || l.ExpiresAt == nil || l.ExpiresSoon || l.SecretID != rec.ID || l.CheckedAt == nil {
		t.Fatalf("%+v", l)
	}
	// The server was asked exactly three things, and the only tool called is the read-only one.
	methods, tools := f.seen()
	if methods != "initialize,notifications/initialized,tools/list,tools/call" || tools != "orchestrator_capabilities" {
		t.Fatalf("asked: %s / %s", methods, tools)
	}
	// The sign-in is nowhere Tiimi writes: not the database, the event, the result or the receipt.
	raw, _ := json.Marshal(st)
	ev, _ := e.s.T3Events(context.Background(), e.person)
	evRaw, _ := json.Marshal(ev)
	mustNotContain(t, "the result", string(raw), t3Token)
	mustNotContain(t, "the events", string(evRaw), t3Token)
	mustNotContain(t, "the database", dumpAll(t, e.db), t3Token)
	if len(ev) != 1 || ev[0].Kind != "connected" {
		t.Fatalf("%+v", ev)
	}
}

func TestAServerThatRefusesTheSignInLeavesNoLink(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	f.set(func(f *fakeServer) { f.valid = "something-else-entirely" })
	_, err := e.connectT3(f, rec.ID, nil)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "not_verified" {
		t.Fatalf("%v", err)
	}
	if st, _ := e.s.T3Status(context.Background(), e.person); st.Linked {
		t.Fatal("a link was recorded for a sign-in the server did not accept")
	}
	if ev, _ := e.s.T3Events(context.Background(), e.person); len(ev) != 0 {
		t.Fatalf("nothing happened, so nothing is recorded: %+v", ev)
	}
	// Not a T3 server at all: the same refusal, with its own reason.
	f.set(func(f *fakeServer) { f.valid, f.notT3 = t3Token, true })
	_, err = e.connectT3(f, rec.ID, nil)
	if !errors.As(err, &de) || de.Code != "not_verified" || !strings.Contains(de.Message, "not as a T3 Code server") {
		t.Fatalf("%v", err)
	}
	// And a server that is not there.
	f.srv.Close()
	if _, err = e.connectT3(f, rec.ID, nil); err == nil || !strings.Contains(err.Error(), "could not be reached") {
		t.Fatalf("%v", err)
	}
}

func TestConnectRefusalsThatNeedNoServer(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	gh, _ := e.addSecret("github one", tokenA)
	ctx := context.Background()
	ok := domain.ConnectT3{OperationID: op(), Address: f.srv.URL, SecretID: rec.ID, GrantedScope: domain.T3ScopeRead}
	neg, huge := -5, 400*24*3600
	for name, mut := range map[string]func(*domain.ConnectT3){
		"no credential":           func(c *domain.ConnectT3) { c.SecretID = "" },
		"unknown credential":      func(c *domain.ConnectT3) { c.SecretID = "nope" },
		"a github credential":     func(c *domain.ConnectT3) { c.SecretID = gh.ID },
		"a wider grant":           func(c *domain.ConnectT3) { c.GrantedScope = "orchestration:read orchestration:admin" },
		"operate only":            func(c *domain.ConnectT3) { c.GrantedScope = "orchestration:operate" },
		"negative lifetime":       func(c *domain.ConnectT3) { c.ExpiresInSeconds = &neg },
		"a lifetime over a year":  func(c *domain.ConnectT3) { c.ExpiresInSeconds = &huge },
		"plain http off loopback": func(c *domain.ConnectT3) { c.Address = "http://192.168.1.20:3773" },
		"an address with a path":  func(c *domain.ConnectT3) { c.Address = f.srv.URL + "/mcp" },
		"an address with a login": func(c *domain.ConnectT3) { c.Address = "https://user:pw@example.com" },
		"no address":              func(c *domain.ConnectT3) { c.Address = "" },
	} {
		in := ok
		in.OperationID = op()
		mut(&in)
		if _, err := e.s.ConnectT3(ctx, e.person, in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if m, _ := f.seen(); m != "" || f.hits.Load() != 0 {
		t.Fatalf("a refusal must not reach the server: %s hits=%d", m, f.hits.Load())
	}
}

func TestOnlyOneLinkExistsAndRenewingKeepsIt(t *testing.T) {
	e, _, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	first, err := e.connectT3(f, rec.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A second credential, or another address, is refused: disconnect first.
	other := e.t3Secret("T3 other", t3Token)
	if _, err = e.connectT3(f, other.ID, nil); err == nil {
		t.Fatal("a second link was accepted")
	}
	g := newFakeServer(t)
	if _, err = e.connectT3(g, rec.ID, nil); err == nil {
		t.Fatal("the same credential pointed at another server was accepted")
	}
	// Replacing the sign-in and connecting again with the same address and record renews the link.
	if _, err = e.s.ReplaceSecret(ctx, e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: t3Token2}); err != nil {
		t.Fatal(err)
	}
	f.set(func(f *fakeServer) { f.valid = t3Token2 })
	day := 24 * 3600
	renewed, err := e.connectT3(f, rec.ID, &day)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Link.ID != first.Link.ID || renewed.Link.ExpiresAt == nil || !renewed.Link.ExpiresSoon {
		t.Fatalf("%+v", renewed.Link)
	}
	ev, _ := e.s.T3Events(ctx, e.person)
	if len(ev) != 2 || ev[0].Kind != "reconnected" || ev[1].Kind != "connected" {
		t.Fatalf("%+v", ev)
	}
}

func TestARetriedConnectIsOneLinkAndOneEvent(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	in := domain.ConnectT3{OperationID: "connect-retry-0001", Address: f.srv.URL, SecretID: rec.ID, GrantedScope: domain.T3ScopeRead}
	a, err := e.s.ConnectT3(context.Background(), e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.s.ConnectT3(context.Background(), e.person, in)
	if err != nil || a.Link.ID != b.Link.ID {
		t.Fatalf("%v %+v", err, b)
	}
	if ev, _ := e.s.T3Events(context.Background(), e.person); len(ev) != 1 {
		t.Fatalf("%+v", ev)
	}
	in.Address = strings.Replace(f.srv.URL, "127.0.0.1", "localhost", 1)
	if _, err = e.s.ConnectT3(context.Background(), e.person, in); err == nil {
		t.Fatal("the same operation id with different input must be refused")
	}
}

func TestACheckRecordsWhatIsWrongAndKeepsWhatWasLearned(t *testing.T) {
	e, _, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	check := func() *domain.T3Link {
		st, err := e.s.CheckT3(ctx, e.person, domain.T3Ref{OperationID: op()})
		if err != nil {
			t.Fatal(err)
		}
		return st.Link
	}
	// The server stops accepting the sign-in.
	e.clock.advance(time.Minute)
	f.set(func(f *fakeServer) { f.valid = "revoked" })
	l := check()
	if l.Status != domain.T3SignInEnded || !strings.Contains(l.Detail, "no longer accepts") || l.ServerVersion != "0.1.9" || l.Providers != 2 {
		t.Fatalf("what was learned must survive a failed check: %+v", l)
	}
	// It is not T3 any more.
	f.set(func(f *fakeServer) { f.valid, f.notT3 = t3Token, true })
	if l = check(); l.Status != domain.T3NotT3 {
		t.Fatalf("%+v", l)
	}
	// It comes back, now with a different interface.
	f.set(func(f *fakeServer) {
		f.notT3 = false
		f.tools = strings.Replace(fakeT3Tools, `"clientRequestId":{}`, `"x":{}`, -1)
	})
	if l = check(); l.Status != domain.T3Connected || !l.Launch.Offered || l.Launch.RetryKey {
		t.Fatalf("a launch that cannot be retried safely must be reported as such: %+v", l)
	}
	// Down.
	f.srv.Close()
	if l = check(); l.Status != domain.T3Unreachable || !strings.Contains(l.Detail, "could not be reached") {
		t.Fatalf("%+v", l)
	}
	ev, _ := e.s.T3Events(ctx, e.person)
	if len(ev) != 5 || ev[0].Kind != "checked" {
		t.Fatalf("every check is on the record: %d", len(ev))
	}
	raw, _ := json.Marshal(ev)
	mustNotContain(t, "the history", string(raw), t3Token)
	// No link, no check.
	other, _, _ := t3Env(t)
	if _, err := other.s.CheckT3(ctx, other.person, domain.T3Ref{OperationID: op()}); err == nil {
		t.Fatal("checked a link that does not exist")
	}
}

func TestExpiryIsJudgedFromTheClockWithoutAskingTheServer(t *testing.T) {
	e, _, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	week := 7 * 24 * 3600
	if _, err := e.connectT3(f, rec.ID, &week); err != nil {
		t.Fatal(err)
	}
	status := func() *domain.T3Link {
		st, err := e.s.T3Status(ctx, e.person)
		if err != nil {
			t.Fatal(err)
		}
		return st.Link
	}
	before := f.hits.Load()
	if l := status(); l.Status != domain.T3Connected || l.ExpiresSoon {
		t.Fatalf("%+v", l)
	}
	e.clock.advance(5 * 24 * time.Hour) // two days left
	if l := status(); l.Status != domain.T3Connected || !l.ExpiresSoon {
		t.Fatalf("it must warn three days ahead: %+v", l)
	}
	e.clock.advance(2*24*time.Hour + time.Second) // past the end
	l := status()
	if l.Status != domain.T3SignInEnded || !strings.Contains(l.Detail, "T3 does not renew it") || l.ExpiresSoon {
		t.Fatalf("%+v", l)
	}
	if f.hits.Load() != before {
		t.Fatal("reading the status must never touch the network")
	}
	// Signing in again (a new token, connect again) restores it.
	if _, err := e.s.ReplaceSecret(ctx, e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: t3Token2}); err != nil {
		t.Fatal(err)
	}
	f.set(func(f *fakeServer) { f.valid = t3Token2 })
	if st, err := e.connectT3(f, rec.ID, &week); err != nil || st.Link.Status != domain.T3Connected {
		t.Fatalf("%v %+v", err, st)
	}
}

func TestAnExpiryTheServerNeverStatedIsNotInvented(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	st, err := e.connectT3(f, rec.ID, nil)
	if err != nil || st.Link.ExpiresAt != nil || st.Link.ExpiresSoon {
		t.Fatalf("%v %+v", err, st.Link)
	}
	e.clock.advance(400 * 24 * time.Hour)
	if now, _ := e.s.T3Status(context.Background(), e.person); now.Link.Status != domain.T3Connected {
		t.Fatal("with no stated end, only a check can say the sign-in ended")
	}
}

func TestASignInThatVanishedFromTheCredentialStoreIsSaidSo(t *testing.T) {
	e, vault, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := vault.Delete(secretRef(e.person.WorkspaceID, rec.ID)); err != nil {
		t.Fatal(err)
	}
	st, _ := e.s.T3Status(ctx, e.person)
	if st.Link.Status != domain.T3CredentialMissing || !strings.Contains(st.Link.Detail, "no longer in the credential store") {
		t.Fatalf("%+v", st.Link)
	}
	before := f.hits.Load()
	st, err := e.s.CheckT3(ctx, e.person, domain.T3Ref{OperationID: op()})
	if err != nil || st.Link.Status != domain.T3CredentialMissing {
		t.Fatalf("%v %+v", err, st)
	}
	if f.hits.Load() != before {
		t.Fatal("with no sign-in there is nothing to send")
	}
	// Putting a sign-in back and connecting again restores it.
	if _, err = e.s.ReplaceSecret(ctx, e.person, domain.ReplaceSecret{OperationID: op(), ID: rec.ID, Secret: t3Token}); err != nil {
		t.Fatal(err)
	}
	if st, err = e.connectT3(f, rec.ID, nil); err != nil || st.Link.Status != domain.T3Connected {
		t.Fatalf("%v %+v", err, st)
	}
}

func TestDisconnectingRemovesTheLinkAndTheSignInButKeepsTheHistory(t *testing.T) {
	e, vault, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	// The credential cannot be removed from under the link.
	_, err := e.s.RemoveSecret(ctx, e.person, domain.SecretRef{OperationID: op(), ID: rec.ID})
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "in_use" {
		t.Fatalf("%v", err)
	}
	if ok, _ := vault.Exists(secretRef(e.person.WorkspaceID, rec.ID)); !ok {
		t.Fatal("the refused removal still deleted the sign-in")
	}
	st, err := e.s.DisconnectT3(ctx, e.person, domain.T3Ref{OperationID: op()})
	if err != nil || st.Linked {
		t.Fatalf("%v %+v", err, st)
	}
	if ok, _ := vault.Exists(secretRef(e.person.WorkspaceID, rec.ID)); ok {
		t.Fatal("the sign-in is still in the credential store")
	}
	if list, _ := e.s.SecretsList(ctx, e.person); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	if now, _ := e.s.T3Status(ctx, e.person); now.Linked {
		t.Fatal("still linked")
	}
	ev, _ := e.s.T3Events(ctx, e.person)
	if len(ev) != 2 || ev[0].Kind != "disconnected" {
		t.Fatalf("%+v", ev)
	}
	// What a disconnect cannot do is said on the record: T3 still has the sign-in until it is revoked there.
	if d, _ := ev[0].Detail.(map[string]any); d["revokedInT3"] != false {
		t.Fatalf("%+v", ev[0].Detail)
	}
	// Disconnecting again is not an error.
	if st, err = e.s.DisconnectT3(ctx, e.person, domain.T3Ref{OperationID: op()}); err != nil || st.Linked {
		t.Fatalf("%v", err)
	}
	// And a fresh link can be made afterwards.
	again := e.t3Secret("T3 again", t3Token)
	if st, err = e.connectT3(f, again.ID, nil); err != nil || !st.Linked {
		t.Fatalf("%v", err)
	}
}

func TestADisconnectThatCannotReachTheCredentialStoreChangesNothing(t *testing.T) {
	e, vault, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	vault.Fail = errors.New("keychain is locked")
	if _, err := e.s.DisconnectT3(ctx, e.person, domain.T3Ref{OperationID: op()}); err == nil {
		t.Fatal("a disconnect that could not delete the sign-in must fail")
	}
	st, _ := e.s.T3Status(ctx, e.person)
	if !st.Linked {
		t.Fatal("the link was dropped while the sign-in is still stored")
	}
	if list, _ := e.s.SecretsList(ctx, e.person); len(list) != 1 {
		t.Fatal("the credential record was dropped")
	}
	vault.Fail = nil
	if st, err := e.s.DisconnectT3(ctx, e.person, domain.T3Ref{OperationID: op()}); err != nil || st.Linked {
		t.Fatalf("a retry must finish the job: %v", err)
	}
}

func TestTheNetworkIsNeverTouchedWhileTheWriterIsHeld(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	gate := make(chan struct{})
	f.set(func(f *fakeServer) { f.gate = gate })
	done := make(chan error, 1)
	go func() { _, err := e.connectT3(f, rec.ID, nil); done <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for f.hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.hits.Load() == 0 {
		t.Fatal("the connect never reached the server")
	}
	// While the server is stalled, other work still commits promptly.
	wrote := make(chan struct{})
	go func() { newIssue(t, e.s, e.person, "written while T3 is slow"); close(wrote) }()
	select {
	case <-wrote:
	case <-time.After(3 * time.Second):
		t.Fatal("a slow T3 server blocked an ordinary write: the transaction was held across the network call")
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestT3MethodsAreForPeopleOnlyAndTheLinkIsNotExported(t *testing.T) {
	for _, m := range []string{"t3.status", "t3.events", "t3.connect", "t3.check", "t3.disconnect", "t3.options", "t3.set_launch"} {
		a, known := domain.AccessFor(m)
		if !known || !a.HumanOnly {
			t.Errorf("%s must be person-only", m)
		}
	}
	e, _, f := t3Env(t)
	e.s.SetDataDir(t.TempDir())
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.Export(context.Background(), e.person)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, x := range res.Excluded {
		have[strings.SplitN(x, " — ", 2)[0]] = true
	}
	if !have["t3_link"] || !have["t3_link_event"] {
		t.Fatalf("the link must be excluded from an export: %v", res.Excluded)
	}
}

func TestT3LinkHistoryIsAppendOnly(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec("UPDATE t3_link_event SET kind='checked'"); err == nil {
		t.Fatal("history was edited")
	}
	if _, err := e.db.Exec("DELETE FROM t3_link_event"); err == nil {
		t.Fatal("history was deleted")
	}
}

func TestAnAgentCannotUseTheLinkOrItsSignIn(t *testing.T) {
	e, _, f := t3Env(t)
	rec := e.t3Secret("T3 local", t3Token)
	// Even if a caller bypassed the method table, an agent identity cannot cause the sign-in to be read.
	if _, err := e.s.ConnectT3(context.Background(), e.a1, domain.ConnectT3{OperationID: op(), Address: f.srv.URL, SecretID: rec.ID}); err == nil {
		t.Fatal("an agent connected T3")
	}
	if f.hits.Load() != 0 {
		t.Fatal("the server was asked on an agent's behalf")
	}
}

func TestALinkReplacedWhileItWasBeingCheckedIsNotOverwrittenByTheOldAnswer(t *testing.T) {
	e, _, f := t3Env(t)
	ctx := context.Background()
	rec := e.t3Secret("T3 local", t3Token)
	if _, err := e.connectT3(f, rec.ID, nil); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	f.set(func(f *fakeServer) { f.gate = gate })
	before := f.hits.Load()
	done := make(chan error, 1)
	go func() { _, err := e.s.CheckT3(ctx, e.person, domain.T3Ref{OperationID: op()}); done <- err }()
	for f.hits.Load() == before {
		time.Sleep(5 * time.Millisecond)
	}
	// While that check waits, the link is removed and made again: a different link with the same address.
	f.set(func(f *fakeServer) { f.gate = nil })
	if _, err := e.s.DisconnectT3(ctx, e.person, domain.T3Ref{OperationID: op()}); err != nil {
		t.Fatal(err)
	}
	again := e.t3Secret("T3 again", t3Token)
	second, err := e.connectT3(f, again.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	close(gate)
	if err = <-done; err == nil {
		t.Fatal("the old check was recorded against a link it did not check")
	}
	st, _ := e.s.T3Status(ctx, e.person)
	if st.Link.ID != second.Link.ID || len(func() []domain.T3Event { ev, _ := e.s.T3Events(ctx, e.person); return ev }()) != 3 {
		t.Fatalf("%+v", st.Link)
	}
}
