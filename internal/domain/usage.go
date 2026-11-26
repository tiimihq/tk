package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Usage accounting (B031). Pure rules: normalization of provider token semantics, canonical
// identity for deduplication, and rollup that never counts the same tokens twice.
//
// Rules that every function here upholds:
//   - Unknown is not zero. A category a source did not report is nil, and totals say how many
//     events were missing it.
//   - Reasoning tokens are already inside output tokens; they are recorded for information and
//     never added again.
//   - A parent's inclusive usage is not summed with the children it already contains.
//   - Cost is not computed here: tokens are the permanent record, and pricing is separate (B032).

// Tokens is one usage observation in canonical categories. A nil category is unknown.
type Tokens struct {
	FreshInput   *int64 `json:"freshInput"`   // input the provider processed at full price (excludes cache reads and writes)
	CacheRead    *int64 `json:"cacheRead"`    // input served from cache
	CacheWrite5m *int64 `json:"cacheWrite5m"` // input written to the 5-minute cache
	CacheWrite1h *int64 `json:"cacheWrite1h"` // input written to the 1-hour cache
	Output       *int64 `json:"output"`       // everything generated, including any reasoning
	// Reasoning is how much of Output was reasoning, when the provider says. Informational only:
	// it is already inside Output and is never added to a total.
	Reasoning *int64 `json:"reasoning"`
}

func i64(v int64) *int64 { return &v }

// Categories are the summable categories, in a fixed order.
var Categories = []string{"freshInput", "cacheRead", "cacheWrite5m", "cacheWrite1h", "output"}

func (t Tokens) field(name string) *int64 {
	switch name {
	case "freshInput":
		return t.FreshInput
	case "cacheRead":
		return t.CacheRead
	case "cacheWrite5m":
		return t.CacheWrite5m
	case "cacheWrite1h":
		return t.CacheWrite1h
	case "output":
		return t.Output
	}
	return nil
}

// Known reports whether any summable category is known: an observation with nothing in it
// says nothing and is refused.
func (t Tokens) Known() bool {
	for _, c := range Categories {
		if t.field(c) != nil {
			return true
		}
	}
	return false
}

func (t Tokens) Equal(o Tokens) bool {
	for _, c := range Categories {
		a, b := t.field(c), o.field(c)
		if (a == nil) != (b == nil) || (a != nil && *a != *b) {
			return false
		}
	}
	return true
}

// Vector is a stable fingerprint of the summable categories (unknown is distinct from zero).
func (t Tokens) Vector() string {
	parts := make([]string, len(Categories))
	for i, c := range Categories {
		if v := t.field(c); v == nil {
			parts[i] = "?"
		} else {
			parts[i] = fmt.Sprint(*v)
		}
	}
	return strings.Join(parts, "/")
}

const maxTokens = int64(1) << 40

// Validate refuses negative or absurd counts and an empty observation.
func (t Tokens) Validate() error {
	for _, c := range append(append([]string{}, Categories...), "reasoning") {
		var v *int64
		if c == "reasoning" {
			v = t.Reasoning
		} else {
			v = t.field(c)
		}
		if v != nil && (*v < 0 || *v > maxTokens) {
			return Fail("validation_failed", "Token counts must be between 0 and 2^40", "usage."+c)
		}
	}
	if !t.Known() {
		return Fail("validation_failed", "An observation must report at least one token category", "usage")
	}
	if t.Reasoning != nil && t.Output != nil && *t.Reasoning > *t.Output {
		return Fail("validation_failed", "Reasoning tokens are part of output, so they cannot exceed it", "usage.reasoning")
	}
	return nil
}

// ---- normalization ----

// UsageShapes are the provider formats NormalizeUsage understands.
var UsageShapes = []string{"canonical", "anthropic", "openai", "paperclip"}

func num(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if v >= 0 && v == float64(int64(v)) {
				n := int64(v)
				return &n
			}
		case int64:
			n := v
			return &n
		case int:
			n := int64(v)
			return &n
		}
	}
	return nil
}

func nested(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

func sub(a, b *int64) *int64 {
	if a == nil || b == nil {
		return nil
	}
	if *a < *b {
		return nil // inconsistent source: do not invent a negative; report unknown
	}
	return i64(*a - *b)
}

// NormalizeUsage maps a provider's usage object onto canonical categories.
//
//	canonical  freshInput, cacheRead, cacheWrite5m, cacheWrite1h, output, reasoning
//	anthropic  input_tokens (fresh only), cache_read_input_tokens, cache_creation_input_tokens
//	           (split by cache_creation.ephemeral_5m/1h when given), output_tokens
//	openai     input_tokens INCLUDES cached tokens (so fresh = input - cached), output_tokens
//	           INCLUDES reasoning tokens
//	paperclip  tk's legacy event: inputTokens = fresh + cache writes, cachedInputTokens = cache read;
//	           the exact split is used when a "tokens" object is present
//
// ACP "usage_update" (used/size) is context occupancy, not consumption, and is refused.
func NormalizeUsage(shape string, raw map[string]any) (Tokens, error) {
	var t Tokens
	switch shape {
	case "canonical":
		t = Tokens{FreshInput: num(raw, "freshInput"), CacheRead: num(raw, "cacheRead"), CacheWrite5m: num(raw, "cacheWrite5m"), CacheWrite1h: num(raw, "cacheWrite1h"),
			Output: num(raw, "output"), Reasoning: num(raw, "reasoning")}
	case "anthropic":
		t = Tokens{FreshInput: num(raw, "input_tokens"), CacheRead: num(raw, "cache_read_input_tokens"), Output: num(raw, "output_tokens")}
		write := num(raw, "cache_creation_input_tokens")
		if cc := nested(raw, "cache_creation"); cc != nil {
			t.CacheWrite5m, t.CacheWrite1h = num(cc, "ephemeral_5m_input_tokens"), num(cc, "ephemeral_1h_input_tokens")
		} else if write != nil {
			// Anthropic's default cache lifetime is 5 minutes; with no split the whole write is 5m.
			t.CacheWrite5m = write
		}
	case "openai":
		input := num(raw, "input_tokens", "prompt_tokens")
		var cached *int64
		if d := nested(raw, "input_tokens_details"); d != nil {
			cached = num(d, "cached_tokens")
		} else if d := nested(raw, "prompt_tokens_details"); d != nil {
			cached = num(d, "cached_tokens")
		}
		if cached == nil {
			cached = num(raw, "cached_input_tokens")
		}
		t.CacheRead, t.Output = cached, num(raw, "output_tokens", "completion_tokens")
		switch {
		case input != nil && cached != nil:
			t.FreshInput = sub(input, cached) // input includes the cached part
		case input != nil && cached == nil:
			t.FreshInput = nil // cannot separate fresh from cached: unknown, not the whole input
		}
		if d := nested(raw, "output_tokens_details"); d != nil {
			t.Reasoning = num(d, "reasoning_tokens")
		} else if d := nested(raw, "completion_tokens_details"); d != nil {
			t.Reasoning = num(d, "reasoning_tokens")
		}
	case "paperclip":
		if exact := nested(raw, "tokens"); exact != nil {
			t = Tokens{FreshInput: num(exact, "freshInput"), CacheRead: num(exact, "cacheRead"), CacheWrite5m: num(exact, "cacheWrite5m"), CacheWrite1h: num(exact, "cacheWrite1h"), Output: num(exact, "output")}
		} else {
			// inputTokens folds cache writes into input, so fresh cannot be separated: leave it
			// unknown rather than attributing cache writes to fresh input.
			t = Tokens{CacheRead: num(raw, "cachedInputTokens"), Output: num(raw, "outputTokens")}
		}
	case "acp-context", "acp":
		return t, Fail("not_consumption", "An ACP usage_update reports how much of the context window is in use, not how many tokens were consumed; it cannot be recorded as usage", "shape")
	default:
		return t, Fail("validation_failed", "shape must be one of: "+strings.Join(UsageShapes, ", "), "shape")
	}
	return t, t.Validate()
}

// ---- canonical identity ----

// CanonicalKey identifies the underlying provider request, so two sources reporting the same one
// collapse into a single event. A provider request id is the strongest identity; without one, a
// session plus time, model and token vector is used; without a session, nothing can be matched
// across sources and the observation stands alone.
func CanonicalKey(provider, requestID, harness, sessionID string, occurred time.Time, model string, t Tokens, source, sourceEventID string) string {
	switch {
	case strings.TrimSpace(requestID) != "":
		return "req:" + strings.ToLower(strings.TrimSpace(provider)) + ":" + strings.TrimSpace(requestID)
	case strings.TrimSpace(sessionID) != "":
		sum := sha256.Sum256([]byte(strings.Join([]string{harness, sessionID, fmt.Sprint(occurred.UnixMilli()), model, t.Vector()}, "|")))
		return "obs:" + hex.EncodeToString(sum[:16])
	}
	return "src:" + source + ":" + sourceEventID
}

// Trust ranks how much a source's numbers are believed when sources disagree. Numbers read from
// the provider's own log beat a harness's report, which beats a worker's self-report.
var sourceTrust = map[string]int{"claude-code-log": 4, "codex-log": 4, "tk": 4, "tk-legacy": 3, "t3": 3, "manual": 2, "agent-report": 1}

func SourceTrust(source string) (int, bool) { t, ok := sourceTrust[source]; return t, ok }

// KnownSources lists the sources usage may be recorded from.
func KnownSources() []string {
	out := make([]string, 0, len(sourceTrust))
	for s := range sourceTrust {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// ---- rollup ----

// Totals sums canonical events. Unknown counts say how many events did not report a category, so
// a total is never mistaken for complete.
type Totals struct {
	FreshInput   int64 `json:"freshInput"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite5m int64 `json:"cacheWrite5m"`
	CacheWrite1h int64 `json:"cacheWrite1h"`
	Output       int64 `json:"output"`
	// Reasoning is part of Output, shown for information; it is not added to anything.
	Reasoning int64 `json:"reasoning"`
	// Events is how many canonical events were summed; Contained how many were left out because a
	// parent's inclusive report already counted them.
	Events    int `json:"events"`
	Contained int `json:"contained"`
	Conflicts int `json:"conflicts"`
	// Unknown maps a category to how many summed events did not report it.
	Unknown map[string]int `json:"unknown"`
	// Complete is true when every summed event reported every category.
	Complete bool `json:"complete"`
}

// TotalInput is everything sent as input: fresh, cache reads and cache writes.
func (t Totals) TotalInput() int64 {
	return t.FreshInput + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
}

func (t *Totals) add(e RollupEvent) {
	t.Events++
	if e.Conflict {
		t.Conflicts++
	}
	for _, c := range Categories {
		v := e.Tokens.field(c)
		if v == nil {
			t.Unknown[c]++
			continue
		}
		switch c {
		case "freshInput":
			t.FreshInput += *v
		case "cacheRead":
			t.CacheRead += *v
		case "cacheWrite5m":
			t.CacheWrite5m += *v
		case "cacheWrite1h":
			t.CacheWrite1h += *v
		case "output":
			t.Output += *v
		}
	}
	if e.Tokens.Reasoning != nil {
		t.Reasoning += *e.Tokens.Reasoning
	}
}

func (t *Totals) merge(o Totals) {
	t.FreshInput += o.FreshInput
	t.CacheRead += o.CacheRead
	t.CacheWrite5m += o.CacheWrite5m
	t.CacheWrite1h += o.CacheWrite1h
	t.Output += o.Output
	t.Reasoning += o.Reasoning
	t.Events += o.Events
	t.Contained += o.Contained
	t.Conflicts += o.Conflicts
	for k, v := range o.Unknown {
		t.Unknown[k] += v
	}
}

func NewTotals() Totals { return Totals{Unknown: map[string]int{}, Complete: true} }

func (t Totals) finish() Totals {
	t.Complete = true
	for _, n := range t.Unknown {
		if n > 0 {
			t.Complete = false
		}
	}
	return t
}

// Finish recomputes Complete after merging.
func (t Totals) Finish() Totals { return t.finish() }

// Merge adds another set of totals into this one (used to combine attempts and issue-level usage).
func (t *Totals) Merge(o Totals) { t.merge(o) }

// RollupEvent is one canonical event as the rollup sees it.
type RollupEvent struct {
	ID string
	// SessionID is the attempt session the event belongs to; "" means the attempt itself.
	SessionID string
	// Inclusive means the event's tokens already include everything its session's children used.
	Inclusive bool
	Conflict  bool
	Tokens    Tokens
}

// Rollup sums one attempt's events without counting anything twice. parents maps a session to its
// parent session ("" for a top-level session); the attempt itself is the root, "". A node carrying an
// inclusive event is counted by that event alone: its own non-inclusive events and every
// descendant's events are contained in it, so they are retained and reported but not added.
// Otherwise a node counts its own events plus each child. Sessions the parent map does not connect
// to the attempt are treated as top-level, so reported usage is never silently dropped. The
// returned set holds the ids of contained events.
func Rollup(events []RollupEvent, parents map[string]string) (Totals, map[string]bool) {
	bySession := map[string][]RollupEvent{}
	known := map[string]bool{}
	for s := range parents {
		known[s] = true
	}
	for _, e := range events {
		bySession[e.SessionID] = append(bySession[e.SessionID], e)
		if e.SessionID != "" {
			known[e.SessionID] = true
		}
	}
	children := map[string][]string{}
	for s := range known {
		p := parents[s]
		if p != "" && !known[p] {
			p = "" // parent unknown: treat as top-level rather than lose it
		}
		if p == s {
			p = ""
		}
		children[p] = append(children[p], s)
	}
	for _, kids := range children {
		sort.Strings(kids)
	}
	contained := map[string]bool{}
	var containAll func(node string, depth int)
	containAll = func(node string, depth int) {
		if depth > 32 {
			return
		}
		for _, c := range children[node] {
			for _, e := range bySession[c] {
				contained[e.ID] = true
			}
			containAll(c, depth+1)
		}
	}
	var total func(node string, depth int) Totals
	total = func(node string, depth int) Totals {
		out := NewTotals()
		if depth > 32 {
			return out
		}
		inclusive := false
		for _, e := range bySession[node] {
			if e.Inclusive {
				inclusive = true
			}
		}
		if inclusive {
			for _, e := range bySession[node] {
				if e.Inclusive {
					out.add(e)
				} else {
					contained[e.ID] = true
				}
			}
			containAll(node, depth)
			return out
		}
		for _, e := range bySession[node] {
			out.add(e)
		}
		for _, c := range children[node] {
			out.merge(total(c, depth+1))
		}
		return out
	}
	result := total("", 0)
	result.Contained = len(contained)
	return result.finish(), contained
}

// ---- shapes and commands ----

const (
	AttributionAttempt      = "attempt"
	AttributionIssue        = "issue"
	AttributionUnattributed = "unattributed"
	AttributionAdjusted     = "adjusted"

	GranularityRequest = "request"
	GranularityBatch   = "batch" // several requests summed by the source; individual requests are not recoverable
	GranularitySession = "session"

	UnattributedNoSession     = "no_session"
	UnattributedNotBound      = "session_not_bound"
	UnattributedOutsideWindow = "outside_attempt_window"
	UnattributedLegacyIssue   = "legacy_issue_not_imported"
	UnattributedAdjustedAway  = "adjusted_unattributed"

	MaxUsageRaw   = 64 * 1024
	MaxUsageBatch = 200
	// WindowSkew tolerates clock differences between a harness and Tiimi when deciding whether
	// usage happened during an attempt.
	WindowSkew = 5 * time.Second
)

// RecordUsage reports one usage observation. SourceEventID is its identity: sending the same
// (source, sourceEventId) again is a no-op, so collectors can retry freely.
type RecordUsage struct {
	// Source says who is reporting. An agent credential always reports as "agent-report"; a person
	// or a collector running as the person names its source.
	Source        string `json:"source,omitempty"`
	SourceEventID string `json:"sourceEventId"`
	Harness       string `json:"harness"`
	Provider      string `json:"provider,omitempty"`
	Model         string `json:"model,omitempty"`
	// SessionExternalID is the provider/harness session the usage belongs to; combined with Harness
	// it is how usage finds its attempt once the session is bound (attempts.attach_session).
	SessionExternalID string `json:"sessionExternalId,omitempty"`
	// RequestID is the provider's own request or message id. When present it is the strongest
	// identity, so two sources reporting the same request collapse into one event.
	RequestID  string         `json:"requestId,omitempty"`
	OccurredAt string         `json:"occurredAt"`
	Shape      string         `json:"shape"` // see UsageShapes
	Usage      map[string]any `json:"usage"`
	// Inclusive marks an observation whose tokens already include its child sessions' usage.
	Inclusive   bool   `json:"inclusive,omitempty"`
	Granularity string `json:"granularity,omitempty"`
	Replies     *int   `json:"replies,omitempty"`
	// AttemptID asserts which attempt this belongs to. An agent may assert only its own.
	AttemptID string `json:"attemptId,omitempty"`
	// Raw is the original payload, retained verbatim; defaults to Usage.
	Raw json.RawMessage `json:"raw,omitempty"`
}

type RecordUsageBatch struct {
	Events []RecordUsage `json:"events"`
}

type UsageEvent struct {
	// Seq is the event's position in the ledger, used to page through it.
	Seq                int64    `json:"seq"`
	ID                 string   `json:"id"`
	CanonicalKey       string   `json:"canonicalKey"`
	Harness            string   `json:"harness"`
	Provider           string   `json:"provider"`
	Model              string   `json:"model"`
	SessionExternalID  string   `json:"sessionExternalId"`
	OccurredAt         string   `json:"occurredAt"`
	Tokens             Tokens   `json:"tokens"`
	Inclusive          bool     `json:"inclusive"`
	Granularity        string   `json:"granularity"`
	Replies            *int     `json:"replies"`
	Conflict           bool     `json:"conflict"`
	Observations       int      `json:"observations"`
	Sources            []string `json:"sources"`
	IssueID            *string  `json:"issueId"`
	AttemptID          *string  `json:"attemptId"`
	SessionID          *string  `json:"sessionId"`
	Attribution        string   `json:"attribution"`
	UnattributedReason string   `json:"unattributedReason"`
}

// UsageRecorded says what recording did. Created is a new canonical event; Deduplicated means the
// observation joined an event another source had already reported; Duplicate means this exact
// observation had already been recorded and nothing changed.
type UsageRecorded struct {
	Event        UsageEvent `json:"event"`
	Created      bool       `json:"created"`
	Deduplicated bool       `json:"deduplicated"`
	Duplicate    bool       `json:"duplicate"`
}

type UsageBatchResult struct {
	Results      []UsageBatchItem `json:"results"`
	Created      int              `json:"created"`
	Deduplicated int              `json:"deduplicated"`
	Duplicate    int              `json:"duplicate"`
	Failed       int              `json:"failed"`
}

type UsageBatchItem struct {
	Index    int            `json:"index"`
	Recorded *UsageRecorded `json:"recorded,omitempty"`
	Error    *Error         `json:"error,omitempty"`
}

type AttemptUsage struct {
	AttemptID string `json:"attemptId"`
	Number    int    `json:"number"`
	State     string `json:"state"`
	ActorID   string `json:"actorId"`
	Totals    Totals `json:"totals"`
}

// UsageSummary is what an issue (or one attempt) has consumed: failed, interrupted and returned
// attempts included, parents' inclusive usage not added to their children, unknown shown as unknown.
type UsageSummary struct {
	IssueID  string         `json:"issueId"`
	Totals   Totals         `json:"totals"`
	Attempts []AttemptUsage `json:"attempts"`
	// IssueLevel is usage charged to the issue without an attempt (for example usage imported from
	// before attempts existed). It is included in Totals.
	IssueLevel Totals `json:"issueLevel"`
}

type UsageQuery struct {
	IssueID   string `json:"issueId,omitempty"`
	AttemptID string `json:"attemptId,omitempty"`
}

type UsageEventsQuery struct {
	IssueID      string `json:"issueId,omitempty"`
	AttemptID    string `json:"attemptId,omitempty"`
	Unattributed bool   `json:"unattributed,omitempty"`
	After        int64  `json:"after,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

// AllocateUsage corrects where an event is charged. Give an attempt, an issue, or neither (to
// leave it unattributed). It is recorded as an adjustment with the reason and what it replaced.
type AllocateUsage struct {
	OperationID string `json:"operationId"`
	EventID     string `json:"eventId"`
	IssueID     string `json:"issueId,omitempty"`
	AttemptID   string `json:"attemptId,omitempty"`
	Reason      string `json:"reason"`
}

type UsageAdjustment struct {
	ID              int64   `json:"id,string"`
	EventID         string  `json:"eventId"`
	At              string  `json:"at"`
	ByID            string  `json:"byId"`
	Reason          string  `json:"reason"`
	FromAttribution string  `json:"fromAttribution"`
	FromIssueID     *string `json:"fromIssueId"`
	FromAttemptID   *string `json:"fromAttemptId"`
	ToIssueID       *string `json:"toIssueId"`
	ToAttemptID     *string `json:"toAttemptId"`
}

type NormalizeLegacyResult struct {
	Normalized        int `json:"normalized"`
	AlreadyNormalized int `json:"alreadyNormalized"`
	Invalid           int `json:"invalid"`
	Unattributed      int `json:"unattributed"`
}

// ValidateUsageIdentity checks the descriptive fields of a report.
func ValidateUsageIdentity(in RecordUsage) error {
	if id := strings.TrimSpace(in.SourceEventID); id == "" || len(id) > 200 || hasControl(id) {
		return Fail("validation_failed", "sourceEventId is 1–200 characters; it is what makes a retry safe", "sourceEventId")
	}
	if !contains(KnownHarnesses, strings.TrimSpace(in.Harness)) {
		return Fail("validation_failed", "harness must be one of: "+strings.Join(KnownHarnesses, ", "), "harness")
	}
	for _, f := range []struct {
		name, v string
		max     int
	}{{"provider", in.Provider, 40}, {"model", in.Model, 100}, {"sessionExternalId", in.SessionExternalID, MaxExternalID}, {"requestId", in.RequestID, 200}} {
		if len(strings.TrimSpace(f.v)) > f.max || hasControl(f.v) {
			return Fail("validation_failed", fmt.Sprintf("%s is at most %d characters", f.name, f.max), f.name)
		}
	}
	switch in.Granularity {
	case "", GranularityRequest, GranularityBatch, GranularitySession:
	default:
		return Fail("validation_failed", "granularity must be request, batch or session", "granularity")
	}
	if in.Replies != nil && (*in.Replies < 1 || *in.Replies > 1_000_000) {
		return Fail("validation_failed", "replies must be 1–1,000,000", "replies")
	}
	return nil
}

// ParseOccurred reads an RFC 3339 time and refuses implausible ones: before 2000, or more than an
// hour ahead of now (a clock that far off would poison attribution by time window).
func ParseOccurred(raw string, now time.Time) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return t, Fail("validation_failed", "occurredAt must be an RFC 3339 time", "occurredAt")
	}
	if t.Year() < 2000 || t.After(now.Add(time.Hour)) {
		return t, Fail("validation_failed", "occurredAt is implausible: before 2000 or more than an hour in the future", "occurredAt")
	}
	return t.UTC(), nil
}

// TokensConflict reports whether two observations of the same request disagree: some category
// both report has a different value. One knowing a category the other does not is not a conflict.
func TokensConflict(a, b Tokens) bool {
	for _, c := range Categories {
		x, y := a.field(c), b.field(c)
		if x != nil && y != nil && *x != *y {
			return true
		}
	}
	return false
}
