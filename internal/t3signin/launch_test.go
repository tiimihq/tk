package t3signin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const launchTools = `{"tools":[
{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}},
{"name":"t3_thread_launch","inputSchema":{"type":"object","properties":{"title":{"type":"string"},"message":{"type":"string"},"scratch":{"type":"boolean"},"projectId":{"type":"string"},"clientRequestId":{"type":"string"},
 "modelSelection":{"type":"object","properties":{"provider":{},"instanceId":{},"model":{},"options":{}},"required":["model"]},
 "runtimeMode":{"anyOf":[{"const":"full-access"},{"const":"auto"},{"const":"supervised"},{"const":"read-only"}]}},"required":["title"]},"annotations":{"destructiveHint":true}},
{"name":"t3_thread_wait","inputSchema":{"type":"object","properties":{"threadId":{"type":"string"},"timeoutMs":{"type":"number"}},"required":["threadId"]},"annotations":{"readOnlyHint":true,"idempotentHint":true}},
{"name":"t3_thread_interrupt","inputSchema":{"type":"object","properties":{"threadId":{"type":"string"},"reason":{"type":"string"},"clientRequestId":{"type":"string"}},"required":["threadId"]},"annotations":{"destructiveHint":true}},
{"name":"t3_thread_read","inputSchema":{"type":"object","properties":{"threadId":{"type":"string"},"limit":{"type":"number"}},"required":["threadId"]}},
{"name":"t3_project_delete","inputSchema":{"type":"object","properties":{"projectId":{"type":"string"}}},"annotations":{"destructiveHint":true}}]}`

const capsJSON = `{"structuredContent":{"features":{"cancellation":true,"asyncPolling":true},"runtimeMode":"supervised","interactionMode":"default","providers":[
{"displayName":"Claude","driverKind":"claude","providerInstanceId":"claude","canRunChildTask":true,"models":[{"id":"claude-sonnet-5-5"},{"id":"claude-haiku-5-5"}]},
{"displayName":"Codex","driverKind":"codex","providerInstanceId":"codex","models":[{"id":"gpt-6-sol"}]}]},"content":[]}`

// t3sim is a fake T3 thread engine: launches are idempotent by clientRequestId (unless dupe is set),
// a short wait times out while the run is going, interrupt stops it, and an idle interrupt errors.
type t3sim struct {
	mu          sync.Mutex
	dupe        bool
	threads     map[string]string // clientRequestId -> threadId
	nextID      int
	running     map[string]bool
	interrupts  map[string]string // clientRequestId -> threadId
	launchArgs  []map[string]any
	interrupted []string
	failWait    bool
	hangWait    bool
}

func newSim() *t3sim {
	return &t3sim{threads: map[string]string{}, running: map[string]bool{}, interrupts: map[string]string{}}
}

func (s *t3sim) hook(name string, a map[string]any) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tid, _ := a["threadId"].(string)
	switch name {
	case "orchestrator_capabilities":
		return capsJSON, true
	case "t3_thread_launch":
		s.launchArgs = append(s.launchArgs, a)
		rid, _ := a["clientRequestId"].(string)
		id, seen := s.threads[rid]
		if !seen || s.dupe {
			s.nextID++
			id = fmt.Sprintf("thr_TEST%08d", s.nextID)
			s.threads[rid] = id
			s.running[id] = true
		}
		return fmt.Sprintf(`{"structuredContent":{"threadId":"%s","runId":"run_ABCDEFGH0001","status":"running","link":"t3-thread://v2/env/%s"},"content":[]}`, id, id), true
	case "t3_thread_wait":
		if s.hangWait {
			s.mu.Unlock()
			time.Sleep(3 * time.Second)
			s.mu.Lock()
		}
		if s.failWait {
			return `{"isError":true,"content":[{"type":"text","text":"wait exploded"}]}`, true
		}
		if s.running[tid] {
			return `{"structuredContent":{"status":"running","waitTimedOut":true},"content":[]}`, true
		}
		return `{"structuredContent":{"status":"interrupted","waitTimedOut":false},"content":[]}`, true
	case "t3_thread_interrupt":
		rid, _ := a["clientRequestId"].(string)
		s.interrupted = append(s.interrupted, tid)
		if prev, ok := s.interrupts[rid]; ok && prev == tid {
			return `{"structuredContent":{"stopped":true,"replayed":true},"content":[]}`, true
		}
		if s.running[tid] {
			s.running[tid] = false
			s.interrupts[rid] = tid
			return `{"structuredContent":{"stopped":true},"content":[]}`, true
		}
		return `{"isError":true,"content":[{"type":"text","text":"no_active_run"}]}`, true
	case "t3_thread_read":
		return `{"structuredContent":{"threadId":"` + tid + `","providerSessionId":"6f9619ff-8b86-d011-b42d-00c04fc964ff","items":[{"text":"SECRET REPLY TEXT"}]},"content":[]}`, true
	}
	return "", false
}

func launch(t *testing.T, f *fakeT3, tweak func(*LaunchOptions)) (LaunchReport, error, string) {
	base, _ := url.Parse(f.srv.URL)
	var out strings.Builder
	o := LaunchOptions{Options: Options{Base: base, Open: f.open(nil), Out: &out, Timeout: 5 * time.Second}}
	if tweak != nil {
		tweak(&o)
	}
	rep, err := Launch(context.Background(), o)
	return rep, err, out.String()
}

func widen(f *fakeT3) { f.grantScope = ScopeRead + " " + ScopeOperate }

func TestALaunchTestIsContainedCheapAndProvesRetrySafety(t *testing.T) {
	f := newFake(t)
	widen(f)
	sim := newSim()
	f.toolsJSON, f.callHook = launchTools, sim.hook
	rep, err, out := launch(t, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	// What it chose: the cheapest named model, the most restrictive mode, a scratch folder.
	if rep.Chosen["model"] != "claude-haiku-5-5" || rep.Chosen["runtimeMode"] != "read-only" || rep.Chosen["workspace"] != "scratch (no project)" {
		t.Fatalf("%+v", rep.Chosen)
	}
	a := sim.launchArgs[0]
	ms, _ := a["modelSelection"].(map[string]any)
	if a["scratch"] != true || a["projectId"] != nil || a["runtimeMode"] != "read-only" || ms["instanceId"] != "claude" || ms["provider"] != "claude" || ms["model"] != "claude-haiku-5-5" || a["message"] != LaunchPrompt || a["title"] != LaunchTitle {
		t.Fatalf("%+v", a)
	}
	// The same launch twice made one thread.
	if rep.Threads != 1 || rep.Findings["launchRetrySafe"] != true || len(sim.threads) != 1 {
		t.Fatalf("%+v %v", rep.Findings, sim.threads)
	}
	// Wait did not cancel; interrupt did; a cancel is retry-safe; an idle cancel is an error the report records.
	if rep.Findings["waitTimedOutFlag"] != true || rep.Findings["statusAfterShortWait"] != "running" || rep.Findings["statusAfterInterrupt"] != "interrupted" {
		t.Fatalf("%+v", rep.Findings)
	}
	if !strings.Contains(fmt.Sprint(rep.Findings["idleInterrupt"]), "no_active_run") {
		t.Fatalf("%+v", rep.Findings["idleInterrupt"])
	}
	// It found where the provider session id lives, by name and format, without keeping it or the text.
	names := fmt.Sprint(rep.Findings["threadReadFieldsMentioningSessionOrProvider"])
	if !strings.Contains(names, "providerSessionId (uuid)") {
		t.Fatalf("%s", names)
	}
	raw, _ := json.Marshal(rep)
	for _, secret := range []string{secretToken, "SECRET REPLY TEXT", "6f9619ff", "thr_TEST"} {
		if strings.Contains(string(raw), secret) || strings.Contains(out, secret) {
			t.Fatalf("%q leaked", secret)
		}
	}
	// Only the five permitted tools were called; the destructive project tool never was.
	allowed := map[string]bool{}
	for _, n := range LaunchTools {
		allowed[n] = true
	}
	for _, c := range f.toolCalls {
		if !allowed[c] {
			t.Fatalf("a tool outside the allowlist was called: %s (%v)", c, f.toolCalls)
		}
	}
	if len(rep.Notes) == 0 || !strings.Contains(strings.Join(rep.Notes, " "), "delete it there") {
		t.Fatalf("%v", rep.Notes)
	}
}

func TestTheTestPromptIsTrivialAndForbidsTools(t *testing.T) {
	if !strings.Contains(LaunchPrompt, "Do not use any tools") || !strings.Contains(LaunchPrompt, "1 to 2000") || len(LaunchPrompt) > 200 {
		t.Fatalf("the prompt must be a trivial, tool-free request: %q", LaunchPrompt)
	}
	if !strings.Contains(LaunchTitle, "safe to delete") {
		t.Fatal("the thread must say it is safe to delete")
	}
}

func TestARepeatedLaunchThatCreatesASecondThreadIsFlaggedAndBothAreStopped(t *testing.T) {
	f := newFake(t)
	widen(f)
	sim := newSim()
	sim.dupe = true
	f.toolsJSON, f.callHook = launchTools, sim.hook
	rep, err, _ := launch(t, f, nil)
	if err == nil || !strings.Contains(err.Error(), "second thread") {
		t.Fatalf("%v", err)
	}
	if rep.Threads != 2 || rep.Findings["launchRetrySafe"] != false {
		t.Fatalf("%+v", rep)
	}
	if len(sim.interrupted) != 2 {
		t.Fatalf("both threads must be interrupted: %v", sim.interrupted)
	}
}

func TestItStopsBeforeLaunchingWhenItCannotChooseSafely(t *testing.T) {
	cases := map[string]func(*fakeT3, *t3sim){
		"no cheap model": func(f *fakeT3, s *t3sim) {
			f.callHook = func(n string, a map[string]any) (string, bool) {
				if n == "orchestrator_capabilities" {
					return strings.Replace(capsJSON, "claude-haiku-5-5", "claude-opus-5-5", 1), true
				}
				return s.hook(n, a)
			}
		},
		"no restrictive mode": func(f *fakeT3, s *t3sim) {
			f.toolsJSON = strings.Replace(strings.Replace(launchTools, `{"const":"supervised"},{"const":"read-only"}`, `{"const":"yolo"}`, 1), "read-only", "x", 0)
		},
		"modes not listed": func(f *fakeT3, s *t3sim) {
			f.toolsJSON = strings.Replace(launchTools, `"runtimeMode":{"anyOf":[{"const":"full-access"},{"const":"auto"},{"const":"supervised"},{"const":"read-only"}]}`, `"runtimeMode":{"type":"string"}`, 1)
		},
		"unreadable model schema": func(f *fakeT3, s *t3sim) {
			f.toolsJSON = strings.Replace(launchTools, `"modelSelection":{"type":"object","properties":{"provider":{},"instanceId":{},"model":{},"options":{}},"required":["model"]}`, `"modelSelection":{"type":"string"}`, 1)
		},
		"schema with no model field": func(f *fakeT3, s *t3sim) {
			f.toolsJSON = strings.Replace(launchTools, `"modelSelection":{"type":"object","properties":{"provider":{},"instanceId":{},"model":{},"options":{}},"required":["model"]}`, `"modelSelection":{"type":"object","properties":{"provider":{}}}`, 1)
		},
		"no interrupt tool offered": func(f *fakeT3, s *t3sim) {
			f.toolsJSON = strings.Replace(launchTools, `{"name":"t3_thread_interrupt"`, `{"name":"something_else"`, 1)
		},
	}
	for name, setup := range cases {
		f := newFake(t)
		widen(f)
		sim := newSim()
		f.toolsJSON, f.callHook = launchTools, sim.hook
		setup(f, sim)
		rep, err, _ := launch(t, f, nil)
		if err == nil || !strings.Contains(err.Error(), "nothing was launched") && !strings.Contains(err.Error(), "does not offer") {
			t.Errorf("%s: %v", name, err)
		}
		if len(sim.launchArgs) != 0 || rep.Threads != 0 {
			t.Errorf("%s: something was launched", name)
		}
	}
}

func TestAWiderGrantThanReadAndOperateStopsBeforeAnyTool(t *testing.T) {
	f := newFake(t)
	f.grantScope = ScopeRead + " " + ScopeOperate + " terminal:operate"
	sim := newSim()
	f.toolsJSON, f.callHook = launchTools, sim.hook
	_, err, _ := launch(t, f, nil)
	if err == nil || !strings.Contains(err.Error(), "more than was asked") || f.mcpHits != 0 {
		t.Fatalf("%v %d", err, f.mcpHits)
	}
}

func TestAFailureAfterLaunchStopsWhatWasStarted(t *testing.T) {
	f := newFake(t)
	widen(f)
	sim := newSim()
	sim.failWait = true
	f.toolsJSON, f.callHook = launchTools, sim.hook
	rep, err, _ := launch(t, f, nil)
	if err == nil || rep.Threads != 1 || len(sim.interrupted) != 1 {
		t.Fatalf("%v %d %v", err, rep.Threads, sim.interrupted)
	}
}

func TestTheDeadlineEndsAHangingTestAndStopsTheThread(t *testing.T) {
	f := newFake(t)
	widen(f)
	sim := newSim()
	sim.hangWait = true
	f.toolsJSON, f.callHook = launchTools, sim.hook
	start := time.Now()
	_, err, _ := launch(t, f, func(o *LaunchOptions) { o.Deadline = 600 * time.Millisecond })
	if err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("%v %v", err, time.Since(start))
	}
	time.Sleep(3500 * time.Millisecond) // let the hanging fake call finish before checking the cleanup
	sim.mu.Lock()
	n := len(sim.interrupted)
	sim.mu.Unlock()
	if n < 1 {
		t.Fatal("the thread must be interrupted even when the deadline passed")
	}
}

func TestAThreadItDidNotCreateIsNeverTouched(t *testing.T) {
	owned := ownedThreads{"mine": true}
	for _, id := range []any{"someone-elses", "", nil} {
		if err := owned.allow("t3_thread_interrupt", map[string]any{"threadId": id}); err == nil {
			t.Errorf("%v was allowed", id)
		}
	}
	if err := owned.allow("t3_thread_wait", map[string]any{"threadId": "mine"}); err != nil {
		t.Fatal(err)
	}
	if err := owned.allow("t3_thread_wait", map[string]any{}); err == nil {
		t.Fatal("a call that names no thread must be refused")
	}
}

func TestModeAndModelChoicesAreDeterministic(t *testing.T) {
	for in, want := range map[string]string{"auto,full-access,supervised": "supervised", "read-only,supervised": "read-only", "approval-required,auto-accept-edits,auto,full-access": "approval-required", "plan,auto": "plan"} {
		got, err := pickMode(strings.Split(in, ","))
		if err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "auto,full-access", "yolo"} {
		var vals []string
		if bad != "" {
			vals = strings.Split(bad, ",")
		}
		if _, err := pickMode(vals); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	var caps map[string]any
	json.Unmarshal([]byte(`{"providers":[{"displayName":"A","providerInstanceId":"a","models":["gpt-6-sol","gpt-6-luna"]},{"displayName":"B","providerInstanceId":"b","models":["claude-haiku-5-5"]}]}`), &caps)
	c, listing, err := pickModel(caps, "haiku")
	if err != nil || c.providerInstanceID != "b" || len(listing) != 3 {
		t.Fatalf("%+v %v %v", c, listing, err)
	}
	if _, _, err = pickModel(caps, "opus"); err == nil {
		t.Fatal("an absent model must not be guessed")
	}
}
