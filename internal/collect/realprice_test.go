package collect

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/pricing"
)

// TestRealLogsPrice runs only when TIIMI_REAL_LOGS=1: it prices the usage in this machine's real logs
// with the shipped rate card and reports coverage (counts only, never amounts or content).
func TestRealLogsPrice(t *testing.T) {
	if os.Getenv("TIIMI_REAL_LOGS") != "1" {
		t.Skip("set TIIMI_REAL_LOGS=1 to check against this machine's real logs")
	}
	rates := pricing.Default().Rates
	for _, kind := range []string{KindClaudeLogs, KindCodexLogs} {
		root, _ := DefaultRoot(kind)
		pattern := filepath.Join(root, "*", "*.jsonl")
		if kind == KindCodexLogs {
			pattern = filepath.Join(root, "*", "*", "*", "rollout-*.jsonl")
		}
		files, _ := filepath.Glob(pattern)
		status := map[string]int{}
		missingModel := map[string]int{}
		modes := 0
		seen := map[string]bool{}
		for _, f := range files {
			cur := Cursor{}
			for {
				res, err := Scan(kind, f, cur, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range res.Observations {
					if seen[o.RequestID] {
						continue
					}
					seen[o.RequestID] = true
					tok, err := domain.NormalizeUsage(o.Shape, o.Usage)
					if err != nil {
						continue
					}
					if pricing.Modifier(o.Usage) != "" {
						modes++
						status["unpriced: mode not modelled"]++
						continue
					}
					rate := pricing.Find(rates, o.Provider, o.Model, o.At)
					if rate == nil {
						status["unpriced: no rate"]++
						missingModel[o.Model]++
						continue
					}
					q := pricing.Estimate(*rate, pricing.Tokens{FreshInput: tok.FreshInput, CacheRead: tok.CacheRead, CacheWrite5m: tok.CacheWrite5m, CacheWrite1h: tok.CacheWrite1h, Output: tok.Output})
					status[q.Status]++
				}
				cur = res.Next
				if !res.More {
					break
				}
			}
		}
		var names []string
		for m := range missingModel {
			names = append(names, m)
		}
		sort.Strings(names)
		t.Logf("%s: distinct requests=%d statuses=%v models without a rate=%v non-standard modes=%d", kind, len(seen), status, names, modes)
		if status["unpriced: no rate"] > 0 {
			t.Errorf("%s: %d requests use models with no rate on the card: %v", kind, status["unpriced: no rate"], names)
		}
	}
}
