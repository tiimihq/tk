package workspaces

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Picker shows the Mac's own folder and file choosers. It returns "" when the person cancels.
type Picker interface {
	Folder(title string) (string, error)
	BackupFile(title string) (string, error)
	// OpenURL opens a web or mail link in the person's own browser or mail app, never inside the window.
	OpenURL(url string) error
}

// DesktopResult is what every desktop.* request returns: the new state, and whether the person cancelled a chooser.
type DesktopResult struct {
	Status
	Canceled bool `json:"canceled,omitempty"`
	// Link is a tiimi:// link waiting for the window (desktop.take_link); Capture is the capture shortcut's state.
	Link    string   `json:"link,omitempty"`
	Capture *Capture `json:"capture,omitempty"`
}

// IsDesktop says whether a method is the window's own (workspace list and switching) rather than a workspace's.
func IsDesktop(method string) bool { return strings.HasPrefix(method, "desktop.") }

func strict(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return domain.Fail("validation_failed", err.Error(), "input")
	}
	return nil
}

// Desktop answers the window's workspace requests. Only the person at this Mac makes them: they arrive through the
// window's bridge, which never carries an agent credential.
func (m *Manager) Desktop(ctx context.Context, method string, input json.RawMessage, pick Picker) (DesktopResult, error) {
	var in struct {
		Name string `json:"name"`
		Key  string `json:"key"`
		URL  string `json:"url"`
	}
	if err := strict(input, &in); err != nil {
		return DesktopResult{Status: m.Status()}, err
	}
	var st Status
	var err error
	switch method {
	case "desktop.workspaces":
		st = m.Status()
	case "desktop.create":
		st, err = m.Create(ctx, in.Name)
	case "desktop.open":
		dir, perr := pick.Folder("Open a Tiimi workspace, or choose an empty folder for a new one")
		if perr != nil || dir == "" {
			return DesktopResult{Status: m.Status(), Canceled: perr == nil}, perr
		}
		st, err = m.Open(ctx, dir)
	case "desktop.restore":
		file, perr := pick.BackupFile("Choose a Tiimi backup to start a new workspace from")
		if perr != nil || file == "" {
			return DesktopResult{Status: m.Status(), Canceled: perr == nil}, perr
		}
		st, err = m.CreateFromBackup(ctx, in.Name, file)
	case "desktop.open_url":
		// A link in a description is opened outside the app, so it can never take over the window. Only https and
		// mailto links, written out in full, are opened.
		u, perr := url.Parse(strings.TrimSpace(in.URL))
		if perr != nil || (u.Scheme != "https" || u.Host == "") && u.Scheme != "mailto" || u.User != nil {
			return DesktopResult{Status: m.Status()}, domain.Fail("invalid_url", "Only https and mailto links open from Tiimi", "url")
		}
		return DesktopResult{Status: m.Status()}, pick.OpenURL(u.String())
	case "desktop.take_link":
		return DesktopResult{Status: m.Status(), Link: m.TakeLink()}, nil
	case "desktop.capture_status":
		m.mu.Lock()
		c := m.capture
		m.mu.Unlock()
		return DesktopResult{Status: m.Status(), Capture: &c}, nil
	case "desktop.switch":
		st, err = m.Switch(ctx, in.Key)
	case "desktop.forget":
		st, err = m.Forget(in.Key)
	case "desktop.rename":
		st, err = m.Rename(ctx, in.Name)
	default:
		return DesktopResult{Status: m.Status()}, domain.Fail("unknown_method", "Unknown desktop request "+method, "method")
	}
	return DesktopResult{Status: st}, err
}
