package secrets

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Keychain is the macOS login keychain, reached through the system `security` tool (no cgo, no
// third-party library). Items are generic passwords: service "Tiimi", account = the reference.
//
// Writing goes through `security -i`, which reads commands from standard input, so the secret (sent
// as hex) is never in the process's argument list where another process could read it.
type Keychain struct {
	Service string
	Tool    string // the security tool; tests may point it elsewhere
	Timeout time.Duration
}

const exitNotFound = 44 // `security`: the specified item could not be found

func NewKeychain() *Keychain {
	return &Keychain{Service: "Tiimi", Tool: "/usr/bin/security", Timeout: 20 * time.Second}
}

// Default returns this platform's store.
func Default() Store { return NewKeychain() }

func (k *Keychain) Name() string { return "macOS Keychain" }

func (k *Keychain) run(stdin string, args ...string) (stdout string, code int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), k.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, k.Tool, args...)
	cmd.WaitDelay = time.Second // a child that outlives the tool must not hold us here
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", -1, errors.Join(ErrUnavailable, errors.New("the keychain did not answer in time (it may be locked and waiting for a person)"))
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		return strings.TrimRight(out.String(), "\n"), 0, nil
	case errors.As(err, &ee):
		return strings.TrimSpace(errb.String()), ee.ExitCode(), nil
	}
	return "", -1, errors.Join(ErrUnavailable, fmt.Errorf("cannot run the security tool: %w", err))
}

func (k *Keychain) Put(ref, secret string) error {
	if err := ValidateRef(ref); err != nil {
		return err
	}
	if err := Validate(secret); err != nil {
		return err
	}
	cmd := fmt.Sprintf("add-generic-password -U -s %s -a %s -X %s\n", k.Service, ref, hex.EncodeToString([]byte(secret)))
	if _, _, err := k.run(cmd, "-i"); err != nil {
		return err
	}
	// `security -i` can report success for a command that failed, so read it back and compare.
	got, err := k.Get(ref)
	if err != nil {
		return fmt.Errorf("the keychain did not keep the secret: %w", err)
	}
	if got != secret {
		return errors.New("the keychain did not keep the secret unchanged")
	}
	return nil
}

func (k *Keychain) Get(ref string) (string, error) {
	if err := ValidateRef(ref); err != nil {
		return "", err
	}
	out, code, err := k.run("", "find-generic-password", "-s", k.Service, "-a", ref, "-w")
	switch {
	case err != nil:
		return "", err
	case code == exitNotFound:
		return "", ErrNotFound
	case code != 0:
		return "", errors.Join(ErrUnavailable, fmt.Errorf("security exited %d: %s", code, trim(out)))
	}
	return out, nil
}

func (k *Keychain) Exists(ref string) (bool, error) {
	if err := ValidateRef(ref); err != nil {
		return false, err
	}
	out, code, err := k.run("", "find-generic-password", "-s", k.Service, "-a", ref)
	switch {
	case err != nil:
		return false, err
	case code == exitNotFound:
		return false, nil
	case code != 0:
		return false, errors.Join(ErrUnavailable, fmt.Errorf("security exited %d: %s", code, trim(out)))
	}
	return true, nil
}

func (k *Keychain) Delete(ref string) error {
	if err := ValidateRef(ref); err != nil {
		return err
	}
	out, code, err := k.run("", "delete-generic-password", "-s", k.Service, "-a", ref)
	switch {
	case err != nil:
		return err
	case code == 0 || code == exitNotFound:
		return nil
	}
	return errors.Join(ErrUnavailable, fmt.Errorf("security exited %d: %s", code, trim(out)))
}

func trim(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
