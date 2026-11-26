// Package t3signin performs one read-only, person-approved sign-in to a T3 Code server and reports what
// that sign-in reveals about the server's MCP interface (B047, stage 2).
//
// It is a spike tool, not a connector, and it is built to be hard to misuse:
//   - It is an ordinary OAuth public client (authorization code with PKCE S256, loopback redirect). A
//     person must approve it in their browser; it never mints, borrows or reads any other credential.
//   - It asks for the read-only scope and aborts if the server grants anything wider.
//   - The access token lives in memory for this run only: it is never written to disk, never printed,
//     never put in a report, and is stripped from any error text.
//   - It sends the token only to the server's own /mcp endpoint, never to another origin, and refuses to
//     follow redirects.
//   - It calls only tools on an explicit allowlist, and refuses any the server marks destructive.
//   - It records the shape of what it sees (names, field names, id formats, counts), not conversation
//     content, and shows project titles only when the caller asks for them.
package t3signin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/t3probe"
)

const (
	ScopeRead = "orchestration:read"
	maxBody   = 1 << 20
)

// ReadAllowlist is every tool this client may call. All are read-style; destructive ones are refused again at call time.
var ReadAllowlist = []string{"orchestrator_capabilities", "t3_project_list"}

type Options struct {
	Base       *url.URL
	ClientName string
	// Open launches the approval URL for the person (the browser). It must not approve anything itself.
	Open func(url string) error
	// Out receives progress lines (never secrets).
	Out io.Writer
	// ShowProjects prints project titles to Out, for the person to choose a test project. They are not stored in the report.
	ShowProjects bool
	Timeout      time.Duration
	HTTP         *http.Client
	Allowlist    []string
	// Scopes is what the client asks for; empty means read-only. A grant that contains any scope not in
	// Scopes is refused and the token discarded.
	Scopes []string
}

type ToolInfo struct {
	// Enums are the literal values a tool's inputs accept, where the schema lists them.
	Enums map[string][]string `json:"enums,omitempty"`
	// Schemas holds the input schemas of the few properties a dispatch must build from (model selection and modes).
	Schemas         map[string]json.RawMessage `json:"schemas,omitempty"`
	Name            string                     `json:"name"`
	Description     string                     `json:"description"`
	ReadOnlyHint    *bool                      `json:"readOnlyHint"`
	DestructiveHint *bool                      `json:"destructiveHint"`
	IdempotentHint  *bool                      `json:"idempotentHint"`
	Inputs          []string                   `json:"inputs"`
	Required        []string                   `json:"required"`
}

type CallResult struct {
	Tool  string `json:"tool"`
	OK    bool   `json:"ok"`
	Shape any    `json:"shape,omitempty"`
	Error string `json:"error,omitempty"`
}

type Report struct {
	Base            string       `json:"base"`
	At              string       `json:"at"`
	GrantedScope    string       `json:"grantedScope"`
	ExpiresInSecs   *int         `json:"expiresInSeconds"`
	HasRefreshToken bool         `json:"hasRefreshToken"`
	ProtocolVersion string       `json:"protocolVersion"`
	ServerName      string       `json:"serverName"`
	ServerVersion   string       `json:"serverVersion"`
	SessionHeader   bool         `json:"mcpSessionHeader"`
	Tools           []ToolInfo   `json:"tools"`
	Calls           []CallResult `json:"calls"`
	// Capabilities is what orchestrator_capabilities said, with ids and options left out.
	Capabilities map[string]any    `json:"capabilities,omitempty"`
	IDFormats    map[string]string `json:"idFormats"`
	Counts       map[string]int    `json:"counts"`
	Notes        []string          `json:"notes"`
}

// redactor removes secrets from any text that might leave this package.
type redactor struct{ secrets []string }

func (r *redactor) add(s string) {
	if len(s) >= 8 {
		r.secrets = append(r.secrets, s)
	}
}
func (r *redactor) clean(s string) string {
	for _, v := range r.secrets {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return s
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return b64(b), nil
}

func sameOrigin(base *url.URL, raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == base.Scheme && u.Host == base.Host
}

func readJSON(resp *http.Response, v any) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    *int   `json:"expires_in"`
	Scope        string `json:"scope"`
	RefreshToken string `json:"refresh_token"`
}

// session is a signed-in, read-or-wider MCP session held in memory.
type session struct {
	c      *mcpClient
	rep    Report
	rd     *redactor
	say    func(string, ...any)
	scopes []string
}

// authorized is a token the person approved, with what is needed to use it. It lives in memory.
type authorized struct {
	tok    tokenResponse
	mcpURL string
	hc     *http.Client
	rd     *redactor
	say    func(string, ...any)
	rep    Report
	scopes []string
}

// Grant is what a person-approved sign-in produced. Token is a secret: the caller keeps it in the
// credential store and nowhere else.
type Grant struct {
	Token string
	// Scope is the grant as the server reported it; empty if the response did not say.
	Scope string
	// ExpiresInSecs is the lifetime the server stated; nil if it did not say.
	ExpiresInSecs *int
	HasRefresh    bool
}

// Authorize performs discovery, registration, the person's approval in their browser and the token
// exchange, and returns the token. It opens no MCP session and calls no tool. The same rules as a
// compatibility run hold: PKCE S256, state and issuer checked, no redirect followed, and the grant is
// refused if it is wider than asked for.
func Authorize(ctx context.Context, o Options) (Grant, error) {
	a, err := authorize(ctx, o)
	if err != nil {
		return Grant{}, err
	}
	return Grant{Token: a.tok.AccessToken, Scope: a.tok.Scope, ExpiresInSecs: a.tok.ExpiresIn, HasRefresh: a.tok.RefreshToken != ""}, nil
}

// authorize performs discovery, registration, the person's approval and the token exchange.
func authorize(ctx context.Context, o Options) (*authorized, error) {
	rep := Report{}
	rd := &redactor{}
	fail := func(format string, a ...any) (*authorized, error) {
		return nil, errors.New(rd.clean(fmt.Sprintf(format, a...)))
	}
	if o.Base == nil {
		return fail("no server address")
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.ClientName == "" {
		o.ClientName = "Tiimi compatibility spike (read-only)"
	}
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{ScopeRead}
	}
	asked := strings.Join(scopes, " ")
	hc := &http.Client{Timeout: 30 * time.Second}
	if o.HTTP != nil {
		c := *o.HTTP
		hc = &c
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	hc.Jar = nil
	say := func(f string, a ...any) { fmt.Fprintf(o.Out, f+"\n", a...) }
	rep.Base, rep.At = o.Base.String(), time.Now().UTC().Format(time.RFC3339)

	// 1. Discovery (anonymous).
	pr := t3probe.Probe(ctx, o.Base, hc)
	if pr.Server == nil || !strings.Contains(pr.Verdict, "standard OAuth sign-in") {
		return fail("this server does not offer the standard sign-in: %s", pr.Verdict)
	}
	srv := pr.Server
	for name, ep := range map[string]string{"authorization": srv.AuthorizationEndpoint, "token": srv.TokenEndpoint, "registration": srv.RegistrationEndpoint} {
		if ep == "" || !sameOrigin(o.Base, ep) {
			return fail("the %s endpoint is missing or on another origin; refusing", name)
		}
	}
	mcpURL := o.Base.String() + "/mcp"

	// 2. Register a public client with a loopback redirect.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail("cannot open the loopback callback: %v", err)
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	regBody, _ := json.Marshal(map[string]any{"client_name": o.ClientName, "redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none", "scope": asked})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.RegistrationEndpoint, bytes.NewReader(regBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fail("registration failed: %v", err)
	}
	var reg struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	err = readJSON(resp, &reg)
	resp.Body.Close()
	if resp.StatusCode/100 != 2 || err != nil || reg.ClientID == "" {
		return fail("registration was refused (status %d)", resp.StatusCode)
	}
	rd.add(reg.ClientSecret)
	say("Registered a test client asking for: %s (it stays registered in T3 until you revoke it).", asked)

	// 3. The person approves in a browser. PKCE and state protect the redirect.
	verifier, _ := randomString(48)
	state, _ := randomString(24)
	sum := sha256.Sum256([]byte(verifier))
	rd.add(verifier)
	q := url.Values{"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {redirect}, "code_challenge": {b64(sum[:])}, "code_challenge_method": {"S256"},
		"state": {state}, "scope": {asked}, "resource": {mcpURL}}
	authURL := srv.AuthorizationEndpoint + "?" + q.Encode()
	type cb struct{ code, state, iss, err string }
	got := make(chan cb, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		select {
		case got <- cb{v.Get("code"), v.Get("state"), v.Get("iss"), v.Get("error")}:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, "Tiimi received the answer. You can close this tab.")
		default:
			http.Error(w, "already answered", http.StatusConflict)
		}
	})
	cbSrv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go cbSrv.Serve(ln)
	defer cbSrv.Close()
	say("Approve the sign-in in your browser. It asks for: %s. Approve only if you started this just now.", asked)
	say("If the browser does not open, open this address yourself:\n%s", authURL)
	if o.Open != nil {
		_ = o.Open(authURL)
	}
	var ans cb
	select {
	case ans = <-got:
	case <-time.After(o.Timeout):
		return fail("no approval arrived within %s", o.Timeout)
	case <-ctx.Done():
		return fail("cancelled")
	}
	switch {
	case ans.err != "":
		return fail("the sign-in was not approved (%s)", ans.err)
	case ans.state != state:
		return fail("the answer did not match this sign-in (state); ignoring it")
	case ans.iss == "" || ans.iss != srv.Issuer:
		return fail("the answer did not name the expected server (iss); ignoring it")
	case ans.code == "":
		return fail("no authorization code came back")
	}
	rd.add(ans.code)

	// 4. Exchange the code. The token stays in memory.
	form := url.Values{"grant_type": {"authorization_code"}, "code": {ans.code}, "redirect_uri": {redirect}, "client_id": {reg.ClientID}, "code_verifier": {verifier}, "resource": {mcpURL}}
	req, _ = http.NewRequestWithContext(ctx, http.MethodPost, srv.TokenEndpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = hc.Do(req)
	if err != nil {
		return fail("token exchange failed: %v", err)
	}
	var tok tokenResponse
	err = readJSON(resp, &tok)
	resp.Body.Close()
	rd.add(tok.AccessToken)
	rd.add(tok.RefreshToken)
	if resp.StatusCode/100 != 2 || err != nil || tok.AccessToken == "" {
		return fail("the server did not issue a token (status %d)", resp.StatusCode)
	}
	if !strings.EqualFold(tok.TokenType, "bearer") {
		return fail("unexpected token type %q", tok.TokenType)
	}
	rep.GrantedScope, rep.ExpiresInSecs, rep.HasRefreshToken = tok.Scope, tok.ExpiresIn, tok.RefreshToken != ""
	if tok.Scope != "" {
		for _, g := range strings.Fields(tok.Scope) {
			if !has(scopes, g) {
				return fail("the server granted more than was asked (%q); discarding the token and stopping", g)
			}
		}
	} else {
		rep.Notes = append(rep.Notes, "The token response did not state its scope; the request was for "+asked+", but the grant could not be confirmed from the response.")
	}
	say("Signed in (%s).", tok.Scope)
	return &authorized{tok: tok, mcpURL: mcpURL, hc: hc, rd: rd, say: say, rep: rep, scopes: scopes}, nil
}

// signIn authorizes and then opens an MCP session and lists its tools.
func signIn(ctx context.Context, o Options) (*session, error) {
	a, err := authorize(ctx, o)
	if err != nil {
		return nil, err
	}
	rep, rd, say, scopes := a.rep, a.rd, a.say, a.scopes
	fail := func(format string, args ...any) (*session, error) {
		return nil, errors.New(rd.clean(fmt.Sprintf(format, args...)))
	}
	say("The token is held in memory only.")
	c := &mcpClient{hc: a.hc, url: a.mcpURL, token: a.tok.AccessToken, rd: rd}
	if err = c.initialize(ctx, &rep); err != nil {
		return fail("initialize failed: %v", err)
	}
	if err = c.listTools(ctx, &rep); err != nil {
		return fail("tools/list failed: %v", err)
	}
	return &session{c: c, rep: rep, rd: rd, say: say, scopes: scopes}, nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Run performs a sign-in and the read-only calls.
func Run(ctx context.Context, o Options) (Report, error) {
	if len(o.Scopes) == 0 {
		o.Scopes = []string{ScopeRead}
	}
	for _, sc := range o.Scopes {
		if sc != ScopeRead {
			return Report{}, errors.New("Run is read-only; it asks for no scope but " + ScopeRead)
		}
	}
	se, err := signIn(ctx, o)
	if err != nil {
		return Report{}, err
	}
	rep, rd, c, say := se.rep, se.rd, se.c, se.say
	allow := o.Allowlist
	if allow == nil {
		allow = ReadAllowlist
	}
	byName := map[string]ToolInfo{}
	for _, t := range rep.Tools {
		byName[t.Name] = t
	}
	rep.IDFormats, rep.Counts = map[string]string{}, map[string]int{}
	for _, name := range allow {
		t, ok := byName[name]
		switch {
		case !ok:
			rep.Calls = append(rep.Calls, CallResult{Tool: name, Error: "not offered to this grant"})
			continue
		case t.DestructiveHint != nil && *t.DestructiveHint:
			rep.Calls = append(rep.Calls, CallResult{Tool: name, Error: "refused: the server marks it destructive"})
			continue
		}
		out, cerr := c.call(ctx, name, map[string]any{})
		if cerr != nil {
			rep.Calls = append(rep.Calls, CallResult{Tool: name, Error: rd.clean(cerr.Error())})
			continue
		}
		rep.Calls = append(rep.Calls, CallResult{Tool: name, OK: true, Shape: shapeOf(out, 0)})
		classifyIDs(out, "", rep.IDFormats)
		switch name {
		case "orchestrator_capabilities":
			rep.Capabilities = capabilitySummary(out)
		case "t3_project_list":
			titles := projectTitles(out)
			rep.Counts["projects"] = len(titles)
			if o.ShowProjects {
				say("Projects visible to this grant (titles only; not saved in the report):")
				for _, t := range titles {
					say("  - %s", t)
				}
			}
		}
	}
	rep.Notes = append(rep.Notes, "Tokens are never stored: this run's token is discarded now. Revoke the test client in T3 (Settings → Sharing & access).")
	sort.Slice(rep.Tools, func(i, j int) bool { return rep.Tools[i].Name < rep.Tools[j].Name })
	return rep, nil
}

type mcpClient struct {
	hc      *http.Client
	url     string
	token   string
	session string
	rd      *redactor
	next    int
}

// StatusError is a refusal by the server's HTTP layer. Code 401 or 403 means the sign-in is no longer
// accepted (expired, revoked or never valid), which a caller must tell apart from a server that is down.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string { return fmt.Sprintf("status %d: %s", e.Code, e.Body) }

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *mcpClient) post(ctx context.Context, body map[string]any, wantID int) (json.RawMessage, http.Header, error) {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, nil, errors.New(c.rd.clean(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, resp.Header, &StatusError{Code: resp.StatusCode, Body: c.rd.clean(string(b))}
	}
	if wantID == 0 {
		return nil, resp.Header, nil // a notification: no answer expected
	}
	ct := resp.Header.Get("Content-Type")
	var payload []byte
	if strings.HasPrefix(ct, "text/event-stream") {
		sc := bufio.NewScanner(io.LimitReader(resp.Body, maxBody))
		sc.Buffer(make([]byte, 64<<10), maxBody)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				d := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				var probe struct {
					ID json.RawMessage `json:"id"`
				}
				if json.Unmarshal([]byte(d), &probe) == nil && string(probe.ID) == fmt.Sprint(wantID) {
					payload = []byte(d)
					break
				}
			}
		}
	} else {
		payload, _ = io.ReadAll(io.LimitReader(resp.Body, maxBody))
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return nil, resp.Header, errors.New("the answer could not be read")
	}
	if env.Error != nil {
		return nil, resp.Header, fmt.Errorf("%d %s", env.Error.Code, c.rd.clean(env.Error.Message))
	}
	return env.Result, resp.Header, nil
}

func (c *mcpClient) rpc(ctx context.Context, method string, params map[string]any) (json.RawMessage, http.Header, error) {
	c.next++
	return c.post(ctx, map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params}, c.next)
}

func (c *mcpClient) initialize(ctx context.Context, rep *Report) error {
	res, hdr, err := c.rpc(ctx, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "tiimi-compat-spike", "version": "0"}})
	if err != nil {
		return err
	}
	var r struct {
		ProtocolVersion string                         `json:"protocolVersion"`
		ServerInfo      struct{ Name, Version string } `json:"serverInfo"`
	}
	_ = json.Unmarshal(res, &r)
	rep.ProtocolVersion, rep.ServerName, rep.ServerVersion = r.ProtocolVersion, r.ServerInfo.Name, r.ServerInfo.Version
	if s := hdr.Get("Mcp-Session-Id"); s != "" {
		c.session, rep.SessionHeader = s, true
		c.rd.add(s)
	}
	_, _, err = c.post(ctx, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, 0)
	return err
}

func (c *mcpClient) listTools(ctx context.Context, rep *Report) error {
	cursor := ""
	for page := 0; page < 10; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, _, err := c.rpc(ctx, "tools/list", params)
		if err != nil {
			return err
		}
		var r struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				InputSchema struct {
					Properties map[string]json.RawMessage `json:"properties"`
					Required   []string                   `json:"required"`
				} `json:"inputSchema"`
				Annotations struct {
					ReadOnly    *bool `json:"readOnlyHint"`
					Destructive *bool `json:"destructiveHint"`
					Idempotent  *bool `json:"idempotentHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err = json.Unmarshal(res, &r); err != nil {
			return errors.New("the tool list could not be read")
		}
		for _, t := range r.Tools {
			d := strings.Join(strings.Fields(t.Description), " ")
			if len(d) > 160 {
				d = d[:157] + "…"
			}
			props := make([]string, 0, len(t.InputSchema.Properties))
			enums := map[string][]string{}
			for k, raw := range t.InputSchema.Properties {
				props = append(props, k)
				if vals := literalValues(raw); len(vals) > 0 {
					enums[k] = vals
				}
			}
			sort.Strings(props)
			if len(enums) == 0 {
				enums = nil
			}
			var schemas map[string]json.RawMessage
			for _, k := range []string{"modelSelection", "runtimeMode", "interactionMode", "workspaceStrategy"} {
				if raw, ok := t.InputSchema.Properties[k]; ok && len(raw) < 8192 {
					if schemas == nil {
						schemas = map[string]json.RawMessage{}
					}
					schemas[k] = raw
				}
			}
			rep.Tools = append(rep.Tools, ToolInfo{Enums: enums, Schemas: schemas, Name: t.Name, Description: d, ReadOnlyHint: t.Annotations.ReadOnly, DestructiveHint: t.Annotations.Destructive, IdempotentHint: t.Annotations.Idempotent, Inputs: props, Required: t.InputSchema.Required})
		}
		if r.NextCursor == "" {
			return nil
		}
		cursor = r.NextCursor
	}
	return nil
}

func (c *mcpClient) call(ctx context.Context, name string, args map[string]any) (any, error) {
	res, _, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var r struct {
		IsError           bool            `json:"isError"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(res, &r) != nil {
		return nil, errors.New("the tool answer could not be read")
	}
	if r.IsError {
		msg := "the tool reported an error"
		if len(r.Content) > 0 {
			msg = c.rd.clean(r.Content[0].Text)
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return nil, errors.New(msg)
	}
	var v any
	if len(r.StructuredContent) > 0 && json.Unmarshal(r.StructuredContent, &v) == nil {
		return v, nil
	}
	if len(r.Content) > 0 && json.Unmarshal([]byte(r.Content[0].Text), &v) == nil {
		return v, nil
	}
	return nil, errors.New("the tool answer was not structured data")
}

// shapeOf describes a value by its field names, types and sizes, never its content.
func shapeOf(v any, depth int) any {
	if depth > 4 {
		return "…"
	}
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			out[k] = shapeOf(val, depth+1)
		}
		return out
	case []any:
		if len(x) == 0 {
			return []any{}
		}
		return map[string]any{"array": len(x), "of": shapeOf(x[0], depth+1)}
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "null"
	}
	return "?"
}

var (
	uuidRe   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	prefixRe = regexp.MustCompile(`^([a-z]{2,12})[_-][A-Za-z0-9]{8,}$`)
	ulidRe   = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
)

// idClass says what an identifier looks like without recording it.
func idClass(s string) string {
	switch {
	case uuidRe.MatchString(s):
		return "uuid"
	case ulidRe.MatchString(s):
		return "ulid"
	case prefixRe.MatchString(s):
		return "prefixed:" + prefixRe.FindStringSubmatch(s)[1]
	}
	return ""
}

// classifyIDs notes, for each id field, the format its values take, keyed by the field's path
// ("projects[].id"), so two different kinds of id that share a name are not blurred together.
func classifyIDs(v any, path string, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			next := k
			if path != "" {
				next = path + "." + k
			}
			classifyIDs(val, next, out)
		}
	case []any:
		for _, val := range x {
			classifyIDs(val, path+"[]", out)
		}
	case string:
		field := path
		if i := strings.LastIndex(path, "."); i >= 0 {
			field = path[i+1:]
		}
		if strings.HasSuffix(field, "Id") || field == "id" {
			c := idClass(x)
			if c == "" {
				c = "other"
			}
			if prev, ok := out[path]; !ok || prev == c {
				out[path] = c
			} else {
				out[path] = "mixed"
			}
		}
	}
}

// literalValues reads the fixed values a JSON-schema property accepts (enum, const, or a union of them).
func literalValues(raw json.RawMessage) []string {
	var sch struct {
		Enum  []any             `json:"enum"`
		Const any               `json:"const"`
		AnyOf []json.RawMessage `json:"anyOf"`
		OneOf []json.RawMessage `json:"oneOf"`
	}
	if json.Unmarshal(raw, &sch) != nil {
		return nil
	}
	var out []string
	add := func(v any) {
		if s, ok := v.(string); ok && len(out) < 24 {
			out = append(out, s)
		}
	}
	for _, v := range sch.Enum {
		add(v)
	}
	if sch.Const != nil {
		add(sch.Const)
	}
	for _, alt := range append(sch.AnyOf, sch.OneOf...) {
		out = append(out, literalValues(alt)...)
	}
	return out
}

// capabilitySummary keeps what orchestrator_capabilities says about the server (feature flags, provider
// kinds and model ids, modes) and drops options and anything that could name a person's setup.
func capabilitySummary(v any) map[string]any {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]any{}
	for _, k := range []string{"features", "runtimeMode", "interactionMode"} {
		if x, ok := m[k]; ok {
			out[k] = x
		}
	}
	var provs []any
	if arr, ok := m["providers"].([]any); ok {
		for _, e := range arr {
			p, _ := e.(map[string]any)
			if p == nil {
				continue
			}
			item := map[string]any{}
			for _, k := range []string{"displayName", "driverKind", "providerInstanceId", "canRunChildTask", "canRunCrossProviderChildTask", "omittedModels"} {
				if x, ok := p[k]; ok {
					item[k] = x
				}
			}
			var models []any
			if ms, ok := p["models"].([]any); ok {
				for _, e := range ms {
					if mm, ok := e.(map[string]any); ok {
						if id, ok := mm["id"].(string); ok {
							models = append(models, id)
						}
					}
				}
			}
			item["models"] = models
			provs = append(provs, item)
		}
	}
	out["providers"] = provs
	return out
}

// projectTitles reads titles from the first list in a project listing. Only titles directly on the
// listed projects are taken, never nested items.
func projectTitles(v any) []string {
	var list []any
	switch x := v.(type) {
	case []any:
		list = x
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if arr, ok := x[k].([]any); ok {
				list = arr
				break
			}
		}
	}
	var out []string
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			if t, ok := m["title"].(string); ok {
				out = append(out, t)
			} else if n, ok := m["name"].(string); ok {
				out = append(out, n)
			}
		}
	}
	return out
}
