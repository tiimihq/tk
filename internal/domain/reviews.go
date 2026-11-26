package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Handoffs, evidence and review decisions (B030). Pure rules and shapes.
//
// Finishing a process is not finishing the work. A worker *submits* evidence; a person decides.
// The decision is bound to a review token, a digest of the brief the work is judged against and
// the exact evidence, so an approval cannot outlive a change to either.

const (
	SubmissionPending   = "pending"
	SubmissionAccepted  = "accepted"
	SubmissionReturned  = "returned" // changes requested
	SubmissionWithdrawn = "withdrawn"
	SubmissionReopened  = "reopened" // was accepted, later reopened with a reason

	EvidenceCheck    = "check"
	EvidenceCommit   = "commit"
	EvidenceLink     = "link"
	EvidenceArtifact = "artifact"
	EvidenceNote     = "note"

	ReviewSubmitted    = "submitted"
	ReviewAccepted     = "accepted"
	ReviewReturned     = "returned"
	ReviewWithdrawn    = "withdrawn"
	ReviewReopened     = "reopened"
	ReviewBriefChanged = "brief_changed"

	MaxEvidenceItems = 50
	MaxEvidenceText  = 2000
	MaxHandoffText   = 4000
	MaxHandoffItems  = 20
	MaxDecisionNote  = 1000
)

// ---- evidence ----

// EvidenceInput is one piece of evidence. Which fields apply depends on Kind; a field that does
// not belong to the kind is refused, so evidence says exactly what it claims and no more.
type EvidenceInput struct {
	Kind  string `json:"kind"`
	Label string `json:"label"` // a short name: the check, the commit subject, the artifact

	// check
	Result  string `json:"result,omitempty"` // pass | fail | skipped | unknown
	Command string `json:"command,omitempty"`
	Output  string `json:"output,omitempty"` // an excerpt, not a log
	// commit
	Repository string `json:"repository,omitempty"`
	SHA        string `json:"sha,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// link and artifact
	URL string `json:"url,omitempty"`
	// artifact
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"` // checksum of the artifact, if known
	// note
	Text string `json:"text,omitempty"`
}

type EvidenceItem struct {
	ID       string        `json:"id"`
	Position int           `json:"position"`
	Evidence EvidenceInput `json:"evidence"`
}

var (
	commitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	hex64     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

var checkResults = []string{"pass", "fail", "skipped", "unknown"}

func tooLong(field, v string, max int) error {
	if len(v) > max || hasControlExceptNewline(v) {
		return Fail("validation_failed", fmt.Sprintf("%s is at most %d bytes of text", field, max), field)
	}
	return nil
}

func hasControlExceptNewline(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidateEvidence checks and normalizes one item.
func ValidateEvidence(in EvidenceInput) (EvidenceInput, error) {
	in.Kind = strings.TrimSpace(in.Kind)
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || len(in.Label) > 200 || hasControl(in.Label) {
		return in, Fail("validation_failed", "Each piece of evidence needs a label of at most 200 characters", "evidence.label")
	}
	// Which fields each kind may carry.
	allowed := map[string][]*string{
		EvidenceCheck:    {&in.Result, &in.Command, &in.Output},
		EvidenceCommit:   {&in.Repository, &in.SHA, &in.Branch},
		EvidenceLink:     {&in.URL},
		EvidenceArtifact: {&in.URL, &in.Path, &in.SHA256},
		EvidenceNote:     {&in.Text},
	}
	fields, ok := allowed[in.Kind]
	if !ok {
		return in, Fail("validation_failed", "evidence kind must be one of: check, commit, link, artifact, note", "evidence.kind")
	}
	permitted := map[*string]bool{}
	for _, f := range fields {
		permitted[f] = true
	}
	for _, f := range []*string{&in.Result, &in.Command, &in.Output, &in.Repository, &in.SHA, &in.Branch, &in.URL, &in.Path, &in.SHA256, &in.Text} {
		*f = strings.TrimSpace(*f)
		if *f != "" && !permitted[f] {
			return in, Fail("validation_failed", "A "+in.Kind+" does not take that field", "evidence."+in.Kind)
		}
	}
	for _, f := range []struct {
		name string
		v    string
		max  int
	}{{"command", in.Command, 500}, {"output", in.Output, MaxEvidenceText}, {"repository", in.Repository, 200}, {"branch", in.Branch, 200}, {"path", in.Path, 500}, {"text", in.Text, MaxEvidenceText}} {
		if err := tooLong("evidence."+f.name, f.v, f.max); err != nil {
			return in, err
		}
	}
	switch in.Kind {
	case EvidenceCheck:
		if !contains(checkResults, in.Result) {
			return in, Fail("validation_failed", "A check needs a result: pass, fail, skipped or unknown. Say fail if it failed; do not omit it", "evidence.result")
		}
	case EvidenceCommit:
		in.SHA = strings.ToLower(in.SHA)
		if !commitSHA.MatchString(in.SHA) {
			return in, Fail("validation_failed", "A commit needs a hex sha of 7–64 characters", "evidence.sha")
		}
	case EvidenceLink:
		url, err := ValidateExternalURL(in.URL)
		if err != nil || url == "" {
			return in, Fail("validation_failed", "A link needs a safe https URL (or plain http to this machine)", "evidence.url")
		}
		in.URL = url
	case EvidenceArtifact:
		if in.URL == "" && in.Path == "" {
			return in, Fail("validation_failed", "An artifact needs a path or a URL", "evidence.path")
		}
		if in.URL != "" {
			url, err := ValidateExternalURL(in.URL)
			if err != nil {
				return in, err
			}
			in.URL = url
		}
		in.SHA256 = strings.ToLower(in.SHA256)
		if in.SHA256 != "" && !hex64.MatchString(in.SHA256) {
			return in, Fail("validation_failed", "sha256 must be 64 hex characters", "evidence.sha256")
		}
	case EvidenceNote:
		if in.Text == "" {
			return in, Fail("validation_failed", "A note needs text", "evidence.text")
		}
	}
	return in, nil
}

// ValidateEvidenceSet applies what a submission must contain. An agent must show at least one
// check it ran, and for coding work the commit it produced; a person may attach whatever shows
// the work was verified, as the validation plan allows "explicit human verification steps".
// A failing check is allowed: honest evidence of failure is better than none.
func ValidateEvidenceSet(actorKind, workKind string, items []EvidenceInput) ([]EvidenceInput, error) {
	if len(items) == 0 {
		return nil, FailWith("evidence_required", "A submission needs evidence", "evidence", nil)
	}
	if len(items) > MaxEvidenceItems {
		return nil, Fail("validation_failed", fmt.Sprintf("At most %d pieces of evidence", MaxEvidenceItems), "evidence")
	}
	out := make([]EvidenceInput, 0, len(items))
	checks, commits := 0, 0
	for _, it := range items {
		v, err := ValidateEvidence(it)
		if err != nil {
			return nil, err
		}
		switch v.Kind {
		case EvidenceCheck:
			checks++
		case EvidenceCommit:
			commits++
		}
		out = append(out, v)
	}
	var missing []Requirement
	if actorKind == "agent" {
		if checks == 0 {
			missing = append(missing, Requirement{Field: "evidence", Code: "required", Message: "An agent must submit at least one check it ran", Suggestion: "Add evidence of kind check with the command and its result"})
		}
		if workKind == WorkCoding && commits == 0 {
			missing = append(missing, Requirement{Field: "evidence", Code: "required", Message: "Coding work must submit the commit it produced", Suggestion: "Add evidence of kind commit with the repository and sha"})
		}
	}
	if len(missing) > 0 {
		return nil, FailWith("evidence_required", missing[0].Message, "evidence", missing)
	}
	return out, nil
}

// ReviewToken identifies exactly what a reviewer is deciding on: the brief the work is judged
// against and every piece of evidence, in order. Deciding requires presenting it, and the
// service recomputes it, so a decision made on one thing cannot be applied to another.
func ReviewToken(briefSHA string, evidence []EvidenceInput) string {
	raw, _ := json.Marshal(struct {
		Brief    string          `json:"brief"`
		Evidence []EvidenceInput `json:"evidence"`
	}{briefSHA, evidence})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ---- who may decide ----

// CanDecide reports whether an actor may accept, return or reopen an issue's work. The
// designated reviewer decides; with no reviewer the accountable owner does. With neither, any
// person may. An agent never decides (the access table also refuses it).
func CanDecide(i Issue, actor Actor) bool {
	if actor.Kind != "human" {
		return false
	}
	switch {
	case i.ReviewerID != nil:
		return *i.ReviewerID == actor.ID
	case i.OwnerID != nil:
		return *i.OwnerID == actor.ID
	}
	return true
}

// ---- handoffs ----

type HandoffInput struct {
	Done             string   `json:"done,omitempty"`
	Next             string   `json:"next,omitempty"`
	FailedApproaches []string `json:"failedApproaches,omitempty"`
	Questions        []string `json:"questions,omitempty"`
}

func (h HandoffInput) Empty() bool {
	return strings.TrimSpace(h.Done) == "" && strings.TrimSpace(h.Next) == "" && len(h.FailedApproaches) == 0 && len(h.Questions) == 0
}

// ValidateHandoff normalizes a handoff sheet.
func ValidateHandoff(in HandoffInput) (HandoffInput, error) {
	var err error
	if in.Done, err = cleanText("done", in.Done, MaxHandoffText, false); err != nil {
		return in, err
	}
	if in.Next, err = cleanText("next", in.Next, MaxHandoffText, false); err != nil {
		return in, err
	}
	list := func(field string, items []string) ([]string, error) {
		if len(items) > MaxHandoffItems {
			return nil, Fail("validation_failed", fmt.Sprintf("At most %d %s", MaxHandoffItems, field), field)
		}
		out := make([]string, 0, len(items))
		for _, it := range items {
			it = strings.TrimSpace(it)
			if it == "" || len(it) > MaxEvidenceText {
				return nil, Fail("validation_failed", fmt.Sprintf("Each entry in %s is 1–%d bytes", field, MaxEvidenceText), field)
			}
			out = append(out, it)
		}
		return out, nil
	}
	if in.FailedApproaches, err = list("failedApproaches", in.FailedApproaches); err != nil {
		return in, err
	}
	in.Questions, err = list("questions", in.Questions)
	return in, err
}

// ---- shapes ----

type Handoff struct {
	ID               string   `json:"id"`
	IssueID          string   `json:"issueId"`
	AttemptID        string   `json:"attemptId"`
	ActorID          string   `json:"actorId"`
	SubmissionID     *string  `json:"submissionId"`
	Kind             string   `json:"kind"` // pause | submission
	Done             string   `json:"done"`
	Next             string   `json:"next"`
	FailedApproaches []string `json:"failedApproaches"`
	Questions        []string `json:"questions"`
	CreatedAt        string   `json:"createdAt"`
}

type Submission struct {
	ID              string `json:"id"`
	IssueID         string `json:"issueId"`
	IssueIdentifier string `json:"issueIdentifier"`
	IssueTitle      string `json:"issueTitle"`
	Priority        string `json:"priority"`
	Number          int    `json:"number"`
	AttemptID       string `json:"attemptId"`
	SubmittedBy     string `json:"submittedBy"`
	State           string `json:"state"`
	Summary         string `json:"summary"`
	// ReviewToken identifies exactly this brief and this evidence; deciding presents it.
	ReviewToken    string  `json:"reviewToken"`
	IssueRevision  int64   `json:"issueRevision,string"`
	SubmittedAt    string  `json:"submittedAt"`
	DecidedAt      *string `json:"decidedAt"`
	DecidedBy      *string `json:"decidedBy"`
	DecisionReason string  `json:"decisionReason"`
	// BriefStale is true when the issue's brief has changed since the work was submitted: an
	// approval would be of work judged against something that no longer holds.
	BriefStale bool `json:"briefStale"`
	// AttemptBriefChanged lists brief fields that changed between when the attempt started and
	// when the work was submitted, so the reviewer knows what it was actually working to.
	AttemptBriefChanged []string `json:"attemptBriefChanged"`
	EvidenceCount       int      `json:"evidenceCount"`
	FailedChecks        int      `json:"failedChecks"`
}

type ReviewEvent struct {
	ID      int64  `json:"id,string"`
	At      string `json:"at"`
	ActorID string `json:"actorId"`
	Kind    string `json:"kind"`
	Payload any    `json:"payload"`
}

type SubmissionDetail struct {
	Submission Submission     `json:"submission"`
	Issue      Issue          `json:"issue"`
	Evidence   []EvidenceItem `json:"evidence"`
	Handoff    *Handoff       `json:"handoff"`
	// BriefChanged lists the brief fields that differ from the issue as it is now.
	BriefChanged []string      `json:"briefChanged"`
	Events       []ReviewEvent `json:"events"`
}

// ---- commands ----

type SubmitWork struct {
	OperationID string          `json:"operationId"`
	AttemptID   string          `json:"attemptId"`
	Summary     string          `json:"summary,omitempty"`
	Handoff     HandoffInput    `json:"handoff,omitempty"`
	Evidence    []EvidenceInput `json:"evidence"`
}

type RecordHandoff struct {
	OperationID string `json:"operationId"`
	AttemptID   string `json:"attemptId"`
	HandoffInput
}

type AcceptWork struct {
	OperationID  string `json:"operationId"`
	SubmissionID string `json:"submissionId"`
	// ReviewToken is the token the reviewer was shown. If the brief or the evidence is not
	// exactly what it identifies, the acceptance is refused as stale.
	ReviewToken string `json:"reviewToken"`
	Note        string `json:"note,omitempty"`
}

type ReturnWork struct {
	OperationID  string `json:"operationId"`
	SubmissionID string `json:"submissionId"`
	Reason       string `json:"reason"` // required: the worker needs to know what to change
}

type ReopenWork struct {
	OperationID string `json:"operationId"`
	IssueID     string `json:"issueId"`
	Reason      string `json:"reason"`
}

type ReviewQuery struct {
	State   string `json:"state,omitempty"`
	IssueID string `json:"issueId,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

func ValidDecisionReason(reason string, required bool) (string, error) {
	return cleanText("reason", reason, MaxDecisionNote, required)
}
