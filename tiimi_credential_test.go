package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

func captureTiimiStdout(t *testing.T, f func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := f()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	return buf.String(), err
}

// A process started for an agent carries its credential in the environment. The CLI must then
// act as that agent, and must never quietly act as the person instead.
func TestCLIActsAsTheAgentWhenACredentialIsInTheEnvironment(t *testing.T) {
	dir, err := os.MkdirTemp("", "tiimi-cli-cred-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- localapi.Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := localapi.NewClient(dir)
	var hello localapi.Hello
	for i := 0; i < 300; i++ {
		raw, err := client.Call(ctx, localapi.Request{Protocol: 1, Method: "hello"})
		if err == nil {
			json.Unmarshal(raw, &hello)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	call := func(method, input string, out any) {
		t.Helper()
		raw, err := client.Call(ctx, localapi.Request{Protocol: 1, WorkspaceID: hello.WorkspaceID, Method: method, Input: json.RawMessage(input)})
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(raw, out)
	}
	var agent domain.Teammate
	call("teammates.create_agent", `{"operationId":"cli-agent-0001","name":"Atlas","profile":{"harness":"claude-code"}}`, &agent)
	var issued domain.IssuedCredential
	call("teammates.issue_credential", `{"id":"`+agent.ID+`","label":"cli test"}`, &issued)

	run := func(args ...string) (string, error) {
		a, flags := splitFlags(args)
		return captureTiimiStdout(t, func() error { return cmdTiimi(a[1:], flags) })
	}
	t.Setenv("TIIMI_CREDENTIAL", "")
	out, err := run("tiimi", "call", dir, "hello")
	var who localapi.Hello
	json.Unmarshal([]byte(out), &who)
	if err != nil || who.Actor.Kind != "human" {
		t.Fatalf("without a credential the CLI is the person: %s %v", out, err)
	}

	t.Setenv("TIIMI_CREDENTIAL", issued.Secret)
	out, err = run("tiimi", "call", dir, "hello")
	json.Unmarshal([]byte(out), &who)
	if err != nil || who.Actor.Kind != "agent" || who.Actor.ID != agent.ID || len(who.Scopes) == 0 {
		t.Fatalf("with a credential the CLI is the agent: %s %v", out, err)
	}
	for _, cmd := range [][]string{{"tiimi", "status", dir}, {"tiimi", "stop", dir}, {"tiimi", "backup", dir}, {"tiimi", "export", dir}} {
		if _, err := run(cmd...); err == nil || !strings.Contains(err.Error(), "permission_denied") {
			t.Errorf("%v as an agent: %v", cmd, err)
		}
	}
	// A bad credential in the environment is an error, never the person's access.
	t.Setenv("TIIMI_CREDENTIAL", "tmi_"+strings.Repeat("0", 16)+"_"+strings.Repeat("0", 64))
	out, err = run("tiimi", "call", dir, "hello")
	if err == nil || !strings.Contains(err.Error(), "unauthenticated") || strings.Contains(out, `"human"`) {
		t.Fatalf("a bad credential must not fall back to the person: %q %v", out, err)
	}
}
