package t3probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// t3 mimics what T3 Code 0.1.9 serves to an unauthenticated client on loopback (captured on 2026-11-19).
func t3(t *testing.T, mutate func(base string, mux *http.ServeMux)) (*httptest.Server, *recorder) {
	rec := &recorder{}
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		w.Write([]byte(`{"error":"invalid_mcp_credential","message":"A valid T3 Code MCP credential is required."}`))
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"resource":"` + srv.URL + `/mcp","authorization_servers":["` + srv.URL + `"],"scopes_supported":["orchestration:read","orchestration:operate"],"bearer_methods_supported":["header"],"resource_name":"T3 Code"}`))
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"issuer":"` + srv.URL + `","authorization_endpoint":"` + srv.URL + `/oauth/mcp/authorize","token_endpoint":"` + srv.URL + `/oauth/mcp/token","registration_endpoint":"` + srv.URL + `/oauth/mcp/register","response_types_supported":["code"],"grant_types_supported":["authorization_code"],"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"],"scopes_supported":["orchestration:read","orchestration:operate"],"authorization_response_iss_parameter_supported":true}`))
	})
	srv = httptest.NewServer(rec.wrap(mux))
	t.Cleanup(srv.Close)
	if mutate != nil {
		mutate(srv.URL, mux)
	}
	return srv, rec
}

type recorder struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (r *recorder) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req.Clone(req.Context()))
		r.mu.Unlock()
		next.ServeHTTP(w, req)
	})
}

func probe(t *testing.T, srv *httptest.Server) Report {
	u, err := ValidateBase(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return Probe(context.Background(), u, nil)
}

func find(r Report, name string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Name == name {
			return &r.Findings[i]
		}
	}
	return nil
}

func TestAServerThatBehavesLikeT3IsReportedAsOfferingASignIn(t *testing.T) {
	srv, rec := t3(t, nil)
	r := probe(t, srv)
	if !r.Reachable || r.MCPStatus != 401 || r.Resource == nil || r.Server == nil || !strings.Contains(r.Verdict, "standard OAuth sign-in") {
		t.Fatalf("%+v", r)
	}
	for _, want := range []string{"MCP endpoint refuses an unauthenticated client", "protected-resource metadata", "authorization-server metadata", "dynamic client registration", "PKCE", "public clients", "authorization-code grant", "issuer in the authorization response"} {
		if f := find(r, want); f == nil || f.Status != StatusSupported {
			t.Errorf("%s: %+v", want, f)
		}
	}
	// What the server does not offer is said, not hidden.
	if f := find(r, "refresh tokens"); f == nil || f.Status != StatusAbsent || !strings.Contains(f.Detail, "approve again") {
		t.Fatalf("%+v", f)
	}
	if len(r.CannotLearn) < 6 {
		t.Fatalf("what only a signed-in client can learn must be listed: %v", r.CannotLearn)
	}
	// The probe sent nothing but anonymous GETs to the three discovery paths.
	paths := map[string]bool{}
	for _, q := range rec.reqs {
		if q.Method != http.MethodGet {
			t.Errorf("a %s was sent: the probe may only read", q.Method)
		}
		if q.Header.Get("Authorization") != "" || q.Header.Get("Cookie") != "" || q.Header.Get("DPoP") != "" {
			t.Errorf("a credential was sent: %v", q.Header)
		}
		paths[q.URL.Path] = true
	}
	for p := range paths {
		if p != "/mcp" && p != "/.well-known/oauth-protected-resource/mcp" && p != "/.well-known/oauth-authorization-server" {
			t.Errorf("unexpected path %s", p)
		}
	}
	if paths["/oauth/mcp/register"] || paths["/oauth/mcp/authorize"] || paths["/oauth/mcp/token"] {
		t.Fatal("the probe must never register a client or start a sign-in")
	}
}

func TestAnUnauthenticatedMCPEndpointThatAnswersIsFlagged(t *testing.T) {
	rec := &recorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200); w.Write([]byte(`{}`)) })
	srv := httptest.NewServer(rec.wrap(mux))
	defer srv.Close()
	r := probe(t, srv)
	if f := find(r, "MCP endpoint refuses an unauthenticated client"); f == nil || f.Status != StatusUnexpected || !strings.Contains(f.Detail, "Do not rely") {
		t.Fatalf("%+v", f)
	}
	if strings.Contains(r.Verdict, "standard OAuth sign-in") {
		t.Fatalf("%s", r.Verdict)
	}
}

func TestRedirectsAreNeverFollowed(t *testing.T) {
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere++ }))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := probe(t, srv)
	if elsewhere != 0 {
		t.Fatalf("the probe followed a redirect to another host %d times", elsewhere)
	}
	if strings.Contains(r.Verdict, "standard OAuth sign-in") {
		t.Fatalf("%s", r.Verdict)
	}
}

func TestADiscoveryPointerToAnotherOriginIsNotFollowed(t *testing.T) {
	elsewhere := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere++; w.Write([]byte(`{"resource":"x"}`)) }))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+other.URL+`/meta"`)
		w.WriteHeader(401)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := probe(t, srv)
	if elsewhere != 0 {
		t.Fatalf("a metadata pointer to another origin was followed")
	}
	if f := find(r, "discovery pointer stays on this server"); f == nil || f.Status != StatusUnexpected {
		t.Fatalf("%+v", r.Findings)
	}
}

func TestEndpointsOnAnotherOriginAreFlagged(t *testing.T) {
	srv, _ := t3(t, nil)
	// A server that advertises its authorization endpoint elsewhere.
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(401)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"resource":"x","scopes_supported":["a"]}`))
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"issuer":"x","authorization_endpoint":"https://evil.example/authorize","token_endpoint":"` + srv.URL + `/t","code_challenge_methods_supported":["S256"],"grant_types_supported":["authorization_code"],"token_endpoint_auth_methods_supported":["none"]}`))
	})
	bad := httptest.NewServer(mux)
	defer bad.Close()
	r := probe(t, bad)
	if f := find(r, "authorization endpoint stays on this server"); f == nil || f.Status != StatusUnexpected {
		t.Fatalf("%+v", r.Findings)
	}
	if strings.Contains(r.Verdict, "standard OAuth sign-in") {
		t.Fatalf("a sign-in that would leave the server must not be offered: %s", r.Verdict)
	}
}

func TestWeakerOrMissingAuthFeaturesAreReportedPlainly(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(401)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"resource":"x"}`)) })
	var base string
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"issuer":"x","authorization_endpoint":"` + base + `/a","token_endpoint":"` + base + `/t","code_challenge_methods_supported":["plain","S256"],"grant_types_supported":["authorization_code","refresh_token"],"token_endpoint_auth_methods_supported":["client_secret_basic"]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL
	r := probe(t, srv)
	for name, want := range map[string]string{"PKCE": StatusUnexpected, "public clients": StatusAbsent, "dynamic client registration": StatusAbsent, "refresh tokens": StatusSupported} {
		if f := find(r, name); f == nil || f.Status != want {
			t.Errorf("%s: %+v", name, f)
		}
	}
	if strings.Contains(r.Verdict, "standard OAuth sign-in") {
		t.Fatalf("%s", r.Verdict)
	}
}

func TestAnOversizedOrJunkDocumentIsHandled(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(401)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"resource":"x","junk":"` + strings.Repeat("a", 5<<20) + `"}`))
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>not json</html>")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := probe(t, srv)
	if f := find(r, "protected-resource metadata"); f == nil || f.Status != StatusUnexpected {
		t.Fatalf("a document over the size limit must not be trusted: %+v", f)
	}
	if f := find(r, "authorization-server metadata"); f == nil || f.Status != StatusUnexpected {
		t.Fatalf("%+v", f)
	}
}

func TestAnUnreachableServerSaysSo(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	u, _ := ValidateBase(srv.URL)
	srv.Close()
	r := Probe(context.Background(), u, nil)
	if r.Reachable || !strings.Contains(r.Verdict, "Not reachable") || find(r, "server reachable") == nil {
		t.Fatalf("%+v", r)
	}
}

func TestOnlySafeAddressesAreAccepted(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:3773", "http://localhost:3773", "http://[::1]:3773", "https://t3.example.com", "https://t3.example.com/"} {
		if _, err := ValidateBase(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "127.0.0.1:3773", "http://192.168.1.20:3773", "http://t3.example.com", "ftp://127.0.0.1", "https://user:pw@t3.example.com", "https://t3.example.com/mcp", "https://t3.example.com/?x=1", "http://127.0.0.1:3773#frag"} {
		if _, err := ValidateBase(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	var _ = url.URL{}
}
