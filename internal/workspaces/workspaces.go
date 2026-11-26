// Package workspaces is the desktop app's list of the workspaces this Mac knows, and the one it is connected to
// (B015). A workspace is a private folder with its own database and its own service; this package never reads or
// writes a workspace's data itself. It only remembers where workspaces are, starts or reaches their service, and
// switches which one the window talks to.
//
// Rules:
//   - No account and no network: creating, opening and restoring are local.
//   - Nothing is ever deleted. Forgetting a workspace removes it from the list; its folder is untouched.
//   - A workspace that is missing (an unplugged drive, a moved folder) is reported, never silently recreated empty.
//   - Only one workspace is connected at a time, and a request can only reach the one that is connected now.
package workspaces

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
)

const (
	RegistryVersion = 1
	DBName          = "workspace.db"
	// MaxSocketPath is the longest path a Unix socket may have on macOS (sun_path is 104 bytes, NUL included). Each
	// workspace's service listens at <folder>/service.sock, so a folder whose path is too long cannot be served.
	MaxSocketPath = 103
	socketName    = "service.sock"
	MaxWorkspaces = 50
)

// Entry is one workspace this Mac knows.
type Entry struct {
	Key string `json:"key"`
	// WorkspaceID is the workspace's own id (from its data), so a link that names a workspace can find it here.
	WorkspaceID  string `json:"workspaceId,omitempty"`
	Dir          string `json:"dir"`
	Name         string `json:"name"`
	AddedAt      string `json:"addedAt"`
	LastOpenedAt string `json:"lastOpenedAt"`
}

// View is an entry as the window shows it.
type View struct {
	Entry
	Current bool `json:"current"`
	// Available is false when the folder is not there or holds no workspace; Problem says which.
	Available bool   `json:"available"`
	Problem   string `json:"problem,omitempty"`
}

// Status is everything the window needs to show the workspace menu or the first-run screen.
type Status struct {
	Current    *View  `json:"current"`
	Workspaces []View `json:"workspaces"`
	// Notice explains something that happened at start (the last workspace is missing, the list was unreadable).
	Notice string `json:"notice,omitempty"`
	// Root is where new workspaces are created.
	Root string `json:"root"`
}

type registry struct {
	Version    int     `json:"version"`
	Last       string  `json:"last"`
	Workspaces []Entry `json:"workspaces"`
}

// Conn reaches one workspace's service. localapi.Supervisor is the real one.
type Conn interface {
	Ensure(ctx context.Context) (localapi.Hello, error)
	Call(ctx context.Context, r localapi.Request) (json.RawMessage, error)
}

// Manager owns the list and the current connection.
type Manager struct {
	path    string
	root    string
	connect func(dir string) Conn
	now     func() time.Time

	mu  sync.Mutex
	reg registry
	// link is a tiimi:// link that arrived before the window was ready to take it; capture says whether the
	// system-wide capture shortcut could be registered.
	link    string
	capture Capture
	cur     Conn
	curKey  string
	hello   localapi.Hello
	notice  string
}

// New makes a manager whose list lives at registryPath and whose new workspaces go under root.
func New(registryPath, root string, connect func(dir string) Conn) *Manager {
	return &Manager{path: registryPath, root: root, connect: connect, now: time.Now}
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") } // fixed width, so it sorts as text

func newKey() string {
	var b [5]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// load reads the list. A missing list is an empty one; an unreadable one is set aside (never deleted) and the
// person is told, since their workspaces themselves are untouched.
func (m *Manager) load() {
	m.reg = registry{Version: RegistryVersion}
	raw, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var r registry
	if err == nil {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		err = dec.Decode(&r)
	}
	if err == nil && r.Version != RegistryVersion {
		err = fmt.Errorf("version %d", r.Version)
	}
	if err != nil {
		aside := m.path + ".unreadable-" + m.now().UTC().Format("20060102T150405Z")
		os.Rename(m.path, aside)
		m.notice = "The list of workspaces could not be read, so it was set aside as " + filepath.Base(aside) + ". No workspace was changed: open each one again from its folder."
		return
	}
	m.reg = r
}

// save writes the list atomically, readable only by this account.
func (m *Manager) save() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m.reg, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func fail(code, msg string) error { return domain.Fail(code, msg, "") }

// Check says whether a folder can be a workspace: "workspace" (it holds one), "empty" (one can be made there), or an
// error that says why not.
func Check(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fail("invalid_folder", "Choose a folder by its full path")
	}
	if n := len(filepath.Join(dir, socketName)); n > MaxSocketPath {
		return "", fail("path_too_long", fmt.Sprintf("This folder's path is too long for macOS to serve a workspace from it (%d characters with the service file; at most %d). Choose a folder closer to your home folder.", n, MaxSocketPath))
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fail("folder_missing", "There is no folder at "+dir+". If it is on a drive, connect the drive and try again.")
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", fail("invalid_folder", "Choose a real folder, not a file or an alias")
	}
	if db, err := os.Lstat(filepath.Join(dir, DBName)); err == nil && db.Mode().IsRegular() {
		if info.Mode().Perm()&0077 != 0 {
			return "", fail("folder_not_private", fmt.Sprintf("This workspace's folder can be read by other accounts on this Mac (permissions %o). Tiimi keeps workspaces private: run chmod 700 on the folder, then open it again.", info.Mode().Perm()))
		}
		return "workspace", nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Name() != ".DS_Store" {
			return "", fail("not_a_workspace", "This folder already holds other files and is not a Tiimi workspace. Choose a workspace folder, or an empty one to start a new workspace in.")
		}
	}
	return "empty", nil
}

func (m *Manager) find(key string) int {
	for i, e := range m.reg.Workspaces {
		if e.Key == key {
			return i
		}
	}
	return -1
}

func (m *Manager) findDir(dir string) int {
	for i, e := range m.reg.Workspaces {
		if filepath.Clean(e.Dir) == filepath.Clean(dir) {
			return i
		}
	}
	return -1
}

func (m *Manager) view(e Entry) View {
	v := View{Entry: e, Current: e.Key == m.curKey && m.cur != nil}
	if kind, err := Check(e.Dir); err != nil {
		v.Problem = err.Error()
		var de *domain.Error
		if errors.As(err, &de) {
			v.Problem = de.Message
		}
	} else if kind != "workspace" {
		v.Problem = "The folder is there but holds no workspace any more."
	} else {
		v.Available = true
	}
	return v
}

// Status reports the list, the current workspace and any notice.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status()
}

func (m *Manager) status() Status {
	st := Status{Workspaces: []View{}, Notice: m.notice, Root: m.root}
	list := append([]Entry(nil), m.reg.Workspaces...)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].LastOpenedAt != list[j].LastOpenedAt {
			return list[i].LastOpenedAt > list[j].LastOpenedAt
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	for _, e := range list {
		v := m.view(e)
		st.Workspaces = append(st.Workspaces, v)
		if v.Current {
			cur := v
			st.Current = &cur
		}
	}
	return st
}

// Start chooses the workspace at launch: the one asked for on the command line, else the last one opened, else an
// existing preview workspace from before workspaces had names. With none, the window shows the first-run screen.
func (m *Manager) Start(ctx context.Context, flagDir, previewDir string) Status {
	m.mu.Lock()
	m.load()
	m.mu.Unlock()
	switch {
	case flagDir != "":
		// A folder named on the command line is an explicit request to use it, so it is made if absent.
		os.MkdirAll(flagDir, 0700)
		if _, err := m.Open(ctx, flagDir); err != nil {
			m.setNotice("The workspace asked for at launch could not be opened: " + message(err))
		}
	case m.lastKey() != "":
		key, name, dir := m.lastEntry()
		if _, err := m.Switch(ctx, key); err != nil {
			m.setNotice(fmt.Sprintf("The last workspace you used, %s, could not be opened from %s: %s Nothing was created in its place.", name, dir, message(err)))
		}
	case previewDir != "":
		if kind, err := Check(previewDir); err == nil && kind == "workspace" {
			if _, err := m.Open(ctx, previewDir); err != nil {
				m.setNotice("The existing preview workspace could not be opened: " + message(err))
			}
		}
	}
	return m.Status()
}

func message(err error) string {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Message
	}
	return err.Error()
}

func (m *Manager) setNotice(s string) {
	m.mu.Lock()
	m.notice = s
	m.mu.Unlock()
}

func (m *Manager) lastKey() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.find(m.reg.Last) < 0 {
		return ""
	}
	return m.reg.Last
}

func (m *Manager) lastEntry() (string, string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.reg.Workspaces[m.find(m.reg.Last)]
	return e.Key, e.Name, e.Dir
}

// person calls the connected service as the local person.
func call[T any](ctx context.Context, c Conn, h localapi.Hello, method string, input any) (T, error) {
	var out T
	raw, err := json.Marshal(input)
	if err != nil {
		return out, err
	}
	res, err := c.Call(ctx, localapi.Request{Protocol: domain.Protocol, WorkspaceID: h.WorkspaceID, Method: method, Input: raw})
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(res, &out)
}

// connectTo starts or reaches the service for dir and reads the workspace's name.
func (m *Manager) connectTo(ctx context.Context, dir string) (Conn, localapi.Hello, domain.WorkspaceInfo, error) {
	c := m.connect(dir)
	h, err := c.Ensure(ctx)
	if err != nil {
		return nil, h, domain.WorkspaceInfo{}, err
	}
	info, err := call[domain.WorkspaceInfo](ctx, c, h, "workspace.get", struct{}{})
	return c, h, info, err
}

// use makes a connected workspace the current one and records it as the last opened.
func (m *Manager) use(c Conn, h localapi.Hello, e Entry) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.LastOpenedAt = stamp(m.now())
	e.WorkspaceID = h.WorkspaceID
	if i := m.find(e.Key); i >= 0 {
		m.reg.Workspaces[i] = e
	} else {
		if len(m.reg.Workspaces) >= MaxWorkspaces {
			return m.status(), fail("too_many_workspaces", fmt.Sprintf("This Mac's list holds at most %d workspaces; forget one you no longer use (its folder is kept).", MaxWorkspaces))
		}
		m.reg.Workspaces = append(m.reg.Workspaces, e)
	}
	m.reg.Last = e.Key
	m.cur, m.curKey, m.hello, m.notice = c, e.Key, h, ""
	return m.status(), m.save()
}

func nameOr(info domain.WorkspaceInfo, fallback string) string {
	if strings.TrimSpace(info.Name) != "" {
		return info.Name
	}
	return fallback
}

// Switch connects to a workspace on the list.
func (m *Manager) Switch(ctx context.Context, key string) (Status, error) {
	m.mu.Lock()
	i := m.find(key)
	if i < 0 {
		m.mu.Unlock()
		return m.Status(), fail("not_found", "That workspace is not on this Mac's list")
	}
	e := m.reg.Workspaces[i]
	m.mu.Unlock()
	kind, err := Check(e.Dir)
	if err != nil {
		return m.Status(), err
	}
	if kind != "workspace" {
		return m.Status(), fail("folder_missing", "The folder "+e.Dir+" no longer holds a workspace. Nothing was created there.")
	}
	c, h, info, err := m.connectTo(ctx, e.Dir)
	if err != nil {
		return m.Status(), err
	}
	e.Name = nameOr(info, e.Name)
	return m.use(c, h, e)
}

// Open adds a folder: a workspace folder is opened; an empty folder becomes a new workspace named after it.
func (m *Manager) Open(ctx context.Context, dir string) (Status, error) {
	dir = filepath.Clean(dir)
	m.mu.Lock()
	if i := m.findDir(dir); i >= 0 {
		key := m.reg.Workspaces[i].Key
		m.mu.Unlock()
		return m.Switch(ctx, key)
	}
	m.mu.Unlock()
	if err := m.room(); err != nil {
		return m.Status(), err
	}
	kind, err := Check(dir)
	if err != nil {
		return m.Status(), err
	}
	if kind == "empty" {
		if err = os.Chmod(dir, 0700); err != nil {
			return m.Status(), err
		}
	}
	c, h, info, err := m.connectTo(ctx, dir)
	if err != nil {
		return m.Status(), err
	}
	name := nameOr(info, filepath.Base(dir))
	if info.Name == "" {
		if info, err = call[domain.WorkspaceInfo](ctx, c, h, "workspace.rename", domain.RenameWorkspace{OperationID: "name-" + newKey() + newKey(), Name: clip(name)}); err == nil {
			name = info.Name
		}
	}
	return m.use(c, h, Entry{Key: newKey(), Dir: dir, Name: name, AddedAt: stamp(m.now())})
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > domain.MaxWorkspaceName {
		return string(r[:domain.MaxWorkspaceName])
	}
	if s == "" {
		return "Workspace"
	}
	return s
}

// room refuses before anything is made when the list is full.
func (m *Manager) room() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.reg.Workspaces) >= MaxWorkspaces {
		return fail("too_many_workspaces", fmt.Sprintf("This Mac's list holds at most %d workspaces; forget one you no longer use (its folder is kept).", MaxWorkspaces))
	}
	return nil
}

// newFolder makes a private folder for a new workspace under the root.
func (m *Manager) newFolder() (string, error) {
	if err := m.room(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return "", err
	}
	dir := filepath.Join(m.root, newKey())
	if n := len(filepath.Join(dir, socketName)); n > MaxSocketPath {
		return "", fail("path_too_long", fmt.Sprintf("The folder for new workspaces (%s) has too long a path for macOS to serve a workspace from it.", m.root))
	}
	return dir, os.Mkdir(dir, 0700)
}

// Create makes a new, empty workspace with a name and connects to it.
func (m *Manager) Create(ctx context.Context, name string) (Status, error) {
	name, err := domain.ValidWorkspaceName(name)
	if err != nil {
		return m.Status(), err
	}
	dir, err := m.newFolder()
	if err != nil {
		return m.Status(), err
	}
	return m.adopt(ctx, dir, name)
}

// adopt connects to a new workspace folder, names it and makes it current; a folder that fails is removed only when
// it holds nothing a person made.
func (m *Manager) adopt(ctx context.Context, dir, name string) (Status, error) {
	c, h, info, err := m.connectTo(ctx, dir)
	if err == nil && name != "" && info.Name != name {
		info, err = call[domain.WorkspaceInfo](ctx, c, h, "workspace.rename", domain.RenameWorkspace{OperationID: "name-" + newKey() + newKey(), Name: name})
	}
	if err != nil {
		return m.Status(), err
	}
	return m.use(c, h, Entry{Key: newKey(), Dir: dir, Name: nameOr(info, "Workspace"), AddedAt: stamp(m.now())})
}

// CreateFromBackup makes a new workspace from a Tiimi backup file and connects to it. The backup itself is only read.
func (m *Manager) CreateFromBackup(ctx context.Context, name, backupPath string) (Status, error) {
	if name != "" {
		var err error
		if name, err = domain.ValidWorkspaceName(name); err != nil {
			return m.Status(), err
		}
	}
	if !filepath.IsAbs(backupPath) {
		return m.Status(), fail("invalid_backup", "Choose a backup file by its full path")
	}
	dir, err := m.newFolder()
	if err != nil {
		return m.Status(), err
	}
	if _, err = localapi.RestoreOffline(ctx, dir, backupPath, true); err != nil {
		os.RemoveAll(dir) // nothing but the failed copy is in it
		return m.Status(), fail("restore_failed", "That backup could not be restored: "+message(err))
	}
	return m.adopt(ctx, dir, name)
}

// Forget removes a workspace from this Mac's list. Its folder and data are never touched.
func (m *Manager) Forget(key string) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.find(key)
	if i < 0 {
		return m.status(), fail("not_found", "That workspace is not on this Mac's list")
	}
	if key == m.curKey && m.cur != nil {
		return m.status(), fail("in_use", "This is the workspace you are in. Switch to another first.")
	}
	m.reg.Workspaces = append(m.reg.Workspaces[:i], m.reg.Workspaces[i+1:]...)
	if m.reg.Last == key {
		m.reg.Last = ""
	}
	return m.status(), m.save()
}

// Rename names the current workspace, in its data and on the list.
func (m *Manager) Rename(ctx context.Context, name string) (Status, error) {
	m.mu.Lock()
	c, h, key := m.cur, m.hello, m.curKey
	m.mu.Unlock()
	if c == nil {
		return m.Status(), ErrNoWorkspace
	}
	info, err := call[domain.WorkspaceInfo](ctx, c, h, "workspace.rename", domain.RenameWorkspace{OperationID: "name-" + newKey() + newKey(), Name: name})
	if err != nil {
		return m.Status(), err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.find(key); i >= 0 {
		m.reg.Workspaces[i].Name = info.Name
	}
	return m.status(), m.save()
}

// ErrNoWorkspace is what a request gets before any workspace is open.
var ErrNoWorkspace = domain.Fail("no_workspace", "No workspace is open. Create one, open a folder or start from a backup.", "")

// Call sends a request to the current workspace. A request stamped for another workspace (a window still showing a
// workspace it switched away from) is refused by that workspace's service, so it never reaches the wrong data.
func (m *Manager) Call(ctx context.Context, r localapi.Request) (json.RawMessage, error) {
	m.mu.Lock()
	c := m.cur
	m.mu.Unlock()
	if c == nil {
		return nil, ErrNoWorkspace
	}
	return c.Call(ctx, r)
}

// Capture is the state of the system-wide capture shortcut: the keys, and whether macOS let Tiimi have them.
type Capture struct {
	Keys    string `json:"keys"`
	Active  bool   `json:"active"`
	Problem string `json:"problem,omitempty"`
}

// SetCapture records whether the capture shortcut was registered; another app may already own the keys.
func (m *Manager) SetCapture(keys string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.capture = Capture{Keys: keys, Active: err == nil}
	if err != nil {
		m.capture.Problem = "macOS did not give Tiimi this shortcut (another app may use it): " + err.Error()
	}
}

// MaxLink bounds a tiimi:// link kept for the window.
const MaxLink = 4096

// OfferLink keeps a tiimi:// link for the window to take. Anything that is not one is dropped and reported false.
func (m *Manager) OfferLink(link string) bool {
	if len(link) > MaxLink || !strings.HasPrefix(strings.ToLower(link), "tiimi:") {
		return false
	}
	m.mu.Lock()
	m.link = link
	m.mu.Unlock()
	return true
}

// TakeLink hands the kept link to the window once.
func (m *Manager) TakeLink() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.link
	m.link = ""
	return l
}
