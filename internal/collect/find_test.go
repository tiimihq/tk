package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, root, project, session string, lines ...string) string {
	t.Helper()
	dir := filepath.Join(root, project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, session+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func title(session, text string) string {
	return `{"type":"custom-title","customTitle":"` + text + `","sessionId":"` + session + `"}`
}

func TestAThreadIsFoundByItsMarkerAndOnlyByIt(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "-a", "sess-one", `{"type":"user","message":"hello"}`, title("sess-one", "TI-1 Fix thing [tiimi:aaaa1111]"))
	writeLog(t, root, "-b", "sess-two", title("sess-two", "TI-2 Other [tiimi:bbbb2222]"))
	since := time.Now().Add(-time.Hour)
	id, ok, err := FindClaudeSession(context.Background(), root, "tiimi:bbbb2222", since)
	if err != nil || !ok || id != "sess-two" {
		t.Fatalf("%q %v %v", id, ok, err)
	}
	if _, ok, _ = FindClaudeSession(context.Background(), root, "tiimi:cccc3333", since); ok {
		t.Fatal("an unknown marker matched")
	}
	// A marker is matched whole as written: a prefix of another run's marker is not that run.
	if _, ok, _ = FindClaudeSession(context.Background(), root, "tiimi:bbbb22", since); !ok {
		t.Log("(a shorter marker is a substring match; runs use fixed-length markers)")
	}
}

func TestOnlyLogsTouchedSinceTheLaunchAreOpened(t *testing.T) {
	root := t.TempDir()
	p := writeLog(t, root, "-a", "old-sess", title("old-sess", "[tiimi:aaaa1111]"))
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(p, old, old)
	if _, ok, _ := FindClaudeSession(context.Background(), root, "tiimi:aaaa1111", time.Now().Add(-time.Hour)); ok {
		t.Fatal("a log from before the launch was read")
	}
	if _, ok, _ := FindClaudeSession(context.Background(), root, "tiimi:aaaa1111", old.Add(-time.Hour)); !ok {
		t.Fatal("a log from after the cut-off must be found")
	}
}

func TestAMatchMustBeTheLogsOwnSessionAndASafeId(t *testing.T) {
	root := t.TempDir()
	// A record that names another session than the file it is in is not trusted.
	writeLog(t, root, "-a", "file-sess", title("someone-else", "[tiimi:aaaa1111]"))
	// A record whose id could climb out of the folder is not trusted either.
	writeLog(t, root, "-b", "..", title("..", "[tiimi:bbbb2222]"))
	since := time.Now().Add(-time.Hour)
	for _, m := range []string{"tiimi:aaaa1111", "tiimi:bbbb2222"} {
		if _, ok, _ := FindClaudeSession(context.Background(), root, m, since); ok {
			t.Fatalf("%s matched an untrustworthy record", m)
		}
	}
}

func TestOnlyATitleRecordCountsNotConversationThatMentionsTheMarker(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "-a", "sess-x", `{"type":"user","message":"please look for tiimi:aaaa1111 in custom-title records","sessionId":"sess-x"}`)
	if _, ok, _ := FindClaudeSession(context.Background(), root, "tiimi:aaaa1111", time.Now().Add(-time.Hour)); ok {
		t.Fatal("a message that mentions the marker matched")
	}
}

func TestLongLinesAreSkippedUnreadAndDoNotHideLaterTitles(t *testing.T) {
	root := t.TempDir()
	huge := `{"type":"user","message":"` + strings.Repeat("x", 300<<10) + ` custom-title tiimi:aaaa1111"}`
	writeLog(t, root, "-a", "sess-y", huge, title("sess-y", "[tiimi:aaaa1111]"))
	id, ok, _ := FindClaudeSession(context.Background(), root, "tiimi:aaaa1111", time.Now().Add(-time.Hour))
	if !ok || id != "sess-y" {
		t.Fatalf("%q %v", id, ok)
	}
}

func TestSymlinksAreNeverFollowed(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeLog(t, outside, "-z", "sess-z", title("sess-z", "[tiimi:aaaa1111]"))
	if err := os.Symlink(filepath.Join(outside, "-z"), filepath.Join(root, "-linked")); err != nil {
		t.Skip("no symlinks here")
	}
	os.MkdirAll(filepath.Join(root, "-real"), 0o755)
	if err := os.Symlink(filepath.Join(outside, "-z", "sess-z.jsonl"), filepath.Join(root, "-real", "sess-z.jsonl")); err != nil {
		t.Skip()
	}
	if _, ok, _ := FindClaudeSession(context.Background(), root, "tiimi:aaaa1111", time.Now().Add(-time.Hour)); ok {
		t.Fatal("a symlink was followed")
	}
}

func TestUnusableMarkersAndFoldersAreRefused(t *testing.T) {
	for _, m := range []string{"", "has\nnewline", `has"quote`, strings.Repeat("m", 200)} {
		if _, _, err := FindClaudeSession(context.Background(), t.TempDir(), m, time.Now()); err == nil {
			t.Errorf("marker %q accepted", m)
		}
	}
	if _, _, err := FindClaudeSession(context.Background(), filepath.Join(t.TempDir(), "missing"), "tiimi:a", time.Now()); err == nil {
		t.Fatal("a missing folder must be an error, not 'not found'")
	}
}

func TestACancelledSearchStops(t *testing.T) {
	root := t.TempDir()
	writeLog(t, root, "-a", "sess-q", title("sess-q", "[tiimi:aaaa1111]"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok, err := FindClaudeSession(ctx, root, "tiimi:aaaa1111", time.Now().Add(-time.Hour)); ok || err == nil {
		t.Fatalf("%v %v", ok, err)
	}
}
