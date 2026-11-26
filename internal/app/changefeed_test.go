package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func TestWaitReturnsExistingChangesImmediately(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	s.Create(ctx, c, domain.Create{OperationID: "create-001", Title: "one"})
	start := time.Now()
	b, err := s.WaitChanges(ctx, c, 0, "", 10*time.Second)
	if err != nil || len(b.Changes) != 1 || b.Head != 1 || len(b.Epoch) != 32 || time.Since(start) > time.Second {
		t.Fatalf("%+v %v %v", b, err, time.Since(start))
	}
}

// A commit landing between a subscriber's read and its wait must still wake it.
func TestNoLostWakeupUnderRace(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	var cursor int64
	for i := 0; i < 40; i++ {
		got := make(chan domain.ChangeBatch, 1)
		go func(after int64) {
			b, _ := s.WaitChanges(ctx, c, after, "", 5*time.Second)
			got <- b
		}(cursor)
		if i%2 == 0 {
			time.Sleep(time.Duration(i%5) * time.Millisecond) // vary the interleaving
		}
		if _, err := s.Create(ctx, c, domain.Create{OperationID: fmt.Sprintf("race-%05d", i), Title: "race"}); err != nil {
			t.Fatal(err)
		}
		select {
		case b := <-got:
			if len(b.Changes) == 0 {
				t.Fatalf("iteration %d: waiter returned empty after a commit", i)
			}
			cursor = b.Changes[len(b.Changes)-1].Cursor
		case <-time.After(3 * time.Second):
			t.Fatalf("iteration %d: lost wake-up", i)
		}
	}
}

func TestChangePagination(t *testing.T) {
	s, c, _ := setup(t)
	ctx := context.Background()
	for i := 0; i < 105; i++ {
		if _, err := s.Create(ctx, c, domain.Create{OperationID: fmt.Sprintf("page-%05d", i), Title: "p"}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.WaitChanges(ctx, c, 0, "", 0)
	if err != nil || len(first.Changes) != 100 || !first.HasMore || first.Head != 105 {
		t.Fatalf("%d %v %d %v", len(first.Changes), first.HasMore, first.Head, err)
	}
	rest, _ := s.WaitChanges(ctx, c, first.Changes[99].Cursor, first.Epoch, 0)
	if len(rest.Changes) != 5 || rest.HasMore || rest.Changes[0].Cursor != 101 {
		t.Fatalf("%+v", rest)
	}
	if plain, _ := s.Changes(ctx, c, 0); len(plain) != 100 {
		t.Fatal("plain Changes page size changed")
	}
}

func TestCursorResetOnEpochOrFutureCursor(t *testing.T) {
	s, c, db := setup(t)
	ctx := context.Background()
	s.Create(ctx, c, domain.Create{OperationID: "create-001", Title: "x"})
	b, _ := s.WaitChanges(ctx, c, 0, "", 0)
	if _, err := s.WaitChanges(ctx, c, b.Head, b.Epoch, 0); err != nil {
		t.Fatalf("valid cursor rejected: %v", err)
	}
	_, err := s.WaitChanges(ctx, c, b.Head+1, b.Epoch, 0)
	code(t, err, "cursor_reset")
	_, err = s.Changes(ctx, c, b.Head+7)
	code(t, err, "cursor_reset")
	// The epoch rotating (a restored or replaced database) invalidates every old cursor.
	if _, err = db.Exec("UPDATE meta SET value='rotated' WHERE key='epoch'"); err != nil {
		t.Fatal(err)
	}
	_, err = s.WaitChanges(ctx, c, b.Head, b.Epoch, 0)
	code(t, err, "cursor_reset")
	fresh, err := s.WaitChanges(ctx, c, 0, "", 0)
	if err != nil || fresh.Epoch != "rotated" || len(fresh.Changes) != 1 {
		t.Fatalf("%+v %v", fresh, err)
	}
	_, err = s.WaitChanges(ctx, c, -1, "", 0)
	code(t, err, "validation_failed")
}

func TestCloseReleasesWaiters(t *testing.T) {
	s, c, _ := setup(t)
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.WaitChanges(context.Background(), c, 0, "", 20*time.Second)
			errs <- err
		}()
	}
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	s.Close()
	s.Close() // idempotent
	wg.Wait()
	close(errs)
	for err := range errs {
		code(t, err, "service_stopping")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("waiters were not released promptly")
	}
}

func TestWaitRespectsCallerCancellationAndCap(t *testing.T) {
	s, c, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := s.WaitChanges(ctx, c, 0, "", 20*time.Second); done <- err }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled wait reported success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait ignored cancellation")
	}
	if MaxWait > 30*time.Second {
		t.Fatal("wait cap must stay below the transport timeout")
	}
}

func TestImportWakesSubscribers(t *testing.T) {
	s, c, _, _ := importSetup(t)
	f := newFixture(t)
	got := make(chan domain.ChangeBatch, 1)
	go func() { b, _ := s.WaitChanges(context.Background(), c, 0, "", 5*time.Second); got <- b }()
	time.Sleep(100 * time.Millisecond)
	if _, err := s.ImportLegacy(context.Background(), c, domain.LegacyImportRequest{SourceHome: f.home}); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-got:
		if len(b.Changes) != 4 {
			t.Fatalf("%+v", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("import did not wake the subscriber")
	}
}
