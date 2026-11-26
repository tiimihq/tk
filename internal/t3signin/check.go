package t3signin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// LinkCheck is what a stored sign-in can prove about a T3 Code server right now: that the server answers
// as an MCP server, that it accepts the sign-in, and what it says about itself. Counts, flags and names
// only; no project, thread or conversation content is read.
type LinkCheck struct {
	ServerName      string `json:"serverName"`
	ServerVersion   string `json:"serverVersion"`
	ProtocolVersion string `json:"protocolVersion"`
	// Features are the flags orchestrator_capabilities reported (cancellation, asyncPolling, …).
	Features map[string]bool `json:"features"`
	// Providers is how many provider instances the server lists, and Models how many models they list.
	Providers int `json:"providers"`
	Models    int `json:"models"`
	// Tools is how many tools the sign-in is shown. The list is not scoped to the grant, so this says
	// nothing about what the grant may do.
	Tools int `json:"tools"`
	// Launch records, from the tool list, whether the facts a safe launch needs are present. It describes
	// the server's interface; it is not a statement that Tiimi launches anything.
	Launch LaunchFacts `json:"launch"`
}

// LaunchFacts are read from the tool list of the connected server.
type LaunchFacts struct {
	// Offered: thread launch, wait and interrupt are all listed.
	Offered bool `json:"offered"`
	// RetryKey: launch and interrupt both take a clientRequestId, which is what makes a retry safe.
	RetryKey bool `json:"retryKey"`
}

// Outcome classes for a failed check, so a caller can say what to do next.
var (
	// ErrSignInEnded: the server refused the sign-in (401/403).
	ErrSignInEnded = errors.New("the server no longer accepts this sign-in")
	// ErrNotT3: the address answered but not as the MCP server this check expects.
	ErrNotT3 = errors.New("the server did not answer as a T3 Code MCP server")
)

// CheckToken signs in with an existing token and reads what the server reports about itself. The token is
// sent only to base's own /mcp endpoint, no redirect is followed, and it is removed from any error text.
// It calls only tools/list and the read-only orchestrator_capabilities tool.
func CheckToken(ctx context.Context, base *url.URL, token string, hc *http.Client) (LinkCheck, error) {
	var out LinkCheck
	if base == nil || token == "" {
		return out, errors.New("an address and a sign-in are required")
	}
	cl := &http.Client{Timeout: 30 * time.Second}
	if hc != nil {
		c := *hc
		cl = &c
	}
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cl.Jar = nil
	rd := &redactor{}
	rd.add(token)
	c := &mcpClient{hc: cl, url: base.String() + "/mcp", token: token, rd: rd}
	var rep Report
	if err := c.initialize(ctx, &rep); err != nil {
		return out, classify(err)
	}
	out.ServerName, out.ServerVersion, out.ProtocolVersion = rep.ServerName, rep.ServerVersion, rep.ProtocolVersion
	if rep.ServerName == "" {
		return out, ErrNotT3
	}
	if err := c.listTools(ctx, &rep); err != nil {
		return out, classify(err)
	}
	out.Tools = len(rep.Tools)
	byName := map[string]ToolInfo{}
	for _, t := range rep.Tools {
		byName[t.Name] = t
	}
	has := func(name, input string) bool {
		t, ok := byName[name]
		if !ok {
			return false
		}
		if input == "" {
			return true
		}
		i := sort.SearchStrings(t.Inputs, input)
		return i < len(t.Inputs) && t.Inputs[i] == input
	}
	out.Launch.Offered = has("t3_thread_launch", "") && has("t3_thread_wait", "") && has("t3_thread_interrupt", "")
	out.Launch.RetryKey = has("t3_thread_launch", "clientRequestId") && has("t3_thread_interrupt", "clientRequestId")
	caps, ok := byName["orchestrator_capabilities"]
	if !ok {
		return out, ErrNotT3
	}
	if caps.DestructiveHint != nil && *caps.DestructiveHint {
		return out, errors.New("the server marks orchestrator_capabilities as destructive; refusing to call it")
	}
	v, err := c.call(ctx, "orchestrator_capabilities", map[string]any{})
	if err != nil {
		return out, classify(err)
	}
	summary := capabilitySummary(v)
	out.Features = map[string]bool{}
	if f, ok := summary["features"].(map[string]any); ok {
		for k, val := range f {
			if b, ok := val.(bool); ok {
				out.Features[k] = b
			}
		}
	}
	if ps, ok := summary["providers"].([]any); ok {
		out.Providers = len(ps)
		for _, p := range ps {
			if m, ok := p.(map[string]any); ok {
				if ms, ok := m["models"].([]any); ok {
					out.Models += len(ms)
				}
			}
		}
	}
	return out, nil
}

func classify(err error) error {
	var se *StatusError
	if errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
		return ErrSignInEnded
	}
	return err
}
