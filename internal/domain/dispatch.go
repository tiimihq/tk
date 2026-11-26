package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Dispatch to T3 Code (B048): rules that decide what Tiimi may conclude from what T3 reports.
//
// Principles carried by this file:
//   - A run is the dispatch of an attempt. It never moves the issue, and a run that completed is not an
//     accepted piece of work: review decides that.
//   - Tiimi concludes only what T3's own status set supports. The statuses below are the installed server's
//     (T3 Code 0.1.9, read from its code); anything else is "unknown", and unknown never ends an attempt.
//   - A cancel is a request. It is acknowledged when T3 says so and complete when T3 reports the run ended.

// Run phases.
const (
	RunLaunching = "launching"
	RunActive    = "active"
	RunEnded     = "ended"
)

// Run outcomes. The first five are T3's own terminal statuses, verbatim.
const (
	OutcomeCompleted      = "completed"
	OutcomeFailed         = "failed"
	OutcomeCancelled      = "cancelled"
	OutcomeInterrupted    = "interrupted"
	OutcomeRolledBack     = "rolled_back"
	OutcomeLaunchAbandon  = "launch_abandoned"
	OutcomeLeaseLapsed    = "lease_lapsed"
	T3StatusUnknown       = "unknown"
	MaxRunPrompt          = 20000
	MaxRunTitle           = 120
	MaxLaunchTries        = 8
	RunLeaseSeconds       = 3600
	MaxRunEventsOut       = 200
	RunLeaseRenewAfterSec = 600
)

// T3 thread statuses, as the installed server defines them: "idle" or a run status.
var (
	t3Active   = []string{"preparing", "queued", "starting", "running", "waiting"}
	t3Terminal = []string{"completed", "failed", "cancelled", "interrupted", "rolled_back"}
)

// StatusClass says what a status T3 reported means to Tiimi: "active", "terminal", "idle" or "unknown".
func StatusClass(status string) string {
	switch {
	case contains(t3Active, status):
		return "active"
	case contains(t3Terminal, status):
		return "terminal"
	case status == "idle":
		return "idle"
	}
	return "unknown"
}

// NormalizeStatus keeps a status only if it is one T3 defines; anything else is recorded as "unknown" so a
// hostile or newer server cannot put arbitrary text into Tiimi's records.
func NormalizeStatus(status string) string {
	if StatusClass(status) == "unknown" {
		return T3StatusUnknown
	}
	return status
}

// AttemptOutcome says how an attempt ends when T3 reports a terminal status. requestedCancel is true when
// Tiimi had asked T3 to stop the run.
func AttemptOutcome(t3Status string, requestedCancel bool) (outcome string, cancel bool) {
	switch t3Status {
	case OutcomeCompleted:
		return "succeeded", false // the process finished; NOT accepted
	case OutcomeFailed, OutcomeRolledBack:
		return "failed", false
	case OutcomeCancelled, OutcomeInterrupted:
		if requestedCancel {
			return "canceled", true
		}
		return "interrupted", false // someone stopped it in T3
	}
	return "", false
}

type Run struct {
	ID        string `json:"id"`
	IssueID   string `json:"issueId"`
	AttemptID string `json:"attemptId"`
	ClaimID   string `json:"claimId"`
	AgentID   string `json:"agentId"`
	Phase     string `json:"phase"`
	// T3Status is the last status T3 reported, verbatim from T3's own set ("unknown" for anything else).
	T3Status string `json:"t3Status"`
	Outcome  string `json:"outcome"`
	// ThreadID and T3RunID are T3's opaque ids; nil until T3 confirms the launch.
	ThreadID    *string `json:"threadId"`
	T3RunID     *string `json:"t3RunId"`
	Title       string  `json:"title"`
	Prompt      string  `json:"prompt"`
	Instance    string  `json:"instance"`
	Model       string  `json:"model"`
	RuntimeMode string  `json:"runtimeMode"`
	T3ProjectID *string `json:"t3ProjectId"`
	Scratch     bool    `json:"scratch"`
	// CancelRequestedAt is when a person asked; CancelAcknowledgedAt is when T3 said it would stop.
	CancelRequestedAt    *string `json:"cancelRequestedAt"`
	CancelAcknowledgedAt *string `json:"cancelAcknowledgedAt"`
	CancelReason         string  `json:"cancelReason"`
	LaunchTries          int     `json:"launchTries"`
	LastError            string  `json:"lastError"`
	LaunchedBy           string  `json:"launchedBy"`
	CreatedAt            string  `json:"createdAt"`
	LaunchedAt           *string `json:"launchedAt"`
	LastSeenAt           *string `json:"lastSeenAt"`
	EndedAt              *string `json:"endedAt"`
	// LogSessionBound is true once the provider session log was matched to this run, so its usage is collected.
	LogSessionBound bool `json:"logSessionBound"`
}

type RunEvent struct {
	ID     int64  `json:"id,string"`
	RunID  string `json:"runId"`
	At     string `json:"at"`
	Actor  string `json:"actorId"`
	Kind   string `json:"kind"`
	Detail any    `json:"detail"`
}

type RunQuery struct {
	IssueID string `json:"issueId,omitempty"`
	// OpenOnly lists runs that have not ended.
	OpenOnly bool `json:"openOnly,omitempty"`
	Limit    int  `json:"limit,omitempty"`
}

type LaunchRun struct {
	OperationID string `json:"operationId"`
	IssueID     string `json:"issueId"`
	// T3ProjectID names where in T3 the run happens. Exactly one of T3ProjectID and Scratch is required;
	// a scratch run is in a throwaway folder and cannot touch a repository.
	T3ProjectID string `json:"t3ProjectId,omitempty"`
	Scratch     bool   `json:"scratch,omitempty"`
	// Instance and Model are chosen from what the server lists; RuntimeMode likewise. None has a default:
	// the person decides how much the run may do.
	Instance    string `json:"instance"`
	Model       string `json:"model"`
	RuntimeMode string `json:"runtimeMode"`
	// OverBudget must be true to start work that an exceeded budget already covers.
	OverBudget bool `json:"overBudget,omitempty"`
}

type CancelRun struct {
	OperationID string `json:"operationId"`
	ID          string `json:"id"`
	Reason      string `json:"reason,omitempty"`
}

type RunOptionsQuery struct {
	// Projects asks for T3 project titles too, so one can be chosen. They are returned and not stored.
	Projects bool `json:"projects,omitempty"`
}

type SetLaunch struct {
	OperationID string `json:"operationId"`
	Enabled     bool   `json:"enabled"`
}

// ValidateLaunch checks what can be checked without the server.
func ValidateLaunch(in LaunchRun) error {
	switch {
	case strings.TrimSpace(in.IssueID) == "":
		return Fail("validation_failed", "issueId is required", "issueId")
	case in.T3ProjectID == "" && !in.Scratch:
		return Fail("validation_failed", "Choose where the run happens: a T3 project, or scratch for a throwaway folder", "t3ProjectId")
	case in.T3ProjectID != "" && in.Scratch:
		return Fail("validation_failed", "A run is in a T3 project or in scratch, not both", "scratch")
	case len(in.T3ProjectID) > 200 || hasControl(in.T3ProjectID):
		return Fail("validation_failed", "t3ProjectId is not valid", "t3ProjectId")
	case strings.TrimSpace(in.Instance) == "" || strings.TrimSpace(in.Model) == "":
		return Fail("validation_failed", "Choose a provider instance and a model from what the server lists", "model")
	case strings.TrimSpace(in.RuntimeMode) == "":
		return Fail("validation_failed", "Choose a runtime mode: it decides how much the run may do without asking", "runtimeMode")
	case len(in.Instance) > 200 || len(in.Model) > 200 || len(in.RuntimeMode) > 100 || hasControl(in.Instance+in.Model+in.RuntimeMode):
		return Fail("validation_failed", "instance, model and runtimeMode are short plain names", "model")
	}
	return nil
}

// RunTitle makes the thread title: the issue and a unique marker. The marker is how the thread's session
// log is found later, so it must be unique and must survive in the title.
func RunTitle(identifier, title, marker string) string {
	suffix := " [" + marker + "]"
	head := identifier + " " + strings.Join(strings.Fields(title), " ")
	max := MaxRunTitle - len(suffix)
	if len(head) > max {
		head = head[:max]
		for len(head) > 0 && !utf8.ValidString(head) {
			head = head[:len(head)-1]
		}
	}
	return head + suffix
}

// RunMarker is the unique part of a title for one run.
func RunMarker(runID string) string {
	id := strings.TrimPrefix(runID, "run_")
	if len(id) > 12 {
		id = id[:12]
	}
	return "tiimi:" + id
}

// RunPrompt is what T3's agent is told: the frozen brief and the rules of the road. It is stored with the
// run so a person can read exactly what was sent. It asks the agent not to claim acceptance: a person decides.
func RunPrompt(b Brief) string {
	var w strings.Builder
	fmt.Fprintf(&w, "You are working on %s: %s\n", b.Identifier, b.Title)
	if b.Description != "" {
		fmt.Fprintf(&w, "\n%s\n", b.Description)
	}
	if len(b.Acceptance) > 0 {
		w.WriteString("\nThe work is done when:\n")
		for _, a := range b.Acceptance {
			fmt.Fprintf(&w, "- %s\n", a)
		}
	}
	if b.Context != "" {
		fmt.Fprintf(&w, "\nContext:\n%s\n", b.Context)
	}
	if b.ValidationPlan != "" {
		fmt.Fprintf(&w, "\nHow to check it:\n%s\n", b.ValidationPlan)
	}
	if b.Repository != "" {
		fmt.Fprintf(&w, "\nRepository: %s", b.Repository)
		if b.BaseRef != "" {
			fmt.Fprintf(&w, " (base %s)", b.BaseRef)
		}
		w.WriteString("\n")
	}
	w.WriteString("\nWhen you stop, say what you changed, what you checked and how, and anything you could not finish. " +
		"Do not describe the work as accepted or approved: a person reviews it.\n")
	out := w.String()
	if len(out) > MaxRunPrompt {
		out = out[:MaxRunPrompt]
		for len(out) > 0 && !utf8.ValidString(out) {
			out = out[:len(out)-1]
		}
	}
	return out
}

// ValidateLaunchHarness says whether an agent may be dispatched to T3: its profile must declare the T3
// harness. A profile is a declaration, so this is a guard against sending the wrong agent's work to T3, not
// proof of anything.
func ValidateLaunchHarness(p *Profile) error {
	if p == nil {
		return Fail("not_launchable", "This agent has no execution profile. Give it one that declares the T3 harness", "issueId")
	}
	if p.Harness != "t3" {
		return Fail("not_launchable", "This agent's profile declares the harness "+p.Harness+", not t3; change its profile before sending its work to T3", "issueId")
	}
	return nil
}
