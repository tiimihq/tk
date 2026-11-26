package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
	"github.com/tiimihq/tk/internal/t3probe"
	"github.com/tiimihq/tk/internal/t3signin"
)

// Explicit scratch namespace until B008 migrates existing tk stores safely.
func cmdTiimi(args []string, flags map[string]bool) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: tk tiimi serve <dir> [--default-appearance] | status <dir> | stop <dir> | backup <dir> | backups <dir> | export <dir> | restore <dir> <backup> [--apply] | t3-probe <address> | t3-signin <address> [--show-projects] | import <dir> <source> <file> [options.json] [--yes] | t3-connect <dir> <address> [--allow-launch] | t3-launch-test <address> [model] | secret-add <dir> <service> <label> [scope ...] | secret-replace <dir> <id> | mcp <dir> (an MCP server for an agent; needs TIIMI_CREDENTIAL) | call <dir> <method> (JSON input on stdin)")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if args[0] == "serve" && len(args) == 2 {
		localapi.Version = version
		localapi.SafeAppearance = flags["default-appearance"] // recovery: show the built-in look whatever was chosen
		return localapi.Serve(ctx, args[1])
	}
	if args[0] == "restore" {
		return cmdTiimiRestore(ctx, args[1:], flags["apply"])
	}
	if args[0] == "t3-probe" {
		return cmdTiimiT3Probe(ctx, args[1:])
	}
	if args[0] == "t3-launch-test" {
		return cmdTiimiT3Launch(ctx, args[1:])
	}
	if args[0] == "mcp" {
		return cmdTiimiMCP(ctx, args[1:])
	}
	if args[0] == "secret-add" || args[0] == "secret-replace" {
		return cmdTiimiSecret(ctx, args[0], args[1:])
	}
	if args[0] == "import" {
		return cmdTiimiImport(ctx, args[1:], flags["yes"])
	}
	if args[0] == "t3-connect" {
		return cmdTiimiT3Connect(ctx, args[1:], flags["allow-launch"])
	}
	if args[0] == "t3-signin" {
		return cmdTiimiT3Signin(ctx, args[1:], flags["show-projects"])
	}
	method := ""
	switch {
	case args[0] == "status" && len(args) == 2:
		method = "service.status"
	case args[0] == "stop" && len(args) == 2:
		method = "service.shutdown"
	case args[0] == "backup" && len(args) == 2:
		method = "backup.create"
	case args[0] == "backups" && len(args) == 2:
		method = "backup.list"
	case args[0] == "export" && len(args) == 2:
		method = "export.create"
	case args[0] == "call" && len(args) == 3:
		method = args[2]
	default:
		return fmt.Errorf("expected serve, status, stop, backup, backups, export, restore or call; tk tiimi help for syntax")
	}
	client := localapi.NewClient(args[1])
	// An agent's environment carries its credential. When it is set the CLI acts as that agent
	// and never as the person, so a process started for an agent cannot fall back to full access.
	credential := os.Getenv("TIIMI_CREDENTIAL")
	hello, e := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, Method: "hello", Credential: credential})
	if e != nil {
		// Same structured shape as every other failure, so an agent can parse any error the same way.
		var de *domain.Error
		if errors.As(e, &de) {
			encoded, _ := json.Marshal(de)
			fmt.Fprintln(os.Stderr, string(encoded))
		}
		return e
	}
	var identity localapi.Hello
	if e = json.Unmarshal(hello, &identity); e != nil {
		return e
	}
	if method == "hello" {
		fmt.Println(string(hello))
		return nil
	}
	raw := []byte("{}") // status, stop, backup, backups and export take no input
	if args[0] == "call" {
		var e error
		if raw, e = io.ReadAll(io.LimitReader(os.Stdin, 128*1024+1)); e != nil {
			return e
		}
		if len(raw) > 128*1024 {
			return fmt.Errorf("input exceeds 128 KiB")
		}
	}
	result, e := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: identity.WorkspaceID, Method: method, Input: raw, Credential: credential})
	if e != nil {
		encoded, _ := json.Marshal(e)
		fmt.Fprintln(os.Stderr, string(encoded))
		return e
	}
	fmt.Println(string(result))
	return nil
}

// cmdTiimiRestore previews a restore by default and applies it only with --apply, because a
// restore replaces the workspace's data (a safety copy is always taken first).
func cmdTiimiRestore(ctx context.Context, rest []string, apply bool) error {
	if len(rest) != 2 {
		return fmt.Errorf("usage: tk tiimi restore <dir> <backup id or absolute path> [--apply]   (preview unless --apply; the service must be stopped to apply)")
	}
	result, err := localapi.RestoreOffline(ctx, rest[0], rest[1], apply)
	if result != nil {
		encoded, _ := json.MarshalIndent(result, "", "  ")
		fmt.Println(string(encoded))
	}
	return err
}

// cmdTiimiT3Probe reports what a running T3 Code server tells an unauthenticated client. It sends no
// credential, registers nothing and changes nothing; see internal/t3probe.
func cmdTiimiT3Probe(ctx context.Context, rest []string) error {
	if len(rest) != 1 {
		return fmt.Errorf("usage: tk tiimi t3-probe <address>   (for example http://127.0.0.1:3773; read-only, sends no credential)")
	}
	base, err := t3probe.ValidateBase(rest[0])
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	encoded, _ := json.MarshalIndent(t3probe.Probe(ctx, base, nil), "", "  ")
	fmt.Println(string(encoded))
	return nil
}

// cmdTiimiT3Signin performs ONE read-only, person-approved sign-in to a T3 Code server and reports the
// shape of its MCP interface. The token is held in memory and discarded; see internal/t3signin.
func cmdTiimiT3Signin(ctx context.Context, rest []string, showProjects bool) error {
	if len(rest) != 1 {
		return fmt.Errorf("usage: tk tiimi t3-signin <address> [--show-projects]   (read-only; you approve it in your browser)")
	}
	base, err := t3probe.ValidateBase(rest[0])
	if err != nil {
		return err
	}
	open := func(u string) error {
		switch runtime.GOOS {
		case "darwin":
			return exec.Command("open", u).Start()
		case "linux":
			return exec.Command("xdg-open", u).Start()
		}
		return nil // the address is printed for the person to open
	}
	report, err := t3signin.Run(ctx, t3signin.Options{Base: base, Open: open, Out: os.Stderr, ShowProjects: showProjects})
	if err != nil {
		return err
	}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(encoded))
	return nil
}

// cmdTiimiT3Launch runs the contained launch/cancel/recovery test against T3 Code: one scratch thread on a
// cheap model in the most restrictive mode, interrupted straight away. The person approves the sign-in and
// chooses its ceiling. See internal/t3signin.
func cmdTiimiT3Launch(ctx context.Context, rest []string) error {
	if len(rest) < 1 || len(rest) > 2 {
		return fmt.Errorf("usage: tk tiimi t3-launch-test <address> [model-substring]   (starts ONE real, cheap, scratch-folder run in T3; you approve the sign-in)")
	}
	base, err := t3probe.ValidateBase(rest[0])
	if err != nil {
		return err
	}
	model := "haiku"
	if len(rest) == 2 {
		model = rest[1]
	}
	open := func(u string) error {
		switch runtime.GOOS {
		case "darwin":
			return exec.Command("open", u).Start()
		case "linux":
			return exec.Command("xdg-open", u).Start()
		}
		return nil
	}
	report, err := t3signin.Launch(ctx, t3signin.LaunchOptions{Options: t3signin.Options{Base: base, Open: open, Out: os.Stderr}, ModelContains: model})
	if report.Steps != nil || report.Chosen != nil {
		encoded, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(encoded))
	}
	return err
}
