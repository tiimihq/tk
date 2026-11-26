package t3signin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// LaunchTest proves launch, retry-safety, wait, cancel and thread-read behaviour on a real T3 server,
// with one deliberately cheap, deliberately contained run (B047, stage 2b).
//
// What keeps it contained:
//   - The person approves a sign-in that includes the operate scope and chooses its runtime-mode ceiling
//     (it is meant to be Supervised); the thread is also launched in the most restrictive mode the
//     server offers. Nothing here can exceed what the person approved.
//   - It always launches into a throwaway scratch folder: it never names a project, so no repository
//     of the person's is touched.
//   - It acts on exactly the threads it created and refuses any other id.
//   - It calls only launch, wait, interrupt, read and capabilities.
//   - It has a hard time limit, and if anything fails after a launch it tries to interrupt what it started.
//   - It stops before launching, with the options printed, if it cannot pick a cheap model and a
//     restrictive mode unambiguously.
// It reports behaviour and shapes, never the thread's text.

const (
	ScopeOperate = "orchestration:operate"
	// LaunchPrompt asks for a long, trivial answer so a cancel has something to stop. It forbids tools.
	LaunchPrompt = "Write the whole numbers from 1 to 2000, one per line, with no other text. Do not use any tools."
	LaunchTitle  = "Tiimi compatibility test (safe to delete)"
)

var LaunchTools = []string{"orchestrator_capabilities", "t3_thread_launch", "t3_thread_wait", "t3_thread_interrupt", "t3_thread_read"}

type LaunchOptions struct {
	Options
	// ModelContains picks the model: the first model id containing it (case-insensitive). Default "haiku".
	ModelContains string
	// Deadline bounds the whole test after sign-in.
	Deadline time.Duration
}

type Step struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Shape  any    `json:"shape,omitempty"`
}

type LaunchReport struct {
	Report
	Chosen   map[string]string `json:"chosen"`
	Steps    []Step            `json:"steps"`
	Findings map[string]any    `json:"findings"`
	// Threads is how many threads the test created. It is meant to be exactly one.
	Threads int `json:"threadsCreated"`
}

var restrictive = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^read[-_ ]?only$`), regexp.MustCompile(`(?i)plan`), regexp.MustCompile(`(?i)supervis|approval|ask|default|manual`),
}

// pickMode chooses the most restrictive runtime mode the server lists, or says it cannot.
func pickMode(values []string) (string, error) {
	if len(values) == 0 {
		return "", errors.New("the server does not list its runtime modes, so the most restrictive one cannot be chosen; nothing was launched")
	}
	for _, re := range restrictive {
		for _, v := range values {
			if re.MatchString(v) {
				return v, nil
			}
		}
	}
	return "", fmt.Errorf("none of the runtime modes (%s) is recognisably restrictive; nothing was launched", strings.Join(values, ", "))
}

type modelChoice struct{ providerInstanceID, driverKind, model, display string }

func pickModel(caps map[string]any, contains string) (modelChoice, []string, error) {
	var listing []string
	provs, _ := caps["providers"].([]any)
	for _, p := range provs {
		pm, _ := p.(map[string]any)
		if pm == nil {
			continue
		}
		inst, _ := pm["providerInstanceId"].(string)
		kind, _ := pm["driverKind"].(string)
		disp, _ := pm["displayName"].(string)
		models, _ := pm["models"].([]any)
		for _, m := range models {
			id, _ := m.(string)
			listing = append(listing, disp+" / "+id)
			if inst != "" && id != "" && strings.Contains(strings.ToLower(id), strings.ToLower(contains)) {
				return modelChoice{inst, kind, id, disp}, listing, nil
			}
		}
	}
	return modelChoice{}, listing, fmt.Errorf("no available model contains %q; nothing was launched", contains)
}

// buildModelSelection makes the modelSelection argument from the schema the server published for it.
// On T3 Code 0.1.9 that schema is {provider, instanceId, model, options} with only model required; each
// field the schema lists is filled from what capabilities said, and a schema with no model field stops the test.
func buildModelSelection(schema json.RawMessage, c modelChoice) (map[string]any, error) {
	var sch struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &sch) != nil || sch.Properties == nil {
		return nil, errors.New("the server did not publish a readable modelSelection schema; nothing was launched")
	}
	out := map[string]any{}
	switch {
	case has2(sch.Properties, "model"):
		out["model"] = c.model
	case has2(sch.Properties, "modelId"):
		out["modelId"] = c.model
	default:
		return nil, errors.New("the modelSelection schema has no model field; nothing was launched")
	}
	if has2(sch.Properties, "instanceId") && c.providerInstanceID != "" {
		out["instanceId"] = c.providerInstanceID
	} else if has2(sch.Properties, "providerInstanceId") && c.providerInstanceID != "" {
		out["providerInstanceId"] = c.providerInstanceID
	}
	if has2(sch.Properties, "provider") && c.driverKind != "" {
		out["provider"] = c.driverKind
	}
	return out, nil
}

func has2(m map[string]json.RawMessage, k string) bool { _, ok := m[k]; return ok }

func field(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func str(v any) string { s, _ := v.(string); return s }

// ownedThreads is the set of threads this test created; it is the only thing the test may act on.
type ownedThreads map[string]bool

func (o ownedThreads) allow(tool string, args map[string]any) error {
	id, _ := args["threadId"].(string)
	if id == "" || !o[id] {
		return fmt.Errorf("refused: %s was asked to act on a thread this test did not create", tool)
	}
	return nil
}

// Launch runs the test. It returns whatever it learned even when it stops early.
func Launch(ctx context.Context, o LaunchOptions) (LaunchReport, error) {
	var lr LaunchReport
	o.Scopes = []string{ScopeRead, ScopeOperate}
	if o.ClientName == "" {
		o.ClientName = "Tiimi compatibility test (supervised)"
	}
	if o.ModelContains == "" {
		o.ModelContains = "haiku"
	}
	if o.Deadline == 0 {
		o.Deadline = 4 * time.Minute
	}
	se, err := signIn(ctx, o.Options)
	if err != nil {
		return lr, err
	}
	lr.Report, lr.Chosen, lr.Findings = se.rep, map[string]string{}, map[string]any{}
	c, rd, say := se.c, se.rd, se.say
	ctx, cancel := context.WithTimeout(ctx, o.Deadline)
	defer cancel()
	byName := map[string]ToolInfo{}
	for _, t := range lr.Tools {
		byName[t.Name] = t
	}
	for _, need := range LaunchTools {
		if _, ok := byName[need]; !ok {
			return lr, fmt.Errorf("the server does not offer %s to this grant; nothing was launched", need)
		}
	}
	step := func(name string, ok bool, detail string, shape any) {
		lr.Steps = append(lr.Steps, Step{Name: name, OK: ok, Detail: rd.clean(detail), Shape: shape})
	}

	// Plan everything before launching anything.
	capOut, err := c.call(ctx, "orchestrator_capabilities", map[string]any{})
	if err != nil {
		return lr, fmt.Errorf("capabilities: %s", rd.clean(err.Error()))
	}
	caps := capabilitySummary(capOut)
	lr.Capabilities = caps
	choice, listing, err := pickModel(caps, o.ModelContains)
	if err != nil {
		say("Available models:")
		for _, l := range listing {
			say("  - %s", l)
		}
		return lr, err
	}
	launchTool := byName["t3_thread_launch"]
	mode, err := pickMode(launchTool.Enums["runtimeMode"])
	if err != nil {
		return lr, err
	}
	msel, err := buildModelSelection(launchTool.Schemas["modelSelection"], choice)
	if err != nil {
		return lr, err
	}
	lr.Chosen = map[string]string{"model": choice.model, "provider": choice.display, "runtimeMode": mode, "workspace": "scratch (no project)"}
	say("Plan: %s (%s), runtime mode %q, a scratch folder, one thread. Launching.", choice.model, choice.display, mode)

	owned := ownedThreads{}
	own := func(tool string, args map[string]any) (any, error) {
		if err := owned.allow(tool, args); err != nil {
			return nil, err
		}
		return c.call(ctx, tool, args)
	}
	cleanup := func() {
		for id := range owned {
			cctx, cc := context.WithTimeout(context.Background(), 20*time.Second)
			c2 := *c
			_, _ = c2.call(cctx, "t3_thread_interrupt", map[string]any{"threadId": id, "reason": "Tiimi compatibility test cleanup", "clientRequestId": "tiimi-b047-cleanup-" + id})
			cc()
		}
	}
	fail := func(format string, a ...any) (LaunchReport, error) {
		cleanup()
		return lr, errors.New(rd.clean(fmt.Sprintf(format, a...)))
	}

	// Launch, then repeat the identical request: a lost reply must not create a second run.
	rid, _ := randomString(12)
	reqID := "tiimi-b047-" + rid
	launchArgs := map[string]any{"title": LaunchTitle, "message": LaunchPrompt, "scratch": true, "modelSelection": msel, "runtimeMode": mode, "clientRequestId": reqID}
	first, err := c.call(ctx, "t3_thread_launch", launchArgs)
	if err != nil {
		return lr, fmt.Errorf("launch failed: %s", rd.clean(err.Error()))
	}
	tid, runID := str(field(first, "threadId")), str(field(first, "runId"))
	if tid == "" {
		return lr, errors.New("the launch answer named no thread")
	}
	owned[tid] = true
	lr.Threads = 1
	step("launch", true, "status "+str(field(first, "status")), shapeOf(first, 0))
	classifyIDs(first, "", lr.IDFormats2())
	second, err2 := c.call(ctx, "t3_thread_launch", launchArgs)
	switch {
	case err2 != nil:
		step("launch again with the same clientRequestId", false, rd.clean(err2.Error()), nil)
		lr.Findings["launchRetry"] = "refused: " + rd.clean(err2.Error())
	case str(field(second, "threadId")) == tid:
		step("launch again with the same clientRequestId", true, "same thread returned; no second run", shapeOf(second, 0))
		lr.Findings["launchRetrySafe"] = true
		if str(field(second, "runId")) != runID {
			lr.Findings["launchRetryRunIdChanged"] = true
		}
	default:
		owned[str(field(second, "threadId"))] = true
		lr.Threads = 2
		step("launch again with the same clientRequestId", false, "A SECOND THREAD WAS CREATED", shapeOf(second, 0))
		lr.Findings["launchRetrySafe"] = false
		return fail("a repeated launch with the same clientRequestId created a second thread; both were interrupted")
	}

	// A wait that times out must not cancel the run.
	w1, err := own("t3_thread_wait", map[string]any{"threadId": tid, "timeoutMs": 3000})
	if err != nil {
		return fail("wait failed: %s", err.Error())
	}
	step("wait with a short timeout", true, "returned", shapeOf(w1, 0))
	lr.Findings["waitTimedOutFlag"] = field(w1, "waitTimedOut")
	lr.Findings["statusAfterShortWait"] = field(w1, "status")

	// Cancel it, retry the cancel with the same id, then cancel again with a new id.
	ireq := "tiimi-b047-int-" + rid
	i1, err := own("t3_thread_interrupt", map[string]any{"threadId": tid, "reason": "Tiimi compatibility test", "clientRequestId": ireq})
	if err != nil {
		return fail("interrupt failed: %s", err.Error())
	}
	step("interrupt", true, "returned", shapeOf(i1, 0))
	i2, err := own("t3_thread_interrupt", map[string]any{"threadId": tid, "reason": "Tiimi compatibility test", "clientRequestId": ireq})
	if err != nil {
		step("interrupt again with the same clientRequestId", false, rd.clean(err.Error()), nil)
		lr.Findings["interruptRetry"] = "refused: " + rd.clean(err.Error())
	} else {
		step("interrupt again with the same clientRequestId", true, "returned", shapeOf(i2, 0))
		lr.Findings["interruptRetryShape"] = shapeOf(i2, 0)
	}
	w2, err := own("t3_thread_wait", map[string]any{"threadId": tid, "timeoutMs": 20000})
	if err != nil {
		return fail("wait after interrupt failed: %s", err.Error())
	}
	step("wait for the end", true, "status "+str(field(w2, "status")), shapeOf(w2, 0))
	lr.Findings["statusAfterInterrupt"] = field(w2, "status")
	i3, err := own("t3_thread_interrupt", map[string]any{"threadId": tid, "reason": "Tiimi compatibility test (idle)", "clientRequestId": ireq + "-idle"})
	if err != nil {
		step("interrupt when nothing is running", true, rd.clean(err.Error()), nil)
		lr.Findings["idleInterrupt"] = "error: " + rd.clean(err.Error())
	} else {
		step("interrupt when nothing is running", true, "returned", shapeOf(i3, 0))
		lr.Findings["idleInterrupt"] = shapeOf(i3, 0)
	}

	// Read it back: record which fields exist (never the text), and whether any carries a provider session id.
	rd1, err := own("t3_thread_read", map[string]any{"threadId": tid, "limit": 3, "maxCharsPerItem": 40})
	if err != nil {
		step("read the thread", false, rd.clean(err.Error()), nil)
	} else {
		step("read the thread", true, "returned", shapeOf(rd1, 0))
		var names []string
		var walk func(v any, path string)
		walk = func(v any, path string) {
			switch x := v.(type) {
			case map[string]any:
				for k, val := range x {
					p := k
					if path != "" {
						p = path + "." + k
					}
					if regexp.MustCompile(`(?i)session|provider|resume|native|external`).MatchString(k) {
						if s, ok := val.(string); ok {
							cls := idClass(s)
							if cls == "" {
								cls = "other"
							}
							names = append(names, p+" ("+cls+")")
						} else {
							names = append(names, p)
						}
					}
					walk(val, p)
				}
			case []any:
				for _, e := range x {
					walk(e, path+"[]")
				}
			}
		}
		walk(rd1, "")
		sort.Strings(names)
		lr.Findings["threadReadFieldsMentioningSessionOrProvider"] = names
	}
	lr.Notes = append(lr.Notes, "One scratch thread named \""+LaunchTitle+"\" was created in T3; delete it there. Revoke the test client in T3 (Settings → Sharing & access).")
	return lr, nil
}

// IDFormats2 returns the report's id-format map, creating it if needed.
func (r *LaunchReport) IDFormats2() map[string]string {
	if r.IDFormats == nil {
		r.IDFormats = map[string]string{}
	}
	return r.IDFormats
}
