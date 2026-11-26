package collect

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FindClaudeSession looks in Claude Code's log folder for the session whose log holds a thread title that
// contains marker, and returns that session's id (B048).
//
// This is how a run Tiimi started in T3 is tied to its provider session without reading any conversation:
// T3 writes the thread's title into the session log as a "custom-title" record that carries the session
// id (proven on T3 0.1.9 for Claude-hosted threads), and Tiimi chose a unique marker for that title.
//
// What bounds the reading:
//   - Only files modified at or after since, so only logs that could belong to a run started then.
//   - Each file is read as lines; a line longer than 64 KiB (conversation content is) is skipped without
//     being kept. Only a short line that contains both "custom-title" and the marker is parsed, and only its
//     session id is taken from it.
//   - Symlinks are never followed, and the folder is walked two levels deep only.
//   - At most maxFiles files and maxFileBytes bytes per file are read.
//   - The id must be safe, and it must equal the log file's own name, or the match is refused.
func FindClaudeSession(ctx context.Context, root, marker string, since time.Time) (string, bool, error) {
	if marker == "" || len(marker) > 128 || strings.ContainsAny(marker, "\r\n\"\\") {
		return "", false, errors.New("the title marker is not usable")
	}
	const maxFiles, maxFileBytes = 3000, int64(512 << 20)
	dirs, err := os.ReadDir(root)
	if err != nil {
		return "", false, err
	}
	checked := 0
	for _, d := range dirs {
		if !d.IsDir() { // a symlinked folder reports as a symlink, not a directory
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if err = ctx.Err(); err != nil {
				return "", false, err
			}
			name := f.Name()
			if !strings.HasSuffix(name, ".jsonl") || !f.Type().IsRegular() {
				continue
			}
			info, err := f.Info()
			if err != nil || info.ModTime().Before(since) || info.Size() > maxFileBytes {
				continue
			}
			if checked++; checked > maxFiles {
				return "", false, errors.New("too many recent logs to search; narrow the log folder")
			}
			if id, ok := titleInFile(ctx, filepath.Join(root, d.Name(), name), strings.TrimSuffix(name, ".jsonl"), marker); ok {
				return id, true, nil
			}
		}
	}
	return "", false, nil
}

func titleInFile(ctx context.Context, path, wantID, marker string) (string, bool) {
	if !ValidSessionID(wantID) {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	mk, ct := []byte(marker), []byte(`"custom-title"`)
	for n := 0; ; n++ {
		if n%2000 == 0 && ctx.Err() != nil {
			return "", false
		}
		line, err := r.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			for errors.Is(err, bufio.ErrBufferFull) { // a long line is conversation: skip it unread
				_, err = r.ReadSlice('\n')
			}
			if err != nil {
				return "", false
			}
			continue
		case err != nil && !errors.Is(err, io.EOF):
			return "", false
		}
		if bytes.Contains(line, ct) && bytes.Contains(line, mk) {
			var rec struct {
				Type        string `json:"type"`
				CustomTitle string `json:"customTitle"`
				SessionID   string `json:"sessionId"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &rec) == nil && rec.Type == "custom-title" && strings.Contains(rec.CustomTitle, marker) &&
				rec.SessionID == wantID && ValidSessionID(rec.SessionID) {
				return rec.SessionID, true
			}
		}
		if err != nil { // EOF
			return "", false
		}
	}
}
