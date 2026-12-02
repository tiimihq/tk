package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tiimihq/tk/cmd/tiimi/updates"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/localapi"
	"github.com/tiimihq/tk/internal/workspaces"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

//go:embed all:assets
var assets embed.FS

// Bridge is the sole bound facade. No arbitrary process or file access is exported: requests go to the current
// workspace's service, and desktop.* requests (the workspace list, switching, creating, opening, restoring) go to the
// workspace manager, which shows the Mac's own choosers for folders and backups.
type Bridge struct {
	manager *workspaces.Manager
	app     *application.App
	window  *application.WebviewWindow
	updates *updates.Controller
}

// Call never carries an agent credential: the window is the person. A transport failure restarts the current
// workspace's helper and retries once (see localapi.Supervisor for why that is safe).
//
// A tiimi:// link waiting for the page is handed only to the main window: if another window took it, the link would
// open where the person is not looking.
func (b *Bridge) Call(call context.Context, request localapi.Request) localapi.Response {
	request.Credential = ""
	ctx := context.Background()
	if request.Method == "desktop.take_link" && !b.fromMain(call) {
		raw, _ := json.Marshal(workspaces.DesktopResult{Status: b.manager.Status()})
		return localapi.Response{Result: json.RawMessage(raw)}
	}
	var result any
	var e error
	if isUpdate(request.Method) {
		result, e = b.updateCall(request.Method, request.Input)
	} else if workspaces.IsDesktop(request.Method) {
		var r workspaces.DesktopResult
		r, e = b.manager.Desktop(ctx, request.Method, request.Input, b)
		result = r
		b.title(r.Status)
	} else {
		var raw json.RawMessage
		raw, e = b.manager.Call(ctx, request)
		result = raw
	}
	if e != nil {
		var de *domain.Error
		if !errors.As(e, &de) {
			de = &domain.Error{Code: "service_unavailable", Message: "The local service is unavailable and could not be restarted. See service.log in the workspace folder. (" + e.Error() + ")"}
		}
		return localapi.Response{Error: de}
	}
	raw, _ := json.Marshal(result)
	return localapi.Response{Result: json.RawMessage(raw)}
}

// fromMain says whether a call came from the main window (Wails puts the calling window in the call's context).
func (b *Bridge) fromMain(call context.Context) bool {
	w, ok := call.Value(application.WindowKey).(application.Window)
	return !ok || w == nil || b.window == nil || w.ID() == b.window.ID()
}

// Folder and BackupFile show the Mac's own choosers.
func (b *Bridge) Folder(title string) (string, error) {
	d := b.app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).SetTitle(title).SetButtonText("Open")
	if b.window != nil {
		d = d.AttachToWindow(b.window)
	}
	return d.PromptForSingleSelection()
}

func (b *Bridge) BackupFile(title string) (string, error) {
	d := b.app.Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).SetTitle(title).AddFilter("Tiimi backups", "*.db").SetButtonText("Restore")
	if b.window != nil {
		d = d.AttachToWindow(b.window)
	}
	return d.PromptForSingleSelection()
}

// captureKeys is the system-wide shortcut that opens the capture box from any app (B020).
const captureKeys = "Ctrl+Alt+T"

// native wires the parts of the app that live outside the page: the menu bar, the system-wide capture shortcut and
// tiimi:// links. Each one only tells the page what happened; the page decides what to show.
func (b *Bridge) native() {
	// The standard App, Edit and Window menus stay, so copy, paste, undo, hide and quit keep working.
	menu := application.NewMenu()
	menu.AddRole(application.AppMenu)
	file := menu.AddSubmenu("File")
	file.Add("Capture an Issue…").OnClick(func(*application.Context) { b.capture() })
	file.Add("Command Palette…").OnClick(func(*application.Context) { b.front(); b.tell("tiimi:palette") })
	file.AddSeparator()
	file.Add("Workspaces…").OnClick(func(*application.Context) { b.front(); b.tell("tiimi:link", "tiimi://workspaces") })
	menu.AddRole(application.EditMenu)
	// Text size (B022): ⌘+ and ⌘− zoom the whole window, so text and layout grow together; ⌘0 is actual size. The
	// stock View menu is not used because its Reload (⌘R) would throw away unsaved work.
	view := menu.AddSubmenu("View")
	view.AddRole(application.ResetZoom)
	view.AddRole(application.ZoomIn)
	view.AddRole(application.ZoomOut)
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)
	menu.AddRole(application.WindowMenu)
	help := menu.AddSubmenu("Help")
	help.Add("Keyboard Shortcuts").OnClick(func(*application.Context) { b.front(); b.tell("tiimi:shortcuts") })
	b.app.Menu.SetApplicationMenu(menu)
	// Registered once the app runs, so a refusal from macOS (another app owns the keys) is known and shown.
	b.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		b.manager.SetCapture(captureKeys, b.app.GlobalShortcut.Register(captureKeys, b.capture))
	})
	// A tiimi:// link opened in another app is kept until the page takes it (it may arrive before the page is ready).
	b.app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		b.openLink(e.Context().URL())
	})
}

// front shows the window and brings it forward, so what a menu, shortcut or link opens is seen.
func (b *Bridge) front() {
	if b.window != nil {
		b.window.Show()
		b.window.Restore()
		b.window.Focus()
	}
}

// tell sends a shell event to the main window only. A link is kept until one page takes it, so if every window
// heard about it, whichever asked first would get it, not necessarily the window the person is looking at.
func (b *Bridge) tell(name string, data ...any) {
	if b.window != nil {
		b.window.EmitEvent(name, data...)
		return
	}
	b.app.Event.Emit(name, data...)
}

// capture brings the window forward and opens quick capture (the system-wide shortcut and the File menu).
func (b *Bridge) capture() { b.front(); b.tell("tiimi:capture") }

// openLink keeps a tiimi:// link for the page and tells it one is waiting; anything else is dropped.
func (b *Bridge) openLink(link string) {
	if b.manager.OfferLink(link) {
		b.front()
		b.tell("tiimi:link")
	}
}

// OpenURL opens a link in the person's default browser or mail app, never inside the window.
func (b *Bridge) OpenURL(u string) error { return b.app.Browser.OpenURL(u) }

// title names the window after the workspace it shows.
func (b *Bridge) title(st workspaces.Status) {
	if b.window == nil {
		return
	}
	if st.Current != nil {
		b.window.SetTitle("Tiimi · " + st.Current.Name)
	} else {
		b.window.SetTitle("Tiimi")
	}
}

// launcher starts the adjacent tk-service helper, logging to the workspace's service.log.
func launcher(dir string) (*exec.Cmd, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	logfile, e := os.OpenFile(filepath.Join(dir, "service.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer logfile.Close() // the child keeps its own descriptor
	command := exec.Command(filepath.Join(filepath.Dir(exe), "tk-service"), "tiimi", "serve", dir)
	command.Stdout, command.Stderr = logfile, logfile
	return command, nil
}

func main() {
	// Relaunched by an update to swap the new version in: that is all this process does, before it touches any
	// workspace (Wails would do this too, but only once the workspace below had already been opened).
	updater.HandleHelperMode()
	home, e := os.UserConfigDir()
	if e != nil {
		log.Fatal(e)
	}
	dir := flag.String("workspace", "", "open this workspace folder (made if absent) instead of the last one used")
	flag.Parse()
	// The list of workspaces and new workspaces live under the app's own folder. New workspace folders get short
	// names, because each workspace's service listens on a socket whose path macOS limits to 104 bytes.
	base := filepath.Join(home, "Tiimi")
	if b := smokeBase(); b != "" {
		base, home = b, b // the update smoke's builds never see this Mac's real folders, even when macOS relaunches them
		if *dir == "" {
			*dir = filepath.Join(b, "ws")
		}
	}
	// Each workspace's service is this release's own: one left running by an earlier version is replaced on open.
	manager := workspaces.New(filepath.Join(base, "workspaces.json"), filepath.Join(base, "w"), func(d string) workspaces.Conn {
		s := localapi.NewSupervisor(d, launcher)
		s.Want = version
		return s
	})
	// The preview builds used one fixed folder; it is adopted once, so nobody's existing work disappears.
	status := manager.Start(context.Background(), *dir, filepath.Join(home, "Tiimi-P0"))
	bridge := &Bridge{manager: manager}
	var window *application.WebviewWindow
	desktop := application.New(application.Options{Name: appName, Description: "Local engineering notebook", Services: []application.Service{application.NewService(bridge)}, Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(assets)}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true}, SingleInstance: &application.SingleInstanceOptions{UniqueID: bundleID, OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
		if window != nil {
			window.Restore()
			window.Focus()
		}
	}}})
	window = desktop.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Tiimi", Width: 1100, Height: 800, MinWidth: 640, MinHeight: 500, URL: "/"})
	bridge.app, bridge.window = desktop, window
	bridge.updates = newUpdates(desktop, base)
	bridge.title(status)
	bridge.native()
	bridge.watchUpdates()
	configureSmoke(desktop, window, bridge)
	if e = desktop.Run(); e != nil {
		log.Fatal(e)
	}
}
