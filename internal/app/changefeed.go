package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// feed wakes waiting subscribers after a commit. It carries no data: a subscriber
// re-reads the durable change history, so a missed or spurious wake-up is harmless and a
// subscriber that was away simply resumes from its cursor.
type feed struct {
	mu     sync.Mutex
	ch     chan struct{}
	closed chan struct{}
	once   sync.Once
}

func newFeed() *feed { return &feed{ch: make(chan struct{}), closed: make(chan struct{})} }

// subscribe returns a channel closed by the next notify. Subscribe before reading, so a
// commit between the read and the wait still wakes the subscriber.
func (f *feed) subscribe() <-chan struct{} {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ch
}

func (f *feed) notify() {
	if f == nil {
		return
	}
	f.mu.Lock()
	close(f.ch)
	f.ch = make(chan struct{})
	f.mu.Unlock()
}

func (f *feed) done() <-chan struct{} {
	if f == nil {
		return nil
	}
	return f.closed
}

// Close releases every waiting subscriber immediately (service shutdown).
func (s *Service) Close() {
	if s.feed != nil {
		s.feed.once.Do(func() { close(s.feed.closed) })
	}
}

// MaxWait bounds a single change wait.
const MaxWait = 25 * time.Second

// Info reports identity facts for the handshake.
func (s *Service) Info(ctx context.Context) (epoch string, schemaVersion int, err error) {
	if err = s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='epoch'").Scan(&epoch); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schemaVersion)
	return
}

func (s *Service) readChanges(ctx context.Context, c domain.Context, after int64, epoch string) (domain.ChangeBatch, error) {
	out := domain.ChangeBatch{Changes: []domain.Change{}}
	if after < 0 {
		return out, domain.Fail("validation_failed", "Cursor must be nonnegative", "after")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = authorize(ctx, tx, c); e != nil {
		return out, e
	}
	if e = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='epoch'").Scan(&out.Epoch); e != nil {
		return out, e
	}
	if epoch != "" && epoch != out.Epoch {
		return out, domain.Fail("cursor_reset", "The workspace database was replaced; reload current data and continue from the new head", "epoch")
	}
	if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(h.cursor),0) FROM history h JOIN issue i ON i.id=h.issue_id WHERE i.workspace_id=?", c.WorkspaceID).Scan(&out.Head); e != nil {
		return out, e
	}
	if after > out.Head {
		return out, domain.Fail("cursor_reset", "Cursor is ahead of this workspace's history (restored or replaced data); reload current data and continue from the head", "after")
	}
	rows, e := tx.QueryContext(ctx, "SELECT h.cursor,h.issue_id,h.revision,h.actor_id FROM history h JOIN issue i ON i.id=h.issue_id WHERE i.workspace_id=? AND h.cursor>? ORDER BY h.cursor LIMIT 101", c.WorkspaceID, after)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var ev domain.Change
		if e = rows.Scan(&ev.Cursor, &ev.IssueID, &ev.Revision, &ev.ActorID); e != nil {
			return out, e
		}
		out.Changes = append(out.Changes, ev)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if len(out.Changes) > 100 {
		out.Changes, out.HasMore = out.Changes[:100], true
	}
	return out, nil
}

// Changes returns up to 100 committed changes after a cursor.
func (s *Service) Changes(ctx context.Context, c domain.Context, after int64) ([]domain.Change, error) {
	b, e := s.readChanges(ctx, c, after, "")
	return b.Changes, e
}

// WaitChanges is the subscription primitive: it returns committed changes after `after`,
// waiting up to `wait` (capped at MaxWait) for one if none exist yet. An empty result at
// the deadline is normal; the caller simply asks again with the same cursor. epoch, when
// given, must match the current database or the cursor is rejected as reset.
func (s *Service) WaitChanges(ctx context.Context, c domain.Context, after int64, epoch string, wait time.Duration) (domain.ChangeBatch, error) {
	if wait > MaxWait {
		wait = MaxWait
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		wake := s.feed.subscribe()
		b, e := s.readChanges(ctx, c, after, epoch)
		if e != nil || len(b.Changes) > 0 || wait <= 0 {
			return b, e
		}
		select {
		case <-wake:
		case <-deadline.C:
			return b, nil
		case <-s.feed.done():
			return b, domain.Fail("service_stopping", "The service is shutting down; reconnect when it is running", "")
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return b, nil
			}
			return b, ctx.Err()
		}
	}
}
