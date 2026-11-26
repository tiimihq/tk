package domain

// Claims (B012). A claim is an exclusive, leased right to execute one issue. At most one is
// active per issue. Every new claim raises the issue's generation, which is the fencing token:
// a worker presents the claim ID and generation with each mutation, and anything older than
// the current claim is rejected, however it got there (expiry, release, reassignment).

const (
	DefaultLeaseSeconds = 900
	MinLeaseSeconds     = 30
	MaxLeaseSeconds     = 3600

	ClaimActive     = "active"
	ClaimReleased   = "released"   // the holder, or a person, let go of it
	ClaimExpired    = "expired"    // the lease ran out without a heartbeat
	ClaimSuperseded = "superseded" // the issue was reassigned, so the right ended
)

// ValidLease reports whether a lease length is within bounds (0 means "use the default").
func ValidLease(seconds int) bool {
	return seconds == 0 || (seconds >= MinLeaseSeconds && seconds <= MaxLeaseSeconds)
}

type Claim struct {
	ID           string  `json:"id"`
	IssueID      string  `json:"issueId"`
	HolderID     string  `json:"holderId"`
	Generation   int64   `json:"generation,string"`
	State        string  `json:"state"`
	LeaseSeconds int     `json:"leaseSeconds"`
	AcquiredAt   string  `json:"acquiredAt"`
	HeartbeatAt  string  `json:"heartbeatAt"`
	ExpiresAt    string  `json:"expiresAt"`
	EndedAt      *string `json:"endedAt"`
	EndReason    string  `json:"endReason"`
	// ProfileRevision is the holder's execution profile revision in effect when it claimed (nil
	// when it had no profile), so a later model change does not rewrite what the work ran under.
	ProfileRevision *int `json:"profileRevision"`
}

type ClaimRequest struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"` // issue ID or identifier
	// ExpectedRevision, when given, must match: a claim based on a stale search result fails.
	ExpectedRevision int64 `json:"expectedRevision,string,omitempty"`
	LeaseSeconds     int   `json:"leaseSeconds,omitempty"`
}

// ClaimNext claims the highest-priority eligible issue assigned to the caller, in one step.
type ClaimNext struct {
	OperationID  string `json:"operationId"`
	LeaseSeconds int    `json:"leaseSeconds,omitempty"`
}

type ClaimResult struct {
	Claim Claim `json:"claim"`
	Issue Issue `json:"issue"`
}

// Heartbeat extends a lease. It is naturally idempotent, so it has no operation ID.
type Heartbeat struct {
	ID           string `json:"id"`
	ClaimID      string `json:"claimId"`
	Generation   int64  `json:"generation,string"`
	LeaseSeconds int    `json:"leaseSeconds,omitempty"`
}

// Release ends a claim. The holder releases with its token; a person may also release
// someone else's claim with Force (for a worker that died), naming the claim they saw so a
// newer claim is never ended by mistake.
type Release struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	ClaimID     string `json:"claimId"`
	Generation  int64  `json:"generation,string"`
	Reason      string `json:"reason,omitempty"`
	Force       bool   `json:"force,omitempty"`
}
