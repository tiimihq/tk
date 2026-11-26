package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/t3signin"
)

const cliToken = "t3tok_CLI_SECRET_0123456789abcdef"

type call struct {
	method string
	in     map[string]any
}

type fakeService struct {
	calls   []call
	linked  *domain.T3Link
	failOn  map[string]error
	created string
}

func (f *fakeService) do(_ context.Context, method string, in map[string]any) (json.RawMessage, error) {
	f.calls = append(f.calls, call{method, in})
	if err := f.failOn[method]; err != nil {
		return nil, err
	}
	switch method {
	case "t3.status":
		return json.Marshal(domain.T3Status{Linked: f.linked != nil, Link: f.linked})
	case "secrets.add":
		f.created = "sec-new"
		return json.Marshal(domain.ServiceSecret{ID: "sec-new"})
	case "t3.connect":
		return json.Marshal(domain.T3Status{Linked: true, Link: &domain.T3Link{Status: "connected"}})
	}
	return json.RawMessage(`{}`), nil
}

func (f *fakeService) names() string {
	var n []string
	for _, c := range f.calls {
		n = append(n, c.method)
	}
	return strings.Join(n, ",")
}

func grant(scope string, secs *int) func(context.Context) (t3signin.Grant, error) {
	return func(context.Context) (t3signin.Grant, error) {
		return t3signin.Grant{Token: cliToken, Scope: scope, ExpiresInSecs: secs}, nil
	}
}

func base() *url.URL { u, _ := url.Parse("http://127.0.0.1:3773"); return u }

func TestConnectStoresTheSignInThenLinksAndNeverPrintsIt(t *testing.T) {
	f := &fakeService{}
	secs := 2592000
	var out bytes.Buffer
	res, err := t3Connect(context.Background(), f.do, base(), grant(domain.T3ScopeRead, &secs), false, &out)
	if err != nil {
		t.Fatal(err)
	}
	if f.names() != "t3.status,secrets.add,t3.connect" {
		t.Fatalf("%s", f.names())
	}
	add, link := f.calls[1].in, f.calls[2].in
	if add["service"] != "t3-code" || add["secret"] != cliToken || strings.Join(add["declaredScopes"].([]string), ",") != domain.T3ScopeRead {
		t.Fatalf("%+v", add)
	}
	if link["secretId"] != "sec-new" || link["address"] != "http://127.0.0.1:3773" || link["grantedScope"] != domain.T3ScopeRead || link["expiresInSeconds"] != 2592000 {
		t.Fatalf("%+v", link)
	}
	if _, has := link["secret"]; has {
		t.Fatal("the link call must not carry the token")
	}
	if strings.Contains(out.String(), cliToken) || strings.Contains(string(res), cliToken) {
		t.Fatal("the token was printed")
	}
	if !strings.Contains(out.String(), "cannot start, message or stop") || !strings.Contains(out.String(), "30 days") {
		t.Fatalf("the person must be told what the link can and cannot do: %q", out.String())
	}
}

func TestAWiderGrantStoresNothing(t *testing.T) {
	f := &fakeService{}
	_, err := t3Connect(context.Background(), f.do, base(), grant("orchestration:read orchestration:operate", nil), false, &bytes.Buffer{})
	if err == nil || f.names() != "t3.status" {
		t.Fatalf("%v %s", err, f.names())
	}
	if strings.Contains(err.Error(), cliToken) {
		t.Fatal("the error carries the token")
	}
}

func TestARefusedLinkRemovesTheSignInItJustStored(t *testing.T) {
	f := &fakeService{failOn: map[string]error{"t3.connect": errors.New("not verified")}}
	var out bytes.Buffer
	if _, err := t3Connect(context.Background(), f.do, base(), grant(domain.T3ScopeRead, nil), false, &out); err == nil {
		t.Fatal("expected a refusal")
	}
	if f.names() != "t3.status,secrets.add,t3.connect,secrets.remove" || f.calls[3].in["id"] != "sec-new" {
		t.Fatalf("a stored sign-in must not be left behind: %s", f.names())
	}
	if _, has := f.calls[2].in["expiresInSeconds"]; has {
		t.Fatal("an expiry the server never stated must not be sent")
	}
}

func TestTheFailedCleanupIsSaidNotHidden(t *testing.T) {
	f := &fakeService{failOn: map[string]error{"t3.connect": errors.New("not verified"), "secrets.remove": errors.New("keychain locked")}}
	var out bytes.Buffer
	_, err := t3Connect(context.Background(), f.do, base(), grant("", nil), false, &out)
	if err == nil || !strings.Contains(out.String(), "could not be removed") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestSigningInAgainReplacesTheStoredSignInInPlace(t *testing.T) {
	f := &fakeService{linked: &domain.T3Link{Address: "http://127.0.0.1:3773", SecretID: "sec-old"}}
	if _, err := t3Connect(context.Background(), f.do, base(), grant(domain.T3ScopeRead, nil), false, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if f.names() != "t3.status,secrets.replace,t3.connect" || f.calls[1].in["id"] != "sec-old" || f.calls[2].in["secretId"] != "sec-old" {
		t.Fatalf("%s %+v", f.names(), f.calls)
	}
}

func TestAnotherServerIsRefusedBeforeAnySignIn(t *testing.T) {
	f := &fakeService{linked: &domain.T3Link{Address: "http://127.0.0.1:9999", SecretID: "sec-old"}}
	asked := false
	_, err := t3Connect(context.Background(), f.do, base(), func(context.Context) (t3signin.Grant, error) {
		asked = true
		return t3signin.Grant{}, nil
	}, false, &bytes.Buffer{})
	if err == nil || asked || f.names() != "t3.status" {
		t.Fatalf("%v asked=%v %s", err, asked, f.names())
	}
}

func TestASignInThatWasNotApprovedStoresNothing(t *testing.T) {
	f := &fakeService{}
	_, err := t3Connect(context.Background(), f.do, base(), func(context.Context) (t3signin.Grant, error) {
		return t3signin.Grant{}, errors.New("no approval arrived")
	}, false, &bytes.Buffer{})
	if err == nil || f.names() != "t3.status" {
		t.Fatalf("%v %s", err, f.names())
	}
}

func TestConnectGrammarTakesNoTokenArgument(t *testing.T) {
	if err := cmdTiimiT3Connect(context.Background(), []string{"/tmp/x", "http://127.0.0.1:3773", cliToken}, false); err == nil || strings.Contains(err.Error(), cliToken) {
		t.Fatalf("%v", err)
	}
	if err := cmdTiimiT3Connect(context.Background(), []string{"/tmp/x", "http://example.com:3773"}, false); err == nil {
		t.Fatal("plain http off loopback must be refused")
	}
}

func TestAllowLaunchAsksForOperateAndRecordsIt(t *testing.T) {
	f := &fakeService{}
	secs := 2592000
	var out bytes.Buffer
	if _, err := t3Connect(context.Background(), f.do, base(), grant("orchestration:read orchestration:operate", &secs), true, &out); err != nil {
		t.Fatal(err)
	}
	add := f.calls[1].in
	if strings.Join(add["declaredScopes"].([]string), ",") != "orchestration:read,orchestration:operate" {
		t.Fatalf("%+v", add)
	}
	if f.calls[2].in["grantedScope"] != "orchestration:read orchestration:operate" {
		t.Fatalf("%+v", f.calls[2].in)
	}
	if !strings.Contains(out.String(), "Nothing starts until you turn launching on") {
		t.Fatalf("a sign-in that could start runs must say nothing starts by itself: %q", out.String())
	}
	// A sign-in that grants more than was asked for is refused whichever way it was asked.
	f = &fakeService{}
	if _, err := t3Connect(context.Background(), f.do, base(), grant("orchestration:read orchestration:operate", nil), false, &bytes.Buffer{}); err == nil || f.names() != "t3.status" {
		t.Fatalf("%v %s", err, f.names())
	}
	if _, err := t3Connect(context.Background(), f.do, base(), grant("orchestration:read orchestration:admin", nil), true, &bytes.Buffer{}); err == nil {
		t.Fatal("an unknown scope was accepted")
	}
}
