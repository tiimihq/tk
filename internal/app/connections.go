package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/collect"
	"github.com/tiimihq/tk/internal/domain"
)

// Connections and usage collectors (B024 local-log slice, B026).
//
// A connection is a person's explicit permission for Tiimi to read one tool's session logs. Rules
// that every function here upholds:
//   - Only a person creates, enables, disables or removes a connection; an agent cannot.
//   - A connection can be enabled only after a check has read a real usage record, so a folder merely
//     existing never reads as a working integration.
//   - Collection reads only sessions already bound to an attempt (attempts.attach_session). Logs of
//     sessions nobody linked to work are never opened.
//   - Logs are only read, and only counters, ids, times and the model name are kept.
//   - Everything collected goes through the same ledger as any other usage, so a request seen by two
//     sources counts once; the cursor only makes re-reading cheap and is safe to lose.
//   - Removing a connection stops collection and forgets the cursors; usage already recorded stays.

const maxBatchesPerSession = 25

func (s *Service) systemContext(ctx context.Context, tx *sql.Tx, workspaceID string) (domain.Context, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT id FROM actor WHERE workspace_id=? AND kind='system' AND active=1", workspaceID).Scan(&id)
	if err != nil {
		return domain.Context{}, fmt.Errorf("no system actor for this workspace: %w", err)
	}
	return domain.Context{WorkspaceID: workspaceID, Actor: domain.Actor{ID: id, Kind: "system"}}, nil
}

type connRow struct {
	id, workspaceID, kind, label, root, status, detail string
	enabled                                            bool
	checked, lastScan                                  sql.NullInt64
	summary                                            string
	created                                            int64
}

const connCols = "id,workspace_id,kind,label,root,enabled,check_status,check_detail,checked_ms,last_scan_ms,last_scan,created_ms"

func scanConn(row scanner) (connRow, error) {
	var c connRow
	var en int
	err := row.Scan(&c.id, &c.workspaceID, &c.kind, &c.label, &c.root, &en, &c.status, &c.detail, &c.checked, &c.lastScan, &c.summary, &c.created)
	c.enabled = en == 1
	return c, err
}

func loadConn(ctx context.Context, tx *sql.Tx, workspaceID, id string) (connRow, error) {
	c, err := scanConn(tx.QueryRowContext(ctx, "SELECT "+connCols+" FROM connection WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.Fail("not_found", "Connection not found", "id")
	}
	return c, err
}

func (s *Service) publicConn(ctx context.Context, tx *sql.Tx, c connRow) (domain.Connection, error) {
	out := domain.Connection{ID: c.id, Kind: c.kind, Harness: domain.ConnectionKinds[c.kind], Label: c.label, Root: c.root, Enabled: c.enabled, Status: c.status, Detail: c.detail, CreatedAt: msStamp(c.created)}
	if c.checked.Valid {
		v := msStamp(c.checked.Int64)
		out.CheckedAt = &v
	}
	if c.lastScan.Valid {
		v := msStamp(c.lastScan.Int64)
		out.LastScanAt = &v
	}
	_ = json.Unmarshal([]byte(c.summary), &out.LastScan)
	if out.LastScan.Problems == nil {
		out.LastScan.Problems = []string{}
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM collector_file WHERE connection_id=?", c.id).Scan(&out.Tracked); err != nil {
		return out, err
	}
	return out, nil
}

func addConnEvent(ctx context.Context, tx *sql.Tx, c domain.Context, connID, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO connection_event(workspace_id,connection_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?)", c.WorkspaceID, connID, at, c.Actor.ID, kind, string(raw))
	return err
}

// ConnectionsList lists the connections that have been added, with the result of their last check.
func (s *Service) ConnectionsList(ctx context.Context, c domain.Context) ([]domain.Connection, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+connCols+" FROM connection WHERE workspace_id=? ORDER BY kind", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var raw []connRow
	for rows.Next() {
		r, err := scanConn(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, r)
	}
	rows.Close()
	out := []domain.Connection{}
	for _, r := range raw {
		p, err := s.publicConn(ctx, tx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ConnectionEvents is the append-only history of one connection (kept after it is removed).
func (s *Service) ConnectionEvents(ctx context.Context, c domain.Context, id string) ([]domain.ConnectionEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,connection_id,at_ms,actor_id,kind,detail FROM connection_event WHERE workspace_id=? AND connection_id=? ORDER BY id DESC LIMIT 100", c.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ConnectionEvent{}
	for rows.Next() {
		var e domain.ConnectionEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.ConnectionID, &at, &e.ActorID, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) storeCheck(ctx context.Context, tx *sql.Tx, c domain.Context, conn connRow) (connRow, error) {
	res := collect.CheckRoot(conn.kind, conn.root)
	now := s.nowMS()
	if _, err := tx.ExecContext(ctx, "UPDATE connection SET check_status=?,check_detail=?,checked_ms=? WHERE id=?", res.Status, res.Detail, now, conn.id); err != nil {
		return conn, err
	}
	if err := addConnEvent(ctx, tx, c, conn.id, "checked", map[string]any{"status": res.Status, "files": res.Files, "sampled": res.Sampled}, now); err != nil {
		return conn, err
	}
	conn.status, conn.detail = res.Status, res.Detail
	conn.checked = sql.NullInt64{Int64: now, Valid: true}
	return conn, nil
}

// AddConnection registers a tool's log folder, disabled, and checks it.
func (s *Service) AddConnection(ctx context.Context, c domain.Context, in domain.AddConnection) (domain.Connection, error) {
	return run(s, ctx, c, in.OperationID, "connection_add", in, func(tx *sql.Tx) (domain.Connection, *domain.Issue, error) {
		var zero domain.Connection
		if _, ok := domain.ConnectionKinds[in.Kind]; !ok {
			return zero, nil, domain.Fail("validation_failed", "kind must be claude-code-logs or codex-logs", "kind")
		}
		if err := domain.ValidateRoot(in.Root); err != nil {
			return zero, nil, err
		}
		root := strings.TrimSpace(in.Root)
		if root == "" {
			d, err := collect.DefaultRoot(in.Kind)
			if err != nil {
				return zero, nil, domain.Fail("validation_failed", "Tiimi cannot work out this tool's default folder; give a root", "root")
			}
			root = d
		}
		root = filepath.Clean(root)
		label := strings.TrimSpace(in.Label)
		if label == "" {
			label = map[string]string{"claude-code-logs": "Claude Code session logs", "codex-logs": "Codex session logs"}[in.Kind]
		}
		if len(label) > 80 {
			return zero, nil, domain.Fail("validation_failed", "label is at most 80 characters", "label")
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM connection WHERE workspace_id=? AND kind=?", c.WorkspaceID, in.Kind).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n > 0 {
			return zero, nil, domain.Fail("already_exists", "That tool is already connected; check or remove it instead", "kind")
		}
		id, now := newID(), s.nowMS()
		if _, err := tx.ExecContext(ctx, "INSERT INTO connection(id,workspace_id,kind,label,root,enabled,created_ms,created_by) VALUES(?,?,?,?,?,0,?,?)", id, c.WorkspaceID, in.Kind, label, root, now, c.Actor.ID); err != nil {
			return zero, nil, err
		}
		if err := addConnEvent(ctx, tx, c, id, "added", map[string]any{"kind": in.Kind}, now); err != nil {
			return zero, nil, err
		}
		conn, err := loadConn(ctx, tx, c.WorkspaceID, id)
		if err != nil {
			return zero, nil, err
		}
		if conn, err = s.storeCheck(ctx, tx, c, conn); err != nil {
			return zero, nil, err
		}
		out, err := s.publicConn(ctx, tx, conn)
		return out, nil, err
	})
}

// CheckConnection reads the folder again and records what it found.
func (s *Service) CheckConnection(ctx context.Context, c domain.Context, in domain.ConnectionRef) (domain.Connection, error) {
	return run(s, ctx, c, in.OperationID, "connection_check", in, func(tx *sql.Tx) (domain.Connection, *domain.Issue, error) {
		var zero domain.Connection
		conn, err := loadConn(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if conn, err = s.storeCheck(ctx, tx, c, conn); err != nil {
			return zero, nil, err
		}
		if conn.enabled && conn.status != collect.StatusAvailable {
			// What was working no longer is: stop reading rather than carry on against a changed format.
			if _, err = tx.ExecContext(ctx, "UPDATE connection SET enabled=0 WHERE id=?", conn.id); err != nil {
				return zero, nil, err
			}
			conn.enabled = false
			if err = addConnEvent(ctx, tx, c, conn.id, "disabled", map[string]any{"reason": "check_failed", "status": conn.status}, s.nowMS()); err != nil {
				return zero, nil, err
			}
		}
		out, err := s.publicConn(ctx, tx, conn)
		return out, nil, err
	})
}

// EnableConnection turns collection on. It re-checks first and refuses unless a real usage record was read.
func (s *Service) EnableConnection(ctx context.Context, c domain.Context, in domain.ConnectionRef) (domain.Connection, error) {
	return run(s, ctx, c, in.OperationID, "connection_enable", in, func(tx *sql.Tx) (domain.Connection, *domain.Issue, error) {
		var zero domain.Connection
		conn, err := loadConn(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if conn, err = s.storeCheck(ctx, tx, c, conn); err != nil {
			return zero, nil, err
		}
		if conn.status != collect.StatusAvailable {
			// The check result is saved even though enabling is refused, so the screen can show why.
			out, perr := s.publicConn(ctx, tx, conn)
			if perr != nil {
				return zero, nil, perr
			}
			if cerr := tx.Commit(); cerr != nil {
				return zero, nil, cerr
			}
			return out, nil, domain.FailWith("not_verified", "Tiimi has not confirmed it can read this tool's usage: "+conn.detail, "id", map[string]any{"status": conn.status})
		}
		if !conn.enabled {
			if _, err = tx.ExecContext(ctx, "UPDATE connection SET enabled=1 WHERE id=?", conn.id); err != nil {
				return zero, nil, err
			}
			if err = addConnEvent(ctx, tx, c, conn.id, "enabled", map[string]any{}, s.nowMS()); err != nil {
				return zero, nil, err
			}
			conn.enabled = true
		}
		out, err := s.publicConn(ctx, tx, conn)
		return out, nil, err
	})
}

// DisableConnection stops collection. Cursors and recorded usage are kept.
func (s *Service) DisableConnection(ctx context.Context, c domain.Context, in domain.ConnectionRef) (domain.Connection, error) {
	return run(s, ctx, c, in.OperationID, "connection_disable", in, func(tx *sql.Tx) (domain.Connection, *domain.Issue, error) {
		var zero domain.Connection
		conn, err := loadConn(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if conn.enabled {
			if _, err = tx.ExecContext(ctx, "UPDATE connection SET enabled=0 WHERE id=?", conn.id); err != nil {
				return zero, nil, err
			}
			if err = addConnEvent(ctx, tx, c, conn.id, "disabled", map[string]any{"reason": "requested"}, s.nowMS()); err != nil {
				return zero, nil, err
			}
			conn.enabled = false
		}
		out, err := s.publicConn(ctx, tx, conn)
		return out, nil, err
	})
}

// RemoveConnection deletes the connection and its cursors. Usage already recorded is kept: it is history.
func (s *Service) RemoveConnection(ctx context.Context, c domain.Context, in domain.ConnectionRef) (domain.Connection, error) {
	return run(s, ctx, c, in.OperationID, "connection_remove", in, func(tx *sql.Tx) (domain.Connection, *domain.Issue, error) {
		var zero domain.Connection
		conn, err := loadConn(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		out, err := s.publicConn(ctx, tx, conn)
		if err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM collector_file WHERE connection_id=?", conn.id); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM connection WHERE id=?", conn.id); err != nil {
			return zero, nil, err
		}
		if err = addConnEvent(ctx, tx, c, conn.id, "removed", map[string]any{"kind": conn.kind}, s.nowMS()); err != nil {
			return zero, nil, err
		}
		return out, nil, nil
	})
}

// ScanConnections collects now, for one connection or every enabled one.
func (s *Service) ScanConnections(ctx context.Context, c domain.Context, in domain.ScanRequest) (domain.ScanResult, error) {
	var out domain.ScanResult
	out.Scans = []domain.ConnectionScan{}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return out, err
	}
	q, args := "SELECT "+connCols+" FROM connection WHERE workspace_id=? AND enabled=1 ORDER BY kind", []any{c.WorkspaceID}
	if in.ID != "" {
		conn, err := loadConn(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			tx.Rollback()
			return out, err
		}
		if !conn.enabled {
			tx.Rollback()
			return out, domain.Fail("not_enabled", "Enable the connection before collecting from it", "id")
		}
		q, args = "SELECT "+connCols+" FROM connection WHERE id=?", []any{in.ID}
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		tx.Rollback()
		return out, err
	}
	var conns []connRow
	for rows.Next() {
		r, err := scanConn(rows)
		if err != nil {
			rows.Close()
			tx.Rollback()
			return out, err
		}
		conns = append(conns, r)
	}
	rows.Close()
	tx.Rollback()
	for _, conn := range conns {
		sum, err := s.collectConnection(ctx, conn)
		if err != nil {
			return out, err
		}
		out.Scans = append(out.Scans, domain.ConnectionScan{ConnectionID: conn.id, Kind: conn.kind, Summary: sum})
	}
	return out, nil
}

// CollectEnabled is the background pass: every enabled connection in every workspace. It is what keeps
// usage current without anyone asking; errors are returned for logging and never stop the service.
func (s *Service) CollectEnabled(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT "+connCols+" FROM connection WHERE enabled=1")
	if err != nil {
		return err
	}
	var conns []connRow
	for rows.Next() {
		r, err := scanConn(rows)
		if err != nil {
			rows.Close()
			return err
		}
		conns = append(conns, r)
	}
	rows.Close()
	var first error
	for _, conn := range conns {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := s.collectConnection(ctx, conn); err != nil && first == nil {
			first = err
		}
	}
	return first
}

type boundSession struct{ externalID string }

// collectConnection reads the new lines of every session bound to an attempt for this connection's tool.
func (s *Service) collectConnection(ctx context.Context, conn connRow) (domain.ScanSummary, error) {
	s.collectMu.Lock()
	defer s.collectMu.Unlock()
	sum := domain.ScanSummary{Problems: []string{}, CaughtUp: true}
	harness := domain.ConnectionKinds[conn.kind]
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT external_id FROM attempt_session WHERE workspace_id=? AND harness=? ORDER BY external_id", conn.workspaceID, harness)
	if err != nil {
		return sum, err
	}
	var sessions []boundSession
	for rows.Next() {
		var b boundSession
		if err = rows.Scan(&b.externalID); err != nil {
			rows.Close()
			return sum, err
		}
		sessions = append(sessions, b)
	}
	rows.Close()
	sum.Sessions = len(sessions)
	problem := func(m string) {
		if len(sum.Problems) < 5 {
			sum.Problems = append(sum.Problems, m)
		}
	}
	for _, b := range sessions {
		if ctx.Err() != nil {
			return sum, ctx.Err()
		}
		if !collect.ValidSessionID(b.externalID) {
			problem("A bound session has an id that cannot name a log file, so its log is not read.")
			continue
		}
		found, err := s.collectSession(ctx, conn, b.externalID, &sum, problem)
		if err != nil {
			return sum, err
		}
		if found {
			sum.Found++
		}
	}
	raw, _ := json.Marshal(sum)
	_, err = s.db.ExecContext(ctx, "UPDATE connection SET last_scan_ms=?,last_scan=? WHERE id=?", s.nowMS(), string(raw), conn.id)
	return sum, err
}

func (s *Service) collectSession(ctx context.Context, conn connRow, session string, sum *domain.ScanSummary, problem func(string)) (bool, error) {
	var path, stateRaw string
	var offset int64
	err := s.db.QueryRowContext(ctx, "SELECT path,offset,state FROM collector_file WHERE connection_id=? AND session_external_id=?", conn.id, session).Scan(&path, &offset, &stateRaw)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if !known {
		p, ok := collect.Locate(conn.kind, conn.root, session)
		if !ok {
			return false, nil // the log is not there (yet): nothing to read, nothing wrong
		}
		path, offset, stateRaw = p, 0, "{}"
	}
	cur := collect.Cursor{}
	_ = json.Unmarshal([]byte(stateRaw), &cur)
	cur.Offset = offset
	for batch := 0; batch < maxBatchesPerSession; batch++ {
		res, err := collect.Scan(conn.kind, path, cur, session)
		if err != nil {
			problem("A session log could not be read: " + errText(err))
			return true, nil
		}
		advanced := res.Next.Offset != cur.Offset || res.Next.Model != cur.Model || res.Next.SessionID != cur.SessionID
		if err = s.commitBatch(ctx, conn, session, path, res, sum); err != nil {
			return true, err
		}
		cur = res.Next
		if !res.More {
			return true, nil
		}
		if !advanced {
			return true, nil
		}
	}
	sum.CaughtUp = false
	return true, nil
}

func errText(err error) string { return strings.ReplaceAll(err.Error(), "\n", " ") }

// commitBatch records one scan's observations and moves the cursor in one transaction, so a crash
// can neither lose usage nor leave the cursor ahead of what was recorded.
func (s *Service) commitBatch(ctx context.Context, conn connRow, session, path string, res collect.Result, sum *domain.ScanSummary) error {
	if res.Lines == 0 && len(res.Observations) == 0 {
		return nil // nothing new: no write, so an idle pass costs no disk
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The connection must still be enabled: a person may have switched it off or removed it meanwhile.
	var enabled int
	if err = tx.QueryRowContext(ctx, "SELECT enabled FROM connection WHERE id=?", conn.id).Scan(&enabled); err != nil || enabled != 1 {
		return nil
	}
	sys, err := s.systemContext(ctx, tx, conn.workspaceID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	created := false
	for _, o := range res.Observations {
		if seen[o.SourceEventID] {
			continue // a reply written on several lines while it streamed
		}
		seen[o.SourceEventID] = true
		sum.Observations++
		rec, err := s.recordUsage(ctx, tx, sys, domain.RecordUsage{
			Source: o.Source, SourceEventID: o.SourceEventID, Harness: o.Harness, Provider: o.Provider, Model: o.Model,
			SessionExternalID: session, RequestID: o.RequestID, OccurredAt: o.At.Format(time.RFC3339Nano), Shape: o.Shape, Usage: o.Usage, Raw: o.Raw,
		})
		if err != nil {
			var de *domain.Error
			if errors.As(err, &de) {
				sum.Rejected++
				continue
			}
			return err
		}
		switch {
		case rec.Duplicate:
			sum.Duplicate++
		case rec.Created:
			sum.Created++
			created = true
			if rec.Event.Attribution == domain.AttributionUnattributed {
				sum.Unattributed++
			}
		default:
			sum.Deduplicated++
			created = true
		}
	}
	sum.Lines += res.Lines
	sum.Skipped += res.Skipped
	state, _ := json.Marshal(res.Next)
	if _, err = tx.ExecContext(ctx, `INSERT INTO collector_file(connection_id,session_external_id,path,offset,state,lines_read,observations,updated_ms) VALUES(?,?,?,?,?,?,?,?)
 ON CONFLICT(connection_id,session_external_id) DO UPDATE SET path=excluded.path,offset=excluded.offset,state=excluded.state,lines_read=lines_read+excluded.lines_read,observations=observations+excluded.observations,updated_ms=excluded.updated_ms`,
		conn.id, session, path, res.Next.Offset, string(state), res.Lines, len(seen), s.nowMS()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if created {
		s.feed.notify()
	}
	return nil
}
