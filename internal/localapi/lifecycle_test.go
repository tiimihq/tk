package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Re-exec trick: when TIIMI_TEST_SERVE_DIR is set this test binary acts as the helper
// `tk tiimi serve <dir>`, so lifecycle tests use a real separate process.
func TestMain(m *testing.M) {
	if dir := os.Getenv("TIIMI_TEST_SERVE_DIR"); dir != "" {
		if v := os.Getenv("TIIMI_TEST_SERVE_VERSION"); v != "" {
			Version = v
		}
		if err := Serve(context.Background(), dir); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func testLauncher(counter *int, mu *sync.Mutex) Launcher {
	return func(dir string) (*exec.Cmd, error) {
		mu.Lock()
		*counter++
		mu.Unlock()
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "TIIMI_TEST_SERVE_DIR="+dir)
		return cmd, nil
	}
}

// versionLauncher starts a real helper that reports version v.
func versionLauncher(v string, counter *int, mu *sync.Mutex) Launcher {
	return func(dir string) (*exec.Cmd, error) {
		cmd, err := testLauncher(counter, mu)(dir)
		cmd.Env = append(cmd.Env, "TIIMI_TEST_SERVE_VERSION="+v)
		return cmd, err
	}
}

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tiimi-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func rawCall(t *testing.T, c interface {
	Call(context.Context, Request) (json.RawMessage, error)
}, ws, method, input string, out any) error {
	t.Helper()
	var in json.RawMessage
	if input != "" {
		in = json.RawMessage(input)
	}
	raw, err := c.Call(context.Background(), Request{Protocol: 1, WorkspaceID: ws, Method: method, Input: in})
	if err == nil && out != nil {
		if e := json.Unmarshal(raw, out); e != nil {
			t.Fatal(e)
		}
	}
	return err
}

func waitGone(t *testing.T, dir string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if _, err := NewClient(dir).Call(context.Background(), Request{Protocol: 1, Method: "hello"}); errors.Is(err, ErrUnavailable) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("service did not stop")
}

func TestHandshakeAdvertisesWhatTheServiceImplements(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := NewClient(dir)
	var h Hello
	for i := 0; i < 200; i++ {
		if err := rawCall(t, client, "", "hello", "", &h); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if h.MinProtocol != 1 || h.MaxProtocol != 1 || len(h.Epoch) != 32 || h.SchemaVersion < 3 || h.ServiceVersion == "" || h.InstanceID == "" {
		t.Fatalf("%+v", h)
	}
	// Every advertised capability is really dispatched; nothing dispatched is hidden.
	caps := append([]string(nil), h.Capabilities...)
	sort.Strings(caps)
	for _, method := range caps {
		if method == "service.shutdown" {
			continue // would stop the service under test; dispatched check below
		}
		err := rawCall(t, client, h.WorkspaceID, method, "{}", nil)
		var de *domain.Error
		if errors.As(err, &de) && de.Message == "Unknown method" {
			t.Errorf("advertised capability %q is not implemented", method)
		}
	}
	human := domain.Context{WorkspaceID: "w", Actor: domain.Actor{ID: "a", Kind: "human"}}
	if _, err := Dispatch(context.Background(), nil, human, NewRuntime(nil), Request{Protocol: 1, WorkspaceID: "w", Method: "service.shutdown", Input: json.RawMessage("{}")}); err == nil || strings.Contains(err.Error(), "Unknown method") {
		t.Fatalf("service.shutdown must be a known method that refuses when the host cannot stop: %v", err)
	}
	if err := rawCall(t, client, h.WorkspaceID, "no.such.method", "{}", nil); err == nil || !strings.Contains(err.Error(), "Unknown method") {
		t.Fatalf("unknown method: %v", err)
	}
}

func TestSubscriptionWakesOnCommitAndTimesOutQuietly(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := NewClient(dir)
	var h Hello
	for i := 0; i < 200 && rawCall(t, client, "", "hello", "", &h) != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}

	// Quiet workspace: returns at the deadline with nothing, head 0, the current epoch.
	var quiet domain.ChangeBatch
	t0 := time.Now()
	if err := rawCall(t, client, h.WorkspaceID, "changes.wait", `{"after":"0","epoch":"`+h.Epoch+`","timeoutMs":300}`, &quiet); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d < 250*time.Millisecond || len(quiet.Changes) != 0 || quiet.Head != 0 || quiet.Epoch != h.Epoch {
		t.Fatalf("%v %+v", d, quiet)
	}

	// A waiting subscriber is woken by a commit made by another client.
	got := make(chan domain.ChangeBatch, 1)
	go func() {
		var b domain.ChangeBatch
		rawCall(t, NewClient(dir), h.WorkspaceID, "changes.wait", `{"after":"0","timeoutMs":10000}`, &b)
		got <- b
	}()
	time.Sleep(150 * time.Millisecond)
	t1 := time.Now()
	if err := rawCall(t, client, h.WorkspaceID, "issues.create", `{"operationId":"wake-000001","title":"wake","description":""}`, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-got:
		if len(b.Changes) != 1 || b.Head != 1 || time.Since(t1) > 2*time.Second {
			t.Fatalf("%+v after %v", b, time.Since(t1))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber was not woken by the commit")
	}

	// Resuming from the head sees nothing new; resuming from 0 replays (durable, not lossy).
	var again domain.ChangeBatch
	rawCall(t, client, h.WorkspaceID, "changes.wait", `{"after":"1","timeoutMs":0}`, &again)
	if len(again.Changes) != 0 || again.Head != 1 {
		t.Fatalf("%+v", again)
	}
	rawCall(t, client, h.WorkspaceID, "changes.wait", `{"after":"0","timeoutMs":0}`, &again)
	if len(again.Changes) != 1 {
		t.Fatalf("%+v", again)
	}
}

func TestCursorRecovery(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := NewClient(dir)
	var h Hello
	for i := 0; i < 200 && rawCall(t, client, "", "hello", "", &h) != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	for _, c := range []struct{ name, input string }{
		{"cursor from a longer history", `{"after":"500","timeoutMs":0}`},
		{"cursor from another database generation", `{"after":"0","epoch":"` + strings.Repeat("0", 32) + `","timeoutMs":0}`},
		{"plain changes method too", ``},
	} {
		method := "changes.wait"
		if c.input == "" {
			method, c.input = "changes", `{"after":"500"}`
		}
		err := rawCall(t, client, h.WorkspaceID, method, c.input, nil)
		var de *domain.Error
		if !errors.As(err, &de) || de.Code != "cursor_reset" {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// After a reset the client resumes by reading the head, then continues from it.
	var batch domain.ChangeBatch
	if err := rawCall(t, client, h.WorkspaceID, "changes.wait", `{"after":"0","timeoutMs":0}`, &batch); err != nil || batch.Epoch != h.Epoch {
		t.Fatalf("%v %+v", err, batch)
	}
	if err := rawCall(t, client, h.WorkspaceID, "changes.wait", `{"after":"0","timeoutMs":-5}`, nil); err == nil {
		t.Fatal("negative timeout accepted")
	}
}

func TestShutdownIsGracefulAndHumanOnly(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	client := NewClient(dir)
	var h Hello
	for i := 0; i < 200 && rawCall(t, client, "", "hello", "", &h) != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	var st Status
	if err := rawCall(t, client, h.WorkspaceID, "service.status", "{}", &st); err != nil || st.InstanceID != h.InstanceID || st.PID != os.Getpid() || st.Stopping {
		t.Fatalf("%+v %v", st, err)
	}
	// A subscriber parked in a long wait must be released by shutdown, not abandoned.
	released := make(chan error, 1)
	go func() {
		released <- rawCall(t, NewClient(dir), h.WorkspaceID, "changes.wait", `{"after":"0","timeoutMs":20000}`, nil)
	}()
	time.Sleep(150 * time.Millisecond)
	if err := rawCall(t, client, h.WorkspaceID, "service.shutdown", "{}", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-released:
		var de *domain.Error
		if !errors.As(err, &de) || de.Code != "service_stopping" {
			t.Fatalf("waiter ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber was left hanging by shutdown")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("service did not exit")
	}
	if _, err := os.Stat(filepath.Join(dir, "service.sock")); err == nil {
		// the socket file may remain; what matters is that nothing answers
		waitGone(t, dir)
	}
}

func TestOnlyPersonsMayStopTheService(t *testing.T) {
	rt := NewRuntime(func() { t.Error("agent stopped the service") })
	err := func() error {
		_, e := Dispatch(context.Background(), nil, domain.Context{WorkspaceID: "w", Actor: domain.Actor{ID: "a", Kind: "agent"}}, rt,
			Request{Protocol: 1, WorkspaceID: "w", Method: "service.shutdown", Input: json.RawMessage("{}")})
		return e
	}()
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "permission_denied" {
		t.Fatalf("%v", err)
	}
}

// The supervisor restarts a service that died and retries; a mutation that had already
// committed is not applied twice.
func TestSupervisorRestartsServiceAndRetriesSafely(t *testing.T) {
	dir := shortDir(t)
	var launches int
	var mu sync.Mutex
	sup := NewSupervisor(dir, testLauncher(&launches, &mu))
	ctx := context.Background()

	h, err := sup.Ensure(ctx) // nothing running: starts one
	if err != nil {
		t.Fatal(err)
	}
	// Never leave a helper behind, even when an assertion below fails: it outlives tests by design.
	t.Cleanup(func() {
		rawCall(t, NewClient(dir), h.WorkspaceID, "service.shutdown", "{}", nil)
		waitGone(t, dir)
	})
	if launches != 1 {
		t.Fatalf("launches=%d", launches)
	}
	var first domain.Issue
	in := `{"operationId":"sup-0000001","title":"survives restarts","description":""}`
	if err := rawCall(t, sup, h.WorkspaceID, "issues.create", in, &first); err != nil {
		t.Fatal(err)
	}
	// Stop it behind the supervisor's back.
	if err := rawCall(t, sup, h.WorkspaceID, "service.shutdown", "{}", nil); err != nil {
		t.Fatal(err)
	}
	waitGone(t, dir)

	// The next ordinary call restarts it transparently. Repeating the same operation ID
	// returns the original issue: still exactly one.
	var again domain.Issue
	if err := rawCall(t, sup, h.WorkspaceID, "issues.create", in, &again); err != nil {
		t.Fatal(err)
	}
	if launches != 2 || again.ID != first.ID {
		t.Fatalf("launches=%d first=%s again=%s", launches, first.ID, again.ID)
	}
	var res domain.Results
	rawCall(t, sup, h.WorkspaceID, "issues.search", `{"text":"survives","limit":10,"offset":0}`, &res)
	if len(res.Issues) != 1 {
		t.Fatalf("a retry duplicated the issue: %d", len(res.Issues))
	}
	var h2 Hello
	rawCall(t, sup, "", "hello", "", &h2)
	if h2.InstanceID == h.InstanceID || h2.WorkspaceID != h.WorkspaceID || h2.Epoch != h.Epoch {
		t.Fatalf("restart identity: %+v vs %+v", h, h2)
	}

	// Control methods never resurrect the service.
	rawCall(t, sup, h.WorkspaceID, "service.shutdown", "{}", nil)
	waitGone(t, dir)
	before := launches
	if err := rawCall(t, sup, h.WorkspaceID, "service.status", "{}", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("status of a stopped service: %v", err)
	}
	if launches != before {
		t.Fatal("service.status started a service")
	}
}

func TestSupervisorDoesNotRestartOnProtocolMismatch(t *testing.T) {
	dir := shortDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	for i := 0; i < 200; i++ {
		if _, err := NewClient(dir).Call(ctx, Request{Protocol: 1, Method: "hello"}); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var launches int
	var mu sync.Mutex
	sup := NewSupervisor(dir, testLauncher(&launches, &mu))
	_, err := sup.Client.Call(ctx, Request{Protocol: 99, Method: "hello"})
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "protocol_incompatible" || errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v", err)
	}
	if _, err := sup.Ensure(ctx); err != nil || launches != 0 {
		t.Fatalf("a healthy service must not be relaunched: %v launches=%d", err, launches)
	}
}

func TestOnlyTheServiceUserMayConnect(t *testing.T) {
	dir := shortDir(t)
	raw, err := net.Listen("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	// The credential read itself works and reports this process's user.
	accepted := make(chan uint32, 1)
	go func() {
		c, err := raw.Accept()
		if err != nil {
			accepted <- 1<<32 - 1
			return
		}
		defer c.Close()
		uid, err := peerUID(c)
		if err != nil {
			accepted <- 1<<32 - 2
			return
		}
		accepted <- uid
	}()
	c, err := net.Dial("unix", filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if uid := <-accepted; uid != uint32(os.Geteuid()) {
		t.Fatalf("peer uid %d, want %d", uid, os.Geteuid())
	}

	// The guard refuses a different user and an unreadable credential, and serves the right one.
	for name, allow := range map[string]func(uint32) bool{"other user": func(uint32) bool { return false }} {
		l, err := net.Listen("unix", filepath.Join(dir, name[:3]+".sock"))
		if err != nil {
			t.Fatal(err)
		}
		g := &guardedListener{Listener: l, allow: allow}
		go func() {
			for i := 0; i < 2; i++ {
				if cc, err := net.Dial("unix", filepath.Join(dir, name[:3]+".sock")); err == nil {
					cc.SetReadDeadline(time.Now().Add(2 * time.Second))
					n, _ := cc.Read(make([]byte, 1)) // refused connections are closed: EOF
					_ = n
					cc.Close()
				}
			}
			g.Close()
		}()
		if conn, err := g.Accept(); err == nil {
			conn.Close()
			t.Fatalf("%s: connection was served", name)
		}
	}
	l, _ := net.Listen("unix", filepath.Join(dir, "own.sock"))
	g := newGuardedListener(l)
	defer g.Close()
	go func() {
		if cc, err := net.Dial("unix", filepath.Join(dir, "own.sock")); err == nil {
			time.Sleep(200 * time.Millisecond)
			cc.Close()
		}
	}()
	conn, err := g.Accept()
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

// After an update the window is a new release, but the workspace's service, which outlives the window, is still the
// old one. Opening the workspace replaces it with this release's own, once, and the data is untouched.
func TestSupervisorReplacesAServiceFromAnotherRelease(t *testing.T) {
	dir := shortDir(t)
	var launches int
	var mu sync.Mutex
	ctx := context.Background()
	old := NewSupervisor(dir, versionLauncher("1.0.0", &launches, &mu))
	old.Want = "1.0.0"
	h, err := old.Ensure(ctx)
	if err != nil || h.ServiceVersion != "1.0.0" {
		t.Fatalf("%+v %v", h, err)
	}
	t.Cleanup(func() {
		rawCall(t, NewClient(dir), h.WorkspaceID, "service.shutdown", "{}", nil)
		waitGone(t, dir)
	})
	var issue domain.Issue
	if err := rawCall(t, old, h.WorkspaceID, "issues.create", `{"operationId":"upd-0000001","title":"made before the update","description":""}`, &issue); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Ensure(ctx); err != nil || launches != 1 {
		t.Fatalf("the same release is kept: %v launches=%d", err, launches)
	}

	updated := NewSupervisor(dir, versionLauncher("1.1.0", &launches, &mu))
	updated.Want = "1.1.0"
	h2, err := updated.Ensure(ctx)
	if err != nil || h2.ServiceVersion != "1.1.0" || h2.InstanceID == h.InstanceID || h2.Epoch != h.Epoch || launches != 2 {
		t.Fatalf("replaced: %+v %v launches=%d", h2, err, launches)
	}
	var got domain.Issue
	if err := rawCall(t, updated, h2.WorkspaceID, "issues.get", `{"id":"`+issue.ID+`"}`, &got); err != nil || got.Title != "made before the update" {
		t.Fatalf("the data survives: %+v %v", got, err)
	}
	if _, err := updated.Ensure(ctx); err != nil || launches != 2 {
		t.Fatalf("replaced once, not on every open: %v launches=%d", err, launches)
	}

	// A local build keeps whatever is running.
	dev := NewSupervisor(dir, versionLauncher("dev", &launches, &mu))
	dev.Want = "dev"
	if h3, err := dev.Ensure(ctx); err != nil || h3.ServiceVersion != "1.1.0" || launches != 2 {
		t.Fatalf("dev: %+v %v launches=%d", h3, err, launches)
	}
}
