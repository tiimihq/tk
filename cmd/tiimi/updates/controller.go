// Package updates drives the Wails updater for the Tiimi window: the Updates screen, the daily check and the restart
// into a new version. What a release is and what a download must be live in internal/update, which has no Wails code.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tiimihq/tk/internal/update"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

// CheckEvery is how often an automatic check runs.
const CheckEvery = 24 * time.Hour

// Status is what the Updates screen shows.
type Status struct {
	Version   string `json:"version"`
	Channel   string `json:"channel"`
	Problem   string `json:"problem,omitempty"` // why this app cannot update itself; the state is then "off"
	State     string `json:"state"`             // off, idle, checking, up-to-date, available, downloading, ready, error
	Offer     *Offer `json:"offer,omitempty"`
	Error     string `json:"error,omitempty"`
	AutoCheck bool   `json:"autoCheck"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

// Offer is a newer release.
type Offer struct {
	Version     string `json:"version"`
	Name        string `json:"name,omitempty"`
	Notes       string `json:"notes,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Size        int64  `json:"size,omitempty"`
}

type prefs struct {
	AutoCheck bool   `json:"autoCheck"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

// Controller drives the Wails updater for the Updates screen and the daily check.
type Controller struct {
	build update.Build
	u     *updater.Updater
	path  string // where the person's choices are kept

	mu       sync.Mutex
	st       Status
	verified string // the staged app that passed CheckBundle; Restart installs nothing else
}

// New sets up updates for a running app. app is the running .app bundle (or executable); a location the app cannot
// replace itself in is a problem, not an error. The updater is configured only when nothing stands in the way.
func New(b update.Build, u *updater.Updater, prefsPath, app string) *Controller {
	c := &Controller{build: b, u: u, path: prefsPath}
	p := c.load()
	c.st = Status{Version: b.Version, Channel: b.Channel, AutoCheck: p.AutoCheck, CheckedAt: p.CheckedAt, State: "idle"}
	c.st.Problem = b.Problem()
	if c.st.Problem == "" {
		c.st.Problem = LocationProblem(app)
	}
	if c.st.Problem == "" {
		key, _ := b.Key()
		provider, err := endpoint.New(endpoint.Config{URL: b.Feed, Channel: b.Channel, HTTPClient: client()})
		if err == nil {
			err = u.Init(updater.Config{CurrentVersion: b.Version, Providers: []updater.Provider{provider}, PublicKey: key, Channel: b.Channel, Window: updater.WindowNone})
		}
		if err != nil && !errors.Is(err, updater.ErrAlreadyConfigured) {
			c.st.Problem = "Updates could not be set up: " + err.Error()
		}
	}
	if c.st.Problem != "" {
		c.st.State = "off"
	}
	return c
}

// client has no overall time limit, so a large download on a slow line is not cut off; connecting and the server's
// first reply are bounded, and the caller's context bounds the rest.
func client() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second, ForceAttemptHTTP2: true}}
}

// LocationProblem says why an app at this path could not replace itself: macOS runs a downloaded app from a read-only
// copy until it is moved, and an app on a disk image or in a folder the person cannot write cannot be swapped.
func LocationProblem(app string) string {
	if app == "" {
		return ""
	}
	if strings.Contains(app, "/AppTranslocation/") || strings.HasPrefix(app, "/Volumes/") {
		return "Move Tiimi to your Applications folder to get updates. It is running from a temporary, read-only place."
	}
	if strings.HasSuffix(app, ".app") && syscall.Access(filepath.Dir(app), 2 /* W_OK */) != nil {
		return "Tiimi cannot update itself here, because you cannot change the folder it is in (" + filepath.Dir(app) + ")."
	}
	return ""
}

// Status returns the current state.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

// Due says whether an automatic check should run now.
func (c *Controller) Due(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.State == "off" || !c.st.AutoCheck || c.busy() || c.st.State == "available" || c.st.State == "ready" {
		return false
	}
	last, err := time.Parse(time.RFC3339, c.st.CheckedAt)
	return err != nil || now.Sub(last) >= CheckEvery
}

func (c *Controller) busy() bool { return c.st.State == "checking" || c.st.State == "downloading" }

// Check asks the feed for a newer release.
func (c *Controller) Check(ctx context.Context) Status {
	c.mu.Lock()
	if c.st.State == "off" || c.busy() || c.st.State == "ready" {
		defer c.mu.Unlock()
		return c.st
	}
	c.st.State, c.st.Error = "checking", ""
	c.mu.Unlock()

	rel, err := c.u.Check(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.st.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	c.saveLocked()
	switch {
	case err != nil:
		c.st.State, c.st.Error = "error", "Could not check for updates: "+plain(err)
	case rel == nil:
		c.st.State, c.st.Offer = "up-to-date", nil
	default:
		o := &Offer{Version: rel.Version, Name: rel.Name, Notes: rel.Notes, Size: rel.Artifact.Size}
		if !rel.PublishedAt.IsZero() {
			o.PublishedAt = rel.PublishedAt.UTC().Format(time.RFC3339)
		}
		c.st.State, c.st.Offer = "available", o
	}
	return c.st
}

// Install downloads the offered release, checks its signature (the updater) and that it is the release offered for
// this channel (CheckBundle), and stages it. Nothing on disk changes until Restart.
func (c *Controller) Install(ctx context.Context) Status {
	c.mu.Lock()
	if c.st.State != "available" || c.st.Offer == nil {
		defer c.mu.Unlock()
		return c.st
	}
	offer := *c.st.Offer
	c.st.State, c.st.Error, c.verified = "downloading", "", ""
	c.mu.Unlock()

	err := c.u.DownloadAndInstall(ctx)
	staged := c.u.DownloadedPath()
	if err == nil {
		err = update.CheckBundle(staged, update.Want{BundleID: c.build.BundleID, Version: offer.Version, TeamID: c.build.TeamID})
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		// The offer stays, so the person can try again; a staged download that failed the check is never installed,
		// and the next download replaces it.
		c.st.State, c.st.Error = "available", "The update was not installed: "+plain(err)
		return c.st
	}
	c.verified, c.st.State = staged, "ready"
	return c.st
}

// Restart replaces the app with the staged update and relaunches it. before runs first (Tiimi stops its workspace
// services there, so the new version starts its own). If anything fails, the running app stays as it was.
func (c *Controller) Restart(ctx context.Context, before func(context.Context) error) error {
	c.mu.Lock()
	ready := c.st.State == "ready" && c.verified != "" && c.verified == c.u.DownloadedPath()
	c.mu.Unlock()
	if !ready {
		return errors.New("No checked update is waiting to be installed.")
	}
	if before != nil {
		if err := before(ctx); err != nil {
			return err
		}
	}
	if err := c.u.Restart(ctx); err != nil {
		c.mu.Lock()
		c.st.Error = "Could not restart into the update: " + plain(err)
		c.mu.Unlock()
		return err
	}
	return nil
}

// SetAuto turns the daily check on or off.
func (c *Controller) SetAuto(on bool) Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.st.AutoCheck = on
	c.saveLocked()
	return c.st
}

func (c *Controller) load() prefs {
	p := prefs{AutoCheck: true}
	if raw, err := os.ReadFile(c.path); err == nil {
		_ = json.Unmarshal(raw, &p)
	}
	return p
}

func (c *Controller) saveLocked() {
	if c.path == "" {
		return
	}
	raw, _ := json.Marshal(prefs{AutoCheck: c.st.AutoCheck, CheckedAt: c.st.CheckedAt})
	_ = os.MkdirAll(filepath.Dir(c.path), 0o700)
	tmp := c.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, c.path)
	}
}

// plain drops the "updater: " and "endpoint: " prefixes the library puts on its errors.
func plain(err error) string {
	s := err.Error()
	for _, p := range []string{"updater: ", "endpoint: "} {
		s = strings.ReplaceAll(s, p, "")
	}
	return s
}
