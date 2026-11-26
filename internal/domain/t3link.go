package domain

import (
	"strings"
)

// The link to a T3 Code server (observation only; B024 credential use, groundwork for B048).
//
// Rules the types below carry:
//   - The sign-in itself is never part of any of these types. It lives in the operating system's credential
//     store, and a link holds only the id of that record.
//   - A link says what the last check found. "connected" is recorded only after the server answered as a
//     T3 Code MCP server, accepted the sign-in, and reported its capabilities. Nothing else is "connected".
//   - A link grants Tiimi no ability to start, message or stop anything in T3. Launching is a separate,
//     deliberately enabled feature that does not exist yet.

// T3ScopeRead is the only grant a link accepts today: it lets Tiimi read what the server says about itself.
const T3ScopeRead = "orchestration:read"

// T3ScopeOperate lets a sign-in start, message and stop work. A link records whether the sign-in has it;
// launching also needs a person to turn it on.
const T3ScopeOperate = "orchestration:operate"

// T3Grant reads a stated grant. ok is false for anything but "read" or "read operate" (in any order); an
// empty statement is read-only requested, unconfirmed (operate is false: it is never assumed).
func T3Grant(scope string) (read, operate, ok bool) {
	f := strings.Fields(scope)
	if len(f) == 0 {
		return false, false, true
	}
	for _, x := range f {
		switch x {
		case T3ScopeRead:
			read = true
		case T3ScopeOperate:
			operate = true
		default:
			return false, false, false
		}
	}
	return read, operate, read // operate alone is refused: a sign-in that cannot read cannot be checked
}

// T3 link states.
const (
	T3Connected         = "connected"
	T3SignInEnded       = "sign_in_ended"
	T3CredentialMissing = "credential_missing"
	T3Unreachable       = "unreachable"
	T3NotT3             = "not_t3"
)

// T3ExpiryWarningMS is how long before a sign-in ends the screen starts saying so (three days).
const T3ExpiryWarningMS = 3 * 24 * 60 * 60 * 1000

// T3LaunchFacts say what the connected server's interface offers for launching work. They describe the
// server; they do not mean Tiimi can launch anything.
type T3LaunchFacts struct {
	// Offered: thread launch, wait and interrupt are all listed.
	Offered bool `json:"offered"`
	// RetryKey: launch and interrupt both accept a client request id, which makes a retry safe.
	RetryKey bool `json:"retryKey"`
}

type T3Link struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	// SecretID names the credential record holding the sign-in; the sign-in itself is not here.
	SecretID string `json:"secretId"`
	// GrantedScope is what the sign-in response stated; empty when it did not say.
	GrantedScope string `json:"grantedScope"`
	Status       string `json:"status"`
	// Detail says what to do about a state that is not "connected".
	Detail   string `json:"detail"`
	SignedIn string `json:"signedInAt"`
	// ExpiresAt is when the server said the sign-in stops working; nil when it did not say.
	ExpiresAt *string `json:"expiresAt"`
	// ExpiresSoon is true within three days of ExpiresAt. It is computed when read, not stored.
	ExpiresSoon bool `json:"expiresSoon"`
	// GrantsOperate is true when the sign-in's stated grant includes operate. LaunchEnabled is a person's
	// separate decision to let Tiimi start runs; it is off until they turn it on.
	GrantsOperate bool `json:"grantsOperate"`
	LaunchEnabled bool `json:"launchEnabled"`
	// Refreshable is always false today: T3 0.1.9 issues no refresh grant, so a person signs in again.
	Refreshable   bool            `json:"refreshable"`
	ServerName    string          `json:"serverName"`
	ServerVersion string          `json:"serverVersion"`
	Protocol      string          `json:"protocol"`
	Features      map[string]bool `json:"features"`
	Providers     int             `json:"providers"`
	Models        int             `json:"models"`
	Tools         int             `json:"tools"`
	Launch        T3LaunchFacts   `json:"launch"`
	CheckedAt     *string         `json:"checkedAt"`
	CreatedAt     string          `json:"createdAt"`
}

// T3Status is the answer to "is T3 linked": Link is nil when it is not.
type T3Status struct {
	Linked bool    `json:"linked"`
	Link   *T3Link `json:"link"`
}

type ConnectT3 struct {
	OperationID string `json:"operationId"`
	Address     string `json:"address"`
	// SecretID is a credential filed under the T3 Code service that holds the sign-in's token.
	SecretID string `json:"secretId"`
	// GrantedScope and ExpiresInSeconds are what the sign-in response said. Both may be empty.
	GrantedScope     string `json:"grantedScope,omitempty"`
	ExpiresInSeconds *int   `json:"expiresInSeconds,omitempty"`
}

type T3Ref struct {
	OperationID string `json:"operationId"`
}

type T3Event struct {
	ID     int64  `json:"id,string"`
	LinkID string `json:"linkId"`
	At     string `json:"at"`
	Actor  string `json:"actorId"`
	Kind   string `json:"kind"`
	Detail any    `json:"detail"`
}

// ValidateConnectT3 checks what can be checked without asking the server.
func ValidateConnectT3(in ConnectT3) error {
	switch {
	case strings.TrimSpace(in.SecretID) == "":
		return Fail("validation_failed", "secretId is required: store the sign-in first (tk tiimi t3-connect does both)", "secretId")
	case !validGrant(in.GrantedScope):
		return Fail("validation_failed", "Tiimi accepts a T3 sign-in that grants "+T3ScopeRead+", with or without "+T3ScopeOperate+", and nothing else", "grantedScope")
	case in.ExpiresInSeconds != nil && (*in.ExpiresInSeconds <= 0 || *in.ExpiresInSeconds > 366*24*3600):
		return Fail("validation_failed", "expiresInSeconds must be between 1 second and a year", "expiresInSeconds")
	}
	return nil
}

func validGrant(scope string) bool { _, _, ok := T3Grant(scope); return ok }
