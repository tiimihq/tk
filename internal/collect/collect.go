// Package collect reads token usage out of the local session logs that Claude Code and Codex write.
//
// It is deliberately narrow. It reads only what accounting needs (a message or response id, a
// timestamp, a model name and the usage counters) and never keeps prompts, replies, tool output or
// file contents. It only ever reads; it never writes to, moves or deletes a log. It does not launch,
// resume or talk to either tool. Nothing here touches the database: callers get observations and a
// cursor, and decide what to record.
package collect

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	KindClaudeLogs = "claude-code-logs"
	KindCodexLogs  = "codex-logs"

	// ScanBatch is how many observations one scan returns at most, so one pass is a bounded transaction.
	ScanBatch = 2000
)

// maxLine bounds one log line. Transcripts hold tool results of many megabytes; a line longer than
// this is skipped rather than held in memory. A variable only so a test can lower it.
var maxLine = 32 << 20

// Kinds lists the supported connection kinds with the harness each one reports usage for.
var Kinds = map[string]string{KindClaudeLogs: "claude-code", KindCodexLogs: "codex"}

// Source is the ledger source name for a kind.
func Source(kind string) string {
	if kind == KindCodexLogs {
		return "codex-log"
	}
	return "claude-code-log"
}

// DefaultRoot is where each tool keeps its logs on this machine.
func DefaultRoot(kind string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch kind {
	case KindClaudeLogs:
		return filepath.Join(home, ".claude", "projects"), nil
	case KindCodexLogs:
		return filepath.Join(home, ".codex", "sessions"), nil
	}
	return "", fmt.Errorf("unknown connection kind %q", kind)
}

// Observation is one billed model reply, in the shape the usage ledger records.
type Observation struct {
	Source, Harness, Provider, Model string
	SessionID, RequestID             string
	SourceEventID                    string
	At                               time.Time
	Shape                            string
	Usage                            map[string]any
	// Raw is what the source said about this reply, minus anything but counters, ids and the model.
	Raw json.RawMessage
}

// Cursor is how far a file has been read, plus what later lines need to know from earlier ones.
type Cursor struct {
	Offset    int64  `json:"offset"`
	SessionID string `json:"sessionId,omitempty"` // Codex: from session_meta
	Model     string `json:"model,omitempty"`     // Codex: from the latest turn_context
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// ValidSessionID reports whether an id is safe to use in a file name. Session ids arrive from agents,
// so anything that could climb out of the log folder or act as a glob is refused.
func ValidSessionID(id string) bool { return safeID.MatchString(id) }

// Locate finds the log file of one session under root. It returns false when there is none, or when
// the id is not safe to look up.
func Locate(kind, root, sessionID string) (string, bool) {
	if !ValidSessionID(sessionID) {
		return "", false
	}
	var pattern string
	switch kind {
	case KindClaudeLogs:
		pattern = filepath.Join(root, "*", sessionID+".jsonl")
	case KindCodexLogs:
		pattern = filepath.Join(root, "*", "*", "*", "rollout-*-"+sessionID+".jsonl")
	default:
		return "", false
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return "", false
	}
	sort.Strings(matches)
	for _, m := range matches {
		rel, err := filepath.Rel(root, m)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if info, err := os.Lstat(m); err == nil && info.Mode().IsRegular() { // a symlink could point anywhere
			return m, true
		}
	}
	return "", false
}

// readLine returns one line without its newline. complete is false when the file ended before a
// newline, which means the writer has not finished the line yet. A line over maxLine is consumed
// and reported as skipped.
func readLine(r *bufio.Reader) (line []byte, consumed int64, complete, skipped bool, err error) {
	var buf []byte
	for {
		chunk, e := r.ReadSlice('\n')
		consumed += int64(len(chunk))
		if !skipped {
			if len(buf)+len(chunk) > maxLine {
				skipped, buf = true, nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch {
		case e == nil:
			return bytes.TrimRight(buf, "\r\n"), consumed, true, skipped, nil
		case errors.Is(e, bufio.ErrBufferFull):
			continue
		case errors.Is(e, io.EOF):
			return nil, consumed, false, skipped, nil
		default:
			return nil, consumed, false, skipped, e
		}
	}
}

// Result is what one scan found.
type Result struct {
	Observations []Observation
	Next         Cursor
	// Lines is how many complete lines were read; Skipped how many were too long to read.
	Lines, Skipped int
	// More is true when the batch limit stopped the scan before the end of the file.
	More bool
}

// Scan reads the complete lines of a log from the cursor, returning the usage observations in them.
// A final line without a newline is left for next time: it may be half written. Lines that are not
// valid JSON, or are not usage, are skipped without error: logs contain much else.
func Scan(kind, path string, cur Cursor, fallbackSession string) (Result, error) {
	var res Result
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return res, err
	}
	if cur.Offset > info.Size() { // the file was replaced or truncated: read it again from the top
		cur = Cursor{SessionID: cur.SessionID}
		cur.Offset = 0
	}
	if _, err = f.Seek(cur.Offset, io.SeekStart); err != nil {
		return res, err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	res.Next = cur
	if res.Next.SessionID == "" {
		res.Next.SessionID = fallbackSession
	}
	for {
		if len(res.Observations) >= ScanBatch {
			res.More = true
			break
		}
		line, n, complete, skipped, err := readLine(r)
		if err != nil {
			return res, err
		}
		if !complete {
			break
		}
		res.Next.Offset += n
		res.Lines++
		if skipped {
			res.Skipped++
			continue
		}
		var o *Observation
		switch kind {
		case KindClaudeLogs:
			o = parseClaude(line, res.Next.SessionID)
		case KindCodexLogs:
			o = parseCodex(line, &res.Next)
		}
		if o != nil {
			res.Observations = append(res.Observations, *o)
		}
	}
	return res, nil
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

type claudeLine struct {
	Type        string `json:"type"`
	RequestID   string `json:"requestId"`
	Timestamp   string `json:"timestamp"`
	SessionID   string `json:"sessionId"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		ID    string          `json:"id"`
		Model string          `json:"model"`
		Usage json.RawMessage `json:"usage"`
	} `json:"message"`
}

// parseClaude reads one Claude Code transcript line. Claude Code writes a reply on several lines as it
// streams, all carrying the same ids and the same usage; the ledger collapses them by message id.
func parseClaude(line []byte, session string) *Observation {
	if !bytes.Contains(line, []byte(`"assistant"`)) || !bytes.Contains(line, []byte(`"usage"`)) {
		return nil // cheap rejection: most lines are not replies
	}
	var l claudeLine
	if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.Message.ID == "" || len(l.Message.Usage) == 0 {
		return nil
	}
	if l.Message.Model == "<synthetic>" { // Claude Code's own placeholder (an error, an interrupt): no API call
		return nil
	}
	at, ok := parseTime(l.Timestamp)
	if !ok {
		return nil
	}
	var usage map[string]any
	if json.Unmarshal(l.Message.Usage, &usage) != nil || len(usage) == 0 {
		return nil
	}
	if l.SessionID != "" {
		session = l.SessionID
	}
	id := "claude:" + l.Message.ID
	if l.RequestID != "" {
		id += ":" + l.RequestID
	}
	raw, _ := json.Marshal(map[string]any{"model": l.Message.Model, "messageId": l.Message.ID, "requestId": l.RequestID, "sidechain": l.IsSidechain, "usage": usage})
	return &Observation{Source: Source(KindClaudeLogs), Harness: "claude-code", Provider: "anthropic", Model: l.Message.Model, SessionID: session,
		RequestID: l.Message.ID, SourceEventID: id, At: at.UTC(), Shape: "anthropic", Usage: usage, Raw: raw}
}

type codexLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   struct {
		ID         string          `json:"id"`
		Model      string          `json:"model"`
		ResponseID string          `json:"response_id"`
		Usage      json.RawMessage `json:"usage"`
	} `json:"payload"`
}

type codexUsage struct {
	Input      *int64 `json:"input_tokens"`
	Cached     *int64 `json:"cached_input_tokens"`
	CacheWrite *int64 `json:"cache_write_input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Reasoning  *int64 `json:"reasoning_output_tokens"`
}

// parseCodex reads one Codex rollout line. session_meta and turn_context lines update the cursor (the
// session id and the model apply to the usage records that follow); a token_usage_record is one
// response's own usage. The running totals in token_count events repeat the same numbers and are ignored.
func parseCodex(line []byte, cur *Cursor) *Observation {
	switch {
	case bytes.Contains(line, []byte(`"session_meta"`)), bytes.Contains(line, []byte(`"turn_context"`)), bytes.Contains(line, []byte(`"token_usage_record"`)):
	default:
		return nil
	}
	var l codexLine
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	switch l.Type {
	case "session_meta":
		if ValidSessionID(l.Payload.ID) {
			cur.SessionID = l.Payload.ID
		}
		return nil
	case "turn_context":
		if l.Payload.Model != "" {
			cur.Model = l.Payload.Model
		}
		return nil
	case "token_usage_record":
	default:
		return nil
	}
	if l.Payload.ResponseID == "" || len(l.Payload.Usage) == 0 {
		return nil
	}
	at, ok := parseTime(l.Timestamp)
	if !ok {
		return nil
	}
	var u codexUsage
	if json.Unmarshal(l.Payload.Usage, &u) != nil || (u.Input == nil && u.Output == nil) {
		return nil
	}
	usage := map[string]any{}
	set := func(k string, v *int64) {
		if v != nil {
			usage[k] = float64(*v)
		}
	}
	// OpenAI counts cached input inside input_tokens. A cache write is neither fresh nor cached, and its
	// lifetime is not reported, so it is not assigned to the 5-minute or 1-hour category: when it is
	// non-zero those categories stay unknown and the total says so.
	write := int64(0)
	if u.CacheWrite != nil {
		write = *u.CacheWrite
	}
	if u.Input != nil && u.Cached != nil && *u.Input >= *u.Cached+write {
		usage["freshInput"] = float64(*u.Input - *u.Cached - write)
	}
	set("cacheRead", u.Cached)
	set("output", u.Output)
	set("reasoning", u.Reasoning)
	if u.CacheWrite != nil && write == 0 {
		usage["cacheWrite5m"], usage["cacheWrite1h"] = float64(0), float64(0)
	}
	model := cur.Model
	raw, _ := json.Marshal(map[string]any{"model": model, "responseId": l.Payload.ResponseID, "usage": json.RawMessage(l.Payload.Usage)})
	return &Observation{Source: Source(KindCodexLogs), Harness: "codex", Provider: "openai", Model: model, SessionID: cur.SessionID,
		RequestID: l.Payload.ResponseID, SourceEventID: "codex:" + l.Payload.ResponseID, At: at.UTC(), Shape: "canonical", Usage: usage, Raw: raw}
}

// Check statuses. "available" is only ever reported after a real usage record was parsed from a real
// log, so a connection is never shown as working on the strength of a folder merely existing.
const (
	StatusNotFound     = "not_found"
	StatusUnreadable   = "unreadable"
	StatusUnverified   = "unverified"   // the folder exists but holds no session yet to confirm the format
	StatusUnrecognized = "unrecognized" // logs are there but no usage record could be read: the format may have changed
	StatusAvailable    = "available"
)

// Check says whether a connection's folder can be read and the logs in it are understood.
type Check struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
	// Files and Sampled are counts only; no file names or contents are reported.
	Files   int `json:"files"`
	Sampled int `json:"sampled"`
}

// CheckRoot inspects root without modifying anything. It samples the most recently written logs and
// reports "available" only if it parses at least one usage record.
func CheckRoot(kind, root string) Check {
	info, err := os.Stat(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Check{Status: StatusNotFound, Detail: "That folder does not exist. The tool may not be installed or may not have run yet."}
	case err != nil:
		return Check{Status: StatusUnreadable, Detail: "Tiimi cannot read that folder: " + err.Error()}
	case !info.IsDir():
		return Check{Status: StatusUnreadable, Detail: "That path is not a folder."}
	}
	if _, err = os.ReadDir(root); err != nil {
		return Check{Status: StatusUnreadable, Detail: "Tiimi cannot read that folder: " + err.Error()}
	}
	var pattern string
	switch kind {
	case KindClaudeLogs:
		pattern = filepath.Join(root, "*", "*.jsonl")
	case KindCodexLogs:
		pattern = filepath.Join(root, "*", "*", "*", "rollout-*.jsonl")
	default:
		return Check{Status: StatusUnrecognized, Detail: "Unknown connection kind."}
	}
	files, _ := filepath.Glob(pattern)
	c := Check{Files: len(files)}
	if len(files) == 0 {
		c.Status, c.Detail = StatusUnverified, "The folder exists but holds no session logs yet, so the format cannot be confirmed."
		return c
	}
	type fm struct {
		path string
		mod  time.Time
	}
	var all []fm
	for _, f := range files {
		if i, err := os.Lstat(f); err == nil && i.Mode().IsRegular() {
			all = append(all, fm{f, i.ModTime()})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	for n, f := range all {
		if n >= 20 {
			break
		}
		c.Sampled++
		if hasUsage(kind, f.path) {
			c.Status, c.Detail = StatusAvailable, "Usage records were read from a recent session log."
			return c
		}
	}
	c.Status, c.Detail = StatusUnrecognized, "Session logs are there, but no usage record could be read from the most recent ones. The log format may have changed; usage will not be collected until it is understood."
	return c
}

// hasUsage reports whether the first part of a log contains at least one usage record.
func hasUsage(kind, path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	cur := Cursor{}
	for i := 0; i < 20000; i++ {
		line, _, complete, skipped, err := readLine(r)
		if err != nil || !complete {
			return false
		}
		if skipped {
			continue
		}
		switch kind {
		case KindClaudeLogs:
			if parseClaude(line, "") != nil {
				return true
			}
		case KindCodexLogs:
			if parseCodex(line, &cur) != nil {
				return true
			}
		}
	}
	return false
}
