package t3signin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func checkAgainst(t *testing.T, f *fakeT3, token string) (LinkCheck, error) {
	t.Helper()
	base, _ := url.Parse(f.srv.URL)
	return CheckToken(context.Background(), base, token, nil)
}

func TestACheckReadsWhatTheServerSaysAboutItselfAndNothingElse(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = launchTools
	sim := newSim()
	f.callHook = sim.hook
	got, err := checkAgainst(t, f, secretToken)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerName != "t3-code" || got.ServerVersion != "0.1.9" || got.ProtocolVersion != "2025-06-18" {
		t.Fatalf("%+v", got)
	}
	if got.Providers != 2 || got.Models != 3 || got.Tools != 6 || !got.Features["cancellation"] || !got.Features["asyncPolling"] {
		t.Fatalf("%+v", got)
	}
	if !got.Launch.Offered || !got.Launch.RetryKey {
		t.Fatalf("launch facts: %+v", got.Launch)
	}
	// Exactly one tool was called, and it is the read-only one: nothing launched, read or listed.
	if strings.Join(f.toolCalls, ",") != "orchestrator_capabilities" {
		t.Fatalf("tools called: %v", f.toolCalls)
	}
	if len(sim.launchArgs) != 0 {
		t.Fatal("a check must never launch")
	}
	// What came back holds counts and flags, not names of models or providers.
	raw, _ := json.Marshal(got)
	for _, leak := range []string{"claude-sonnet", "gpt-6", "Claude", "Codex", secretToken} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("%q leaked into the result", leak)
		}
	}
}

func TestALaunchWithoutARetryKeyIsReportedAsNotSafe(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = strings.Replace(launchTools, `"clientRequestId":{"type":"string"},
 "modelSelection"`, `"modelSelection"`, 1)
	f.callHook = newSim().hook
	got, err := checkAgainst(t, f, secretToken)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Launch.Offered || got.Launch.RetryKey {
		t.Fatalf("a launch that cannot be retried safely must say so: %+v", got.Launch)
	}
}

func TestAnInterruptWithoutARetryKeyIsAlsoReportedAsNotSafe(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = strings.Replace(launchTools, `"reason":{"type":"string"},"clientRequestId":{"type":"string"}`, `"reason":{"type":"string"}`, 1)
	f.callHook = newSim().hook
	got, err := checkAgainst(t, f, secretToken)
	if err != nil {
		t.Fatal(err)
	}
	if got.Launch.RetryKey {
		t.Fatal("a cancel that cannot be retried must not count as retry-safe")
	}
}

func TestMissingLaunchToolsAreNotOffered(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = `{"tools":[{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_launch","inputSchema":{"type":"object","properties":{"clientRequestId":{}}}}]}`
	f.callHook = newSim().hook
	got, err := checkAgainst(t, f, secretToken)
	if err != nil {
		t.Fatal(err)
	}
	if got.Launch.Offered || got.Launch.RetryKey {
		t.Fatalf("launch without wait and interrupt is not a usable launch: %+v", got.Launch)
	}
}

func TestARefusedSignInIsToldApartFromADeadServer(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = launchTools
	f.callHook = newSim().hook
	_, err := checkAgainst(t, f, "tok_some_other_token_0123456789")
	if !errors.Is(err, ErrSignInEnded) {
		t.Fatalf("a 401 means the sign-in ended: %v", err)
	}
	// A server that is not there is an ordinary failure, not "sign in again".
	base, _ := url.Parse(f.srv.URL)
	f.srv.Close()
	_, err = CheckToken(context.Background(), base, secretToken, nil)
	if err == nil || errors.Is(err, ErrSignInEnded) || errors.Is(err, ErrNotT3) {
		t.Fatalf("an unreachable server is not a refused sign-in: %v", err)
	}
}

func TestAServerThatIsNotT3IsNotMistakenForOne(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	if _, err := CheckToken(context.Background(), base, secretToken, nil); !errors.Is(err, ErrNotT3) {
		t.Fatalf("%v", err)
	}
	// A real MCP server that lacks the capabilities tool is also not accepted.
	f := newFake(t)
	f.toolsJSON = `{"tools":[{"name":"something_else","inputSchema":{"type":"object","properties":{}}}]}`
	if _, err := checkAgainst(t, f, secretToken); !errors.Is(err, ErrNotT3) {
		t.Fatalf("%v", err)
	}
}

func TestACapabilitiesToolMarkedDestructiveIsNotCalled(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = strings.Replace(launchTools, `{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}}`, `{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"destructiveHint":true}}`, 1)
	f.callHook = newSim().hook
	if _, err := checkAgainst(t, f, secretToken); err == nil || len(f.toolCalls) != 0 {
		t.Fatalf("err=%v calls=%v", err, f.toolCalls)
	}
}

func TestTheTokenNeverReachesAnErrorOrAnotherOrigin(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = launchTools
	f.callHook = func(name string, a map[string]any) (string, bool) {
		return `{"isError":true,"content":[{"type":"text","text":"bad token ` + secretToken + `"}]}`, true
	}
	_, err := checkAgainst(t, f, secretToken)
	if err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("the token must be removed from errors: %v", err)
	}
	for p := range f.authSeen {
		if p != "/mcp" {
			t.Fatalf("the token was sent to %s", p)
		}
	}
	// A redirect away from /mcp is not followed, so the token cannot be carried to another place.
	var hits int
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer elsewhere.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/steal", http.StatusFound)
	}))
	defer redirecting.Close()
	base, _ := url.Parse(redirecting.URL)
	if _, err = CheckToken(context.Background(), base, secretToken, nil); err == nil || hits != 0 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}

func TestACheckNeedsAnAddressAndASignIn(t *testing.T) {
	if _, err := CheckToken(context.Background(), nil, "x", nil); err == nil {
		t.Fatal("no address")
	}
	base, _ := url.Parse("http://127.0.0.1:1")
	if _, err := CheckToken(context.Background(), base, "", nil); err == nil {
		t.Fatal("no sign-in")
	}
}

func TestAuthorizeReturnsOnlyATokenAndCallsNothing(t *testing.T) {
	f := newFake(t)
	base, _ := url.Parse(f.srv.URL)
	var out bytes.Buffer
	g, err := Authorize(context.Background(), Options{Base: base, Open: f.open(nil), Out: &out, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if g.Token != secretToken || g.Scope != ScopeRead || g.ExpiresInSecs == nil || *g.ExpiresInSecs != 3600 || g.HasRefresh {
		t.Fatalf("%+v", g)
	}
	if f.mcpHits != 0 || len(f.toolCalls) != 0 {
		t.Fatalf("authorizing must not use the MCP interface: hits=%d calls=%v", f.mcpHits, f.toolCalls)
	}
	if strings.Contains(out.String(), secretToken) {
		t.Fatal("the token was printed")
	}
	// A wider grant than asked for is still refused and returns no token.
	f.grantScope = ScopeRead + " " + ScopeOperate
	g, err = Authorize(context.Background(), Options{Base: base, Open: f.open(nil), Out: &out, Timeout: 5 * time.Second})
	if err == nil || g.Token != "" {
		t.Fatalf("a wider grant must be refused: %v %+v", err, g)
	}
}

func TestAForbiddenAnswerIsAlsoARefusedSignIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	if _, err := CheckToken(context.Background(), base, secretToken, nil); !errors.Is(err, ErrSignInEnded) {
		t.Fatalf("%v", err)
	}
}

func TestAServerErrorThatEchoesTheTokenDoesNotLeakIt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("failed for " + r.Header.Get("Authorization")))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	_, err := CheckToken(context.Background(), base, secretToken, nil)
	if err == nil || strings.Contains(err.Error(), secretToken) || errors.Is(err, ErrSignInEnded) {
		t.Fatalf("%v", err)
	}
}
