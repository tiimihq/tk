package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

// ServiceBackend is the local Tiimi service as one agent sees it, authenticated by that agent's credential.
type ServiceBackend struct {
	client      *localapi.Client
	credential  string
	workspaceID string
	actor       domain.Actor
	methods     []string
}

// ErrNeedsAgentCredential is returned when no agent credential is available. An MCP server never falls back
// to acting as the person who owns the workspace.
var ErrNeedsAgentCredential = errors.New("tk tiimi mcp acts as an agent and never as a person: set TIIMI_CREDENTIAL to an agent credential (a person issues one with teammates.issue_credential)")

// Connect authenticates with the service and learns which methods the credential may call.
func Connect(ctx context.Context, dir, credential string) (*ServiceBackend, error) {
	if credential == "" {
		return nil, ErrNeedsAgentCredential
	}
	b := &ServiceBackend{client: localapi.NewClient(dir), credential: credential}
	raw, err := b.client.Call(ctx, localapi.Request{Protocol: domain.Protocol, Method: "hello", Credential: credential})
	if err != nil {
		return nil, fmt.Errorf("cannot reach the Tiimi service in %s (is it running?): %w", dir, err)
	}
	var h localapi.Hello
	if err = json.Unmarshal(raw, &h); err != nil {
		return nil, err
	}
	if h.Actor.Kind != "agent" {
		return nil, fmt.Errorf("the credential authenticated as a %s, but an MCP server acts only as an agent", h.Actor.Kind)
	}
	b.workspaceID, b.actor, b.methods = h.WorkspaceID, h.Actor, h.Capabilities
	return b, nil
}

func (b *ServiceBackend) Call(ctx context.Context, method string, input json.RawMessage) (json.RawMessage, error) {
	return b.client.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: b.workspaceID, Method: method, Input: input, Credential: b.credential})
}

func (b *ServiceBackend) Methods() []string { return b.methods }

func (b *ServiceBackend) Identity() (string, string) { return "agent " + b.actor.ID, b.actor.Kind }
