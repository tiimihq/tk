// Package t3probe checks what a running T3 Code server tells an unauthenticated client.
//
// It exists so the compatibility claims in docs/tiimi-t3-compatibility.md can be re-run against any
// T3 version rather than taken on trust. It is deliberately narrow:
//   - It sends no credential of any kind (no Authorization header, no cookie, no token) and never
//     reads another session's credential.
//   - It makes only GET requests to discovery documents and to the MCP endpoint (which must refuse it).
//     It registers no OAuth client, creates no thread and changes nothing.
//   - It follows no redirect, reads at most 64 KB per response, and trusts no URL a server names that is
//     on a different origin.
//   - Plain http is allowed only for loopback; anything else must be https.
//
// What it cannot learn without a person signing in (the tool list, identifier formats, event replay,
// what a read-only grant can see) is listed in the report, not guessed.
package t3probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxBody = 64 << 10

const (
	StatusSupported  = "supported"
	StatusAbsent     = "absent"
	StatusUnexpected = "unexpected"
)

type Finding struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type ResourceMeta struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
	BearerMethods        []string `json:"bearer_methods_supported"`
	ResourceName         string   `json:"resource_name"`
}

type ServerMeta struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	ResponseTypes         []string `json:"response_types_supported"`
	GrantTypes            []string `json:"grant_types_supported"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported       []string `json:"scopes_supported"`
	IssParameter          bool     `json:"authorization_response_iss_parameter_supported"`
}

type Report struct {
	BaseURL   string        `json:"baseUrl"`
	ProbedAt  string        `json:"probedAt"`
	Reachable bool          `json:"reachable"`
	MCPStatus int           `json:"mcpStatus"`
	Resource  *ResourceMeta `json:"protectedResource"`
	Server    *ServerMeta   `json:"authorizationServer"`
	Findings  []Finding     `json:"findings"`
	// Verdict is one sentence: whether an external client can start a sign-in, or why not.
	Verdict string `json:"verdict"`
	// CannotLearn lists what only a signed-in client can find out. None of it is assumed.
	CannotLearn []string `json:"cannotLearnWithoutSignIn"`
}

var cannotLearn = []string{
	"The tool list and the exact input and output shapes of each tool on this version",
	"The format of thread, run, task and environment identifiers",
	"Whether and how a thread exposes the provider's own session id",
	"Event replay and reconnect behaviour for an external client",
	"What a read-only grant can see, and what a refused call returns",
	"How long an access token lasts, and whether any refresh exists",
	"Rate limits and concurrency limits",
	"Launch, cancel and recovery behaviour (only provable by a person choosing a test task)",
}

// ValidateBase accepts an https URL, or an http URL only on loopback, with no credentials, path or query.
func ValidateBase(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, errors.New("give the server's address, such as http://127.0.0.1:3773")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("give only the address: no credentials, path or query")
	}
	host := u.Hostname()
	switch u.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, errors.New("plain http is only allowed on loopback; use https for anything else")
		}
	default:
		return nil, errors.New("the address must start with http:// (loopback only) or https://")
	}
	u.Path = ""
	return u, nil
}

type fetched struct {
	status int
	header http.Header
	body   []byte
	err    error
}

func get(ctx context.Context, c *http.Client, target string) fetched {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fetched{err: err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "tiimi-compat-probe")
	resp, err := c.Do(req)
	if err != nil {
		return fetched{err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return fetched{status: resp.StatusCode, header: resp.Header, body: body, err: err}
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func sameOrigin(base *url.URL, raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == base.Scheme && u.Host == base.Host
}

// Probe reads the server's public discovery documents and checks that its MCP endpoint refuses an
// unauthenticated request in the standard way. client may be nil.
func Probe(ctx context.Context, base *url.URL, client *http.Client) Report {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	// Never follow a redirect: a server must not be able to send the probe somewhere else.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil

	r := Report{BaseURL: base.String(), ProbedAt: time.Now().UTC().Format(time.RFC3339), Findings: []Finding{}, CannotLearn: cannotLearn}
	add := func(name, status, detail string) { r.Findings = append(r.Findings, Finding{name, status, detail}) }

	mcp := get(ctx, &c, base.String()+"/mcp")
	if mcp.err != nil {
		add("server reachable", StatusAbsent, "Nothing answered at this address: "+mcp.err.Error())
		r.Verdict = "Not reachable. Check the address and that T3 Code is running."
		return r
	}
	r.Reachable, r.MCPStatus = true, mcp.status
	switch {
	case mcp.status == 401 && strings.HasPrefix(strings.ToLower(mcp.header.Get("WWW-Authenticate")), "bearer"):
		add("MCP endpoint refuses an unauthenticated client", StatusSupported, "GET /mcp returned 401 with a Bearer challenge, as a protected resource should.")
	case mcp.status == 200:
		add("MCP endpoint refuses an unauthenticated client", StatusUnexpected, "GET /mcp answered 200 without any credential. Do not rely on this server's access control.")
	default:
		add("MCP endpoint refuses an unauthenticated client", StatusUnexpected, fmt.Sprintf("GET /mcp returned %d without a Bearer challenge.", mcp.status))
	}

	metaURL := base.String() + "/.well-known/oauth-protected-resource/mcp"
	if ch := mcp.header.Get("WWW-Authenticate"); strings.Contains(ch, "resource_metadata=") {
		if i := strings.Index(ch, `resource_metadata="`); i >= 0 {
			rest := ch[i+len(`resource_metadata="`):]
			if j := strings.Index(rest, `"`); j > 0 {
				if sameOrigin(base, rest[:j]) {
					metaURL = rest[:j]
				} else {
					add("discovery pointer stays on this server", StatusUnexpected, "The challenge points at a different origin; it was not followed.")
				}
			}
		}
	}
	res := get(ctx, &c, metaURL)
	if res.err == nil && res.status == 200 {
		var m ResourceMeta
		if json.Unmarshal(res.body, &m) == nil && m.Resource != "" {
			r.Resource = &m
			add("protected-resource metadata", StatusSupported, "Resource "+m.Resource+" with scopes "+strings.Join(m.ScopesSupported, ", ")+".")
		} else {
			add("protected-resource metadata", StatusUnexpected, "The document could not be read.")
		}
	} else {
		add("protected-resource metadata", StatusAbsent, "No discovery document was served.")
	}

	srv := get(ctx, &c, base.String()+"/.well-known/oauth-authorization-server")
	if srv.err != nil || srv.status != 200 {
		add("authorization-server metadata", StatusAbsent, "No authorization-server document was served.")
		r.Verdict = "An external client cannot start a standard sign-in: no authorization-server metadata."
		return r
	}
	var s ServerMeta
	if json.Unmarshal(srv.body, &s) != nil || s.Issuer == "" {
		add("authorization-server metadata", StatusUnexpected, "The document could not be read.")
		r.Verdict = "An external client cannot start a standard sign-in: the metadata is unreadable."
		return r
	}
	r.Server = &s
	add("authorization-server metadata", StatusSupported, "Issuer "+s.Issuer+".")
	for name, ep := range map[string]string{"authorization endpoint": s.AuthorizationEndpoint, "token endpoint": s.TokenEndpoint, "registration endpoint": s.RegistrationEndpoint} {
		switch {
		case ep == "":
			if name == "registration endpoint" {
				add("dynamic client registration", StatusAbsent, "No registration endpoint: a client could not register itself.")
			} else {
				add(name, StatusAbsent, "Not advertised.")
			}
		case !sameOrigin(base, ep):
			add(name+" stays on this server", StatusUnexpected, "It points at a different origin; a client should not send a sign-in there without a person's say-so.")
		default:
			if name == "registration endpoint" {
				add("dynamic client registration", StatusSupported, "A client can register itself (nothing was registered by this probe).")
			}
		}
	}
	if has(s.CodeChallengeMethods, "S256") && !has(s.CodeChallengeMethods, "plain") {
		add("PKCE", StatusSupported, "Authorization code with S256 only.")
	} else {
		add("PKCE", StatusUnexpected, "S256 is not the only challenge method: "+strings.Join(s.CodeChallengeMethods, ", ")+".")
	}
	if has(s.TokenAuthMethods, "none") {
		add("public clients", StatusSupported, "A client without a secret can sign in, so there is no shared secret to store.")
	} else {
		add("public clients", StatusAbsent, "Clients need a secret, which Tiimi has no safe place to keep yet.")
	}
	if has(s.GrantTypes, "authorization_code") {
		add("authorization-code grant", StatusSupported, "A person approves the client in the browser.")
	} else {
		add("authorization-code grant", StatusAbsent, "No authorization-code grant.")
	}
	if has(s.GrantTypes, "refresh_token") {
		add("refresh tokens", StatusSupported, "A sign-in can be renewed without asking again.")
	} else {
		add("refresh tokens", StatusAbsent, "No refresh grant is advertised: when a sign-in ends, a person must approve again.")
	}
	if s.IssParameter {
		add("issuer in the authorization response", StatusSupported, "Lets a client detect a response meant for a different server.")
	}

	ok := r.Reachable && mcp.status == 401 && r.Resource != nil && has(s.CodeChallengeMethods, "S256") && has(s.GrantTypes, "authorization_code") && has(s.TokenAuthMethods, "none")
	for _, f := range r.Findings {
		if f.Status == StatusUnexpected {
			ok = false
		}
	}
	if ok {
		r.Verdict = "An external client can start a standard OAuth sign-in (authorization code with PKCE, public client) that a person must approve. Nothing beyond this can be learned without that approval."
	} else {
		r.Verdict = "This server does not offer a standard sign-in an external client can safely use; see the findings."
	}
	return r
}
