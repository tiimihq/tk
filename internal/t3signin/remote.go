package t3signin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Remote is a signed-in connection to a T3 Code server that can start, follow and stop work (B048).
//
// What keeps it contained, in code and not by convention:
//   - It calls only five tools: capabilities and project list (read), thread launch and thread interrupt
//     (the only two that change anything), and thread wait (read). Nothing else is reachable.
//   - Launch and interrupt are refused unless the server's own tool list says each takes a
//     clientRequestId, because that is what makes a retry after a lost reply safe. A server without it
//     is not used to launch.
//   - It acts only on the thread and run ids its caller passes, and the caller (the service) passes only
//     ids it recorded from its own launches.
//   - The token goes only to the server's own /mcp address and never through a redirect; it is removed
//     from any error text.
//   - A runtime mode or model that the server does not list is refused before anything is sent.
type Remote struct {
	c     *mcpClient
	tools map[string]ToolInfo
}

// Tools Remote may call. Only the two marked here change anything.
const (
	toolCaps      = "orchestrator_capabilities"
	toolProjects  = "t3_project_list"
	toolLaunch    = "t3_thread_launch"
	toolWait      = "t3_thread_wait"
	toolInterrupt = "t3_thread_interrupt"
)

// Dial opens a session with a stored sign-in and reads the server's tool list.
func Dial(ctx context.Context, base *url.URL, token string, hc *http.Client) (*Remote, error) {
	if base == nil || token == "" {
		return nil, errors.New("an address and a sign-in are required")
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
		return nil, classify(err)
	}
	if rep.ServerName == "" {
		return nil, ErrNotT3
	}
	if err := c.listTools(ctx, &rep); err != nil {
		return nil, classify(err)
	}
	r := &Remote{c: c, tools: map[string]ToolInfo{}}
	for _, t := range rep.Tools {
		r.tools[t.Name] = t
	}
	return r, nil
}

func (r *Remote) inputs(tool string) map[string]bool {
	m := map[string]bool{}
	for _, in := range r.tools[tool].Inputs {
		m[in] = true
	}
	return m
}

// RetrySafe says whether the server's launch and interrupt both take a clientRequestId.
func (r *Remote) RetrySafe() bool {
	return r.inputs(toolLaunch)["clientRequestId"] && r.inputs(toolInterrupt)["clientRequestId"]
}

func (r *Remote) readCall(ctx context.Context, tool string, args map[string]any) (any, error) {
	t, ok := r.tools[tool]
	if !ok {
		return nil, fmt.Errorf("%w: the server does not offer %s", ErrNotT3, tool)
	}
	if t.DestructiveHint != nil && *t.DestructiveHint {
		return nil, fmt.Errorf("the server marks %s as destructive; refusing to call it", tool)
	}
	v, err := r.c.call(ctx, tool, args)
	return v, classify(err)
}

// ProviderOption is one provider instance and the model ids it lists.
type ProviderOption struct {
	Instance string   `json:"instance"`
	Driver   string   `json:"driver"`
	Display  string   `json:"display"`
	Models   []string `json:"models"`
}

// ProjectOption is a T3 project a run can be started in: its id and title, nothing else.
type ProjectOption struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// RunOptions is what a person chooses from when starting a run.
type RunOptions struct {
	Providers []ProviderOption `json:"providers"`
	Modes     []string         `json:"modes"`
	RetrySafe bool             `json:"retrySafe"`
	Projects  []ProjectOption  `json:"projects,omitempty"`
	// MoreProjects is true when the project list had another page that was not read.
	MoreProjects bool `json:"moreProjects,omitempty"`
}

// Options reads providers, models and runtime modes (and, if asked, project titles). It changes nothing.
func (r *Remote) Options(ctx context.Context, withProjects bool) (RunOptions, error) {
	out := RunOptions{Providers: []ProviderOption{}, Modes: append([]string{}, r.tools[toolLaunch].Enums["runtimeMode"]...), RetrySafe: r.RetrySafe()}
	sort.Strings(out.Modes)
	v, err := r.readCall(ctx, toolCaps, map[string]any{})
	if err != nil {
		return out, err
	}
	sum := capabilitySummary(v)
	provs, _ := sum["providers"].([]any)
	for _, p := range provs {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}
		po := ProviderOption{Instance: str(pm["providerInstanceId"]), Driver: str(pm["driverKind"]), Display: str(pm["displayName"]), Models: []string{}}
		if ms, ok := pm["models"].([]any); ok {
			for _, m := range ms {
				if id := str(m); id != "" {
					po.Models = append(po.Models, id)
				}
			}
		}
		if po.Instance != "" {
			out.Providers = append(out.Providers, po)
		}
	}
	if withProjects {
		pv, err := r.readCall(ctx, toolProjects, map[string]any{})
		if err != nil {
			return out, err
		}
		out.Projects, out.MoreProjects = projectOptions(pv)
	}
	return out, nil
}

func projectOptions(v any) ([]ProjectOption, bool) {
	var list []any
	more := false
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
			if arr, ok := x[k].([]any); ok && list == nil {
				list = arr
			}
		}
		if c := x["nextCursor"]; c != nil && c != "" {
			more = true
		}
	}
	var out []ProjectOption
	for _, e := range list {
		m, _ := e.(map[string]any)
		if m == nil {
			continue
		}
		id := str(m["projectId"])
		if id == "" {
			id = str(m["id"])
		}
		title := str(m["title"])
		if title == "" {
			title = str(m["name"])
		}
		if id != "" {
			out = append(out, ProjectOption{ID: id, Title: title})
		}
	}
	return out, more
}

// LaunchRequest is everything a launch sends. ClientRequestID is required: it is the retry key.
type LaunchRequest struct {
	Title           string
	Message         string
	ProjectID       string
	Scratch         bool
	Instance        string
	Driver          string
	Model           string
	RuntimeMode     string
	ClientRequestID string
}

type LaunchResult struct {
	ThreadID string `json:"threadId"`
	RunID    string `json:"runId"`
	Status   string `json:"status"`
}

// Launch starts one thread. The same ClientRequestID returns the same thread and run (proven on 0.1.9), so
// calling it again after a lost reply is safe.
func (r *Remote) Launch(ctx context.Context, q LaunchRequest) (LaunchResult, error) {
	var out LaunchResult
	switch {
	case q.ClientRequestID == "" || q.Title == "" || q.Message == "":
		return out, errors.New("a launch needs a title, a message and a retry key")
	case q.ProjectID == "" && !q.Scratch:
		return out, errors.New("a launch needs a T3 project, or an explicit scratch folder")
	case q.ProjectID != "" && q.Scratch:
		return out, errors.New("a launch is in a project or a scratch folder, not both")
	}
	t, ok := r.tools[toolLaunch]
	if !ok {
		return out, fmt.Errorf("%w: the server does not offer %s", ErrNotT3, toolLaunch)
	}
	if !r.RetrySafe() {
		return out, errors.New("this server's launch cannot be retried safely (no clientRequestId); Tiimi will not launch")
	}
	args := map[string]any{"title": q.Title, "message": q.Message, "clientRequestId": q.ClientRequestID}
	if q.Scratch {
		args["scratch"] = true
	} else {
		args["projectId"] = q.ProjectID
	}
	if modes := t.Enums["runtimeMode"]; q.RuntimeMode != "" {
		if !has(modes, q.RuntimeMode) {
			return out, fmt.Errorf("the server does not list the runtime mode %q (it lists: %s)", q.RuntimeMode, strings.Join(modes, ", "))
		}
		args["runtimeMode"] = q.RuntimeMode
	}
	if q.Model != "" {
		opts, err := r.Options(ctx, false)
		if err != nil {
			return out, err
		}
		listed := false
		for _, p := range opts.Providers {
			if p.Instance == q.Instance && has(p.Models, q.Model) {
				listed = true
			}
		}
		if !listed {
			return out, fmt.Errorf("the server does not list the model %q on %q", q.Model, q.Instance)
		}
		msel, err := buildModelSelection(t.Schemas["modelSelection"], modelChoice{providerInstanceID: q.Instance, driverKind: q.Driver, model: q.Model})
		if err != nil {
			return out, err
		}
		args["modelSelection"] = msel
	}
	v, err := r.c.call(ctx, toolLaunch, args)
	if err != nil {
		return out, classify(err)
	}
	out = LaunchResult{ThreadID: str(field(v, "threadId")), RunID: str(field(v, "runId")), Status: str(field(v, "status"))}
	if out.ThreadID == "" {
		return LaunchResult{}, errors.New("the server's answer to a launch did not name a thread")
	}
	return out, nil
}

type WaitResult struct {
	Status   string `json:"status"`
	RunID    string `json:"runId"`
	TimedOut bool   `json:"timedOut"`
}

// Wait asks where a thread stands, waiting up to timeout. A timeout never cancels anything.
func (r *Remote) Wait(ctx context.Context, threadID, runID string, timeout time.Duration) (WaitResult, error) {
	var out WaitResult
	if threadID == "" {
		return out, errors.New("a thread id is required")
	}
	args := map[string]any{"threadId": threadID, "timeoutMs": timeout.Milliseconds()}
	if runID != "" {
		args["runId"] = runID
	}
	v, err := r.readCall(ctx, toolWait, args)
	if err != nil {
		return out, err
	}
	tm, _ := field(v, "timedOut").(bool)
	return WaitResult{Status: str(field(v, "status")), RunID: str(field(v, "runId")), TimedOut: tm}, nil
}

type InterruptResult struct {
	Status string `json:"status"`
	RunID  string `json:"runId"`
}

// Interrupt asks T3 to stop a run. It is a request: T3 says "interrupt_requested" and the run's own status
// later says it stopped. The same ClientRequestID is safe to repeat.
func (r *Remote) Interrupt(ctx context.Context, threadID, runID, reason, clientRequestID string) (InterruptResult, error) {
	var out InterruptResult
	if threadID == "" || clientRequestID == "" {
		return out, errors.New("a thread id and a retry key are required")
	}
	if _, ok := r.tools[toolInterrupt]; !ok {
		return out, fmt.Errorf("%w: the server does not offer %s", ErrNotT3, toolInterrupt)
	}
	if !r.RetrySafe() {
		return out, errors.New("this server's cancel cannot be retried safely (no clientRequestId); Tiimi will not call it")
	}
	args := map[string]any{"threadId": threadID, "clientRequestId": clientRequestID}
	if runID != "" {
		args["runId"] = runID
	}
	if reason != "" {
		args["reason"] = reason
	}
	v, err := r.c.call(ctx, toolInterrupt, args)
	if err != nil {
		return out, classify(err)
	}
	return InterruptResult{Status: str(field(v, "status")), RunID: str(field(v, "runId"))}, nil
}
