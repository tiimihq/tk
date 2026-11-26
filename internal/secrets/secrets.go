// Package secrets keeps credentials for outside services (a T3 sign-in, a GitHub or Linear token) in the
// operating system's credential store, never in Tiimi's database, logs, exports or backups.
//
// Rules this package upholds:
//   - There is no plaintext fallback. If the platform has no supported store, every operation fails
//     with ErrUnavailable and the caller says so; a secret is never written to a file instead.
//   - A secret never travels on a command line. The macOS store passes it through the standard input of
//     `security -i`, as hex.
//   - Errors never contain the secret. Anything a tool prints is scrubbed of it before it is returned.
//   - Existence can be checked without reading the secret (no prompt, no exposure).
package secrets

import (
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	// ErrNotFound means nothing is stored under that reference.
	ErrNotFound = errors.New("no secret stored under that reference")
	// ErrUnavailable means this platform has no supported credential store, or it cannot be used now
	// (for example the keychain is locked and cannot be unlocked without a person).
	ErrUnavailable = errors.New("the credential store is not available")
)

// MaxSecretBytes bounds a stored secret. Real tokens are far shorter.
const MaxSecretBytes = 4096

// Store is a credential store. A reference is an opaque, unique name chosen by Tiimi.
type Store interface {
	// Put stores or replaces the secret. After a nil return the secret has been read back and matches.
	Put(ref, secret string) error
	// Get returns the secret.
	Get(ref string) (string, error)
	// Exists reports whether a secret is stored, without reading it.
	Exists(ref string) (bool, error)
	// Delete removes the secret. Deleting what is not there is not an error.
	Delete(ref string) error
	// Name says which store this is, for display ("macOS Keychain").
	Name() string
}

// Validate checks a secret before it is stored: non-empty, bounded, printable text with no spaces at
// the ends, so it round-trips through the store unchanged and cannot smuggle control characters.
func Validate(secret string) error {
	switch {
	case secret == "":
		return errors.New("the secret is empty")
	case len(secret) > MaxSecretBytes:
		return errors.New("the secret is longer than 4096 bytes")
	case !utf8.ValidString(secret):
		return errors.New("the secret is not valid text")
	case secret != strings.TrimSpace(secret):
		return errors.New("the secret starts or ends with a space or line break")
	}
	for _, r := range secret {
		if r < 0x20 || r == 0x7f {
			return errors.New("the secret contains a control character")
		}
	}
	return nil
}

// ValidateRef checks a reference: short, plain, and safe to put in a command.
func ValidateRef(ref string) error {
	if ref == "" || len(ref) > 200 {
		return errors.New("a secret reference is 1-200 characters")
	}
	for _, r := range ref {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '/'
		if !ok {
			return errors.New("a secret reference uses letters, digits and - _ . / only")
		}
	}
	return nil
}

// Scrub removes every occurrence of each secret from text, in plain and hex form. Use it on anything
// that came from outside and could echo a secret back (a tool's error output, a server's reply).
func Scrub(text string, secret ...string) string {
	for _, s := range secret {
		if len(s) < 4 {
			continue // too short to tell from ordinary text; real secrets are longer
		}
		text = strings.ReplaceAll(text, s, "[secret]")
		text = strings.ReplaceAll(text, hex.EncodeToString([]byte(s)), "[secret]")
	}
	return text
}

// Memory is an in-process store for tests and for hosts that deliberately keep secrets in memory only.
type Memory struct {
	mu   sync.Mutex
	m    map[string]string
	Fail error // when set, every operation returns it (to test a locked or broken store)
}

func NewMemory() *Memory { return &Memory{m: map[string]string{}} }

func (s *Memory) Name() string { return "memory" }
func (s *Memory) Put(ref, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Fail != nil {
		return s.Fail
	}
	if err := ValidateRef(ref); err != nil {
		return err
	}
	if err := Validate(secret); err != nil {
		return err
	}
	s.m[ref] = secret
	return nil
}
func (s *Memory) Get(ref string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Fail != nil {
		return "", s.Fail
	}
	v, ok := s.m[ref]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}
func (s *Memory) Exists(ref string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Fail != nil {
		return false, s.Fail
	}
	_, ok := s.m[ref]
	return ok, nil
}
func (s *Memory) Delete(ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Fail != nil {
		return s.Fail
	}
	delete(s.m, ref)
	return nil
}

// Refs lists what is stored (for tests that check nothing was left behind).
func (s *Memory) Refs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for k := range s.m {
		out = append(out, k)
	}
	return out
}

type unsupported struct{ why string }

// Unsupported is the store on a platform with no supported credential store: every operation fails.
func Unsupported(why string) Store { return unsupported{why} }

func (u unsupported) Name() string                { return "none" }
func (u unsupported) Put(string, string) error    { return u.err() }
func (u unsupported) Get(string) (string, error)  { return "", u.err() }
func (u unsupported) Exists(string) (bool, error) { return false, u.err() }
func (u unsupported) Delete(string) error         { return u.err() }
func (u unsupported) err() error                  { return errors.Join(ErrUnavailable, errors.New(u.why)) }
