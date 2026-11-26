package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Inbox: durable notices for the people and agents a change concerns.
//
// Rules:
//   - A notice is written in the same transaction as the change that causes it.
//   - One change can notify a recipient once: (recipient, dedupe key) is unique, so a retry, a replay or a
//     second code path cannot double up.
//   - Nobody is notified of their own action.
//   - A person can turn a kind off; that stops new notices of that kind for them and nothing else. The
//     change itself, and what the person can see elsewhere, is untouched. Agents have no preferences.
//   - A recipient sees and changes only their own notices.
//   - Only the read and handled marks ever change; notices are never edited or deleted.

type notice struct {
	kind        string
	recipients  []string
	issue       *domain.Issue
	subjectKind string
	subjectID   string
	dedupe      string
	summary     string
	detail      map[string]any
	by          string
}

func (s *Service) actorName(ctx context.Context, tx *sql.Tx, id string) string {
	var name string
	if tx.QueryRowContext(ctx, "SELECT coalesce(display_name,'') FROM actor WHERE id=?", id).Scan(&name) != nil || name == "" {
		return "Someone"
	}
	return name
}

// activeHumans lists the workspace's active people, leaving out one actor.
func (s *Service) activeHumans(ctx context.Context, tx *sql.Tx, workspaceID, exclude string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM actor WHERE workspace_id=? AND kind='human' AND active=1 AND id<>? ORDER BY id", workspaceID, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) isActiveHuman(ctx context.Context, tx *sql.Tx, workspaceID, id string) bool {
	var n int
	return tx.QueryRowContext(ctx, "SELECT count(*) FROM actor WHERE id=? AND workspace_id=? AND kind='human' AND active=1", id, workspaceID).Scan(&n) == nil && n == 1
}

// personAudience picks who should hear about something on an issue: the first of the given roles that is an
// active person other than the actor, otherwise every other active person. A workspace with one person who
// caused the change has no audience, which is right: they were there.
func (s *Service) personAudience(ctx context.Context, tx *sql.Tx, workspaceID, exclude string, roles ...*string) ([]string, error) {
	for _, r := range roles {
		if r != nil && *r != exclude && s.isActiveHuman(ctx, tx, workspaceID, *r) {
			return []string{*r}, nil
		}
	}
	return s.activeHumans(ctx, tx, workspaceID, exclude)
}

func (s *Service) wantsKind(ctx context.Context, tx *sql.Tx, recipient, kind string) bool {
	var enabled int
	err := tx.QueryRowContext(ctx, "SELECT enabled FROM inbox_preference WHERE actor_id=? AND kind=?", recipient, kind).Scan(&enabled)
	return err != nil || enabled == 1 // no row is the default: on
}

// raise writes one notice for each recipient who should have it. It reports how many were written.
func (s *Service) raise(ctx context.Context, tx *sql.Tx, workspaceID string, n notice) (int, error) {
	info, ok := domain.InboxKindInfo(n.kind)
	if !ok {
		return 0, domain.Fail("internal", "unknown inbox kind "+n.kind, "")
	}
	detail, _ := json.Marshal(n.detail)
	if n.detail == nil {
		detail = []byte("{}")
	}
	var issueID any
	if n.issue != nil {
		issueID = n.issue.ID
	}
	var by any
	if n.by != "" {
		by = n.by
	}
	seen, written := map[string]bool{}, 0
	for _, r := range n.recipients {
		if r == "" || r == n.by || seen[r] {
			continue
		}
		seen[r] = true
		var kind string
		var active int
		if tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", r, workspaceID).Scan(&kind, &active) != nil || active != 1 {
			continue
		}
		switch {
		case kind == "human" && !info.People, kind == "agent" && !info.Agents, kind != "human" && kind != "agent":
			continue
		case kind == "human" && !s.wantsKind(ctx, tx, r, n.kind):
			continue
		}
		res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO inbox_item(id,workspace_id,recipient_id,kind,issue_id,subject_kind,subject_id,dedupe_key,summary,detail,by_id,created_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
			newID(), workspaceID, r, n.kind, issueID, n.subjectKind, n.subjectID, n.kind+":"+n.dedupe, n.summary, string(detail), by, s.nowMS())
		if err != nil {
			return written, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			written++
		}
	}
	return written, nil
}

// ---- reads and marks ----

const inboxCols = "n.id,n.kind,n.summary,coalesce(n.issue_id,''),coalesce(i.identifier,''),coalesce(i.title,''),n.subject_kind,n.subject_id,coalesce(n.by_id,''),n.created_ms,n.read_ms,n.done_ms,n.detail,n.seq"

func scanInbox(row scanner) (domain.InboxItem, error) {
	var it domain.InboxItem
	var created int64
	var read, done sql.NullInt64
	var detail string
	if err := row.Scan(&it.ID, &it.Kind, &it.Summary, &it.IssueID, &it.IssueKey, &it.IssueTitle, &it.SubjectKind, &it.SubjectID, &it.ByID, &created, &read, &done, &detail, &it.Cursor); err != nil {
		return it, err
	}
	it.CreatedAt = msStamp(created)
	if read.Valid {
		it.Read, it.ReadAt = true, msStamp(read.Int64)
	}
	if done.Valid {
		it.Done, it.DoneAt = true, msStamp(done.Int64)
	}
	_ = json.Unmarshal([]byte(detail), &it.Detail)
	return it, nil
}

func inboxCounts(ctx context.Context, tx *sql.Tx, c domain.Context) (domain.InboxCounts, error) {
	var out domain.InboxCounts
	err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(done_ms IS NULL),0), coalesce(sum(done_ms IS NULL AND read_ms IS NULL),0) FROM inbox_item WHERE recipient_id=? AND workspace_id=?", c.Actor.ID, c.WorkspaceID).Scan(&out.Open, &out.Unread)
	return out, err
}

// InboxList returns the caller's own notices, newest first.
func (s *Service) InboxList(ctx context.Context, c domain.Context, q domain.InboxQuery) (domain.InboxPage, error) {
	var zero domain.InboxPage
	q, err := domain.ValidateInboxQuery(q)
	if err != nil {
		return zero, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	where, args := []string{"n.recipient_id=?", "n.workspace_id=?"}, []any{c.Actor.ID, c.WorkspaceID}
	switch q.State {
	case domain.InboxOpen:
		where = append(where, "n.done_ms IS NULL")
	case domain.InboxUnread:
		where = append(where, "n.done_ms IS NULL", "n.read_ms IS NULL")
	case domain.InboxDone:
		where = append(where, "n.done_ms IS NOT NULL")
	}
	if q.Kind != "" {
		where, args = append(where, "n.kind=?"), append(args, q.Kind)
	}
	if q.Before > 0 {
		where, args = append(where, "n.seq<?"), append(args, q.Before)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+inboxCols+" FROM inbox_item n LEFT JOIN issue i ON i.id=n.issue_id WHERE "+strings.Join(where, " AND ")+" ORDER BY n.seq DESC LIMIT ?", append(args, q.Limit+1)...)
	if err != nil {
		return zero, err
	}
	defer rows.Close()
	out := domain.InboxPage{Items: []domain.InboxItem{}}
	for rows.Next() {
		it, err := scanInbox(rows)
		if err != nil {
			return zero, err
		}
		out.Items = append(out.Items, it)
	}
	if err = rows.Err(); err != nil {
		return zero, err
	}
	if len(out.Items) > q.Limit {
		out.Items, out.HasMore = out.Items[:q.Limit], true
		out.Next = out.Items[q.Limit-1].Cursor
	}
	var ids []string
	for _, it := range out.Items {
		if it.IssueID != "" {
			ids = append(ids, it.IssueID)
		}
	}
	contexts, err := inboxContexts(ctx, tx, c.WorkspaceID, ids)
	if err != nil {
		return zero, err
	}
	for n := range out.Items {
		out.Items[n].Context = contexts[out.Items[n].IssueID]
	}
	counts, err := inboxCounts(ctx, tx, c)
	if err != nil {
		return zero, err
	}
	out.Open, out.Unread = counts.Open, counts.Unread
	return out, nil
}

// InboxCount is the cheap count behind a badge.
func (s *Service) InboxCount(ctx context.Context, c domain.Context) (domain.InboxCounts, error) {
	var zero domain.InboxCounts
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	return inboxCounts(ctx, tx, c)
}

func (s *Service) markInbox(ctx context.Context, c domain.Context, m domain.InboxMark, column string) (domain.InboxMarkResult, error) {
	var zero domain.InboxMarkResult
	m, err := domain.ValidateInboxMark(m)
	if err != nil {
		return zero, err
	}
	set := true
	if m.Value != nil {
		set = *m.Value
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	var value any
	if set {
		value = s.nowMS()
	}
	// Setting a mark keeps the first time it was set; clearing one only touches notices that have it.
	cond := column + " IS NULL"
	if !set {
		cond = column + " IS NOT NULL"
	}
	query := "UPDATE inbox_item SET " + column + "=? WHERE recipient_id=? AND workspace_id=? AND " + cond
	args := []any{value, c.Actor.ID, c.WorkspaceID}
	if m.All {
		if m.Kind != "" {
			query, args = query+" AND kind=?", append(args, m.Kind)
		}
	} else {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(m.IDs)), ",")
		query = query + " AND id IN (" + marks + ")"
		for _, id := range m.IDs {
			args = append(args, id)
		}
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return zero, err
	}
	n, _ := res.RowsAffected()
	counts, err := inboxCounts(ctx, tx, c)
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	if n > 0 {
		s.feed.notify()
	}
	return domain.InboxMarkResult{Changed: int(n), InboxCounts: counts}, nil
}

// InboxMarkRead marks the caller's own notices read (or unread with value=false).
func (s *Service) InboxMarkRead(ctx context.Context, c domain.Context, m domain.InboxMark) (domain.InboxMarkResult, error) {
	return s.markInbox(ctx, c, m, "read_ms")
}

// InboxMarkDone marks the caller's own notices handled (or open again with value=false). Handling a notice
// leaves it on record and does not do anything about what it was for.
func (s *Service) InboxMarkDone(ctx context.Context, c domain.Context, m domain.InboxMark) (domain.InboxMarkResult, error) {
	return s.markInbox(ctx, c, m, "done_ms")
}

// ---- preferences ----

// InboxPreferences lists every kind a person can receive with whether it is on.
func (s *Service) InboxPreferences(ctx context.Context, c domain.Context) ([]domain.InboxPreference, error) {
	if err := requireHuman(c); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	out := []domain.InboxPreference{}
	for _, k := range domain.InboxKinds {
		if k.People {
			out = append(out, domain.InboxPreference{Kind: k.Kind, Label: k.Label, Description: k.Description, Enabled: s.wantsKind(ctx, tx, c.Actor.ID, k.Kind)})
		}
	}
	return out, nil
}

// SetInboxPreference turns a kind on or off for the caller.
func (s *Service) SetInboxPreference(ctx context.Context, c domain.Context, in domain.SetInboxPreference) ([]domain.InboxPreference, error) {
	if err := requireHuman(c); err != nil {
		return nil, err
	}
	k, ok := domain.InboxKindInfo(in.Kind)
	if !ok || !k.People {
		return nil, domain.Fail("validation_failed", "Unknown kind of notice: "+in.Kind, "kind")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO inbox_preference(workspace_id,actor_id,kind,enabled,set_ms) VALUES(?,?,?,?,?) ON CONFLICT(actor_id,kind) DO UPDATE SET enabled=excluded.enabled,set_ms=excluded.set_ms",
		c.WorkspaceID, c.Actor.ID, in.Kind, enabled, s.nowMS()); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.InboxPreferences(ctx, c)
}
