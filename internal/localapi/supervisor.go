package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Launcher builds the command that runs `serve` for a workspace directory. The caller owns
// logging and the helper's path; localapi only starts it and waits for the handshake.
type Launcher func(dir string) (*exec.Cmd, error)

// Supervisor is a Client that can bring the service back. If a call fails at the transport
// level it starts the service (single-flight), then retries the call once. That retry is
// safe: every mutation carries an operation ID, so a call that actually committed before the
// connection broke returns its original result instead of applying twice.
//
// service.* methods are never retried or used to start the service: asking for status must
// not resurrect a service, and a shutdown must not be repeated against its replacement.
type Supervisor struct {
	*Client
	Dir     string
	Launch  Launcher
	Timeout time.Duration // how long to wait for a started service to answer; default 5s
	// Want is the service version this app ships. A running service of any other version (left behind by the app
	// before an update, or by another install) is stopped and replaced by this app's own, so after an update the
	// window and its services are the same release. "" or "dev" keeps whatever is running.
	Want string

	mu sync.Mutex
}

func NewSupervisor(dir string, launch Launcher) *Supervisor {
	return &Supervisor{Client: NewClient(dir), Dir: dir, Launch: launch}
}

func isControl(method string) bool { return strings.HasPrefix(method, "service.") }

// Ensure returns a handshake from a running service, starting one if none answers.
func (s *Supervisor) Ensure(ctx context.Context) (Hello, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hello := func() (Hello, error) {
		raw, err := s.Client.Call(ctx, Request{Protocol: domain.Protocol, Method: "hello"})
		var h Hello
		if err == nil {
			err = json.Unmarshal(raw, &h)
		}
		return h, err
	}
	h, err := hello()
	if err == nil {
		if !s.stale(h) {
			return h, nil
		}
		if err = s.retire(ctx, h); err != nil {
			return h, err
		}
		h, err = hello()
	}
	if err == nil {
		return h, nil // something else started a service meanwhile
	}
	if !errors.Is(err, ErrUnavailable) {
		return h, err // a structured refusal (for example a protocol mismatch) is not an outage
	}
	if s.Launch == nil {
		return h, err
	}
	cmd, err := s.Launch(s.Dir)
	if err != nil {
		return h, fmt.Errorf("could not start the local service: %w", err)
	}
	if err = cmd.Start(); err != nil {
		return h, fmt.Errorf("could not start the local service: %w", err)
	}
	go cmd.Wait() // reaped when it exits; the service outlives this process by design
	limit := s.Timeout
	if limit == 0 {
		limit = 5 * time.Second
	}
	deadline := time.Now().Add(limit)
	for {
		if h, err = hello(); err == nil || !errors.Is(err, ErrUnavailable) {
			return h, err
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return h, fmt.Errorf("the local service did not start: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stale says whether a running service is a different release from this app.
func (s *Supervisor) stale(h Hello) bool {
	return s.Want != "" && s.Want != "dev" && s.Launch != nil && h.ServiceVersion != s.Want
}

// retire stops a service of another version and waits for it to go. Stopping drains calls in flight for up to 10s.
func (s *Supervisor) retire(ctx context.Context, h Hello) error {
	if _, err := s.Client.Call(ctx, Request{Protocol: domain.Protocol, WorkspaceID: h.WorkspaceID, Method: "service.shutdown", Input: json.RawMessage("{}")}); err != nil && !errors.Is(err, ErrUnavailable) {
		return fmt.Errorf("a Tiimi service of version %s is running for this workspace and could not be stopped for this version (%s): %w", h.ServiceVersion, s.Want, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := s.Client.Call(ctx, Request{Protocol: domain.Protocol, Method: "hello"})
		if errors.Is(err, ErrUnavailable) {
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("the Tiimi service of version %s for this workspace did not stop", h.ServiceVersion)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Call performs a request, recovering once from an unavailable service.
func (s *Supervisor) Call(ctx context.Context, r Request) (json.RawMessage, error) {
	raw, err := s.Client.Call(ctx, r)
	if err == nil || !errors.Is(err, ErrUnavailable) || isControl(r.Method) || s.Launch == nil {
		return raw, err
	}
	if _, e := s.Ensure(ctx); e != nil {
		return nil, e
	}
	return s.Client.Call(ctx, r)
}
