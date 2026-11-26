package t3signin

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// dialSim connects Remote to the fake server with the launch-capable tool list and the simulator.
func dialSim(t *testing.T, tools string) (*Remote, *fakeT3, *t3sim) {
	t.Helper()
	f := newFake(t)
	f.toolsJSON = tools
	sim := newSim()
	f.callHook = func(name string, a map[string]any) (string, bool) {
		if name == "t3_thread_interrupt" {
			tid, _ := a["threadId"].(string)
			sim.mu.Lock()
			sim.interrupted = append(sim.interrupted, tid)
			was := sim.running[tid]
			sim.running[tid] = false
			sim.mu.Unlock()
			if was {
				return `{"structuredContent":{"threadId":"` + tid + `","runId":"run_ABCDEFGH0001","status":"interrupt_requested"},"content":[]}`, true
			}
			return `{"structuredContent":{"threadId":"` + tid + `","runId":null,"status":"no_active_run"},"content":[]}`, true
		}
		if name == "t3_thread_wait" { // the field is "timedOut" on the installed server
			tid, _ := a["threadId"].(string)
			sim.mu.Lock()
			running := sim.running[tid]
			sim.mu.Unlock()
			if running {
				return `{"structuredContent":{"threadId":"` + tid + `","runId":"run_ABCDEFGH0001","status":"running","timedOut":true},"content":[]}`, true
			}
			return `{"structuredContent":{"threadId":"` + tid + `","runId":"run_ABCDEFGH0001","status":"interrupted","timedOut":false},"content":[]}`, true
		}
		return sim.hook(name, a)
	}
	base, _ := url.Parse(f.srv.URL)
	r, err := Dial(context.Background(), base, secretToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, f, sim
}

func TestOptionsListWhatAPersonChoosesFromAndNothingElse(t *testing.T) {
	r, f, _ := dialSim(t, withProjects(launchTools))
	o, err := r.Options(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if !o.RetrySafe || len(o.Providers) != 2 || o.Providers[0].Instance != "claude" || strings.Join(o.Providers[0].Models, ",") != "claude-sonnet-5-5,claude-haiku-5-5" {
		t.Fatalf("%+v", o)
	}
	if len(o.Modes) != 4 || o.Modes[0] != "auto" {
		t.Fatalf("modes: %v", o.Modes)
	}
	if len(o.Projects) != 1 || o.Projects[0].ID != "proj_ABCDEFGH1234" || o.Projects[0].Title != "Secret Client Project" {
		t.Fatalf("%+v", o.Projects)
	}
	raw, _ := json.Marshal(o)
	if strings.Contains(string(raw), "/Users/x/secret") {
		t.Fatal("a project's folder was passed on")
	}
	if strings.Join(f.toolCalls, ",") != "orchestrator_capabilities,t3_project_list" {
		t.Fatalf("%v", f.toolCalls)
	}
	// Without asking for projects, none are read.
	f.toolCalls = nil
	if o, _ = r.Options(context.Background(), false); len(o.Projects) != 0 || len(f.toolCalls) != 1 {
		t.Fatalf("%v", f.toolCalls)
	}
}

func TestLaunchSendsExactlyWhatWasChosenAndIsRetrySafe(t *testing.T) {
	r, _, sim := dialSim(t, launchTools)
	ctx := context.Background()
	req := LaunchRequest{Title: "TI-1 tiimi:abc", Message: "Do the work.", ProjectID: "proj_ABCDEFGH1234", Instance: "claude", Driver: "claude", Model: "claude-haiku-5-5", RuntimeMode: "supervised", ClientRequestID: "tiimi-run-1"}
	a, err := r.Launch(ctx, req)
	if err != nil || a.ThreadID == "" || a.RunID == "" || a.Status != "running" {
		t.Fatalf("%+v %v", a, err)
	}
	args := sim.launchArgs[0]
	ms, _ := args["modelSelection"].(map[string]any)
	if args["title"] != req.Title || args["message"] != "Do the work." || args["projectId"] != "proj_ABCDEFGH1234" || args["runtimeMode"] != "supervised" || args["clientRequestId"] != "tiimi-run-1" || ms["model"] != "claude-haiku-5-5" || ms["instanceId"] != "claude" || ms["provider"] != "claude" {
		t.Fatalf("%+v", args)
	}
	if _, has := args["scratch"]; has {
		t.Fatal("a project launch must not also be a scratch launch")
	}
	// A lost reply is retried with the same key and finds the same thread.
	b, err := r.Launch(ctx, req)
	if err != nil || b.ThreadID != a.ThreadID || len(sim.threads) != 1 {
		t.Fatalf("a retry made a second thread: %+v %v %d", b, err, len(sim.threads))
	}
	// A scratch launch is explicit.
	req.ProjectID, req.Scratch, req.ClientRequestID = "", true, "tiimi-run-2"
	if _, err = r.Launch(ctx, req); err != nil || sim.launchArgs[2]["scratch"] != true {
		t.Fatalf("%v %+v", err, sim.launchArgs)
	}
}

func TestLaunchRefusesWhatItCannotDoSafely(t *testing.T) {
	r, f, sim := dialSim(t, launchTools)
	ctx := context.Background()
	ok := LaunchRequest{Title: "t", Message: "m", ProjectID: "p", Instance: "claude", Driver: "claude", Model: "claude-haiku-5-5", RuntimeMode: "supervised", ClientRequestID: "k"}
	for name, mut := range map[string]func(*LaunchRequest){
		"no retry key":                func(q *LaunchRequest) { q.ClientRequestID = "" },
		"no title":                    func(q *LaunchRequest) { q.Title = "" },
		"no message":                  func(q *LaunchRequest) { q.Message = "" },
		"no place":                    func(q *LaunchRequest) { q.ProjectID = "" },
		"project and scratch":         func(q *LaunchRequest) { q.Scratch = true },
		"a mode not listed":           func(q *LaunchRequest) { q.RuntimeMode = "yolo" },
		"a model not listed":          func(q *LaunchRequest) { q.Model = "gpt-imaginary" },
		"a model on another instance": func(q *LaunchRequest) { q.Instance = "codex" },
	} {
		q := ok
		mut(&q)
		if _, err := r.Launch(ctx, q); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if len(sim.launchArgs) != 0 {
		t.Fatalf("a refused launch still reached the server: %v", sim.launchArgs)
	}
	// A server whose launch has no retry key is never used to launch, and its cancel is never called.
	noKey := strings.Replace(strings.Replace(launchTools, `"clientRequestId":{"type":"string"},
 "modelSelection"`, `"modelSelection"`, 1), `,"clientRequestId":{"type":"string"}`, ``, 1)
	r2, _, sim2 := dialSim(t, noKey)
	if r2.RetrySafe() {
		t.Fatal("RetrySafe must be false")
	}
	if _, err := r2.Launch(ctx, ok); err == nil || len(sim2.launchArgs) != 0 {
		t.Fatalf("%v", err)
	}
	if _, err := r2.Interrupt(ctx, "thr_1", "", "", "k"); err == nil {
		t.Fatal("cancel on a server with no retry key")
	}
	_ = f
}

func TestWaitFollowsARunAndATimeoutDoesNotCancel(t *testing.T) {
	r, _, sim := dialSim(t, launchTools)
	ctx := context.Background()
	l, err := r.Launch(ctx, LaunchRequest{Title: "t", Message: "m", Scratch: true, ClientRequestID: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.Wait(ctx, l.ThreadID, l.RunID, 3*time.Second)
	if err != nil || w.Status != "running" || !w.TimedOut {
		t.Fatalf("%+v %v", w, err)
	}
	if len(sim.interrupted) != 0 {
		t.Fatal("waiting must never stop a run")
	}
	if _, err = r.Wait(ctx, "", "", time.Second); err == nil {
		t.Fatal("a wait with no thread")
	}
}

func TestInterruptIsARequestAndIdleIsAnOrdinaryAnswer(t *testing.T) {
	r, _, _ := dialSim(t, launchTools)
	ctx := context.Background()
	l, _ := r.Launch(ctx, LaunchRequest{Title: "t", Message: "m", Scratch: true, ClientRequestID: "k1"})
	a, err := r.Interrupt(ctx, l.ThreadID, l.RunID, "cancelled from Tiimi", "cancel-1")
	if err != nil || a.Status != "interrupt_requested" {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := r.Interrupt(ctx, l.ThreadID, "", "", "cancel-2")
	if err != nil || b.Status != "no_active_run" || b.RunID != "" {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err = r.Interrupt(ctx, "", "", "", "k"); err == nil {
		t.Fatal("no thread")
	}
	if _, err = r.Interrupt(ctx, "thr", "", "", ""); err == nil {
		t.Fatal("no retry key")
	}
}

func TestADeadSignInAndTheTokenInErrors(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = launchTools
	base, _ := url.Parse(f.srv.URL)
	if _, err := Dial(context.Background(), base, "tok_not_the_right_one_0123456789", nil); !errors.Is(err, ErrSignInEnded) {
		t.Fatalf("%v", err)
	}
	f.callHook = func(name string, a map[string]any) (string, bool) {
		return `{"isError":true,"content":[{"type":"text","text":"bad token ` + secretToken + `"}]}`, true
	}
	r, err := Dial(context.Background(), base, secretToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Launch(context.Background(), LaunchRequest{Title: "t", Message: "m", Scratch: true, ClientRequestID: "k"})
	if err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("%v", err)
	}
	if _, err = r.Wait(context.Background(), "thr", "", time.Second); err == nil || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("%v", err)
	}
}

func TestAServerWithoutTheToolsIsNotUsed(t *testing.T) {
	f := newFake(t)
	f.toolsJSON = `{"tools":[{"name":"orchestrator_capabilities","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}}]}`
	base, _ := url.Parse(f.srv.URL)
	r, err := Dial(context.Background(), base, secretToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Launch(context.Background(), LaunchRequest{Title: "t", Message: "m", Scratch: true, ClientRequestID: "k"}); !errors.Is(err, ErrNotT3) {
		t.Fatalf("%v", err)
	}
	if _, err = r.Wait(context.Background(), "thr", "", time.Second); !errors.Is(err, ErrNotT3) {
		t.Fatalf("%v", err)
	}
	if _, err = r.Interrupt(context.Background(), "thr", "", "", "k"); !errors.Is(err, ErrNotT3) {
		t.Fatalf("%v", err)
	}
}

func withProjects(tools string) string {
	return strings.Replace(tools, `{"name":"t3_project_delete"`, `{"name":"t3_project_list","inputSchema":{"type":"object","properties":{"limit":{"type":"number"}}},"annotations":{"readOnlyHint":true}},
{"name":"t3_project_delete"`, 1)
}

func TestACancelWithoutARetryKeyMakesTheWholeServerUnsafe(t *testing.T) {
	onlyLaunchHasKey := strings.Replace(launchTools, `"reason":{"type":"string"},"clientRequestId":{"type":"string"}`, `"reason":{"type":"string"}`, 1)
	r, _, sim := dialSim(t, onlyLaunchHasKey)
	if r.RetrySafe() {
		t.Fatal("a server whose cancel cannot be retried safely is not retry-safe")
	}
	if _, err := r.Launch(context.Background(), LaunchRequest{Title: "t", Message: "m", Scratch: true, ClientRequestID: "k"}); err == nil || len(sim.launchArgs) != 0 {
		t.Fatalf("launching on such a server could not be stopped safely: %v", err)
	}
	onlyInterruptHasKey := strings.Replace(launchTools, `"clientRequestId":{"type":"string"},
 "modelSelection"`, `"modelSelection"`, 1)
	if r2, _, _ := dialSim(t, onlyInterruptHasKey); r2.RetrySafe() {
		t.Fatal("a launch that cannot be retried safely is not retry-safe")
	}
}
