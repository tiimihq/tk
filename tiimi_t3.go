package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
	"github.com/tiimihq/tk/internal/t3probe"
	"github.com/tiimihq/tk/internal/t3signin"
)

// tk tiimi t3-connect <dir> <address>
//
// Links this workspace to a T3 Code server, read-only unless --allow-launch. You approve the sign-in in your browser; Tiimi asks
// for exactly orchestration:read and refuses a wider grant. The token goes straight into the credential
// store through the service and is never printed, written to a file or passed as an argument. The link
// then reports what the server says about itself; nothing is launched, messaged or stopped in T3.
//
// A sign-in lasts about 30 days and cannot be renewed, so run this again when it ends: it replaces the
// stored sign-in in place. Check, status and disconnect are service methods:
//
//	tk tiimi call <dir> t3.status | t3.check | t3.disconnect
func cmdTiimiT3Connect(ctx context.Context, rest []string, allowLaunch bool) error {
	if len(rest) != 2 {
		return fmt.Errorf("usage: tk tiimi t3-connect <dir> <address> [--allow-launch]   (read-only unless --allow-launch; you approve the sign-in in your browser; status, check and disconnect: tk tiimi call <dir> t3.status | t3.check | t3.disconnect)")
	}
	base, err := t3probe.ValidateBase(rest[1])
	if err != nil {
		return err
	}
	client := localapi.NewClient(rest[0])
	hello, err := client.Call(ctx, localapi.Request{Protocol: domain.Protocol, Method: "hello"})
	if err != nil {
		return err
	}
	var identity localapi.Hello
	if err = json.Unmarshal(hello, &identity); err != nil {
		return err
	}
	call := func(ctx context.Context, method string, input map[string]any) (json.RawMessage, error) {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		input["operationId"] = "cli-" + hex.EncodeToString(b[:])
		raw, _ := json.Marshal(input)
		return client.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: identity.WorkspaceID, Method: method, Input: raw})
	}
	scopes, name := []string{t3signin.ScopeRead}, "Tiimi (read-only link)"
	if allowLaunch {
		scopes, name = []string{t3signin.ScopeRead, t3signin.ScopeOperate}, "Tiimi (can start runs when you turn it on)"
	}
	authorize := func(ctx context.Context) (t3signin.Grant, error) {
		return t3signin.Authorize(ctx, t3signin.Options{Base: base, ClientName: name, Scopes: scopes, Open: openInBrowser, Out: os.Stderr})
	}
	result, err := t3Connect(ctx, call, base, authorize, allowLaunch, os.Stderr)
	if err != nil {
		var de *domain.Error
		if errors.As(err, &de) {
			encoded, _ := json.Marshal(de)
			fmt.Fprintln(os.Stderr, string(encoded))
		}
		return err
	}
	fmt.Println(string(result))
	return nil
}

func openInBrowser(u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", u).Start()
	case "linux":
		return exec.Command("xdg-open", u).Start()
	}
	return nil // the address is printed for the person to open
}

type serviceCall func(ctx context.Context, method string, input map[string]any) (json.RawMessage, error)

// t3Connect is the whole flow, with the service and the sign-in passed in so it can be tested without a
// browser or a T3 server. It never prints or returns the token.
func t3Connect(ctx context.Context, call serviceCall, base *url.URL, authorize func(context.Context) (t3signin.Grant, error), allowLaunch bool, out io.Writer) (json.RawMessage, error) {
	address := base.String()
	raw, err := call(ctx, "t3.status", map[string]any{})
	if err != nil {
		return nil, err
	}
	var st domain.T3Status
	if err = json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.Linked && st.Link.Address != address {
		return nil, fmt.Errorf("T3 is already linked to %s. Disconnect it first: tk tiimi call <dir> t3.disconnect", st.Link.Address)
	}
	grant, err := authorize(ctx)
	if err != nil {
		return nil, err
	}
	scope := strings.TrimSpace(grant.Scope)
	_, operate, ok := domain.T3Grant(scope)
	if !ok || (operate && !allowLaunch) {
		return nil, fmt.Errorf("the sign-in granted %q, which is more than was asked for; nothing was stored", scope)
	}
	var secretID string
	created := false
	if st.Linked {
		secretID = st.Link.SecretID
		if _, err = call(ctx, "secrets.replace", map[string]any{"id": secretID, "secret": grant.Token}); err != nil {
			return nil, err
		}
	} else {
		declared := strings.Fields(scope)
		raw, err = call(ctx, "secrets.add", map[string]any{"service": "t3-code", "label": "T3 Code (" + base.Host + ")", "declaredScopes": declared, "secret": grant.Token})
		if err != nil {
			return nil, err
		}
		var rec domain.ServiceSecret
		if err = json.Unmarshal(raw, &rec); err != nil || rec.ID == "" {
			return nil, errors.New("the credential was stored but the service's answer could not be read; see: tk tiimi call <dir> secrets.list")
		}
		secretID, created = rec.ID, true
	}
	in := map[string]any{"address": address, "secretId": secretID, "grantedScope": scope}
	if grant.ExpiresInSecs != nil {
		in["expiresInSeconds"] = *grant.ExpiresInSecs
	}
	result, err := call(ctx, "t3.connect", in)
	if err != nil {
		if created {
			// Do not leave a sign-in stored for a link that was not made.
			if _, rerr := call(ctx, "secrets.remove", map[string]any{"id": secretID}); rerr != nil {
				fmt.Fprintf(out, "The link was refused and the stored sign-in could not be removed (%v). Remove it: tk tiimi call <dir> secrets.remove\n", rerr)
			}
		}
		return nil, err
	}
	if operate {
		fmt.Fprintln(out, "Linked, with a sign-in that could start runs. Nothing starts until you turn launching on (tk tiimi call <dir> t3.set_launch) and choose a run yourself (dispatch.launch).")
	} else {
		fmt.Fprintln(out, "Linked. Tiimi can read what this T3 server reports about itself; it cannot start, message or stop anything.")
	}
	fmt.Fprintln(out, "The sign-in ends in about 30 days and cannot be renewed: run this command again then. To revoke it in T3: Settings → Sharing & access.")
	return result, nil
}
