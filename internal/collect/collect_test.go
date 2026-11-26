package collect

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func claude(id, req, session string, out int, extra string) string {
	return fmt.Sprintf(`{"type":"assistant","requestId":%q,"timestamp":"2027-01-01T10:00:00.250Z","sessionId":%q,%s"message":{"id":%q,"model":"claude-sonnet-x","content":[{"type":"text","text":"SECRET PROMPT TEXT"}],"usage":{"input_tokens":12,"cache_read_input_tokens":8000,"cache_creation_input_tokens":300,"output_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":100},"service_tier":"standard"}}}`, req, session, extra, id, out)
}

func TestClaudeRepliesBecomeObservationsAndNothingElse(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	write(t, p,
		`{"type":"user","message":{"content":"SECRET USER PROMPT"}}`,
		`not json at all`,
		claude("msg_1", "req_1", "s1", 450, ""),
		claude("msg_1", "req_1", "s1", 450, ""), // the same reply written again while streaming
		`{"type":"assistant","timestamp":"2027-01-01T10:00:00Z","message":{"id":"msg_x","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}`,
		`{"type":"assistant","timestamp":"2027-01-01T10:00:00Z","message":{"id":"msg_y","model":"m","content":[]}}`, // no usage
		claude("msg_2", "req_2", "s1", 7, `"isSidechain":true,`),
	)
	res, err := Scan(KindClaudeLogs, p, Cursor{}, "fallback")
	if err != nil {
		t.Fatal(err)
	}
	if res.Lines != 7 || len(res.Observations) != 3 {
		t.Fatalf("lines %d, observations %d", res.Lines, len(res.Observations))
	}
	o := res.Observations[0]
	if o.Source != "claude-code-log" || o.Harness != "claude-code" || o.Provider != "anthropic" || o.Shape != "anthropic" || o.RequestID != "msg_1" ||
		o.SourceEventID != "claude:msg_1:req_1" || o.SessionID != "s1" || o.Model != "claude-sonnet-x" || o.At.Format("2006-01-02T15:04:05.000Z") != "2027-01-01T10:00:00.250Z" {
		t.Fatalf("%+v", o)
	}
	if o.Usage["output_tokens"].(float64) != 450 || o.Usage["cache_creation"].(map[string]any)["ephemeral_1h_input_tokens"].(float64) != 100 {
		t.Fatalf("%+v", o.Usage)
	}
	// What is kept is counters and ids; the conversation never is.
	for _, ob := range res.Observations {
		if strings.Contains(string(ob.Raw), "SECRET") {
			t.Fatalf("raw leaked content: %s", ob.Raw)
		}
	}
	var raw map[string]any
	if err = json.Unmarshal(res.Observations[2].Raw, &raw); err != nil || raw["sidechain"] != true {
		t.Fatalf("%v %v", raw, err)
	}
	if res.Next.Offset == 0 || res.More {
		t.Fatalf("%+v", res.Next)
	}
}

func TestAnUnfinishedLastLineIsLeftForNextTime(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	write(t, p, claude("msg_1", "r1", "s1", 5, ""))
	half := claude("msg_2", "r2", "s1", 9, "")
	appendTo(t, p, half[:len(half)/2]) // the writer is mid-line
	first, err := Scan(KindClaudeLogs, p, Cursor{}, "s1")
	if err != nil || len(first.Observations) != 1 {
		t.Fatalf("%d %v", len(first.Observations), err)
	}
	// Reading again changes nothing, and does not misparse the half line.
	again, _ := Scan(KindClaudeLogs, p, first.Next, "s1")
	if len(again.Observations) != 0 || again.Next.Offset != first.Next.Offset {
		t.Fatalf("%+v", again)
	}
	appendTo(t, p, half[len(half)/2:]+"\n")
	done, err := Scan(KindClaudeLogs, p, first.Next, "s1")
	if err != nil || len(done.Observations) != 1 || done.Observations[0].RequestID != "msg_2" {
		t.Fatalf("%+v %v", done, err)
	}
}

func TestResumingFromACursorNeverRereadsAndATruncatedFileIsReadAgain(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	write(t, p, claude("msg_1", "r1", "s1", 5, ""), claude("msg_2", "r2", "s1", 5, ""))
	a, _ := Scan(KindClaudeLogs, p, Cursor{}, "s1")
	appendTo(t, p, claude("msg_3", "r3", "s1", 5, "")+"\n")
	b, _ := Scan(KindClaudeLogs, p, a.Next, "s1")
	if len(a.Observations) != 2 || len(b.Observations) != 1 || b.Observations[0].RequestID != "msg_3" {
		t.Fatalf("%d %d", len(a.Observations), len(b.Observations))
	}
	// The file was replaced by a shorter one: the old offset means nothing now.
	write(t, p, claude("msg_9", "r9", "s1", 1, ""))
	c, err := Scan(KindClaudeLogs, p, b.Next, "s1")
	if err != nil || len(c.Observations) != 1 || c.Observations[0].RequestID != "msg_9" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestAScanIsBoundedAndPicksUpWhereItStopped(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	var lines []string
	for i := 0; i < ScanBatch+5; i++ {
		lines = append(lines, claude(fmt.Sprintf("msg_%d", i), "r", "s1", 1, ""))
	}
	write(t, p, lines...)
	a, _ := Scan(KindClaudeLogs, p, Cursor{}, "s1")
	if !a.More || len(a.Observations) != ScanBatch {
		t.Fatalf("%v %d", a.More, len(a.Observations))
	}
	b, _ := Scan(KindClaudeLogs, p, a.Next, "s1")
	if b.More || len(b.Observations) != 5 || b.Observations[0].RequestID != fmt.Sprintf("msg_%d", ScanBatch) {
		t.Fatalf("%v %d", b.More, len(b.Observations))
	}
}

func TestAnOverlongLineIsSkippedNotHeld(t *testing.T) {
	old := maxLine
	maxLine = 4096
	defer func() { maxLine = old }()
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	write(t, p, claude("msg_1", "r", "s1", 1, ""), `{"type":"user","x":"`+strings.Repeat("a", 100000)+`"}`, claude("msg_2", "r", "s1", 1, ""))
	// claude() lines are under 4096 bytes
	res, err := Scan(KindClaudeLogs, p, Cursor{}, "s1")
	if err != nil || res.Skipped != 1 || len(res.Observations) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
}

func codexMeta(id string) string {
	return fmt.Sprintf(`{"type":"session_meta","timestamp":"2027-01-01T09:00:00.000Z","payload":{"id":%q,"cwd":"/x"}}`, id)
}
func codexTurn(model string) string {
	return fmt.Sprintf(`{"type":"turn_context","timestamp":"2027-01-01T09:00:01.000Z","payload":{"model":%q}}`, model)
}
func codexRecord(resp string, in, cached, write, out, reasoning int) string {
	return fmt.Sprintf(`{"type":"token_usage_record","timestamp":"2027-01-01T10:00:00.500Z","payload":{"response_id":%q,"usage":{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":%d,"total_tokens":0}}}`, resp, in, cached, write, out, reasoning)
}

func TestCodexResponsesCarryTheSessionAndModelAcrossScans(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout-2027-01-01T09-00-00-abc-123.jsonl")
	write(t, p, codexMeta("abc-123"), codexTurn("gpt-x"), `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":9}}}}`, codexRecord("resp_1", 1000, 800, 0, 300, 120))
	a, err := Scan(KindCodexLogs, p, Cursor{}, "")
	if err != nil || len(a.Observations) != 1 {
		t.Fatalf("%d %v", len(a.Observations), err)
	}
	o := a.Observations[0]
	if o.Source != "codex-log" || o.Harness != "codex" || o.Provider != "openai" || o.Model != "gpt-x" || o.SessionID != "abc-123" || o.RequestID != "resp_1" || o.SourceEventID != "codex:resp_1" || o.Shape != "canonical" {
		t.Fatalf("%+v", o)
	}
	u := o.Usage
	if u["freshInput"] != 200.0 || u["cacheRead"] != 800.0 || u["output"] != 300.0 || u["reasoning"] != 120.0 || u["cacheWrite5m"] != 0.0 || u["cacheWrite1h"] != 0.0 {
		t.Fatalf("%+v", u)
	}
	// A later scan has no session_meta or turn_context in view; the cursor remembers them.
	appendTo(t, p, codexRecord("resp_2", 50, 0, 0, 5, 0)+"\n")
	b, _ := Scan(KindCodexLogs, p, a.Next, "")
	if len(b.Observations) != 1 || b.Observations[0].Model != "gpt-x" || b.Observations[0].SessionID != "abc-123" {
		t.Fatalf("%+v", b.Observations)
	}
}

func TestACodexCacheWriteIsNeverGivenALifetimeItWasNotTold(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	write(t, p, codexMeta("s"), codexRecord("resp_1", 1000, 600, 100, 40, 0))
	res, _ := Scan(KindCodexLogs, p, Cursor{}, "")
	u := res.Observations[0].Usage
	if u["freshInput"] != 300.0 {
		t.Fatalf("fresh excludes cached and written input: %+v", u)
	}
	if _, ok := u["cacheWrite5m"]; ok {
		t.Fatalf("a cache write's lifetime is not reported and must stay unknown: %+v", u)
	}
	if _, ok := u["cacheWrite1h"]; ok {
		t.Fatalf("%+v", u)
	}
	// An inconsistent record leaves fresh input unknown rather than inventing a negative.
	write(t, p, codexMeta("s"), codexRecord("resp_2", 100, 90, 50, 4, 0))
	res, _ = Scan(KindCodexLogs, p, Cursor{}, "")
	if _, ok := res.Observations[0].Usage["freshInput"]; ok {
		t.Fatalf("%+v", res.Observations[0].Usage)
	}
}

func TestOnlyASafeSessionIDFindsAFile(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "proj-a", "good-id_1.jsonl"), claude("m", "r", "good-id_1", 1, ""))
	write(t, filepath.Join(root, "2027", "01", "02", "rollout-2027-01-02T00-00-00-cx-9.jsonl"), codexMeta("cx-9"))
	if p, ok := Locate(KindClaudeLogs, root, "good-id_1"); !ok || filepath.Base(p) != "good-id_1.jsonl" {
		t.Fatalf("%q %v", p, ok)
	}
	if p, ok := Locate(KindCodexLogs, root, "cx-9"); !ok || !strings.HasSuffix(p, "cx-9.jsonl") {
		t.Fatalf("%q %v", p, ok)
	}
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.jsonl"), "x")
	for _, bad := range []string{"", "../secret", "proj-a/good-id_1", "*", "good-id_?", "a b", "good-id_1\x00", strings.Repeat("a", 129), "-lead", ".hidden"} {
		if p, ok := Locate(KindClaudeLogs, root, bad); ok {
			t.Errorf("%q located %q", bad, p)
		}
	}
	// A symlink in the log folder is not followed, so a link cannot make Tiimi read another file.
	if err := os.Symlink(filepath.Join(outside, "secret.jsonl"), filepath.Join(root, "proj-a", "linked.jsonl")); err == nil {
		if p, ok := Locate(KindClaudeLogs, root, "linked"); ok {
			t.Fatalf("followed a symlink to %s", p)
		}
	}
	if _, ok := Locate(KindClaudeLogs, root, "missing"); ok {
		t.Fatal("found a file that is not there")
	}
	if _, ok := Locate("other", root, "good-id_1"); ok {
		t.Fatal("unknown kind")
	}
}

func TestACheckOnlySaysAvailableAfterReadingRealUsage(t *testing.T) {
	root := t.TempDir()
	if c := CheckRoot(KindClaudeLogs, filepath.Join(root, "nope")); c.Status != StatusNotFound {
		t.Fatalf("%+v", c)
	}
	file := filepath.Join(root, "afile")
	os.WriteFile(file, []byte("x"), 0o644)
	if c := CheckRoot(KindClaudeLogs, file); c.Status != StatusUnreadable {
		t.Fatalf("%+v", c)
	}
	empty := filepath.Join(root, "empty")
	os.MkdirAll(empty, 0o755)
	if c := CheckRoot(KindClaudeLogs, empty); c.Status != StatusUnverified || c.Files != 0 {
		t.Fatalf("a folder with nothing in it proves nothing: %+v", c)
	}
	odd := filepath.Join(root, "odd")
	write(t, filepath.Join(odd, "p", "s.jsonl"), `{"type":"user"}`, `{"something":"else"}`)
	if c := CheckRoot(KindClaudeLogs, odd); c.Status != StatusUnrecognized || c.Files != 1 || c.Sampled != 1 {
		t.Fatalf("logs without usage must not read as working: %+v", c)
	}
	ok := filepath.Join(root, "ok")
	write(t, filepath.Join(ok, "p", "s.jsonl"), `{"type":"user"}`, claude("m", "r", "s", 1, ""))
	if c := CheckRoot(KindClaudeLogs, ok); c.Status != StatusAvailable {
		t.Fatalf("%+v", c)
	}
	cx := filepath.Join(root, "cx")
	write(t, filepath.Join(cx, "2027", "01", "01", "rollout-x.jsonl"), codexMeta("x"), codexRecord("r", 1, 0, 0, 1, 0))
	if c := CheckRoot(KindCodexLogs, cx); c.Status != StatusAvailable {
		t.Fatalf("%+v", c)
	}
	// The same folder checked as the other kind is not recognized: it is the format that is checked.
	if c := CheckRoot(KindCodexLogs, ok); c.Status != StatusUnverified {
		t.Fatalf("%+v", c)
	}
	// An unreadable folder is reported as such (skipped when running as root, who can read anything).
	locked := filepath.Join(root, "locked")
	os.MkdirAll(locked, 0o755)
	if os.Chmod(locked, 0) == nil && os.Geteuid() != 0 {
		defer os.Chmod(locked, 0o755)
		if c := CheckRoot(KindClaudeLogs, locked); c.Status != StatusUnreadable {
			t.Fatalf("%+v", c)
		}
	}
}

func TestTheCollectorNeverWritesToALog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	write(t, p, claude("msg_1", "r1", "s1", 5, ""))
	before, _ := os.ReadFile(p)
	info1, _ := os.Stat(p)
	if err := os.Chmod(p, 0o444); err != nil { // a read-only file still scans
		t.Fatal(err)
	}
	if _, err := Scan(KindClaudeLogs, p, Cursor{}, "s1"); err != nil {
		t.Fatal(err)
	}
	CheckRoot(KindClaudeLogs, filepath.Dir(p))
	after, _ := os.ReadFile(p)
	info2, _ := os.Stat(p)
	if string(before) != string(after) || !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatal("a log was modified")
	}
}
