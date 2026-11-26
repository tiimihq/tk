package collect

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

// TestRealLogsParse runs only when TIIMI_REAL_LOGS=1. It reads this machine's actual Claude Code and
// Codex logs (read-only, counts only printed) and proves the parsers and the ledger's normalization
// agree with what the tools really write today. It records nothing and prints no content.
func TestRealLogsParse(t *testing.T) {
	if os.Getenv("TIIMI_REAL_LOGS") != "1" {
		t.Skip("set TIIMI_REAL_LOGS=1 to check against this machine's real logs")
	}
	for _, kind := range []string{KindClaudeLogs, KindCodexLogs} {
		root, _ := DefaultRoot(kind)
		c := CheckRoot(kind, root)
		t.Logf("%s: status=%s files=%d sampled=%d", kind, c.Status, c.Files, c.Sampled)
		if c.Status == StatusNotFound {
			continue
		}
		pattern := filepath.Join(root, "*", "*.jsonl")
		if kind == KindCodexLogs {
			pattern = filepath.Join(root, "*", "*", "*", "rollout-*.jsonl")
		}
		files, _ := filepath.Glob(pattern)
		type fm struct {
			p string
			m int64
		}
		var all []fm
		for _, f := range files {
			if i, err := os.Stat(f); err == nil {
				all = append(all, fm{f, i.ModTime().UnixNano()})
			}
		}
		sort.Slice(all, func(i, j int) bool { return all[i].m > all[j].m })
		obs, rejected, bad := 0, 0, 0
		unknown := map[string]int{}
		ids := map[string]bool{}
		for n, f := range all {
			if n >= 15 {
				break
			}
			cur := Cursor{}
			for {
				res, err := Scan(kind, f.p, cur, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range res.Observations {
					obs++
					ids[o.RequestID] = true
					tok, err := domain.NormalizeUsage(o.Shape, o.Usage)
					if err != nil || !tok.Known() {
						rejected++
						continue
					}
					for _, cat := range domain.Categories {
						switch cat {
						case "freshInput":
							if tok.FreshInput == nil {
								unknown[cat]++
							}
						case "cacheRead":
							if tok.CacheRead == nil {
								unknown[cat]++
							}
						case "cacheWrite5m":
							if tok.CacheWrite5m == nil {
								unknown[cat]++
							}
						case "cacheWrite1h":
							if tok.CacheWrite1h == nil {
								unknown[cat]++
							}
						case "output":
							if tok.Output == nil {
								unknown[cat]++
							}
						}
					}
					if o.SessionID == "" || o.Model == "" || !ValidSessionID(o.SessionID) {
						bad++
					}
				}
				cur = res.Next
				if !res.More {
					break
				}
			}
		}
		t.Logf("%s: observations=%d distinct request ids=%d rejected by the ledger=%d missing session/model=%d unknown categories=%v", kind, obs, len(ids), rejected, bad, unknown)
		if obs == 0 {
			t.Errorf("%s: no usage read from the most recent logs", kind)
		}
		if rejected > 0 {
			t.Errorf("%s: %d observations were not accepted by the ledger's normalizer", kind, rejected)
		}
	}
}
