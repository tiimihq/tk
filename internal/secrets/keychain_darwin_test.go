package secrets

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stand-in for `security` that keeps items as files and records every argument list it was given, so a
// test can prove the secret never appears in one. It behaves like the real tool where it matters:
// `-i` reads commands from standard input and exits 0 even when a command failed; a missing item exits 44.
func fakeSecurity(t *testing.T) (tool, argLog, dir string) {
	t.Helper()
	dir = t.TempDir()
	argLog = filepath.Join(dir, "args.log")
	tool = filepath.Join(dir, "security")
	body := `#!/bin/sh
D="` + dir + `"
echo "$@" >> "$D/args.log"
case "$1" in
-i)
  while read -r cmd _u _s svc _a acct _x hex; do
    if [ "$cmd" = add-generic-password ] && [ -z "$FAKE_FAIL_ADD" ]; then
      printf '%s' "$hex" > "$D/item-$svc-$(echo "$acct" | tr / _)"
    fi
  done
  exit 0;;
find-generic-password)
  svc=""; acct=""; want=""
  shift
  while [ $# -gt 0 ]; do
    case "$1" in -s) svc="$2"; shift;; -a) acct="$2"; shift;; -w) want=1;; esac
    shift
  done
  f="$D/item-$svc-$(echo "$acct" | tr / _)"
  [ -f "$f" ] || { echo "The specified item could not be found in the keychain." >&2; exit 44; }
  if [ -n "$want" ]; then
    # hex -> text
    xxd -r -p "$f"; echo
  fi
  exit 0;;
delete-generic-password)
  shift
  while [ $# -gt 0 ]; do case "$1" in -s) svc="$2"; shift;; -a) acct="$2"; shift;; esac; shift; done
  f="$D/item-$svc-$(echo "$acct" | tr / _)"
  [ -f "$f" ] || exit 44
  rm "$f"; exit 0;;
esac
exit 1
`
	if err := os.WriteFile(tool, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return tool, argLog, dir
}

func fakeKeychain(t *testing.T) (*Keychain, string, string) {
	tool, argLog, dir := fakeSecurity(t)
	return &Keychain{Service: "TiimiTest", Tool: tool, Timeout: 10 * time.Second}, argLog, dir
}

func TestKeychainRoundTripNeverPutsSecretInArguments(t *testing.T) {
	k, argLog, _ := fakeKeychain(t)
	secret := "ghp_Round-Trip.secret/value+123"
	if err := k.Put("tiimi/ws/cred1", secret); err != nil {
		t.Fatal(err)
	}
	if ok, err := k.Exists("tiimi/ws/cred1"); err != nil || !ok {
		t.Fatalf("exists: %v %v", ok, err)
	}
	got, err := k.Get("tiimi/ws/cred1")
	if err != nil || got != secret {
		t.Fatalf("get: %q %v", got, err)
	}
	args, _ := os.ReadFile(argLog)
	hexForm := fmt.Sprintf("%x", secret)
	if strings.Contains(string(args), secret) || strings.Contains(string(args), hexForm) {
		t.Fatalf("the secret reached a command line:\n%s", args)
	}
	if err := k.Delete("tiimi/ws/cred1"); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete("tiimi/ws/cred1"); err != nil {
		t.Fatalf("deleting what is gone must not fail: %v", err)
	}
	if _, err := k.Get("tiimi/ws/cred1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if ok, _ := k.Exists("tiimi/ws/cred1"); ok {
		t.Fatal("still exists")
	}
}

func TestKeychainReplace(t *testing.T) {
	k, _, _ := fakeKeychain(t)
	if err := k.Put("a/b", "first-value"); err != nil {
		t.Fatal(err)
	}
	if err := k.Put("a/b", "second-value"); err != nil {
		t.Fatal(err)
	}
	if v, _ := k.Get("a/b"); v != "second-value" {
		t.Fatalf("got %q", v)
	}
}

func TestKeychainPutDetectsAWriteThatSilentlyFailed(t *testing.T) {
	k, _, _ := fakeKeychain(t)
	t.Setenv("FAKE_FAIL_ADD", "1")
	if err := k.Put("a/b", "some-secret"); err == nil {
		t.Fatal("a write that did not happen was reported as stored")
	}
}

func TestKeychainRefusesBadInputBeforeRunningAnything(t *testing.T) {
	k, argLog, _ := fakeKeychain(t)
	for _, ref := range []string{"a b", "a;rm", "a\nb", ""} {
		if k.Put(ref, "valid-secret") == nil {
			t.Errorf("ref %q accepted", ref)
		}
	}
	if k.Put("ok", "bad\nsecret") == nil {
		t.Error("bad secret accepted")
	}
	if _, err := os.Stat(argLog); err == nil {
		t.Error("the tool was run for input that should have been refused")
	}
}

func TestKeychainMissingToolAndTimeoutAreUnavailable(t *testing.T) {
	k := &Keychain{Service: "x", Tool: "/nonexistent/security", Timeout: time.Second}
	if _, err := k.Exists("a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing tool: %v", err)
	}
	tool, _, dir := fakeSecurity(t)
	slow := filepath.Join(dir, "slow")
	os.WriteFile(slow, []byte("#!/bin/sh\nsleep 5\n"), 0o755)
	_ = tool
	k = &Keychain{Service: "x", Tool: slow, Timeout: 200 * time.Millisecond}
	start := time.Now()
	if _, err := k.Exists("a"); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("timeout: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("did not give up")
	}
}

// Against the real login keychain, only when asked for: it writes and then deletes one item under a
// service name no other code uses.
func TestRealKeychain(t *testing.T) {
	if os.Getenv("TIIMI_REAL_KEYCHAIN") != "1" {
		t.Skip("set TIIMI_REAL_KEYCHAIN=1 to run against the real keychain")
	}
	k := NewKeychain()
	k.Service = fmt.Sprintf("TiimiTest-%d", rand.Int63())
	ref := "tiimi/test/real"
	defer k.Delete(ref)
	secret := "real-keychain-Secret_123/+="
	if err := k.Put(ref, secret); err != nil {
		t.Fatal(err)
	}
	if v, err := k.Get(ref); err != nil || v != secret {
		t.Fatalf("%q %v", v, err)
	}
	if err := k.Put(ref, secret+"x"); err != nil {
		t.Fatal(err)
	}
	if v, _ := k.Get(ref); v != secret+"x" {
		t.Fatal("replace failed")
	}
	if ok, err := k.Exists(ref); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := k.Delete(ref); err != nil {
		t.Fatal(err)
	}
	if ok, _ := k.Exists(ref); ok {
		t.Fatal("not deleted")
	}
}
