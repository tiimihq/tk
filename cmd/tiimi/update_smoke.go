//go:build p0test

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tiimihq/tk/internal/localapi"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// updateSmokeBase is stamped into the update smoke's builds (scripts/update-smoke.py). macOS relaunches an updated app
// itself, without this process's environment, so the folder is part of the build: the relaunched app still uses it and
// never this Mac's real Tiimi folders.
var updateSmokeBase = ""

func smokeBase() string { return updateSmokeBase }

// updateSmoke runs one update from the shell's own paths: record which release is running and which service version
// its workspace answers with, then check, download and verify, and restart into the update if one passed. It quits
// when there is nothing to install, or when installing failed.
func updateSmoke(app *application.App, b *Bridge) {
	if updateSmokeBase == "" {
		return
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			out := map[string]any{"version": version, "pid": os.Getpid(), "app": appBundle()}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			st0 := b.manager.Status()
			out["workspaces"], out["notice"] = len(st0.Workspaces), st0.Notice
			if st := st0; st.Current != nil {
				var h localapi.Hello
				raw, err := b.manager.Call(ctx, localapi.Request{Protocol: 1, Method: "hello"})
				if err == nil {
					_ = json.Unmarshal(raw, &h)
				}
				out["serviceVersion"], out["workspace"] = h.ServiceVersion, st.Current.Dir
			}
			st := b.updates.Check(ctx)
			out["check"] = st
			if st.State == "available" {
				st = b.updates.Install(ctx)
				out["install"] = st
			}
			write := func() {
				raw, _ := json.MarshalIndent(out, "", " ")
				_ = os.WriteFile(filepath.Join(updateSmokeBase, "launched-"+version+".json"), raw, 0o600)
			}
			if st.State == "ready" {
				out["restart"] = "requested"
				write()
				if err := b.updates.Restart(ctx, nil); err != nil {
					out["restart"] = err.Error()
					write()
					app.Quit()
				}
				return
			}
			write()
			fmt.Fprintln(os.Stderr, "update smoke: nothing installed; quitting")
			app.Quit()
		}()
	})
}
