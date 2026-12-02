package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tiimihq/tk/cmd/tiimi/updates"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/update"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// Stamped by scripts/release-desktop.sh with -ldflags "-X main.version=1.2.3 ...". A local build keeps these defaults
// and does not update itself.
var (
	version   = "dev"
	channel   = "preview"
	feed      = ""
	updateKey = ""
	teamID    = ""
	bundleID  = "dev.tiimi.p0"
	appName   = "Tiimi Preview"
)

func build() update.Build {
	return update.Build{Version: version, Channel: channel, Feed: feed, PublicKey: updateKey, TeamID: teamID, BundleID: bundleID}
}

// appBundle is the .app this process runs from, or the executable when it is not in one.
func appBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	if i := strings.Index(exe, ".app/Contents/MacOS/"); i >= 0 {
		return exe[:i+len(".app")]
	}
	return exe
}

// isUpdate says whether a bridge request is one of the app's own update methods.
func isUpdate(method string) bool { return strings.HasPrefix(method, "app.update") }

// updateCall answers the Updates screen. Checking and downloading wait for the result; the page shows progress from
// the tiimi:update-progress event meanwhile.
func (b *Bridge) updateCall(request string, input json.RawMessage) (any, error) {
	c := b.updates
	switch request {
	case "app.update_status":
		return c.Status(), nil
	case "app.update_check":
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return c.Check(ctx), nil
	case "app.update_install":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		return c.Install(ctx), nil
	case "app.update_restart":
		if err := c.Restart(context.Background(), nil); err != nil {
			return nil, &domain.Error{Code: "invalid_state", Message: err.Error()}
		}
		return c.Status(), nil
	case "app.update_auto":
		var in struct {
			On *bool `json:"on"`
		}
		if err := json.Unmarshal(input, &in); err != nil || in.On == nil {
			return nil, &domain.Error{Code: "validation_failed", Message: "Say whether to check automatically", Field: "on"}
		}
		return c.SetAuto(*in.On), nil
	}
	return nil, errors.New("unknown update method")
}

// watchUpdates forwards download progress to the page and runs the daily check: a minute after launch, then hourly
// it asks whether a day has passed. Finding an update only tells the page; nothing downloads unasked.
func (b *Bridge) watchUpdates() {
	b.app.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) { b.tell("tiimi:update-progress", e.Data) })
	go func() {
		time.Sleep(time.Minute)
		for {
			if b.updates.Due(time.Now()) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				if st := b.updates.Check(ctx); st.State == "available" {
					b.tell("tiimi:update", st)
				}
				cancel()
			}
			time.Sleep(time.Hour)
		}
	}()
}

// newUpdates sets up the controller for this app.
func newUpdates(desktop *application.App, base string) *updates.Controller {
	return updates.New(build(), desktop.Updater, filepath.Join(base, "update.json"), appBundle())
}
