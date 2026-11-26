package workspaces

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

// testConn runs a workspace's real service in this process the first time it is needed.
type testConn struct {
	*localapi.Supervisor
	start func()
}

func (c *testConn) Ensure(ctx context.Context) (localapi.Hello, error) {
	c.start()
	var h localapi.Hello
	var err error
	for n := 0; n < 1000; n++ {
		if h, err = c.Supervisor.Ensure(ctx); err == nil {
			return h, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return h, err
}

type env struct {
	t        *testing.T
	base     string // a short folder: socket paths must stay under 104 bytes
	registry string
	root     string
	ctx      context.Context
	mu       sync.Mutex
	started  map[string]bool
}

func newEnv(t *testing.T) *env {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket service")
	}
	base, err := os.MkdirTemp("/tmp", "tw")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &env{t: t, base: base, registry: filepath.Join(base, "workspaces.json"), root: filepath.Join(base, "w"), ctx: ctx, started: map[string]bool{}}
	t.Cleanup(func() { cancel(); time.Sleep(50 * time.Millisecond); os.RemoveAll(base) })
	return e
}

func (e *env) connect(dir string) Conn {
	return &testConn{Supervisor: localapi.NewSupervisor(dir, nil), start: func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.started[dir] {
			e.started[dir] = true
			go func() {
				localapi.Serve(e.ctx, dir)
				e.mu.Lock()
				delete(e.started, dir) // stopped: the next connection starts it again, as the real launcher would
				e.mu.Unlock()
			}()
		}
	}}
}

func (e *env) manager() *Manager { return New(e.registry, e.root, e.connect) }

func (e *env) must(st Status, err error) Status {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func codeOf(err error) string {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}

// callAs sends a request the way the window does: stamped with the workspace id it believes it is in.
func callAs(t *testing.T, m *Manager, workspaceID, method string, input any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(input)
	return m.Call(context.Background(), localapi.Request{Protocol: domain.Protocol, WorkspaceID: workspaceID, Method: method, Input: raw})
}

func hello(t *testing.T, m *Manager) localapi.Hello {
	t.Helper()
	raw, err := m.Call(context.Background(), localapi.Request{Protocol: domain.Protocol, Method: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	var h localapi.Hello
	json.Unmarshal(raw, &h)
	return h
}

func TestTheFirstRunHasNothingAndCreatesNothing(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	st := m.Start(e.ctx, "", "")
	if st.Current != nil || len(st.Workspaces) != 0 || st.Notice != "" || st.Root != e.root {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(e.registry); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("starting wrote a list")
	}
	if _, err := os.Stat(e.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("starting made a folder")
	}
	if _, err := m.Call(e.ctx, localapi.Request{Method: "hello"}); codeOf(err) != "no_workspace" {
		t.Fatalf("%v", err)
	}
}

func TestCreatingAWorkspaceNeedsNoAccountAndComesBackNextTime(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	if _, err := m.Create(e.ctx, "   "); codeOf(err) != "validation_failed" {
		t.Fatalf("a name is required: %v", err)
	}
	if _, err := m.Create(e.ctx, strings.Repeat("x", 81)); codeOf(err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	st := e.must(m.Create(e.ctx, "  Engineering  "))
	if st.Current == nil || st.Current.Name != "Engineering" || !st.Current.Available || len(st.Workspaces) != 1 {
		t.Fatalf("%+v", st)
	}
	info, _ := os.Stat(st.Current.Dir)
	if !strings.HasPrefix(st.Current.Dir, e.root) || info.Mode().Perm() != 0700 {
		t.Fatalf("%s %v", st.Current.Dir, info.Mode())
	}
	reg, _ := os.Stat(e.registry)
	if reg.Mode().Perm() != 0600 {
		t.Fatalf("the list is private: %v", reg.Mode())
	}
	// The name lives in the workspace's own data.
	h := hello(t, m)
	raw, err := callAs(t, m, h.WorkspaceID, "workspace.get", struct{}{})
	if err != nil || !strings.Contains(string(raw), `"name":"Engineering"`) {
		t.Fatalf("%s %v", raw, err)
	}
	// Next launch opens it again.
	again := e.manager().Start(e.ctx, "", "")
	if again.Current == nil || again.Current.Key != st.Current.Key || again.Notice != "" {
		t.Fatalf("%+v", again)
	}
	// The workspace entered last is the one that comes back, not the first one made.
	second := e.must(m.Create(e.ctx, "Second")).Current
	if got := e.manager().Start(e.ctx, "", ""); got.Current == nil || got.Current.Key != second.Key {
		t.Fatalf("%+v", got.Current)
	}
}

func TestSwitchingReachesOnlyTheChosenWorkspaceAndAStaleWindowIsRefused(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	a := e.must(m.Create(e.ctx, "Alpha")).Current
	ha := hello(t, m)
	if _, err := callAs(t, m, ha.WorkspaceID, "issues.create", map[string]any{"operationId": "op-alpha-0001", "title": "Only in Alpha", "description": "x"}); err != nil {
		t.Fatal(err)
	}
	b := e.must(m.Create(e.ctx, "Beta")).Current
	hb := hello(t, m)
	if ha.WorkspaceID == hb.WorkspaceID || a.Dir == b.Dir {
		t.Fatal("two workspaces share an identity")
	}
	// A window still stamped with Alpha cannot reach Beta's data.
	if _, err := callAs(t, m, ha.WorkspaceID, "issues.search", map[string]any{"text": "Alpha"}); err == nil || !strings.Contains(err.Error(), "Workspace mismatch") {
		t.Fatalf("a request for another workspace was answered: %v", err)
	}
	raw, err := callAs(t, m, hb.WorkspaceID, "issues.search", map[string]any{"text": "Alpha"})
	if err != nil || strings.Contains(string(raw), "Only in Alpha") {
		t.Fatalf("Beta sees Alpha's work: %s %v", raw, err)
	}
	// Back to Alpha: its work is there, and it is the one restored next time.
	st := e.must(m.Switch(e.ctx, a.Key))
	if st.Current.Key != a.Key || hello(t, m).WorkspaceID != ha.WorkspaceID {
		t.Fatalf("%+v", st.Current)
	}
	raw, _ = callAs(t, m, ha.WorkspaceID, "issues.search", map[string]any{"text": "Alpha"})
	if !strings.Contains(string(raw), "Only in Alpha") {
		t.Fatalf("%s", raw)
	}
	if got := e.manager().Start(e.ctx, "", ""); got.Current == nil || got.Current.Key != a.Key {
		t.Fatalf("the last workspace used is the one restored: %+v", got.Current)
	}
	// The most recently opened is listed first.
	if st.Workspaces[0].Key != a.Key {
		t.Fatalf("%+v", st.Workspaces)
	}
	if _, err := m.Switch(e.ctx, "nope"); codeOf(err) != "not_found" {
		t.Fatalf("%v", err)
	}
}

func TestAMissingWorkspaceIsReportedAndNeverRecreatedEmpty(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	a := e.must(m.Create(e.ctx, "On the external drive")).Current
	e.must(m.Create(e.ctx, "Local"))
	e.must(m.Switch(e.ctx, a.Key))
	moved := a.Dir + "-unplugged"
	// Stop Alpha's service first, as unplugging a drive would.
	if _, err := callAs(t, m, hello(t, m).WorkspaceID, "service.shutdown", struct{}{}); err != nil && !strings.Contains(err.Error(), "unavailable") {
		// some builds answer and then close; either way the service stops
	}
	time.Sleep(100 * time.Millisecond)
	if err := os.Rename(a.Dir, moved); err != nil {
		t.Fatal(err)
	}
	st := e.manager().Start(e.ctx, "", "")
	if st.Current != nil || !strings.Contains(st.Notice, "On the external drive") || !strings.Contains(st.Notice, "Nothing was created in its place") {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(a.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an empty workspace was made where the missing one was")
	}
	for _, v := range st.Workspaces {
		if v.Key == a.Key && (v.Available || !strings.Contains(v.Problem, "connect the drive")) {
			t.Fatalf("%+v", v)
		}
	}
	// A folder that is there but empty (its database removed) is not quietly made into a new, empty workspace.
	other := st.Workspaces[0]
	if other.Key == a.Key {
		other = st.Workspaces[1]
	}
	emptied := filepath.Join(e.base, "emptied")
	os.Rename(other.Dir, emptied)
	os.Mkdir(other.Dir, 0700)
	if _, err := e.manager().Switch(e.ctx, other.Key); err == nil {
		t.Fatal("an emptied workspace folder was opened")
	}
	m3 := e.manager()
	m3.Start(e.ctx, "", "")
	if _, err := m3.Switch(e.ctx, other.Key); codeOf(err) != "folder_missing" || !strings.Contains(err.Error(), "Nothing was created there") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(other.Dir, DBName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a database was made in the emptied folder")
	}
	// Once it is back, it opens.
	os.Rename(moved, a.Dir)
	m2 := e.manager()
	m2.Start(e.ctx, "", "")
	if st := e.must(m2.Switch(e.ctx, a.Key)); st.Current == nil || st.Current.Name != "On the external drive" {
		t.Fatalf("%+v", st.Current)
	}
}

func TestOpeningAFolderOpensAWorkspaceOrStartsOneInAnEmptyFolderAndRefusesAnythingElse(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	empty := filepath.Join(e.base, "Side project")
	os.Mkdir(empty, 0755)
	os.WriteFile(filepath.Join(empty, ".DS_Store"), []byte("x"), 0644)
	st := e.must(m.Open(e.ctx, empty))
	if st.Current == nil || st.Current.Name != "Side project" || st.Current.Dir != empty {
		t.Fatalf("%+v", st.Current)
	}
	if info, _ := os.Stat(empty); info.Mode().Perm() != 0700 {
		t.Fatalf("a folder made into a workspace is made private: %v", info.Mode())
	}
	// Opening the same folder again does not list it twice.
	e.must(m.Create(e.ctx, "Other"))
	st = e.must(m.Open(e.ctx, empty+"/"))
	if len(st.Workspaces) != 2 || st.Current.Dir != empty {
		t.Fatalf("%+v", st)
	}
	// A folder of other files is not taken over.
	docs := filepath.Join(e.base, "docs")
	os.Mkdir(docs, 0700)
	os.WriteFile(filepath.Join(docs, "notes.txt"), []byte("mine"), 0600)
	if _, err := m.Open(e.ctx, docs); codeOf(err) != "not_a_workspace" {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(docs, DBName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a database was put among someone's files")
	}
	// Not relative, not missing, not a file, not an alias, not too long, not readable by others.
	if _, err := m.Open(e.ctx, "relative/path"); codeOf(err) != "invalid_folder" {
		t.Fatalf("%v", err)
	}
	if _, err := m.Open(e.ctx, filepath.Join(e.base, "nothing-here")); codeOf(err) != "folder_missing" {
		t.Fatalf("%v", err)
	}
	if _, err := m.Open(e.ctx, filepath.Join(docs, "notes.txt")); codeOf(err) != "invalid_folder" {
		t.Fatalf("%v", err)
	}
	link := filepath.Join(e.base, "alias")
	os.Symlink(empty, link)
	if _, err := m.Open(e.ctx, link); codeOf(err) != "invalid_folder" {
		t.Fatalf("%v", err)
	}
	long := filepath.Join(e.base, strings.Repeat("d", 100))
	os.Mkdir(long, 0700)
	if _, err := m.Open(e.ctx, long); codeOf(err) != "path_too_long" || !strings.Contains(err.Error(), "at most 103") {
		t.Fatalf("%v", err)
	}
	shared := filepath.Join(e.base, "shared")
	os.Mkdir(shared, 0700)
	os.WriteFile(filepath.Join(shared, DBName), []byte{}, 0600)
	os.Chmod(shared, 0755)
	if _, err := m.Open(e.ctx, shared); codeOf(err) != "folder_not_private" || !strings.Contains(err.Error(), "chmod 700") {
		t.Fatalf("%v", err)
	}
	if info, _ := os.Stat(shared); info.Mode().Perm() != 0755 {
		t.Fatal("an existing workspace's permissions were changed without asking")
	}
}

func TestForgettingKeepsTheFolderAndTheWorkspaceInUseCannotBeForgotten(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	a := e.must(m.Create(e.ctx, "Alpha")).Current
	b := e.must(m.Create(e.ctx, "Beta")).Current
	if _, err := m.Forget(b.Key); codeOf(err) != "in_use" {
		t.Fatalf("%v", err)
	}
	st := e.must(m.Forget(a.Key))
	if len(st.Workspaces) != 1 || st.Workspaces[0].Key != b.Key {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, DBName)); err != nil {
		t.Fatal("forgetting deleted data")
	}
	if _, err := m.Forget(a.Key); codeOf(err) != "not_found" {
		t.Fatalf("%v", err)
	}
	// It can be opened again from its folder, with its name.
	if st := e.must(m.Open(e.ctx, a.Dir)); st.Current.Name != "Alpha" || len(st.Workspaces) != 2 {
		t.Fatalf("%+v", st)
	}
}

func TestAnUnreadableListIsSetAsideAndNothingElseIsTouched(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	a := e.must(m.Create(e.ctx, "Alpha")).Current
	os.WriteFile(e.registry, []byte(`{"version":1,"workspaces":[{"key":`), 0600)
	st := e.manager().Start(e.ctx, "", "")
	if st.Current != nil || len(st.Workspaces) != 0 || !strings.Contains(st.Notice, "could not be read") {
		t.Fatalf("%+v", st)
	}
	matches, _ := filepath.Glob(e.registry + ".unreadable-*")
	if len(matches) != 1 {
		t.Fatalf("the unreadable list is kept for a person to look at: %v", matches)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, DBName)); err != nil {
		t.Fatal("a workspace was touched")
	}
	// Nor is one with fields this version does not know.
	os.WriteFile(e.registry, []byte(`{"version":1,"last":"","workspaces":[],"sync":"cloud"}`), 0600)
	if st := e.manager().Start(e.ctx, "", ""); !strings.Contains(st.Notice, "could not be read") {
		t.Fatalf("%+v", st)
	}
	// A list from a newer version is not guessed at either.
	os.WriteFile(e.registry, []byte(`{"version":2,"last":"","workspaces":[]}`), 0600)
	if st := e.manager().Start(e.ctx, "", ""); !strings.Contains(st.Notice, "could not be read") {
		t.Fatalf("%+v", st)
	}
}

func TestStartingFromABackupMakesANewWorkspaceAndLeavesTheBackupAlone(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	a := e.must(m.Create(e.ctx, "Alpha")).Current
	h := hello(t, m)
	callAs(t, m, h.WorkspaceID, "issues.create", map[string]any{"operationId": "op-alpha-0002", "title": "Survives the trip", "description": "x"})
	raw, err := callAs(t, m, h.WorkspaceID, "backup.create", struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Path string `json:"path"`
	}
	json.Unmarshal(raw, &b)
	if b.Path == "" {
		t.Fatalf("%s", raw)
	}
	before, _ := os.ReadFile(b.Path)

	st := e.must(m.CreateFromBackup(e.ctx, "", b.Path))
	if st.Current == nil || st.Current.Key == a.Key || st.Current.Dir == a.Dir || st.Current.Name != "Alpha" {
		t.Fatalf("a restored workspace keeps its name unless given one: %+v", st.Current)
	}
	h2 := hello(t, m)
	raw, _ = callAs(t, m, h2.WorkspaceID, "issues.search", map[string]any{"text": "Survives"})
	if !strings.Contains(string(raw), "Survives the trip") {
		t.Fatalf("%s", raw)
	}
	after, _ := os.ReadFile(b.Path)
	if string(before) != string(after) {
		t.Fatal("the backup was changed")
	}
	st = e.must(m.CreateFromBackup(e.ctx, "Alpha, restored", b.Path))
	if st.Current.Name != "Alpha, restored" {
		t.Fatalf("%+v", st.Current)
	}
	// A file that is not a backup leaves nothing behind.
	bogus := filepath.Join(e.base, "not-a-backup.db")
	os.WriteFile(bogus, []byte("nope"), 0600)
	entries, _ := os.ReadDir(e.root)
	if _, err := m.CreateFromBackup(e.ctx, "X", bogus); codeOf(err) != "restore_failed" {
		t.Fatalf("%v", err)
	}
	if again, _ := os.ReadDir(e.root); len(again) != len(entries) {
		t.Fatal("a failed restore left a folder")
	}
	if _, err := m.CreateFromBackup(e.ctx, "X", "relative.db"); codeOf(err) != "invalid_backup" {
		t.Fatalf("%v", err)
	}
}

func TestAPreviewWorkspaceFromBeforeNamesIsAdoptedOnceAndKept(t *testing.T) {
	e := newEnv(t)
	preview := filepath.Join(e.base, "Tiimi-P0")
	m := e.manager()
	m.Start(e.ctx, preview, "") // made by the old launch path
	e.manager()
	os.Remove(e.registry)
	// A fresh list adopts the existing preview workspace instead of asking to create one.
	st := e.manager().Start(e.ctx, "", preview)
	if st.Current == nil || st.Current.Dir != preview || st.Current.Name != "Tiimi-P0" {
		t.Fatalf("%+v", st)
	}
	// An empty or absent preview folder is not adopted.
	os.Remove(e.registry)
	emptyPreview := filepath.Join(e.base, "empty-preview")
	os.Mkdir(emptyPreview, 0700)
	if st := e.manager().Start(e.ctx, "", emptyPreview); st.Current != nil {
		t.Fatalf("%+v", st)
	}
	if _, err := os.Stat(filepath.Join(emptyPreview, DBName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a workspace was started in an empty preview folder")
	}
	os.Remove(e.registry)
	if st := e.manager().Start(e.ctx, "", filepath.Join(e.base, "absent")); st.Current != nil {
		t.Fatalf("%+v", st)
	}
}

func TestRenamingChangesTheDataAndTheList(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	if _, err := m.Rename(e.ctx, "x"); codeOf(err) != "no_workspace" {
		t.Fatalf("%v", err)
	}
	a := e.must(m.Create(e.ctx, "Alpha")).Current
	if _, err := m.Rename(e.ctx, ""); codeOf(err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	st := e.must(m.Rename(e.ctx, "Platform team"))
	if st.Current.Name != "Platform team" {
		t.Fatalf("%+v", st.Current)
	}
	// The name is the workspace's: a fresh list that opens the folder finds it.
	os.Remove(e.registry)
	m2 := e.manager()
	m2.Start(e.ctx, "", "")
	if st := e.must(m2.Open(e.ctx, a.Dir)); st.Current.Name != "Platform team" {
		t.Fatalf("%+v", st.Current)
	}
}

func TestTheListIsBounded(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	m.mu.Lock()
	for i := 0; i < MaxWorkspaces; i++ {
		m.reg.Workspaces = append(m.reg.Workspaces, Entry{Key: newKey(), Dir: "/nowhere/" + newKey(), Name: "old"})
	}
	m.mu.Unlock()
	if _, err := m.Create(e.ctx, "One too many"); codeOf(err) != "too_many_workspaces" {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(e.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a folder was made for a workspace that could not be listed")
	}
	empty := filepath.Join(e.base, "empty")
	os.Mkdir(empty, 0755)
	if _, err := m.Open(e.ctx, empty); codeOf(err) != "too_many_workspaces" {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(empty, DBName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a workspace was started in a folder that could not be listed")
	}
}

type fakePicker struct {
	folder, file string
	opened       *[]string
}

func (p fakePicker) OpenURL(u string) error {
	if p.opened != nil {
		*p.opened = append(*p.opened, u)
	}
	return nil
}

func (p fakePicker) Folder(string) (string, error)     { return p.folder, nil }
func (p fakePicker) BackupFile(string) (string, error) { return p.file, nil }

func TestTheWindowsRequestsGoThroughOneStrictEntry(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	r, err := m.Desktop(e.ctx, "desktop.create", json.RawMessage(`{"name":"Alpha"}`), fakePicker{})
	if err != nil || r.Current == nil || r.Current.Name != "Alpha" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = m.Desktop(e.ctx, "desktop.create", json.RawMessage(`{"name":"B","path":"/etc"}`), fakePicker{}); codeOf(err) != "validation_failed" {
		t.Fatalf("an unknown key is refused, not ignored: %v", err)
	}
	if _, err = m.Desktop(e.ctx, "desktop.delete", nil, fakePicker{}); codeOf(err) != "unknown_method" {
		t.Fatalf("%v", err)
	}
	// Cancelling a chooser changes nothing and says it was cancelled.
	r, err = m.Desktop(e.ctx, "desktop.open", nil, fakePicker{})
	if err != nil || !r.Canceled || r.Current.Name != "Alpha" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = m.Desktop(e.ctx, "desktop.restore", json.RawMessage(`{"name":"X"}`), fakePicker{})
	if err != nil || !r.Canceled || len(r.Workspaces) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	// A chosen folder opens.
	dir := filepath.Join(e.base, "chosen")
	os.Mkdir(dir, 0700)
	r, err = m.Desktop(e.ctx, "desktop.open", nil, fakePicker{folder: dir})
	if err != nil || r.Current.Dir != dir || r.Canceled {
		t.Fatalf("%+v %v", r, err)
	}
	byName := func(r DesktopResult, name string) View {
		for _, v := range r.Workspaces {
			if v.Name == name {
				return v
			}
		}
		t.Fatalf("no %s in %+v", name, r.Workspaces)
		return View{}
	}
	if r.Workspaces[0].Dir != dir {
		t.Fatalf("the one opened last is listed first: %+v", r.Workspaces)
	}
	a := byName(r, "Alpha")
	if r, err = m.Desktop(e.ctx, "desktop.switch", json.RawMessage(`{"key":"`+a.Key+`"}`), fakePicker{}); err != nil || r.Current.Key != a.Key {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err = m.Desktop(e.ctx, "desktop.rename", json.RawMessage(`{"name":"Alpha 2"}`), fakePicker{}); err != nil || r.Current.Name != "Alpha 2" {
		t.Fatalf("%+v %v", r, err)
	}
	other := byName(r, "chosen").Key
	if r, err = m.Desktop(e.ctx, "desktop.forget", json.RawMessage(`{"key":"`+other+`"}`), fakePicker{}); err != nil || len(r.Workspaces) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err = m.Desktop(e.ctx, "desktop.workspaces", nil, fakePicker{}); err != nil || r.Current.Name != "Alpha 2" {
		t.Fatalf("%+v %v", r, err)
	}
	if !IsDesktop("desktop.switch") || IsDesktop("issues.search") {
		t.Fatal("IsDesktop")
	}
}

func TestOnlyFullHTTPSAndMailtoLinksOpenOutsideTheWindow(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	var opened []string
	p := fakePicker{opened: &opened}
	for _, ok := range []string{"https://example.com/a?b=c", "mailto:someone@example.com", " https://example.com "} {
		if _, err := m.Desktop(e.ctx, "desktop.open_url", json.RawMessage(`{"url":`+strconvQuote(ok)+`}`), p); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://example.com", "javascript:alert(1)", "file:///etc/passwd", "https:///nohost", "//example.com", "https://user:pw@example.com", "attachment:abc", "#/issues/TI-1", ""} {
		if _, err := m.Desktop(e.ctx, "desktop.open_url", json.RawMessage(`{"url":`+strconvQuote(bad)+`}`), p); codeOf(err) != "invalid_url" {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if len(opened) != 3 || opened[2] != "https://example.com" {
		t.Fatalf("%v", opened)
	}
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestALinkWaitsForTheWindowOnceAndTheCaptureShortcutSaysIfItWorks(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	m.Start(e.ctx, "", "")
	st := e.must(m.Create(e.ctx, "Alpha"))
	if st.Current.WorkspaceID == "" || st.Current.WorkspaceID != hello(t, m).WorkspaceID {
		t.Fatalf("the list knows each workspace's own id, so a link can find it: %+v", st.Current)
	}
	for _, bad := range []string{"https://example.com", "javascript:alert(1)", "tiimi:" + strings.Repeat("x", MaxLink)} {
		if m.OfferLink(bad) {
			t.Fatalf("%q was kept", bad)
		}
	}
	if !m.OfferLink("tiimi://issue/TI-12") {
		t.Fatal("a tiimi link was refused")
	}
	r, err := m.Desktop(e.ctx, "desktop.take_link", nil, fakePicker{})
	if err != nil || r.Link != "tiimi://issue/TI-12" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ = m.Desktop(e.ctx, "desktop.take_link", nil, fakePicker{}); r.Link != "" {
		t.Fatal("a link is handed over once")
	}
	m.SetCapture("Ctrl+Alt+T", nil)
	if r, _ = m.Desktop(e.ctx, "desktop.capture_status", nil, fakePicker{}); r.Capture == nil || !r.Capture.Active || r.Capture.Keys != "Ctrl+Alt+T" {
		t.Fatalf("%+v", r.Capture)
	}
	m.SetCapture("Ctrl+Alt+T", errors.New("already registered"))
	if r, _ = m.Desktop(e.ctx, "desktop.capture_status", nil, fakePicker{}); r.Capture.Active || !strings.Contains(r.Capture.Problem, "another app may use it") {
		t.Fatalf("%+v", r.Capture)
	}
}
