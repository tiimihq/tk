// Package app owns Tiimi commands and queries for all transports.
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

type Service struct {
	db      *sql.DB
	dataDir string
	feed    *feed
	// clock is the time source for leases; tests replace it. nil means the wall clock.
	clock func() time.Time
	// attachmentQuota bounds the bytes of attachments a workspace keeps; 0 means domain.MaxWorkspaceAttachments.
	attachmentQuota int64
	build           string // version stamped into backup manifests
	// collectMu keeps one collection pass at a time, whether it was asked for or is the background one.
	collectMu sync.Mutex
	// runMu keeps one pass over T3 runs at a time, whether it was asked for or is the background one.
	runMu sync.Mutex
	// importMu keeps one external import apply at a time.
	importMu sync.Mutex
	// safeAppearance shows the built-in theme whatever was chosen (a recovery launch); see SetSafeAppearance.
	safeAppearance bool
	// vault is where secrets for outside services are kept. nil means none is configured.
	vault secrets.Store
}

func New(db *sql.DB) *Service { return &Service{db: db, feed: newFeed(), clock: time.Now} }
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Bootstrap creates the scratch workspace's local person once; no legacy identity is inferred.
func (s *Service) Bootstrap() (domain.Context, error) {
	tx, e := s.db.Begin()
	if e != nil {
		return domain.Context{}, e
	}
	defer tx.Rollback()
	var c domain.Context
	c.Actor.Kind = "human"
	e = tx.QueryRow("SELECT id FROM workspace LIMIT 1").Scan(&c.WorkspaceID)
	if errors.Is(e, sql.ErrNoRows) {
		c.WorkspaceID = newID()
		_, e = tx.Exec("INSERT INTO workspace(id) VALUES(?)", c.WorkspaceID)
	}
	if e != nil {
		return c, e
	}
	e = tx.QueryRow("SELECT id FROM actor WHERE workspace_id=? AND kind='human' LIMIT 1", c.WorkspaceID).Scan(&c.Actor.ID)
	if errors.Is(e, sql.ErrNoRows) {
		c.Actor.ID = newID()
		_, e = tx.Exec("INSERT INTO actor(id,workspace_id,kind,display_name) VALUES(?,?,'human','You')", c.Actor.ID, c.WorkspaceID)
	}
	if e != nil {
		return c, e
	}
	// Automatic events (a lease expiring) are attributed to the workspace's system actor.
	var system string
	e = tx.QueryRow("SELECT id FROM actor WHERE workspace_id=? AND kind='system'", c.WorkspaceID).Scan(&system)
	if errors.Is(e, sql.ErrNoRows) {
		_, e = tx.Exec("INSERT INTO actor(id,workspace_id,kind,display_name) VALUES(?,?,'system','Tiimi')", newID(), c.WorkspaceID)
	}
	if e != nil {
		return c, e
	}
	return c, tx.Commit()
}
func authorize(ctx context.Context, tx *sql.Tx, c domain.Context) error {
	var kind string
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", c.Actor.ID, c.WorkspaceID).Scan(&kind, &active); err != nil || kind != c.Actor.Kind {
		return domain.Fail("permission_denied", "Actor does not belong to this workspace", "actor")
	}
	if active != 1 {
		return domain.Fail("actor_inactive", "This teammate has been deactivated and can no longer act", "actor")
	}
	return nil
}
func validate(title, description string) error {
	if strings.TrimSpace(title) == "" || len(title) > 500 {
		return domain.Fail("validation_failed", "Title must contain 1–500 bytes", "title")
	}
	if len(description) > 100000 {
		return domain.Fail("validation_failed", "Description exceeds 100000 bytes", "description")
	}
	return nil
}

// run executes a state-changing command exactly once per (workspace, actor, operation ID).
// The command, its history row and its receipt commit together; a retry with the same input
// returns the original result even after later edits, and reusing an ID with different input
// is refused. fn returns the command's result and, when the command changed an issue, that
// issue so its new revision is recorded in the change history.
func run[T any](s *Service, ctx context.Context, c domain.Context, op, kind string, input any, fn func(*sql.Tx) (T, *domain.Issue, error)) (T, error) {
	var zero T
	if len(op) < 8 || len(op) > 128 {
		return zero, domain.Fail("validation_failed", "Operation ID must contain 8–128 bytes", "operationId")
	}
	raw, _ := json.Marshal(input)
	hash := sha256.Sum256(append([]byte(kind+":"), raw...))
	digest := hex.EncodeToString(hash[:])
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	var previous, result string
	err = tx.QueryRowContext(ctx, "SELECT input_hash,result FROM receipt WHERE workspace_id=? AND actor_id=? AND operation_id=?", c.WorkspaceID, c.Actor.ID, op).Scan(&previous, &result)
	if err == nil {
		if previous != digest {
			return zero, domain.Fail("operation_conflict", "Operation ID already used with different input", "operationId")
		}
		err = json.Unmarshal([]byte(result), &zero)
		return zero, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}
	res, issue, err := fn(tx)
	if err != nil {
		return zero, err
	}
	if raw, err = json.Marshal(res); err != nil {
		return zero, err
	}
	if issue != nil {
		if err = recordHistory(ctx, tx, c, *issue, s.nowMS()); err != nil {
			return zero, err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO receipt(workspace_id,actor_id,operation_id,input_hash,result) VALUES(?,?,?,?,?)", c.WorkspaceID, c.Actor.ID, op, digest, string(raw)); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	s.feed.notify()
	return res, nil
}

// mutate is run for commands whose result is the changed issue itself.
func (s *Service) mutate(ctx context.Context, c domain.Context, op, kind string, input any, fn func(*sql.Tx) (domain.Issue, error)) (domain.Issue, error) {
	return run(s, ctx, c, op, kind, input, func(tx *sql.Tx) (domain.Issue, *domain.Issue, error) {
		i, err := fn(tx)
		if err != nil {
			return i, nil, err
		}
		return i, &i, nil
	})
}
func (s *Service) Get(ctx context.Context, c domain.Context, id string) (domain.Issue, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return domain.Issue{}, e
	}
	defer tx.Rollback()
	if e = authorize(ctx, tx, c); e != nil {
		return domain.Issue{}, e
	}
	return get(ctx, tx, c, id)
}

// validStatus are the stable workflow categories. Commands may still only create draft or
// triage work; the others exist so imported and future work is queryable.
var validStatus = map[string]bool{"draft": true, "triage": true, "ready": true, "in_progress": true, "in_review": true, "done": true, "canceled": true}

func (s *Service) Search(ctx context.Context, c domain.Context, q domain.Query) (domain.Results, error) {
	out := domain.Results{Issues: []domain.Issue{}, Matches: []domain.Match{}, Coverage: "local-workspace"}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if err := domain.ValidateQuery(q); err != nil {
		return out, err
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = authorize(ctx, tx, c); e != nil {
		return out, e
	}
	from := " FROM issue i"
	where := " WHERE i.workspace_id=?"
	args := []any{c.WorkspaceID}
	order := " ORDER BY i.created_at DESC,i.id"
	if q.Sort == "rank" {
		order = " ORDER BY CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END,i.rank,i.id"
	}
	reason, ranked := domain.ReasonFilter, false
	if text := strings.TrimSpace(q.Text); text != "" {
		// Dedicated exact display/UUID match; otherwise ranked FTS tokens, safely quoted.
		var exists int
		e = tx.QueryRowContext(ctx, "SELECT count(*) FROM issue WHERE workspace_id=? AND (id=? OR identifier=? OR id IN (SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?))", c.WorkspaceID, text, strings.ToUpper(text), c.WorkspaceID, strings.ToUpper(text)).Scan(&exists)
		if e != nil {
			return out, e
		}
		if exists > 0 {
			where += " AND (i.id=? OR i.identifier=? OR i.id IN (SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?))"
			args = append(args, text, strings.ToUpper(text), c.WorkspaceID, strings.ToUpper(text))
			reason = domain.ReasonID
		} else {
			from += " JOIN issue_fts f ON f.id=i.id"
			where += " AND issue_fts MATCH ?"
			args = append(args, ftsQuery(q.Text))
			order = " ORDER BY bm25(issue_fts),i.id"
			reason, ranked = domain.ReasonText, true
		}
	}
	me := func(v string) string {
		if v == domain.Me {
			return c.Actor.ID
		}
		return v
	}
	for col, v := range map[string]string{"owner_id": q.OwnerID, "executor_id": q.ExecutorID, "reviewer_id": q.ReviewerID} {
		if v != "" {
			where += " AND i." + col + "=?"
			args = append(args, me(v))
		}
	}
	switch q.ExecutorKind {
	case "human", "agent":
		where += " AND i.executor_id IN (SELECT id FROM actor WHERE workspace_id=? AND kind=?)"
		args = append(args, c.WorkspaceID, q.ExecutorKind)
	case "none":
		where += " AND i.executor_id IS NULL"
	}
	if q.Open {
		where += " AND i.status NOT IN ('done','canceled')"
	}
	if q.Status != "" {
		where += " AND i.status=?"
		args = append(args, q.Status)
	}
	if q.CreatorID != "" {
		where += " AND i.creator_id=?"
		args = append(args, me(q.CreatorID))
	}
	if q.Type != "" {
		where += " AND i.type=?"
		args = append(args, q.Type)
	}
	if q.Priority != "" {
		where += " AND i.priority=?"
		args = append(args, q.Priority)
	}
	if q.ProjectID != "" {
		where += " AND i.project_id=?"
		args = append(args, q.ProjectID)
	}
	if q.SprintID != "" {
		where += " AND i.id IN (SELECT issue_id FROM sprint_member WHERE sprint_id=? AND (outcome IS NULL OR outcome NOT IN ('removed','sprint_canceled')))"
		args = append(args, q.SprintID)
	}
	if q.Unscheduled {
		where += " AND i.id NOT IN (SELECT issue_id FROM sprint_member WHERE removed_ms IS NULL)"
	}
	// A deferral ends at its moment (the start of its day in its zone): from then the issue is back in the queue.
	switch q.Deferred {
	case "hide":
		where += " AND NOT (i.status='triage' AND i.deferred_until_ms IS NOT NULL AND i.deferred_until_ms>?)"
		args = append(args, s.nowMS())
	case "only":
		where += " AND i.status='triage' AND i.deferred_until_ms>?"
		args = append(args, s.nowMS())
	}
	if q.MilestoneID != "" {
		where += " AND i.milestone_id=?"
		args = append(args, q.MilestoneID)
	}
	if q.FieldID != "" || q.FieldValue != "" {
		clause, fargs, ferr := customFieldClause(ctx, tx, c.WorkspaceID, q.FieldID, q.FieldValue)
		if ferr != nil {
			return out, ferr
		}
		where += clause
		args = append(args, fargs...)
	}
	if q.ParentID != "" {
		where += " AND i.parent_id IN (SELECT p.id FROM issue p WHERE p.workspace_id=? AND (p.id=? OR p.identifier=? OR p.id IN (SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?)))"
		args = append(args, c.WorkspaceID, q.ParentID, strings.ToUpper(q.ParentID), c.WorkspaceID, strings.ToUpper(q.ParentID))
	}
	// The total is counted with the same conditions, up to a bound, so a broad search stays cheap.
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1"+from+where+" LIMIT ?)", append(append([]any{}, args...), domain.MaxCounted+1)...).Scan(&out.Total); e != nil {
		return out, e
	}
	if out.Total > domain.MaxCounted {
		out.Total, out.TotalCapped = domain.MaxCounted, true
	}
	cols := columns
	if ranked {
		// Matched words are marked with control characters that cannot occur in stored text, then split into segments,
		// so a result is never rendered as markup.
		cols += ",highlight(issue_fts,1,char(1),char(2)),snippet(issue_fts,2,char(1),char(2),'…',16)"
	}
	args = append(args, q.Limit+1, q.Offset)
	rows, e := tx.QueryContext(ctx, "SELECT "+cols+from+where+order+" LIMIT ? OFFSET ?", args...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var title, snippet string
		var i domain.Issue
		if ranked {
			i, e = scan(extra{rows, []any{&title, &snippet}})
		} else {
			i, e = scan(rows)
		}
		if e != nil {
			return out, e
		}
		out.Issues = append(out.Issues, i)
		out.Matches = append(out.Matches, matchOf(i.ID, reason, title, snippet))
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if len(out.Issues) > q.Limit {
		out.HasMore = true
		out.Issues, out.Matches = out.Issues[:q.Limit], out.Matches[:q.Limit]
	}
	return out, nil
}

// extra scans a row's issue columns and then more columns after them.
type extra struct {
	rows *sql.Rows
	more []any
}

func (x extra) Scan(dest ...any) error { return x.rows.Scan(append(dest, x.more...)...) }

// ftsQuery turns typed words into a literal FTS5 query: every word must appear; the last one may be the start of a
// word, so results follow the typing. Quotes make each word literal, never FTS syntax.
func ftsQuery(text string) string {
	terms := strings.Fields(text)
	for n := range terms {
		terms[n] = `"` + strings.ReplaceAll(terms[n], `"`, `""`) + `"`
	}
	if len(terms) > 0 && !strings.ContainsAny(text[len(text)-1:], " \t\n") {
		terms[len(terms)-1] += "*"
	}
	return strings.Join(terms, " AND ")
}

// segments splits text marked with \x01…\x02 around matched words.
func segments(marked string) []domain.Segment {
	var out []domain.Segment
	hit := false
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, domain.Segment{Text: b.String(), Hit: hit})
			b.Reset()
		}
	}
	for _, r := range marked {
		switch r {
		case '\x01':
			flush()
			hit = true
		case '\x02':
			flush()
			hit = false
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

func hasHit(s []domain.Segment) bool {
	for _, x := range s {
		if x.Hit {
			return true
		}
	}
	return false
}

func matchOf(id, reason, title, snippet string) domain.Match {
	m := domain.Match{IssueID: id, Reason: reason, Fields: []string{}}
	switch reason {
	case domain.ReasonID:
		m.Fields = []string{"identifier"}
	case domain.ReasonText:
		if t := segments(title); hasHit(t) {
			m.Title, m.Fields = t, append(m.Fields, "title")
		}
		if sn := segments(snippet); hasHit(sn) {
			m.Snippet, m.Fields = sn, append(m.Fields, "description")
		}
	}
	return m
}
