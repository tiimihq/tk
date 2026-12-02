package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Manifest is one channel's latest release in the Wails Update Manifest format (schema 1), which the updater's
// endpoint provider reads. Only the artifact's digest is signed; the version and channel are bound to the signed bytes
// by CheckBundle, which requires the app inside to carry exactly the version and bundle identifier named here.
type Manifest struct {
	SchemaVersion int        `json:"schemaVersion"`
	Version       string     `json:"version"`
	Channel       string     `json:"channel"`
	Name          string     `json:"name,omitempty"`
	Notes         string     `json:"notes,omitempty"`
	PublishedAt   string     `json:"publishedAt"`
	Artifacts     []Artifact `json:"artifacts"`
}

// Artifact is one downloadable app archive. An empty Arch matches every processor (a universal app).
type Artifact struct {
	URL           string `json:"url"`
	Filename      string `json:"filename"`
	Filetype      string `json:"filetype"`
	Size          int64  `json:"size"`
	Platform      string `json:"platform"`
	Arch          string `json:"arch,omitempty"`
	DigestAlgo    string `json:"digestAlgo"`
	Digest        string `json:"digest"`
	SignatureAlgo string `json:"signatureAlgo"`
	Signature     string `json:"signature"`
}

// Release describes what to publish.
type Release struct {
	Version, Channel, Name, Notes string
	Archive                       string // the .zip holding exactly one Tiimi .app
	URL                           string // where the archive will be served; relative to the manifest is fine
	Arch                          string // "" for universal
	Published                     time.Time
}

// NewKey makes a release signing key pair, both base64. The private half signs releases and never enters the repository
// or the app; the public half is stamped into every build.
func NewKey() (public, private string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(pub), base64.StdEncoding.EncodeToString(priv), nil
}

// ParsePrivateKey reads a base64 Ed25519 private key (64 bytes, or a 32-byte seed).
func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, errors.New("update: the signing key is not base64")
	}
	switch len(raw) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	}
	return nil, fmt.Errorf("update: the signing key has %d bytes, not 64", len(raw))
}

// Sign hashes the archive, signs the SHA-256 digest (the Wails "ed25519" scheme) and returns the manifest to publish.
func Sign(r Release, key ed25519.PrivateKey) (Manifest, error) {
	if !validChannel(r.Channel) {
		return Manifest{}, fmt.Errorf("update: unknown channel %q", r.Channel)
	}
	if r.Version == "" || r.Version == "dev" || strings.HasPrefix(r.Version, "v") {
		return Manifest{}, errors.New("update: the version must be a release number such as 1.2.3, without a v")
	}
	if !strings.HasSuffix(r.Archive, ".zip") {
		return Manifest{}, errors.New("update: the archive must be a .zip of the app")
	}
	f, err := os.Open(r.Archive)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return Manifest{}, err
	}
	digest := h.Sum(nil)
	url := r.URL
	if url == "" {
		url = filepath.Base(r.Archive)
	}
	published := r.Published
	if published.IsZero() {
		published = time.Now()
	}
	return Manifest{SchemaVersion: 1, Version: r.Version, Channel: r.Channel, Name: r.Name, Notes: r.Notes,
		PublishedAt: published.UTC().Format(time.RFC3339),
		Artifacts: []Artifact{{URL: url, Filename: filepath.Base(r.Archive), Filetype: "zip", Size: size, Platform: "darwin", Arch: r.Arch,
			DigestAlgo: "sha256", Digest: base64.StdEncoding.EncodeToString(digest),
			SignatureAlgo: "ed25519", Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest))}}}, nil
}

// Write saves a manifest as indented JSON.
func (m Manifest) Write(path string) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}
