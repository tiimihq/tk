package app

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) logLine(msg, session string, at time.Duration, in, out int) string {
	ts := e.clock.now().Add(at).UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"type":"assistant","requestId":"req_%s","timestamp":%q,"sessionId":%q,"message":{"id":%q,"model":"claude-x","content":[{"type":"text","text":"SECRET"}],"usage":{"input_tokens":%d,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0,"output_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}}`, msg, ts, session, msg, in, out)
}

func (e *claimEnv) writeLog(root, session string, lines ...string) string {
	e.t.Helper()
	p := filepath.Join(root, "proj", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *claimEnv) appendLog(p string, s string) {
	e.t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	f.WriteString(s)
}

func (e *claimEnv) connect(kind, root string) domain.Connection {
	e.t.Helper()
	c, err := e.s.AddConnection(context.Background(), e.person, domain.AddConnection{OperationID: op(), Kind: kind, Root: root})
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}
func (e *claimEnv) enable(id string) (domain.Connection, error) {
	return e.s.EnableConnection(context.Background(), e.person, domain.ConnectionRef{OperationID: op(), ID: id})
}
func (e *claimEnv) scan(id string) domain.ScanSummary {
	e.t.Helper()
	r, err := e.s.ScanConnections(context.Background(), e.person, domain.ScanRequest{OperationID: op(), ID: id})
	if err != nil || len(r.Scans) != 1 {
		e.t.Fatalf("%+v %v", r, err)
	}
	return r.Scans[0].Summary
}

// ready sets up a Claude connection that is enabled, plus an agent attempt with a bound session.
func (e *claimEnv) readyCollector(session string) (root string, conn domain.Connection, issue domain.Issue, attempt domain.AttemptDetail, logPath string) {
	e.t.Helper()
	root = e.t.TempDir()
	logPath = e.writeLog(root, session, e.logLine("warm", session, 0, 1, 1))
	conn = e.connect("claude-code-logs", root)
	var err error
	if conn, err = e.enable(conn.ID); err != nil {
		e.t.Fatal(err)
	}
	_, ag, r, d := e.working("Atlas-" + session)
	e.bind(ag, d.Attempt.ID, "claude-code", session, "")
	return root, conn, r.Issue, d, logPath
}

func TestAConnectionCannotBeEnabledUntilARealUsageRecordWasRead(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	empty := t.TempDir()
	c := e.connect("claude-code-logs", empty)
	if c.Enabled || c.Status != "unverified" || !strings.Contains(c.Detail, "cannot be confirmed") {
		t.Fatalf("%+v", c)
	}
	_, err := e.enable(c.ID)
	if err == nil || err.(*domain.Error).Code != "not_verified" {
		t.Fatalf("%v", err)
	}
	list, _ := e.s.ConnectionsList(ctx, e.person)
	if len(list) != 1 || list[0].Enabled || list[0].Status != "unverified" || list[0].CheckedAt == nil {
		t.Fatalf("the refusal must leave the reason visible: %+v", list)
	}
	e.writeLog(empty, "s1", e.logLine("m1", "s1", 0, 1, 1))
	got, err := e.enable(c.ID)
	if err != nil || !got.Enabled || got.Status != "available" {
		t.Fatalf("%+v %v", got, err)
	}
	// A folder that is not there is not "connected" either.
	g := e.connect("codex-logs", filepath.Join(t.TempDir(), "nope"))
	if g.Status != "not_found" {
		t.Fatalf("%+v", g)
	}
	if _, err = e.enable(g.ID); err == nil {
		t.Fatal("a missing folder must not be enableable")
	}
}

func TestAddingIsValidatedAndOncePerTool(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	for name, in := range map[string]domain.AddConnection{
		"kind":     {Kind: "vscode"},
		"relative": {Kind: "claude-code-logs", Root: "relative/path"},
		"dotdot":   {Kind: "claude-code-logs", Root: "/a/../etc"},
		"label":    {Kind: "claude-code-logs", Root: "/tmp/x", Label: strings.Repeat("x", 81)},
	} {
		in.OperationID = op()
		if _, err := e.s.AddConnection(ctx, e.person, in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	first := e.connect("claude-code-logs", t.TempDir())
	if _, err := e.s.AddConnection(ctx, e.person, domain.AddConnection{OperationID: op(), Kind: "claude-code-logs", Root: t.TempDir()}); err == nil || err.(*domain.Error).Code != "already_exists" {
		t.Fatalf("%v", err)
	}
	// A retry of the same operation returns the same connection rather than a second one.
	o := op()
	r := t.TempDir()
	a, err1 := e.s.AddConnection(ctx, e.person, domain.AddConnection{OperationID: o, Kind: "codex-logs", Root: r})
	b, err2 := e.s.AddConnection(ctx, e.person, domain.AddConnection{OperationID: o, Kind: "codex-logs", Root: r})
	if err1 != nil || err2 != nil || a.ID != b.ID || first.ID == a.ID {
		t.Fatalf("%v %v %v %v", err1, err2, a.ID, b.ID)
	}
}

func TestOnlyLinkedSessionsAreReadAndTheirUsageIsAttributed(t *testing.T) {
	e := newClaimEnv(t)
	root, conn, issue, attempt, logPath := e.readyCollector("sess-1")
	// A session nobody linked to any work, with plenty of usage: it must never be opened.
	other := e.writeLog(root, "stranger", e.logLine("x1", "stranger", 0, 999, 999))
	if err := os.Chmod(other, 0); err == nil {
		defer os.Chmod(other, 0o644)
	}
	e.appendLog(logPath, e.logLine("m1", "sess-1", 0, 100, 20)+"\n"+e.logLine("m1", "sess-1", 0, 100, 20)+"\n"+e.logLine("m2", "sess-1", 0, 10, 5)+"\n")
	sum := e.scan(conn.ID)
	if sum.Sessions != 1 || sum.Found != 1 || sum.Observations != 3 || sum.Created != 3 || sum.Rejected != 0 || sum.Unattributed != 0 || !sum.CaughtUp {
		t.Fatalf("%+v", sum)
	}
	s := e.summary(issue.ID)
	if s.Totals.FreshInput != 111 || s.Totals.Output != 26 || s.Totals.CacheRead != 3000 || s.Totals.Events != 3 || len(s.Attempts) != 1 || s.Attempts[0].Totals.Events != 3 {
		t.Fatalf("%+v", s.Totals)
	}
	_ = attempt
	var n int
	if err := e.db.QueryRow("SELECT count(*) FROM usage_event WHERE session_external_id='stranger'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("an unlinked session's usage must never be collected: %d %v", n, err)
	}
	if err := e.db.QueryRow("SELECT count(*) FROM collector_file WHERE session_external_id='stranger'").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	// Only counters were kept.
	var raw string
	if err := e.db.QueryRow("SELECT raw FROM usage_observation WHERE source='claude-code-log' LIMIT 1").Scan(&raw); err != nil || strings.Contains(raw, "SECRET") {
		t.Fatalf("%q %v", raw, err)
	}
	var src, by string
	if err := e.db.QueryRow("SELECT o.source,a.kind FROM usage_observation o JOIN actor a ON a.id=o.reported_by LIMIT 1").Scan(&src, &by); err != nil || src != "claude-code-log" || by != "system" {
		t.Fatalf("%q %q %v", src, by, err)
	}
}

func TestACollectorPassIsIncrementalAndSafeToRepeatOrLose(t *testing.T) {
	e := newClaimEnv(t)
	_, conn, issue, _, logPath := e.readyCollector("sess-1")
	e.appendLog(logPath, e.logLine("m1", "sess-1", 0, 100, 20)+"\n")
	first := e.scan(conn.ID)
	again := e.scan(conn.ID)
	if first.Created != 2 || again.Observations != 0 || again.Lines != 0 {
		t.Fatalf("%+v %+v", first, again)
	}
	e.appendLog(logPath, e.logLine("m2", "sess-1", 0, 1, 1)+"\n")
	third := e.scan(conn.ID)
	if third.Created != 1 || third.Lines != 1 {
		t.Fatalf("%+v", third)
	}
	// Lose the bookkeeping entirely: everything is read again and nothing is counted twice.
	if _, err := e.db.Exec("DELETE FROM collector_file"); err != nil {
		t.Fatal(err)
	}
	redo := e.scan(conn.ID)
	if redo.Created != 0 || redo.Duplicate != 3 {
		t.Fatalf("%+v", redo)
	}
	if s := e.summary(issue.ID); s.Totals.Events != 3 || s.Totals.FreshInput != 102 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestAHalfWrittenLineWaitsUntilItIsFinished(t *testing.T) {
	e := newClaimEnv(t)
	_, conn, issue, _, logPath := e.readyCollector("sess-1")
	e.scan(conn.ID) // the warm-up line
	full := e.logLine("m1", "sess-1", 0, 7, 3)
	e.appendLog(logPath, full[:len(full)/2])
	if sum := e.scan(conn.ID); sum.Observations != 0 || sum.Lines != 0 {
		t.Fatalf("%+v", sum)
	}
	e.appendLog(logPath, full[len(full)/2:]+"\n")
	if sum := e.scan(conn.ID); sum.Created != 1 {
		t.Fatalf("%+v", sum)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 8 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestACollectedRequestAndAnAgentsOwnReportCountOnce(t *testing.T) {
	e := newClaimEnv(t)
	_, conn, issue, attempt, logPath := e.readyCollector("sess-1")
	_ = attempt
	ag := e.a1
	// The agent reported this request itself first, a little low...
	if _, err := e.report(ag, domain.RecordUsage{SourceEventID: "self-1", Harness: "claude-code", SessionExternalID: "sess-1", RequestID: "m9", Provider: "anthropic", Shape: "anthropic", Usage: map[string]any{"input_tokens": float64(90), "output_tokens": float64(10)}}); err != nil {
		// a1 is not the working agent; the person reports on its behalf instead
		e.mustReport(e.person, domain.RecordUsage{Source: "manual", SourceEventID: "self-1", Harness: "claude-code", SessionExternalID: "sess-1", RequestID: "m9", Provider: "anthropic", Shape: "anthropic", Usage: map[string]any{"input_tokens": float64(90), "output_tokens": float64(10)}})
	}
	// ...then the provider's own log says what it really was.
	e.appendLog(logPath, e.logLine("m9", "sess-1", 0, 100, 20)+"\n")
	e.scan(conn.ID)
	s := e.summary(issue.ID)
	if s.Totals.Conflicts != 1 || s.Totals.FreshInput != 101 { // 100 from the log + 1 from the warm-up line
		t.Fatalf("one request, two sources, one count: %+v", s.Totals)
	}
}

func TestUsageOutsideTheAttemptWindowIsKeptButNotGuessedOntoTheIssue(t *testing.T) {
	e := newClaimEnv(t)
	_, conn, issue, _, logPath := e.readyCollector("sess-1")
	e.appendLog(logPath, e.logLine("old", "sess-1", -2*time.Hour, 500, 5)+"\n")
	sum := e.scan(conn.ID)
	if sum.Unattributed != 1 || sum.Created != 2 {
		t.Fatalf("%+v", sum)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 1 {
		t.Fatalf("%+v", s.Totals)
	}
	list, _ := e.s.UsageEvents(context.Background(), e.person, domain.UsageEventsQuery{Unattributed: true})
	if len(list) != 1 || list[0].UnattributedReason != "outside_attempt_window" {
		t.Fatalf("%+v", list)
	}
}

func TestImplausibleLinesAreRejectedNotFatal(t *testing.T) {
	e := newClaimEnv(t)
	_, conn, _, _, logPath := e.readyCollector("sess-1")
	e.appendLog(logPath, e.logLine("future", "sess-1", 72*time.Hour, 1, 1)+"\n"+e.logLine("ok", "sess-1", 0, 5, 5)+"\n")
	sum := e.scan(conn.ID)
	if sum.Rejected != 1 || sum.Created != 2 {
		t.Fatalf("%+v", sum)
	}
}

func TestDisablingStopsCollectionAndRemovingKeepsTheUsage(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	_, conn, issue, _, logPath := e.readyCollector("sess-1")
	e.appendLog(logPath, e.logLine("m1", "sess-1", 0, 10, 1)+"\n")
	e.scan(conn.ID)
	if _, err := e.s.DisableConnection(ctx, e.person, domain.ConnectionRef{OperationID: op(), ID: conn.ID}); err != nil {
		t.Fatal(err)
	}
	e.appendLog(logPath, e.logLine("m2", "sess-1", 0, 1000, 1)+"\n")
	if _, err := e.s.ScanConnections(ctx, e.person, domain.ScanRequest{OperationID: op(), ID: conn.ID}); err == nil || err.(*domain.Error).Code != "not_enabled" {
		t.Fatalf("%v", err)
	}
	if err := e.s.CollectEnabled(ctx); err != nil {
		t.Fatal(err)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 11 {
		t.Fatalf("a disabled connection collects nothing: %+v", s.Totals)
	}
	// Enabling again resumes where it stopped.
	if _, err := e.enable(conn.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.CollectEnabled(ctx); err != nil {
		t.Fatal(err)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 1011 {
		t.Fatalf("%+v", s.Totals)
	}
	removed, err := e.s.RemoveConnection(ctx, e.person, domain.ConnectionRef{OperationID: op(), ID: conn.ID})
	if err != nil || removed.ID != conn.ID {
		t.Fatal(err)
	}
	list, _ := e.s.ConnectionsList(ctx, e.person)
	var cursors int
	e.db.QueryRow("SELECT count(*) FROM collector_file").Scan(&cursors)
	if len(list) != 0 || cursors != 0 {
		t.Fatalf("%v %d", list, cursors)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 1011 {
		t.Fatalf("usage already recorded is history: %+v", s.Totals)
	}
	events, _ := e.s.ConnectionEvents(ctx, e.person, conn.ID)
	kinds := []string{}
	for _, ev := range events {
		kinds = append(kinds, ev.Kind)
	}
	if got := strings.Join(kinds, ","); !strings.HasPrefix(got, "removed,enabled,checked,disabled,") || !strings.HasSuffix(got, "checked,added") || strings.Count(got, "disabled") != 1 {
		t.Fatalf("%s", got)
	}
	if _, err = e.db.Exec("UPDATE connection_event SET kind='added'"); err == nil {
		t.Fatal("history must be append-only")
	}
}

func TestAConnectionWhoseFormatNoLongerReadsIsSwitchedOffByItsCheck(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	root, conn, _, _, logPath := e.readyCollector("sess-1")
	_ = root
	// The tool changes what it writes: the log no longer has recognizable usage.
	if err := os.WriteFile(logPath, []byte(`{"type":"user"}`+"\n"+`{"type":"new-shape","tokens":5}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.CheckConnection(ctx, e.person, domain.ConnectionRef{OperationID: op(), ID: conn.ID})
	if err != nil || got.Enabled || got.Status != "unrecognized" {
		t.Fatalf("%+v %v", got, err)
	}
	events, _ := e.s.ConnectionEvents(ctx, e.person, conn.ID)
	if events[0].Kind != "disabled" || events[1].Kind != "checked" || events[0].Detail.(map[string]any)["reason"] != "check_failed" {
		t.Fatalf("%+v", events)
	}
	if _, err = e.enable(conn.ID); err == nil {
		t.Fatal("it must not be enableable while it cannot be read")
	}
}

func TestAnUnsafeSessionIDNeverNamesAFile(t *testing.T) {
	e := newClaimEnv(t)
	root := t.TempDir()
	e.writeLog(root, "warm", e.logLine("m", "warm", 0, 1, 1))
	conn := e.connect("claude-code-logs", root)
	if _, err := e.enable(conn.ID); err != nil {
		t.Fatal(err)
	}
	_, _, _, d := e.working("Atlas")
	// Bound directly, bypassing the validation that normally refuses it.
	if _, err := e.db.Exec("INSERT INTO attempt_session(id,workspace_id,attempt_id,kind,harness,external_id,attached_ms) VALUES('x',?,?,'session','claude-code','../../etc/passwd',1)", e.person.WorkspaceID, d.Attempt.ID); err != nil {
		t.Fatal(err)
	}
	sum := e.scan(conn.ID)
	if sum.Found != 0 || len(sum.Problems) != 1 || !strings.Contains(sum.Problems[0], "cannot name a log file") {
		t.Fatalf("%+v", sum)
	}
}

func TestCodexRolloutsAreCollectedTheSameWay(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	root := t.TempDir()
	ts := func(d time.Duration) string { return e.clock.now().Add(d).UTC().Format(time.RFC3339Nano) }
	rollout := filepath.Join(root, "2027", "01", "15", "rollout-2027-01-15T08-00-00-cx-1.jsonl")
	os.MkdirAll(filepath.Dir(rollout), 0o755)
	body := strings.Join([]string{
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":"cx-1","cwd":"/x"}}`, ts(0)),
		fmt.Sprintf(`{"type":"turn_context","timestamp":%q,"payload":{"model":"gpt-x"}}`, ts(0)),
		fmt.Sprintf(`{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":"resp_1","usage":{"input_tokens":1000,"cached_input_tokens":800,"cache_write_input_tokens":0,"output_tokens":300,"reasoning_output_tokens":120}}}`, ts(0)),
	}, "\n") + "\n"
	if err := os.WriteFile(rollout, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	conn := e.connect("codex-logs", root)
	if _, err := e.enable(conn.ID); err != nil {
		t.Fatal(err)
	}
	_, ag, r, d := e.working("Cx")
	e.bind(ag, d.Attempt.ID, "codex", "cx-1", "")
	sum := e.scan(conn.ID)
	if sum.Created != 1 {
		t.Fatalf("%+v", sum)
	}
	s := e.summary(r.Issue.ID)
	if s.Totals.FreshInput != 200 || s.Totals.CacheRead != 800 || s.Totals.Output != 300 || s.Totals.Reasoning != 120 || !s.Totals.Complete {
		t.Fatalf("%+v", s.Totals)
	}
	e.appendLog(rollout, fmt.Sprintf(`{"type":"token_usage_record","timestamp":%q,"payload":{"response_id":"resp_2","usage":{"input_tokens":50,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":5}}}`, ts(time.Second))+"\n")
	if sum = e.scan(conn.ID); sum.Created != 1 {
		t.Fatalf("%+v", sum)
	}
	var model string
	if err := e.db.QueryRow("SELECT model FROM usage_event WHERE canonical_key='req:openai:resp_2'").Scan(&model); err != nil || model != "gpt-x" {
		t.Fatalf("the model from an earlier turn must carry across scans: %q %v", model, err)
	}
	_ = ctx
}

func TestTheBackgroundPassCollectsForEveryEnabledConnectionAndNoOther(t *testing.T) {
	e := newClaimEnv(t)
	_, on, issue, _, logPath := e.readyCollector("sess-1")
	e.appendLog(logPath, e.logLine("m1", "sess-1", 0, 40, 4)+"\n")
	// A second connection exists but is not enabled.
	other := t.TempDir()
	e.writeLog(other, "sess-1", e.logLine("never", "sess-1", 0, 9999, 1))
	off := e.connect("codex-logs", other)
	_ = off
	_ = on
	if err := e.s.CollectEnabled(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := e.summary(issue.ID); s.Totals.FreshInput != 41 {
		t.Fatalf("%+v", s.Totals)
	}
}

func TestConnectionsAreExportedWithoutPathsOrCursors(t *testing.T) {
	for _, tbl := range []string{"connection", "connection_event"} {
		if r, ok := exportRule(tbl); !ok || r.Include == "" {
			t.Errorf("%s must be exported", tbl)
		}
	}
	if r, _ := exportRule("connection"); len(r.Omit) != 1 || r.Omit[0] != "root" {
		t.Errorf("the local folder path must be omitted: %+v", r)
	}
	if r, ok := exportRule("collector_file"); !ok || r.Include != "" {
		t.Errorf("cursors hold local paths and must not be exported: %+v", r)
	}
}

var _ = sql.ErrNoRows
