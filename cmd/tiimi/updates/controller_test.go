package updates

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/update"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

type host struct{ quits atomic.Int32 }

func (*host) Emit(string, ...any) bool                              { return true }
func (*host) OnEvent(string, func(any)) func()                      { return func() {} }
func (*host) OpenWindow(updater.WindowOptions) updater.WindowHandle { return nil }
func (h *host) Quit()                                               { h.quits.Add(1) }

// appZip is a zipped Tiimi app with the given bundle identifier and version, laid out as a release archives it.
func appZip(t *testing.T, id, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, body string, mode os.FileMode) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	for _, d := range []string{"Tiimi.app/", "Tiimi.app/Contents/", "Tiimi.app/Contents/MacOS/"} {
		add(d, "", os.ModeDir|0o755)
	}
	add("Tiimi.app/Contents/Info.plist", `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+id+
		`</string><key>CFBundleExecutable</key><string>Tiimi</string><key>CFBundleShortVersionString</key><string>`+version+`</string></dict></plist>`, 0o644)
	add("Tiimi.app/Contents/MacOS/Tiimi", "#!/bin/sh\nexit 0\n", 0o755)
	add("Tiimi.app/Contents/MacOS/tk-service", "#!/bin/sh\nexit 0\n", 0o755)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type feed struct {
	manifest []byte
	archive  []byte
	hits     atomic.Int32
}

func (f *feed) serve(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		switch r.URL.Path {
		case "/stable.json":
			w.Write(f.manifest)
		case "/Tiimi.zip":
			w.Write(f.archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// publish signs archive with priv as version on channel, then lets mutate change what is served.
func (f *feed) publish(t *testing.T, priv ed25519.PrivateKey, version, channel string, archive []byte, mutate func(*update.Manifest)) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Tiimi.zip")
	if err := os.WriteFile(p, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := update.Sign(update.Release{Version: version, Channel: channel, Notes: "What changed", Archive: p}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(&m)
	}
	f.manifest, _ = json.Marshal(m)
	f.archive = archive
}

func keys(t *testing.T) (string, ed25519.PrivateKey) {
	pub, privText, err := update.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := update.ParsePrivateKey(privText)
	return pub, priv
}

func setup(t *testing.T, mutate func(*update.Build)) (*Controller, *feed, ed25519.PrivateKey, *host) {
	t.Helper()
	// The stand-in apps are unsigned; signatures of real builds are checked in internal/update and by scripts/update-smoke.py.
	real := update.VerifySignature
	update.VerifySignature = func(string, string) error { return nil }
	t.Cleanup(func() { update.VerifySignature = real })
	pub, priv := keys(t)
	f := &feed{}
	s := f.serve(t)
	b := update.Build{Version: "1.0.0", Channel: "stable", Feed: s.URL + "/stable.json", PublicKey: pub, BundleID: "dev.tiimi.app"}
	if mutate != nil {
		mutate(&b)
	}
	h := &host{}
	c := New(b, updater.New(h), filepath.Join(t.TempDir(), "update.json"), "")
	return c, f, priv, h
}

func TestAnUpdateIsOfferedDownloadedAndCheckedBeforeItCanBeInstalled(t *testing.T) {
	c, f, priv, _ := setup(t, nil)
	f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "1.1.0"), nil)
	st := c.Check(context.Background())
	if st.State != "available" || st.Offer == nil || st.Offer.Version != "1.1.0" || st.Offer.Notes != "What changed" || st.CheckedAt == "" {
		t.Fatalf("check: %+v", st)
	}
	if err := c.Restart(context.Background(), nil); err == nil {
		t.Fatal("nothing is downloaded yet, so restarting must refuse")
	}
	st = c.Install(context.Background())
	if st.State != "ready" || st.Error != "" {
		t.Fatalf("install: %+v", st)
	}
	if !strings.HasSuffix(c.verified, "Tiimi.app") {
		t.Fatalf("staged = %q", c.verified)
	}
	// A failure before the swap leaves the running app as it was.
	stop := errors.New("could not stop the workspace service")
	if err := c.Restart(context.Background(), func(context.Context) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("restart = %v", err)
	}
}

func TestNothingIsOfferedWhenTheFeedHasNothingNewerForThisChannel(t *testing.T) {
	c, f, priv, _ := setup(t, nil)
	f.publish(t, priv, "1.0.0", "stable", appZip(t, "dev.tiimi.app", "1.0.0"), nil)
	if st := c.Check(context.Background()); st.State != "up-to-date" || st.Offer != nil {
		t.Fatalf("same version: %+v", st)
	}
	f.publish(t, priv, "0.9.0", "stable", appZip(t, "dev.tiimi.app", "0.9.0"), nil)
	if st := c.Check(context.Background()); st.State != "up-to-date" {
		t.Fatalf("older version must never be offered: %+v", st)
	}
	f.publish(t, priv, "2.0.0", "preview", appZip(t, "dev.tiimi.preview", "2.0.0"), nil)
	if st := c.Check(context.Background()); st.State != "up-to-date" {
		t.Fatalf("the preview channel's release must not reach stable: %+v", st)
	}
}

func TestADownloadThatIsNotTheSignedOfferedReleaseIsNeverInstalled(t *testing.T) {
	_, other := keys(t)
	cases := map[string]func(t *testing.T, f *feed, priv ed25519.PrivateKey){
		"tampered after signing": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "1.1.0"), nil)
			f.archive = appZip(t, "dev.tiimi.app", "1.1.0-evil")
		},
		"signed by another key": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, other, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "1.1.0"), nil)
		},
		"signature stripped": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "1.1.0"), func(m *update.Manifest) {
				m.Artifacts[0].Signature, m.Artifacts[0].SignatureAlgo = "", ""
			})
		},
		"signature over different bytes": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "1.1.0"), func(m *update.Manifest) {
				m.Artifacts[0].Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte("something else")))
			})
		},
		"the other channel's app, validly signed": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.preview", "1.1.0"), nil)
		},
		"an older app relabelled as newer": func(t *testing.T, f *feed, priv ed25519.PrivateKey) {
			f.publish(t, priv, "1.1.0", "stable", appZip(t, "dev.tiimi.app", "0.9.0"), nil)
		},
	}
	for name, serve := range cases {
		t.Run(name, func(t *testing.T) {
			c, f, priv, h := setup(t, nil)
			serve(t, f, priv)
			if st := c.Check(context.Background()); st.State != "available" {
				t.Fatalf("check: %+v", st)
			}
			st := c.Install(context.Background())
			if st.State != "available" || !strings.HasPrefix(st.Error, "The update was not installed: ") || c.verified != "" {
				t.Fatalf("install must refuse: %+v", st)
			}
			if err := c.Restart(context.Background(), func(context.Context) error { t.Fatal("must not get this far"); return nil }); err == nil {
				t.Fatal("restart must refuse")
			}
			if h.quits.Load() != 0 {
				t.Fatal("the app must not quit")
			}
		})
	}
}

func TestABuildThatCannotUpdateNeverContactsTheFeed(t *testing.T) {
	for name, mutate := range map[string]func(*update.Build){
		"local build": func(b *update.Build) { b.Version = "dev" },
		"no key":      func(b *update.Build) { b.PublicKey = "" },
	} {
		c, f, priv, _ := setup(t, mutate)
		f.publish(t, priv, "9.0.0", "stable", appZip(t, "dev.tiimi.app", "9.0.0"), nil)
		st := c.Check(context.Background())
		if st.State != "off" || st.Problem == "" || f.hits.Load() != 0 {
			t.Fatalf("%s: %+v, %d requests", name, st, f.hits.Load())
		}
		if c.Due(time.Now()) {
			t.Fatalf("%s: no automatic check either", name)
		}
	}
}

func TestTheDailyCheckIsRememberedAndCanBeTurnedOff(t *testing.T) {
	c, f, priv, _ := setup(t, nil)
	f.publish(t, priv, "1.0.0", "stable", appZip(t, "dev.tiimi.app", "1.0.0"), nil)
	now := time.Now()
	if !c.Due(now) {
		t.Fatal("never checked: due")
	}
	c.Check(context.Background())
	if c.Due(now) || !c.Due(now.Add(CheckEvery+time.Minute)) {
		t.Fatal("due again a day after the last check, not before")
	}
	c.SetAuto(false)
	if c.Due(now.Add(48 * time.Hour)) {
		t.Fatal("off means no automatic check")
	}
	again := New(c.build, updater.New(&host{}), c.path, "")
	if st := again.Status(); st.AutoCheck || st.CheckedAt == "" {
		t.Fatalf("the choice and the last check survive a restart: %+v", st)
	}
}

func TestAFeedThatCannotBeReachedIsAnErrorNotAnOffer(t *testing.T) {
	c, _, _, _ := setup(t, func(b *update.Build) { b.Feed = "http://127.0.0.1:1/stable.json" })
	st := c.Check(context.Background())
	if st.State != "error" || !strings.HasPrefix(st.Error, "Could not check for updates: ") || strings.Contains(st.Error, "endpoint: ") {
		t.Fatalf("%+v", st)
	}
}

func TestLocationProblem(t *testing.T) {
	if LocationProblem("/private/var/folders/x/AppTranslocation/ABC/d/Tiimi.app") == "" || LocationProblem("/Volumes/Tiimi/Tiimi.app") == "" {
		t.Fatal("a translocated or disk-image app cannot update itself")
	}
	ok := filepath.Join(t.TempDir(), "Tiimi.app")
	if p := LocationProblem(ok); p != "" {
		t.Fatalf("a writable folder is fine: %s", p)
	}
	locked := t.TempDir()
	os.Chmod(locked, 0o555)
	defer os.Chmod(locked, 0o755)
	if LocationProblem(filepath.Join(locked, "Tiimi.app")) == "" {
		t.Fatal("a folder the person cannot write is a problem")
	}
	if LocationProblem("") != "" {
		t.Fatal("unknown location: no claim")
	}
}
