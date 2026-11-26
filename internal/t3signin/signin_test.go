package t3signin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const secretToken = "tok_SECRET_ACCESS_TOKEN_0123456789abcdef"

// fakeT3 mimics what T3 Code 0.1.9 serves, enough for a full read-only sign-in.
type fakeT3 struct {
	t               *testing.T
	srv             *httptest.Server
	mu              sync.Mutex
	registered      []map[string]any
	toolCalls       []string
	authSeen        map[string]bool // paths that saw an Authorization header
	mcpHits         int
	challenge       string
	clientID        string
	redirect        string
	grantScope      string // what the token endpoint grants
	sse             bool
	crossOrigin     bool
	tokenErrEcho    bool
	redirectTokenTo string
	// toolsJSON replaces the tool list when set; callHook handles tool calls first when set.
	toolsJSON string
	callHook  func(name string, args map[string]any) (result string, handled bool)
	callLog   []string
}

func newFake(t *testing.T) *fakeT3 {
	f := &fakeT3{t: t, authSeen: map[string]bool{}, grantScope: ScopeRead, clientID: "client-abc"}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if r.Header.Get("Authorization") != "" {
			f.authSeen[r.URL.Path] = true
		}
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	base := f.srv.URL
	mux.HandleFunc("/mcp", f.mcp)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"resource":"%s/mcp","authorization_servers":["%s"],"scopes_supported":["orchestration:read","orchestration:operate"]}`, base, base)
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		reg := base + "/oauth/mcp/register"
		if f.crossOrigin {
			reg = "https://evil.example/register"
		}
		fmt.Fprintf(w, `{"issuer":"%s","authorization_endpoint":"%s/oauth/mcp/authorize","token_endpoint":"%s/oauth/mcp/token","registration_endpoint":"%s","grant_types_supported":["authorization_code"],"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"],"authorization_response_iss_parameter_supported":true}`, base, base, base, reg)
	})
	mux.HandleFunc("/oauth/mcp/register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.registered = append(f.registered, body)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"client_id":"%s"}`, f.clientID)
	})
	mux.HandleFunc("/oauth/mcp/token", func(w http.ResponseWriter, r *http.Request) {
		if f.redirectTokenTo != "" {
			http.Redirect(w, r, f.redirectTokenTo, http.StatusFound)
			return
		}
		r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if b64(sum[:]) != f.challenge || r.Form.Get("client_id") != f.clientID || r.Form.Get("redirect_uri") != f.redirect || r.Form.Get("code") != "the-code" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":"%s","token_type":"Bearer","expires_in":3600,"scope":"%s"}`, secretToken, f.grantScope)
	})
	return f
}

// open stands in for the person approving in a browser.
func (f *fakeT3) open(mutate func(q url.Values) url.Values) func(string) error {
	return func(raw string) error {
		u, _ := url.Parse(raw)
		q := u.Query()
		f.mu.Lock()
		f.challenge, f.redirect = q.Get("code_challenge"), q.Get("redirect_uri")
		f.mu.Unlock()
		back := url.Values{"code": {"the-code"}, "state": {q.Get("state")}, "iss": {f.srv.URL}}
		if mutate != nil {
			back = mutate(back)
		}
		go func() {
			time.Sleep(20 * time.Millisecond)
			resp, err := http.Get(f.redirect + "?" + back.Encode())
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

func (f *fakeT3) mcp(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "Bearer "+secretToken {
		f.mu.Lock()
		f.mcpHits++ // only authenticated requests count: the anonymous discovery probe is expected
		f.mu.Unlock()
	}
	if r.Header.Get("Authorization") != "Bearer "+secretToken {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
		w.WriteHeader(401)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	reply := func(result string) {
		var compact bytes.Buffer
		if json.Compact(&compact, []byte(result)) == nil {
			result = compact.String()
		}
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
		if f.sse && req.Method == "tools/list" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", body)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "sess-123456789")
		reply(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"t3-code","version":"0.1.9"}}`)
	case "notifications/initialized":
		w.WriteHeader(202)
	case "tools/list":
		if f.toolsJSON != "" {
			reply(f.toolsJSON)
			return
		}
		reply(`{"tools":[
{"name":"orchestrator_capabilities","description":"What this server can do.","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true,"destructiveHint":false}},
{"name":"t3_project_list","description":"List projects.","inputSchema":{"type":"object","properties":{"limit":{"type":"number"}},"required":[]},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_launch","description":"Create a thread.","inputSchema":{"type":"object","properties":{"message":{"type":"string"},"clientRequestId":{"type":"string"}},"required":["title"]},"annotations":{"destructiveHint":true,"openWorldHint":true}}]}`)
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		json.Unmarshal(req.Params, &p)
		f.mu.Lock()
		f.toolCalls = append(f.toolCalls, p.Name)
		hook := f.callHook
		f.mu.Unlock()
		if hook != nil {
			if res, ok := hook(p.Name, p.Arguments); ok {
				reply(res)
				return
			}
		}
		switch p.Name {
		case "orchestrator_capabilities":
			reply(`{"structuredContent":{"environmentId":"6f9619ff-8b86-d011-b42d-00c04fc964ff","providers":[{"name":"claude","models":["a","b"]}],"runtimeModes":["supervised","auto"]},"content":[]}`)
		case "t3_project_list":
			if f.tokenErrEcho {
				reply(fmt.Sprintf(`{"isError":true,"content":[{"type":"text","text":"bad token %s"}]}`, secretToken))
				return
			}
			reply(`{"structuredContent":{"projects":[{"projectId":"proj_ABCDEFGH1234","title":"Secret Client Project","path":"/Users/x/secret"}]},"content":[]}`)
		default:
			reply(`{"structuredContent":{"threadId":"thr_ZZZZZZZZ9999","runId":null},"content":[]}`)
		}
	default:
		w.WriteHeader(400)
	}
}

func run(t *testing.T, f *fakeT3, mutate func(url.Values) url.Values, tweak func(*Options)) (Report, error, string) {
	base, _ := url.Parse(f.srv.URL)
	var out bytes.Buffer
	o := Options{Base: base, Open: f.open(mutate), Out: &out, Timeout: 5 * time.Second}
	if tweak != nil {
		tweak(&o)
	}
	rep, err := Run(context.Background(), o)
	return rep, err, out.String()
}

func TestAReadOnlySignInReportsTheInterfaceAndKeepsTheTokenToItself(t *testing.T) {
	dir := t.TempDir()
	old, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(old)
	f := newFake(t)
	f.sse = true // tools/list arrives as an event stream
	rep, err, out := run(t, f, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.GrantedScope != ScopeRead || rep.ProtocolVersion != "2025-06-18" || rep.ServerName != "t3-code" || rep.ServerVersion != "0.1.9" || !rep.SessionHeader || rep.HasRefreshToken || rep.ExpiresInSecs == nil || *rep.ExpiresInSecs != 3600 {
		t.Fatalf("%+v", rep)
	}
	if len(rep.Tools) != 3 || rep.Tools[0].Name != "orchestrator_capabilities" {
		t.Fatalf("%+v", rep.Tools)
	}
	var launch ToolInfo
	for _, tl := range rep.Tools {
		if tl.Name == "t3_thread_launch" {
			launch = tl
		}
	}
	if launch.DestructiveHint == nil || !*launch.DestructiveHint || strings.Join(launch.Inputs, ",") != "clientRequestId,message" || strings.Join(launch.Required, ",") != "title" {
		t.Fatalf("%+v", launch)
	}
	// Id formats are classified, never recorded.
	if rep.IDFormats["structuredContent.environmentId"] != "uuid" && rep.IDFormats["environmentId"] != "uuid" || rep.IDFormats["projects[].projectId"] != "prefixed:proj" || rep.Counts["projects"] != 1 {
		t.Fatalf("%+v %+v", rep.IDFormats, rep.Counts)
	}
	raw, _ := json.Marshal(rep)
	for _, secret := range []string{secretToken, "Secret Client Project", "/Users/x/secret", "6f9619ff", "ABCDEFGH1234", "the-code"} {
		if strings.Contains(string(raw), secret) || strings.Contains(out, secret) {
			t.Fatalf("%q leaked into the report or the progress output", secret)
		}
	}
	// Only the allowlisted read tools were called; the destructive one never was.
	if strings.Join(f.toolCalls, ",") != "orchestrator_capabilities,t3_project_list" {
		t.Fatalf("%v", f.toolCalls)
	}
	// The registration asked for read-only, as a public client, on a loopback redirect.
	reg := f.registered[0]
	if reg["scope"] != ScopeRead || reg["token_endpoint_auth_method"] != "none" || !strings.HasPrefix(fmt.Sprint(reg["redirect_uris"]), "[http://127.0.0.1:") {
		t.Fatalf("%+v", reg)
	}
	// The token went only to /mcp, and nothing was written to disk.
	for p := range f.authSeen {
		if p != "/mcp" {
			t.Fatalf("the token was sent to %s", p)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files were written: %v", entries)
	}
}

func TestProjectTitlesAreShownToThePersonOnlyOnRequest(t *testing.T) {
	f := newFake(t)
	rep, err, out := run(t, f, nil, func(o *Options) { o.ShowProjects = true })
	if err != nil || !strings.Contains(out, "Secret Client Project") {
		t.Fatalf("%v %q", err, out)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "Secret Client Project") {
		t.Fatal("titles must not be stored in the report")
	}
}

func TestADestructiveToolIsRefusedEvenIfListedInTheAllowlist(t *testing.T) {
	f := newFake(t)
	rep, err, _ := run(t, f, nil, func(o *Options) { o.Allowlist = []string{"t3_thread_launch", "orchestrator_capabilities"} })
	if err != nil {
		t.Fatal(err)
	}
	if len(f.toolCalls) != 1 || f.toolCalls[0] != "orchestrator_capabilities" {
		t.Fatalf("%v", f.toolCalls)
	}
	if rep.Calls[0].Tool != "t3_thread_launch" || rep.Calls[0].OK || !strings.Contains(rep.Calls[0].Error, "destructive") {
		t.Fatalf("%+v", rep.Calls)
	}
}

func TestAWiderGrantThanAskedForStopsEverything(t *testing.T) {
	f := newFake(t)
	f.grantScope = "orchestration:read orchestration:operate"
	_, err, _ := run(t, f, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "more than was asked") {
		t.Fatalf("%v", err)
	}
	if f.mcpHits != 0 {
		t.Fatalf("a token that is wider than asked for must never be used (%d MCP requests)", f.mcpHits)
	}
}

func TestAnAnswerThatDoesNotBelongToThisSignInIsIgnored(t *testing.T) {
	cases := map[string]func(url.Values) url.Values{
		"state":     func(v url.Values) url.Values { v.Set("state", "someone-elses"); return v },
		"no issuer": func(v url.Values) url.Values { v.Del("iss"); return v },
		"wrong iss": func(v url.Values) url.Values { v.Set("iss", "https://evil.example"); return v },
		"denied": func(v url.Values) url.Values {
			return url.Values{"error": {"access_denied"}, "state": {v.Get("state")}}
		},
		"no code": func(v url.Values) url.Values { v.Del("code"); return v },
	}
	for name, mut := range cases {
		f := newFake(t)
		_, err, _ := run(t, f, mut, nil)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if f.mcpHits != 0 {
			t.Errorf("%s: an MCP request was made", name)
		}
	}
}

func TestAServerThatPointsElsewhereIsNotTrusted(t *testing.T) {
	f := newFake(t)
	f.crossOrigin = true
	_, err, _ := run(t, f, nil, nil)
	if err == nil || len(f.registered) != 0 {
		t.Fatalf("%v %v", err, f.registered)
	}
}

func TestATokenEndpointRedirectIsNotFollowed(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer other.Close()
	f := newFake(t)
	f.redirectTokenTo = other.URL + "/steal"
	_, err, _ := run(t, f, nil, nil)
	if err == nil || hits != 0 {
		t.Fatalf("%v %d", err, hits)
	}
}

func TestASecretNeverSurvivesIntoAnErrorOrTheReport(t *testing.T) {
	f := newFake(t)
	f.tokenErrEcho = true
	rep, err, out := run(t, f, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), secretToken) || strings.Contains(out, secretToken) {
		t.Fatalf("the token leaked: %s", raw)
	}
	var found bool
	for _, c := range rep.Calls {
		if c.Tool == "t3_project_list" && !c.OK && strings.Contains(c.Error, "[redacted]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("%+v", rep.Calls)
	}
}

func TestNobodyApprovingEndsInATimeoutNotAHang(t *testing.T) {
	f := newFake(t)
	base, _ := url.Parse(f.srv.URL)
	start := time.Now()
	_, err := Run(context.Background(), Options{Base: base, Open: func(string) error { return nil }, Timeout: 300 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "no approval") || time.Since(start) > 5*time.Second {
		t.Fatalf("%v", err)
	}
}

func TestIDClassesNameAFormatWithoutRecordingTheValue(t *testing.T) {
	for in, want := range map[string]string{"6f9619ff-8b86-d011-b42d-00c04fc964ff": "uuid", "01ARZ3NDEKTSV4RRFFQ69G5FAV": "ulid", "thr_ABCDEFGH1234": "prefixed:thr", "plain": ""} {
		if got := idClass(in); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
	out := map[string]string{}
	classifyIDs(map[string]any{"a": []any{map[string]any{"threadId": "thr_ABCDEFGH1234"}, map[string]any{"threadId": "6f9619ff-8b86-d011-b42d-00c04fc964ff"}}}, "", out)
	if out["a[].threadId"] != "mixed" {
		t.Fatalf("%v", out)
	}
	shape, _ := json.Marshal(shapeOf(map[string]any{"title": "Secret", "items": []any{map[string]any{"n": 1.0}}}, 0))
	if strings.Contains(string(shape), "Secret") || !strings.Contains(string(shape), `"array":1`) {
		t.Fatalf("%s", shape)
	}
}
