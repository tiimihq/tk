package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

// Explicit opt-in: generates a disposable 10k-issue store and 100k usage fixture.
// Usage records are synthetic input for B031, not an implemented usage ledger.
func TestP0PerformanceFixture(t *testing.T) {
	dir := os.Getenv("TIIMI_PERF_DIR")
	if dir == "" {
		t.Skip("set TIIMI_PERF_DIR to a new empty fixture directory")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, e := sqlite.Open(filepath.Join(dir, "workspace.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db)
	c, e := s.Bootstrap()
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	start := time.Now()
	for n := 0; n < 10000; n++ {
		_, e = s.Create(ctx, c, domain.Create{OperationID: fmt.Sprintf("fixture-%06d", n), Title: fmt.Sprintf("Engineering issue %05d authentication", n), Description: "Synthetic performance fixture; no real execution or usage"})
		if e != nil {
			t.Fatal(e)
		}
	}
	seedMS := time.Since(start).Milliseconds()
	durations := make([]float64, 100)
	for n := range durations {
		start = time.Now()
		r, e := s.Search(ctx, c, domain.Query{Text: "authentication", Limit: 50})
		if e != nil || len(r.Issues) != 50 || !r.HasMore {
			t.Fatal(r, e)
		}
		durations[n] = float64(time.Since(start).Microseconds()) / 1000
	}
	sort.Float64s(durations)
	f, e := os.Create(filepath.Join(dir, "usage.synthetic.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	encoder := json.NewEncoder(f)
	for n := 0; n < 100000; n++ {
		if e = encoder.Encode(map[string]any{"fixture": true, "source": "synthetic-p0", "eventId": fmt.Sprintf("event-%06d", n), "sessionId": fmt.Sprintf("session-%04d", n/100), "inputTokens": 100 + n%100, "outputTokens": 10 + n%10, "billing": nil, "coverage": "synthetic"}); e != nil {
			t.Fatal(e)
		}
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	report := map[string]any{"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "issues": 10000, "syntheticUsageRows": 100000, "seedMilliseconds": seedMS, "searchSamplesMs": durations, "searchP95Ms": durations[94], "scope": "Go service query only; excludes transport, renderer and native launch"}
	raw, _ := json.MarshalIndent(report, "", "  ")
	if e = os.WriteFile(filepath.Join(dir, "performance.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	t.Log(string(raw))
}
