package app

import (
	"context"
	"database/sql"
	"errors"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
	"path/filepath"
	"sync"
	"testing"
)

func setup(t *testing.T) (*Service, domain.Context, *sql.DB) {
	t.Helper()
	db, e := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db)
	c, e := s.Bootstrap()
	if e != nil {
		t.Fatal(e)
	}
	return s, c, db
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var d *domain.Error
	if !errors.As(e, &d) || d.Code != want {
		t.Fatalf("want %s, got %v", want, e)
	}
}
func TestAtomicReceiptsRevisionSearch(t *testing.T) {
	s, c, db := setup(t)
	ctx := context.Background()
	in := domain.Create{OperationID: "create-001", Title: "Fix login timeout", Description: "Session expires"}
	first, e := s.Create(ctx, c, in)
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.Create(ctx, c, in)
	if e != nil || again.ID != first.ID {
		t.Fatalf("retry: %+v %v", again, e)
	}
	in.Title = "Different"
	_, e = s.Create(ctx, c, in)
	code(t, e, "operation_conflict")
	title := "Renew authentication"
	updated, e := s.Update(ctx, c, domain.Update{OperationID: "update-001", ID: first.ID, ExpectedRevision: 1, Title: &title})
	if e != nil || updated.Revision != 2 {
		t.Fatal(updated, e)
	}
	_, e = s.Update(ctx, c, domain.Update{OperationID: "update-002", ID: first.ID, ExpectedRevision: 1, Title: &title})
	code(t, e, "revision_conflict")
	for _, tc := range []struct {
		text  string
		count int
	}{{"login", 0}, {"authentication", 1}, {"TI-1", 1}, {`" OR *`, 0}} {
		r, e := s.Search(ctx, c, domain.Query{Text: tc.text})
		if e != nil || len(r.Issues) != tc.count {
			t.Fatalf("search %q: %+v %v", tc.text, r, e)
		}
	}
	changes, e := s.Changes(ctx, c, 0)
	if e != nil || len(changes) != 2 {
		t.Fatal(changes, e)
	}
	bad := c
	bad.WorkspaceID = "other"
	_, e = s.Get(ctx, bad, first.ID)
	code(t, e, "permission_denied")
	// A failed history insert must roll back issue, FTS and receipt together.
	if _, e = db.Exec("CREATE TRIGGER reject_history BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'test failure'); END"); e != nil {
		t.Fatal(e)
	}
	_, e = s.Create(ctx, c, domain.Create{OperationID: "rollback-001", Title: "rollback marker"})
	if e == nil {
		t.Fatal("expected transaction failure")
	}
	r, e := s.Search(ctx, c, domain.Query{Text: "marker"})
	if e != nil || len(r.Issues) != 0 {
		t.Fatal(r, e)
	}
}
func TestConcurrentEditsOneWinner(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	i, e := s.Create(ctx, c, domain.Create{OperationID: "create-001", Title: "Original"})
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, op := range []string{"update-001", "update-002"} {
		wg.Add(1)
		go func(op string) {
			defer wg.Done()
			title := op
			_, e := s.Update(ctx, c, domain.Update{OperationID: op, ID: i.ID, ExpectedRevision: 1, Title: &title})
			errs <- e
		}(op)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for e := range errs {
		if e == nil {
			wins++
		} else {
			code(t, e, "revision_conflict")
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
}
func TestRestartAndSchemaGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.db")
	db, e := sqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s := New(db)
	c, e := s.Bootstrap()
	if e != nil {
		t.Fatal(e)
	}
	i, e := s.Create(context.Background(), c, domain.Create{OperationID: "create-001", Title: "Persistent"})
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	db, e = sqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s = New(db)
	restored, e := s.Bootstrap()
	if e != nil || restored != c {
		t.Fatal(restored, e)
	}
	got, e := s.Get(context.Background(), c, i.ID)
	if e != nil || got.Title != "Persistent" {
		t.Fatal(got, e)
	}
	db.Exec("PRAGMA user_version=99")
	db.Close()
	if db, e = sqlite.Open(path); e == nil {
		db.Close()
		t.Fatal("new schema accepted")
	}
}
func TestAgentTriageAndBounds(t *testing.T) {
	s, c, db := setup(t)
	_, e := db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('agent',?,'agent')", c.WorkspaceID)
	if e != nil {
		t.Fatal(e)
	}
	c.Actor = domain.Actor{ID: "agent", Kind: "agent"}
	i, e := s.Create(context.Background(), c, domain.Create{OperationID: "agent-001", Title: "Discovery"})
	if e != nil || i.Status != "triage" || i.CreatorID != "agent" || i.OwnerID != nil {
		t.Fatal(i, e)
	}
	_, e = s.Search(context.Background(), c, domain.Query{Limit: 101})
	code(t, e, "validation_failed")
}
