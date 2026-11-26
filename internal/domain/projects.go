package domain

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Projects and milestones (B021).
//
// Rules:
//   - A project is a goal that linked work serves. Health is set by a person and shown with who set it and
//     when; Tiimi never derives or predicts it.
//   - Progress is counted from the project's own linked issues, each issue once, and is never shown
//     without its denominator (see Progress).
//   - Archiving keeps the project, its milestones, its history and its linked issues.

const (
	MaxProjectName      = 80
	MaxObjective        = 2000
	MaxHealthNote       = 500
	MaxRepositories     = 10
	MaxRepositoryLen    = 200
	MaxMilestoneName    = 80
	MaxMilestoneText    = 1000
	MaxMilestoneNote    = 500
	MaxMilestones       = 50
	MaxProjectsListed   = 200
	MaxProjectEventsOut = 200
)

const (
	HealthNone     = ""
	HealthOnTrack  = "on_track"
	HealthAtRisk   = "at_risk"
	HealthOffTrack = "off_track"
)

var Healths = []string{HealthOnTrack, HealthAtRisk, HealthOffTrack}

const (
	MilestoneOpen    = "open"
	MilestoneReached = "reached"
	MilestoneDropped = "dropped"
)

// CoverStickers and CoverTones are the fixed choices for a project cover: a restrained sticker and a paper tone.
var (
	CoverStickers = []string{"none", "compass", "flag", "book", "leaf", "star"}
	CoverTones    = []string{"sand", "sage", "sky", "rose"}
)

type Cover struct {
	Sticker string `json:"sticker"`
	Tone    string `json:"tone"`
}

type Project struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Objective    string   `json:"objective"`
	OwnerID      *string  `json:"ownerId"`
	TargetDate   *string  `json:"targetDate"`
	Health       string   `json:"health"`
	HealthNote   string   `json:"healthNote"`
	HealthBy     *string  `json:"healthBy"`
	HealthAt     *string  `json:"healthAt"`
	Repositories []string `json:"repositories"`
	Cover        Cover    `json:"cover"`
	Revision     int64    `json:"revision,string"`
	CreatedAt    string   `json:"createdAt"`
	CreatedBy    string   `json:"createdBy"`
	UpdatedAt    string   `json:"updatedAt"`
	ArchivedAt   *string  `json:"archivedAt"`
	ArchivedBy   *string  `json:"archivedBy"`
}

type Milestone struct {
	ID          string  `json:"id"`
	ProjectID   string  `json:"projectId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	TargetDate  *string `json:"targetDate"`
	State       string  `json:"state"`
	StateNote   string  `json:"stateNote"`
	StateAt     *string `json:"stateAt"`
	StateBy     *string `json:"stateBy"`
	Revision    int64   `json:"revision,string"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
}

// Progress counts a set of issues. It is computed, never stored.
//
// Only leaf issues (those with no children) are counted, so an epic or story is never counted on top of the
// work inside it. Canceled issues are shown but are not part of the denominator. Points come only from leaf
// issues that have them, and Unpointed says how many counted issues have none, so a points total is never
// mistaken for the whole project. Task counts are not effort: Done of Issues is a share of issues, not of work.
type Progress struct {
	// Issues is the denominator: leaf issues that are not canceled.
	Issues int `json:"issues"`
	Done   int `json:"done"`
	// ByStatus counts the same issues by status.
	ByStatus map[string]int `json:"byStatus"`
	Canceled int            `json:"canceled"`
	// Containers are linked issues that have children: shown, never counted above.
	Containers int `json:"containers"`
	// Points covers the counted issues that carry points.
	PointsDone    int `json:"pointsDone"`
	PointsTotal   int `json:"pointsTotal"`
	Unpointed     int `json:"unpointed"`
	PointedIssues int `json:"pointedIssues"`
}

// ProgressRow is what counting needs to know about one linked issue.
type ProgressRow struct {
	Status      string
	Points      *int
	HasChildren bool
}

// CountProgress counts rows once each.
func CountProgress(rows []ProgressRow) Progress {
	p := Progress{ByStatus: map[string]int{}}
	for _, r := range rows {
		switch {
		case r.HasChildren:
			p.Containers++
		case r.Status == StatusCanceled:
			p.Canceled++
		default:
			p.Issues++
			p.ByStatus[r.Status]++
			if r.Status == StatusDone {
				p.Done++
			}
			if r.Points != nil && *r.Points > 0 {
				p.PointedIssues++
				p.PointsTotal += *r.Points
				if r.Status == StatusDone {
					p.PointsDone += *r.Points
				}
			} else {
				p.Unpointed++
			}
		}
	}
	return p
}

type MilestoneView struct {
	Milestone
	Progress Progress `json:"progress"`
}

// ProjectSummary is a project with its headline numbers, for lists.
type ProjectSummary struct {
	Project
	Progress       Progress `json:"progress"`
	OpenMilestones int      `json:"openMilestones"`
	Milestones     int      `json:"milestones"`
}

type ProjectDetail struct {
	Project
	Progress   Progress        `json:"progress"`
	Milestones []MilestoneView `json:"milestones"`
	// Unplanned counts counted issues in the project that belong to no milestone.
	Unplanned Progress `json:"unplanned"`
}

type ProjectEvent struct {
	ID          int64          `json:"id,string"`
	ProjectID   string         `json:"projectId"`
	MilestoneID *string        `json:"milestoneId"`
	At          string         `json:"at"`
	ActorID     string         `json:"actorId"`
	Kind        string         `json:"kind"`
	Detail      map[string]any `json:"detail"`
}

type CreateProject struct {
	OperationID  string   `json:"operationId"`
	Name         string   `json:"name"`
	Objective    string   `json:"objective,omitempty"`
	OwnerID      string   `json:"ownerId,omitempty"`
	TargetDate   string   `json:"targetDate,omitempty"`
	Repositories []string `json:"repositories,omitempty"`
	Cover        *Cover   `json:"cover,omitempty"`
}

// UpdateProject changes the named fields. For OwnerID and TargetDate an empty string clears. Health is set
// with HealthNote; "none" clears it.
type UpdateProject struct {
	OperationID      string    `json:"operationId"`
	ID               string    `json:"id"`
	ExpectedRevision int64     `json:"expectedRevision,string"`
	Name             *string   `json:"name,omitempty"`
	Objective        *string   `json:"objective,omitempty"`
	OwnerID          *string   `json:"ownerId,omitempty"`
	TargetDate       *string   `json:"targetDate,omitempty"`
	Repositories     *[]string `json:"repositories,omitempty"`
	Cover            *Cover    `json:"cover,omitempty"`
	Health           *string   `json:"health,omitempty"`
	HealthNote       *string   `json:"healthNote,omitempty"`
}

type ProjectRef struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
}

type ProjectQuery struct {
	IncludeArchived bool   `json:"includeArchived,omitempty"`
	Text            string `json:"text,omitempty"`
}

type CreateMilestone struct {
	OperationID string `json:"operationId"`
	ProjectID   string `json:"projectId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	TargetDate  string `json:"targetDate,omitempty"`
}

type UpdateMilestone struct {
	OperationID      string  `json:"operationId"`
	ID               string  `json:"id"`
	ExpectedRevision int64   `json:"expectedRevision,string"`
	Name             *string `json:"name,omitempty"`
	Description      *string `json:"description,omitempty"`
	TargetDate       *string `json:"targetDate,omitempty"`
}

// SetMilestoneState closes a milestone as reached or dropped, or reopens it. The note is why.
type SetMilestoneState struct {
	OperationID      string `json:"operationId"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expectedRevision,string"`
	State            string `json:"state"`
	Note             string `json:"note,omitempty"`
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func cleanLine(field, s string, max int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && required {
		return "", Fail("validation_failed", field+" is required", field)
	}
	if !utf8.ValidString(s) || len(s) > max {
		return "", Fail("validation_failed", field+" must be valid text of at most "+itoa(max)+" bytes", field)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", Fail("validation_failed", field+" must be on one line without control characters", field)
		}
	}
	return s, nil
}

func cleanBlock(field, s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || len(s) > max {
		return "", Fail("validation_failed", field+" must be valid text of at most "+itoa(max)+" bytes", field)
	}
	return s, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// ValidProjectName and the checks below normalize input; they return what to store.
func ValidProjectName(s string) (string, error) { return cleanLine("name", s, MaxProjectName, true) }

func ValidObjective(s string) (string, error) { return cleanBlock("objective", s, MaxObjective) }

func ValidMilestoneName(s string) (string, error) {
	return cleanLine("name", s, MaxMilestoneName, true)
}

func ValidMilestoneText(s string) (string, error) {
	return cleanBlock("description", s, MaxMilestoneText)
}

// ValidDay accepts a calendar date written YYYY-MM-DD, or an empty string meaning none.
func ValidDay(field, s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Format("2006-01-02") != s || t.Year() < 2000 || t.Year() > 2200 {
		return "", Fail("validation_failed", field+" must be a date written YYYY-MM-DD between 2000 and 2200", field)
	}
	return s, nil
}

func ValidRepositories(list []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, r := range list {
		r, err := cleanLine("repositories", r, MaxRepositoryLen, true)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(r, " \t") {
			return nil, Fail("validation_failed", "A repository reference has no spaces: use a URL or owner/name", "repositories")
		}
		if !seen[strings.ToLower(r)] {
			seen[strings.ToLower(r)] = true
			out = append(out, r)
		}
	}
	if len(out) > MaxRepositories {
		return nil, Fail("validation_failed", "A project links at most "+itoa(MaxRepositories)+" repositories", "repositories")
	}
	return out, nil
}

func ValidCover(c Cover) (Cover, error) {
	if c.Sticker == "" {
		c.Sticker = "none"
	}
	if c.Tone == "" {
		c.Tone = "sand"
	}
	if !containsStr(CoverStickers, c.Sticker) {
		return c, Fail("validation_failed", "cover.sticker must be one of: "+strings.Join(CoverStickers, ", "), "cover")
	}
	if !containsStr(CoverTones, c.Tone) {
		return c, Fail("validation_failed", "cover.tone must be one of: "+strings.Join(CoverTones, ", "), "cover")
	}
	return c, nil
}

// ValidHealth accepts one of the health values, or "none" to clear it (stored as empty).
func ValidHealth(s string) (string, error) {
	if s == "none" || s == "" {
		return HealthNone, nil
	}
	if !containsStr(Healths, s) {
		return "", Fail("validation_failed", "health must be one of: on_track, at_risk, off_track, or none to clear it", "health")
	}
	return s, nil
}

func ValidHealthNote(s string) (string, error) { return cleanBlock("healthNote", s, MaxHealthNote) }

// ValidMilestoneState checks a requested outcome and that closing one says why when dropping it.
func ValidMilestoneState(in SetMilestoneState) (string, error) {
	switch in.State {
	case MilestoneOpen, MilestoneReached, MilestoneDropped:
	default:
		return "", Fail("validation_failed", "state must be open, reached or dropped", "state")
	}
	note, err := cleanBlock("note", in.Note, MaxMilestoneNote)
	if err != nil {
		return "", err
	}
	if in.State == MilestoneDropped && note == "" {
		return "", Fail("validation_failed", "Say why the milestone was dropped", "note")
	}
	return note, nil
}

// ValidateProjectQuery bounds a project list query.
func ValidateProjectQuery(q ProjectQuery) (ProjectQuery, error) {
	text, err := cleanLine("text", q.Text, 200, false)
	q.Text = text
	return q, err
}
