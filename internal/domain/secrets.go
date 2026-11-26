package domain

import (
	"strings"

	"github.com/tiimihq/tk/internal/secrets"
)

// Service credentials (B024). The secret value lives in the OS credential store; nothing in this file's
// output types can carry it.

// SecretServices are the services a credential can be filed under. This is a label for the person: it
// does NOT mean Tiimi has a working connector for the service.
var SecretServices = map[string]string{"github": "GitHub", "linear": "Linear", "t3-code": "T3 Code", "other": "Other"}

type ServiceSecret struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	Label   string `json:"label"`
	// DeclaredScopes is what the person says the credential allows. Tiimi has not verified it.
	DeclaredScopes []string `json:"declaredScopes"`
	// Store names where the secret is kept ("macOS Keychain").
	Store string `json:"store"`
	// Status is "stored" (found in the store), "missing" (the record exists but the store has nothing:
	// reconnect), or "unavailable" (the store could not be asked). It says the secret is there, not that
	// the service still accepts it.
	Status     string  `json:"status"`
	Detail     string  `json:"detail"`
	CreatedAt  string  `json:"createdAt"`
	ReplacedAt *string `json:"replacedAt"`
	CreatedBy  string  `json:"createdBy"`
}

type AddSecret struct {
	OperationID    string   `json:"operationId"`
	Service        string   `json:"service"`
	Label          string   `json:"label"`
	DeclaredScopes []string `json:"declaredScopes,omitempty"`
	// Secret is the value. It is sent once, stored in the credential store, and never echoed, logged,
	// recorded in history or kept in the idempotency receipt (it is excluded from the request digest).
	Secret string `json:"secret"`
}

type ReplaceSecret struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Secret      string `json:"secret"`
}

type SecretRef struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
}

type SecretEvent struct {
	ID       int64  `json:"id,string"`
	SecretID string `json:"secretId"`
	At       string `json:"at"`
	ActorID  string `json:"actorId"`
	Kind     string `json:"kind"`
	Detail   any    `json:"detail"`
}

// ValidateAddSecret checks everything about an add except the store itself. Error messages never
// contain the secret.
func ValidateAddSecret(in AddSecret) (label string, scopes []string, err error) {
	if _, ok := SecretServices[in.Service]; !ok {
		return "", nil, Fail("validation_failed", "service must be github, linear, t3-code or other", "service")
	}
	label = strings.TrimSpace(in.Label)
	if label == "" || len(label) > 80 || hasControl(label) {
		return "", nil, Fail("validation_failed", "label is required, at most 80 characters", "label")
	}
	if len(in.DeclaredScopes) > 20 {
		return "", nil, Fail("validation_failed", "at most 20 declared scopes", "declaredScopes")
	}
	scopes = []string{}
	seen := map[string]bool{}
	for _, s := range in.DeclaredScopes {
		s = strings.TrimSpace(s)
		if s == "" || len(s) > 80 || hasControl(s) {
			return "", nil, Fail("validation_failed", "each scope is 1-80 characters", "declaredScopes")
		}
		if !seen[s] {
			seen[s] = true
			scopes = append(scopes, s)
		}
	}
	if e := secrets.Validate(in.Secret); e != nil {
		return "", nil, Fail("validation_failed", e.Error(), "secret")
	}
	return label, scopes, nil
}
