package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func key(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParsePrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return pub, k
}

func TestABuildSaysWhyItCannotUpdate(t *testing.T) {
	pub, _ := key(t)
	ok := Build{Version: "1.2.3", Channel: "stable", Feed: "https://updates.example/stable.json", PublicKey: pub, BundleID: "dev.tiimi.app"}
	if p := ok.Problem(); p != "" {
		t.Fatalf("a complete release build should update: %s", p)
	}
	local := ok
	local.Feed = "http://127.0.0.1:8080/m.json"
	if p := local.Problem(); p != "" {
		t.Fatalf("a loopback feed is allowed for tests: %s", p)
	}
	for name, mutate := range map[string]func(*Build){
		"dev":       func(b *Build) { b.Version = "dev" },
		"no feed":   func(b *Build) { b.Feed = "" },
		"plain web": func(b *Build) { b.Feed = "http://updates.example/stable.json" },
		"channel":   func(b *Build) { b.Channel = "nightly" },
		"bundle":    func(b *Build) { b.BundleID = "" },
		"no key":    func(b *Build) { b.PublicKey = "" },
		"short key": func(b *Build) { b.PublicKey = base64.StdEncoding.EncodeToString(make([]byte, 31)) },
	} {
		b := ok
		mutate(&b)
		if b.Problem() == "" {
			t.Errorf("%s: a build that cannot update safely must say so", name)
		}
	}
}

func TestSignProducesAManifestTheKeyVerifies(t *testing.T) {
	pub, priv := key(t)
	dir := t.TempDir()
	archive := filepath.Join(dir, "Tiimi-1.2.3.zip")
	if err := os.WriteFile(archive, []byte("archive bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Sign(Release{Version: "1.2.3", Channel: "stable", Notes: "Fixes", Archive: archive, Published: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}, priv)
	if err != nil {
		t.Fatal(err)
	}
	a := m.Artifacts[0]
	digest := sha256.Sum256([]byte("archive bytes"))
	if a.Digest != base64.StdEncoding.EncodeToString(digest[:]) || a.Size != 13 || a.URL != "Tiimi-1.2.3.zip" || a.Platform != "darwin" || a.SignatureAlgo != "ed25519" {
		t.Fatalf("artifact = %+v", a)
	}
	sig, _ := base64.StdEncoding.DecodeString(a.Signature)
	pk, _ := Build{PublicKey: pub}.Key()
	if !ed25519.Verify(pk, digest[:], sig) {
		t.Fatal("the signature does not verify under the public key")
	}
	if m.SchemaVersion != 1 || m.PublishedAt != "2027-01-02T03:04:05Z" || m.Channel != "stable" {
		t.Fatalf("manifest = %+v", m)
	}
	out := filepath.Join(dir, "stable.json")
	if err := m.Write(out); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Release{
		"v prefix": {Version: "v1.2.3", Channel: "stable", Archive: archive},
		"dev":      {Version: "dev", Channel: "stable", Archive: archive},
		"channel":  {Version: "1.2.3", Channel: "beta", Archive: archive},
		"not zip":  {Version: "1.2.3", Channel: "stable", Archive: out},
		"missing":  {Version: "1.2.3", Channel: "stable", Archive: filepath.Join(dir, "gone.zip")},
	} {
		if _, err := Sign(r, priv); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

func TestParsePrivateKeyTakesASeedOrAFullKey(t *testing.T) {
	_, priv := key(t)
	seed, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(priv.Seed()))
	if err != nil || !seed.Equal(priv) {
		t.Fatalf("seed: %v", err)
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString(make([]byte, 10))} {
		if _, err := ParsePrivateKey(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

const plistFmt = `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
	`<key>CFBundleURLTypes</key><array><dict><key>CFBundleIdentifier</key><string>nested.should.not.count</string></dict></array>` +
	`<key>CFBundleIdentifier</key><string>%s</string><key>CFBundleExecutable</key><string>Tiimi</string><key>NSHighResolutionCapable</key><true/>` +
	`<key>CFBundleShortVersionString</key><string>%s</string></dict></plist>`

// app writes a minimal Tiimi app bundle.
func app(t *testing.T, dir, id, version string) string {
	t.Helper()
	a := filepath.Join(dir, "Tiimi.app")
	if err := os.MkdirAll(filepath.Join(a, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(a, p), []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("Contents/Info.plist", sprintf(plistFmt, id, version), 0o644)
	write("Contents/MacOS/Tiimi", "#!/bin/sh\n", 0o755)
	write("Contents/MacOS/tk-service", "#!/bin/sh\n", 0o755)
	return a
}

func sprintf(f string, a ...string) string {
	for _, s := range a {
		f = strings.Replace(f, "%s", s, 1)
	}
	return f
}

func TestCheckBundleAcceptsOnlyTheOfferedReleaseOfThisApp(t *testing.T) {
	codesign = func(context.Context, ...string) ([]byte, error) { return nil, nil } // these stand-in apps are unsigned
	defer func() { codesign = realCodesign }()
	want := Want{BundleID: "dev.tiimi.app", Version: "1.2.3"}
	good := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
	if err := CheckBundle(good, want); err != nil {
		t.Fatalf("the offered release should pass: %v", err)
	}
	cases := map[string]func(t *testing.T) string{
		"other channel": func(t *testing.T) string { return app(t, t.TempDir(), "dev.tiimi.preview", "1.2.3") },
		"older build":   func(t *testing.T) string { return app(t, t.TempDir(), "dev.tiimi.app", "1.2.2") },
		"no service": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			os.Remove(filepath.Join(a, "Contents/MacOS/tk-service"))
			return a
		},
		"not executable": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			os.Chmod(filepath.Join(a, "Contents/MacOS/Tiimi"), 0o644)
			return a
		},
		"symlinked executable": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			p := filepath.Join(a, "Contents/MacOS/tk-service")
			os.Remove(p)
			os.Symlink("/bin/sh", p)
			return a
		},
		"binary plist": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			os.WriteFile(filepath.Join(a, "Contents/Info.plist"), []byte("bplist00..."), 0o644)
			return a
		},
		"other executable": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			raw, _ := os.ReadFile(filepath.Join(a, "Contents/Info.plist"))
			os.WriteFile(filepath.Join(a, "Contents/Info.plist"), []byte(strings.Replace(string(raw), "<string>Tiimi</string>", "<string>Other</string>", 1)), 0o644)
			return a
		},
		"stray metadata file": func(t *testing.T) string {
			a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
			os.WriteFile(filepath.Join(a, "Contents/MacOS/._Tiimi"), []byte("x"), 0o644)
			return a
		},
		"not an app": func(t *testing.T) string {
			p := filepath.Join(t.TempDir(), "Tiimi")
			os.WriteFile(p, []byte("x"), 0o755)
			return p
		},
	}
	for name, build := range cases {
		if err := CheckBundle(build(t), want); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
	if err := CheckBundle(good, Want{}); err == nil {
		t.Error("a check with nothing to compare against must refuse")
	}
}

func TestCheckBundleRequiresTheDeveloperTeamWhenOneIsSet(t *testing.T) {
	a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3")
	var got []string
	codesign = func(_ context.Context, args ...string) ([]byte, error) {
		got = args
		return []byte("test-requirement: code failed to satisfy specified code requirement(s)\nmore"), errors.New("exit 3")
	}
	defer func() { codesign = realCodesign }()
	err := CheckBundle(a, Want{BundleID: "dev.tiimi.app", Version: "1.2.3", TeamID: "ABCDE12345"})
	if err == nil || !strings.Contains(err.Error(), "failed to satisfy") || strings.Contains(err.Error(), "more") {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(got, " ") != `--verify --deep --strict -R =anchor apple generic and certificate leaf[subject.OU] = "ABCDE12345" `+a {
		t.Fatalf("codesign args = %q", got)
	}
	codesign = func(context.Context, ...string) ([]byte, error) { return nil, nil }
	if err := CheckBundle(a, Want{BundleID: "dev.tiimi.app", Version: "1.2.3", TeamID: "ABCDE12345"}); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnsignedOrBrokenAppIsRefusedEvenWithoutATeam(t *testing.T) {
	a := app(t, t.TempDir(), "dev.tiimi.app", "1.2.3") // really unsigned: the real codesign runs
	err := CheckBundle(a, Want{BundleID: "dev.tiimi.app", Version: "1.2.3"})
	if err == nil || !strings.HasPrefix(err.Error(), "The downloaded app's signature is not valid: ") {
		t.Fatalf("err = %v", err)
	}
	var got []string
	codesign = func(_ context.Context, args ...string) ([]byte, error) { got = args; return nil, nil }
	defer func() { codesign = realCodesign }()
	if err := CheckBundle(a, Want{BundleID: "dev.tiimi.app", Version: "1.2.3"}); err != nil || strings.Join(got, " ") != "--verify --deep --strict "+a {
		t.Fatalf("%v %q", err, got)
	}
}

var realCodesign = codesign
