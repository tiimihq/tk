package domain

import (
	"errors"
	"testing"
	"time"
)

func eq(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: got %v, want %d", name, got, want)
	}
}

func unknown(t *testing.T, name string, got *int64) {
	t.Helper()
	if got != nil {
		t.Errorf("%s: got %d, want unknown (nil), not a number", name, *got)
	}
}

func TestEachProvidersSemanticsBecomeCanonicalCategories(t *testing.T) {
	// Anthropic: input is fresh only; cache reads and writes are separate; the write splits by lifetime.
	a, err := NormalizeUsage("anthropic", map[string]any{"input_tokens": 100.0, "cache_read_input_tokens": 5000.0, "cache_creation_input_tokens": 800.0,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 300.0, "ephemeral_1h_input_tokens": 500.0}, "output_tokens": 250.0})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "fresh", a.FreshInput, 100)
	eq(t, "cache read", a.CacheRead, 5000)
	eq(t, "5m write", a.CacheWrite5m, 300)
	eq(t, "1h write", a.CacheWrite1h, 500)
	eq(t, "output", a.Output, 250)
	// Without a split, Anthropic's default lifetime is five minutes.
	a, _ = NormalizeUsage("anthropic", map[string]any{"input_tokens": 10.0, "cache_creation_input_tokens": 40.0, "output_tokens": 1.0})
	eq(t, "unsplit write is 5m", a.CacheWrite5m, 40)
	unknown(t, "no 1h", a.CacheWrite1h)

	// OpenAI/Codex: input INCLUDES the cached part, so fresh is input minus cached. Adding the two
	// would count the cached tokens twice.
	o, err := NormalizeUsage("openai", map[string]any{"input_tokens": 1000.0, "input_tokens_details": map[string]any{"cached_tokens": 600.0},
		"output_tokens": 300.0, "output_tokens_details": map[string]any{"reasoning_tokens": 120.0}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "fresh = input - cached", o.FreshInput, 400)
	eq(t, "cache read", o.CacheRead, 600)
	eq(t, "output", o.Output, 300)
	eq(t, "reasoning is informational", o.Reasoning, 120)
	// Reasoning is inside output: no total may add it again.
	tot := NewTotals()
	tot.add(RollupEvent{ID: "x", Tokens: o})
	if tot.Output != 300 || tot.Reasoning != 120 || tot.TotalInput() != 1000 {
		t.Fatalf("%+v", tot)
	}
	// When the provider does not say how much was cached, fresh input is unknown, never the whole input.
	o, _ = NormalizeUsage("openai", map[string]any{"input_tokens": 1000.0, "output_tokens": 5.0})
	unknown(t, "fresh with no cached figure", o.FreshInput)
	unknown(t, "cache read with no figure", o.CacheRead)
	// An inconsistent source (cached > input) yields unknown rather than a negative number.
	o, _ = NormalizeUsage("openai", map[string]any{"input_tokens": 100.0, "input_tokens_details": map[string]any{"cached_tokens": 900.0}, "output_tokens": 1.0})
	unknown(t, "fresh from an inconsistent source", o.FreshInput)

	// tk's legacy events fold cache writes into inputTokens: without the exact split, fresh stays unknown.
	p, err := NormalizeUsage("paperclip", map[string]any{"inputTokens": 900.0, "cachedInputTokens": 4000.0, "outputTokens": 200.0})
	if err != nil {
		t.Fatal(err)
	}
	unknown(t, "fresh (folded with cache writes)", p.FreshInput)
	eq(t, "cache read", p.CacheRead, 4000)
	eq(t, "output", p.Output, 200)
	// ...and the exact split is used when the event carries it.
	p, _ = NormalizeUsage("paperclip", map[string]any{"inputTokens": 900.0, "tokens": map[string]any{"freshInput": 100.0, "cacheRead": 4000.0, "cacheWrite5m": 300.0, "cacheWrite1h": 500.0, "output": 200.0}})
	eq(t, "exact fresh", p.FreshInput, 100)
	eq(t, "exact 1h", p.CacheWrite1h, 500)

	// Canonical passes through; zero is a known zero, absent is unknown.
	c, err := NormalizeUsage("canonical", map[string]any{"freshInput": 0.0, "output": 7.0})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "a known zero", c.FreshInput, 0)
	unknown(t, "an absent category", c.CacheRead)
}

// ACP reports how full the context window is, not how much was spent. Recording it as usage
// would invent consumption, so it is refused outright.
func TestContextOccupancyIsNotConsumption(t *testing.T) {
	for _, shape := range []string{"acp-context", "acp"} {
		_, err := NormalizeUsage(shape, map[string]any{"used": 50000.0, "size": 200000.0})
		var de *Error
		if !errors.As(err, &de) || de.Code != "not_consumption" {
			t.Errorf("%s: %v", shape, err)
		}
	}
}

func TestNormalizationRefusesWhatCannotBeTrusted(t *testing.T) {
	bad := map[string]struct {
		shape string
		raw   map[string]any
	}{
		"unknown shape":            {"gemini-magic", map[string]any{"output": 1.0}},
		"nothing reported":         {"canonical", map[string]any{}},
		"negative":                 {"canonical", map[string]any{"output": -5.0}},
		"fractional":               {"canonical", map[string]any{"output": 1.5}},
		"absurd":                   {"canonical", map[string]any{"output": 1e15}},
		"reasoning exceeds output": {"canonical", map[string]any{"output": 10.0, "reasoning": 50.0}},
		"strings are not counts":   {"canonical", map[string]any{"output": "12"}},
	}
	for name, c := range bad {
		if _, err := NormalizeUsage(c.shape, c.raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheSameProviderRequestHasOneIdentityWhoeverReportsIt(t *testing.T) {
	at := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	tok := Tokens{Output: i64(100)}
	// Two sources that both know the provider's request id agree, whatever else differs.
	a := CanonicalKey("anthropic", "req_01ABC", "claude-code", "sess-1", at, "m", tok, "tk", "e1")
	b := CanonicalKey("Anthropic", " req_01ABC ", "t3", "thread-9", at.Add(time.Hour), "m2", Tokens{Output: i64(1)}, "t3", "e2")
	if a != b {
		t.Fatalf("%s vs %s", a, b)
	}
	// Different providers can reuse an id: they are different requests.
	if a == CanonicalKey("openai", "req_01ABC", "", "", at, "m", tok, "tk", "e1") {
		t.Fatal("a request id is only unique within its provider")
	}
	// Without a request id, the same session, time, model and numbers identify it...
	x := CanonicalKey("", "", "claude-code", "sess-1", at, "m", tok, "tk", "e1")
	y := CanonicalKey("", "", "claude-code", "sess-1", at, "m", tok, "t3", "e2")
	if x != y {
		t.Fatal("two sources seeing the same session event must agree")
	}
	// ...and anything that differs is a different event.
	for name, other := range map[string]string{
		"session": CanonicalKey("", "", "claude-code", "sess-2", at, "m", tok, "tk", "e1"),
		"time":    CanonicalKey("", "", "claude-code", "sess-1", at.Add(time.Millisecond), "m", tok, "tk", "e1"),
		"model":   CanonicalKey("", "", "claude-code", "sess-1", at, "m2", tok, "tk", "e1"),
		"numbers": CanonicalKey("", "", "claude-code", "sess-1", at, "m", Tokens{Output: i64(101)}, "tk", "e1"),
		"harness": CanonicalKey("", "", "codex", "sess-1", at, "m", tok, "tk", "e1"),
	} {
		if other == x {
			t.Errorf("a different %s must be a different event", name)
		}
	}
	// With nothing to match on, an observation stands alone: it is never merged by accident.
	if CanonicalKey("", "", "", "", at, "m", tok, "tk", "e1") == CanonicalKey("", "", "", "", at, "m", tok, "t3", "e1") {
		t.Fatal("observations with no shared identity were merged")
	}
	// Unknown is not zero in the vector, so a missing category cannot match a zero.
	if (Tokens{Output: i64(5)}).Vector() == (Tokens{Output: i64(5), FreshInput: i64(0)}).Vector() {
		t.Fatal("unknown and zero must fingerprint differently")
	}
}

func ev(id, session string, inclusive bool, out int64) RollupEvent {
	return RollupEvent{ID: id, SessionID: session, Inclusive: inclusive, Tokens: Tokens{Output: i64(out), FreshInput: i64(out * 2)}}
}

func TestAParentsInclusiveUsageIsNotSummedWithItsChildren(t *testing.T) {
	parents := map[string]string{"parent": "", "childA": "parent", "childB": "parent", "grand": "childA"}
	// Without an inclusive report, everything counts once.
	all := []RollupEvent{ev("p1", "parent", false, 10), ev("a1", "childA", false, 20), ev("b1", "childB", false, 30), ev("g1", "grand", false, 5)}
	tot, contained := Rollup(all, parents)
	if tot.Output != 65 || tot.Events != 4 || tot.Contained != 0 || len(contained) != 0 || tot.FreshInput != 130 {
		t.Fatalf("%+v", tot)
	}
	// The parent's inclusive report already contains its children and its own requests: counted once.
	withIncl := append(append([]RollupEvent{}, all...), ev("pi", "parent", true, 100))
	tot, contained = Rollup(withIncl, parents)
	if tot.Output != 100 || tot.Events != 1 || tot.Contained != 4 {
		t.Fatalf("a parent's inclusive usage was summed with its children: %+v", tot)
	}
	for _, id := range []string{"p1", "a1", "b1", "g1"} {
		if !contained[id] {
			t.Errorf("%s should be reported as contained, not dropped silently", id)
		}
	}
	if contained["pi"] {
		t.Error("the inclusive event itself is the one that counts")
	}
	// An inclusive report on one child contains only that child's subtree; siblings still count.
	tot, contained = Rollup([]RollupEvent{ev("p1", "parent", false, 10), ev("ai", "childA", true, 50), ev("g1", "grand", false, 5), ev("b1", "childB", false, 30)}, parents)
	if tot.Output != 10+50+30 || tot.Contained != 1 || !contained["g1"] {
		t.Fatalf("%+v %v", tot, contained)
	}
	// An attempt-level inclusive report (no session) covers everything beneath it.
	tot, _ = Rollup(append(append([]RollupEvent{}, all...), ev("whole", "", true, 500)), parents)
	if tot.Output != 500 || tot.Contained != 4 {
		t.Fatalf("%+v", tot)
	}
	// Usage in a session the parent map does not know is still counted, never dropped.
	tot, _ = Rollup([]RollupEvent{ev("o1", "mystery", false, 7), ev("r1", "", false, 3)}, parents)
	if tot.Output != 10 || tot.Events != 2 {
		t.Fatalf("%+v", tot)
	}
	// A nested inclusive report inside an already-contained subtree is contained too, not added.
	tot, _ = Rollup([]RollupEvent{ev("top", "parent", true, 100), ev("inner", "childA", true, 40)}, parents)
	if tot.Output != 100 || tot.Events != 1 {
		t.Fatalf("%+v", tot)
	}
	// Self-parent and unknown-parent entries cannot loop or lose events.
	tot, _ = Rollup([]RollupEvent{ev("s", "loop", false, 4)}, map[string]string{"loop": "loop", "lost": "gone"})
	if tot.Output != 4 {
		t.Fatalf("%+v", tot)
	}
}

func TestTotalsNeverMistakeUnknownForZero(t *testing.T) {
	events := []RollupEvent{
		{ID: "1", Tokens: Tokens{FreshInput: i64(10), Output: i64(5)}},                    // no cache figures
		{ID: "2", Tokens: Tokens{FreshInput: i64(20), CacheRead: i64(0), Output: i64(6)}}, // cache read is a known zero
		{ID: "3", Tokens: Tokens{Output: i64(7), Reasoning: i64(3)}, Conflict: true},      // fresh unknown
	}
	tot, _ := Rollup(events, nil)
	if tot.FreshInput != 30 || tot.Output != 18 || tot.CacheRead != 0 || tot.Reasoning != 3 || tot.Conflicts != 1 {
		t.Fatalf("%+v", tot)
	}
	if tot.Unknown["freshInput"] != 1 || tot.Unknown["cacheRead"] != 2 || tot.Unknown["cacheWrite5m"] != 3 || tot.Unknown["output"] != 0 {
		t.Fatalf("a total must say how many events did not report each category: %v", tot.Unknown)
	}
	if tot.Complete {
		t.Fatal("a total with unknown categories must not claim to be complete")
	}
	full := RollupEvent{ID: "f", Tokens: Tokens{FreshInput: i64(1), CacheRead: i64(0), CacheWrite5m: i64(0), CacheWrite1h: i64(0), Output: i64(1)}}
	if tot, _ = Rollup([]RollupEvent{full}, nil); !tot.Complete {
		t.Fatalf("%+v", tot)
	}
	// Combining attempts keeps the gaps.
	a, b := NewTotals(), NewTotals()
	a.add(events[0])
	b.add(events[2])
	a.Merge(b)
	if a.Unknown["freshInput"] != 1 || a.Finish().Complete {
		t.Fatalf("%+v", a)
	}
	// Empty is complete and zero, with no events.
	if tot, _ = Rollup(nil, nil); tot.Events != 0 || !tot.Complete || tot.TotalInput() != 0 {
		t.Fatalf("%+v", tot)
	}
}

func TestSourcesAreRankedByHowMuchTheirNumbersAreBelieved(t *testing.T) {
	log, _ := SourceTrust("claude-code-log")
	harness, _ := SourceTrust("t3")
	self, _ := SourceTrust("agent-report")
	if !(log > harness && harness > self) {
		t.Fatalf("%d %d %d", log, harness, self)
	}
	if _, ok := SourceTrust("trust-me"); ok {
		t.Fatal("an unknown source was ranked")
	}
	if len(KnownSources()) < 5 {
		t.Fatal("sources")
	}
}
