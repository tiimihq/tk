// Package update is how Tiimi updates itself (B050): what a release build stamps in, the signed manifest a release
// publishes, the checks a downloaded app must pass before it may replace the running one, and the state the Settings
// screen shows.
//
// The download, signature check, swap and relaunch are the Wails updater's (pkg/updater). This package adds what that
// updater cannot know: which channel and which signer a build belongs to, and that the app inside a validly signed
// archive really is the version and channel the manifest named.
package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
)

// Build is what a release stamps into the app with -ldflags. A local build has none of it and does not update itself.
type Build struct {
	Version   string // "0.2.0", or "dev" for a local build
	Channel   string // "stable" or "preview"; each has its own feed and bundle identifier, so neither installs the other
	Feed      string // the update manifest's address; empty means this build does not update itself
	PublicKey string // the release signing key (Ed25519, base64); the only key an update is accepted under
	TeamID    string // the Apple Developer team that signs releases; empty for ad-hoc signed builds
	BundleID  string // this app's bundle identifier; an update must carry the same one
}

// Channels a release can belong to.
var Channels = []string{"stable", "preview"}

// Problem says why this build cannot update itself, or "" when it can.
func (b Build) Problem() string {
	switch {
	case b.Version == "" || b.Version == "dev":
		return "This is a local build. It does not update itself; release builds do."
	case b.Feed == "":
		return "This build was made without an update address, so it does not update itself."
	case !strings.HasPrefix(b.Feed, "https://") && !strings.HasPrefix(b.Feed, "http://127.0.0.1:") && !strings.HasPrefix(b.Feed, "http://localhost:"):
		return "This build's update address is not https, so it is not used."
	case !validChannel(b.Channel):
		return "This build names an unknown release channel, so it does not update itself."
	case b.BundleID == "":
		return "This build has no bundle identifier, so an update could not be matched to it."
	}
	if _, err := b.Key(); err != nil {
		return "This build's update signing key is not valid, so it does not update itself."
	}
	return ""
}

// Key decodes the pinned release key.
func (b Build) Key() (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b.PublicKey))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("update: the public key must be 32 bytes of base64")
	}
	return ed25519.PublicKey(raw), nil
}

func validChannel(c string) bool {
	for _, x := range Channels {
		if c == x {
			return true
		}
	}
	return false
}
