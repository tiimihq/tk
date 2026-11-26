package localapi

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

func themeB64(t *testing.T, id string) string {
	t.Helper()
	m, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": id, "publisher": "acme", "name": "Reset", "version": "1.0.0", "kind": "theme", "license": "MIT", "appearance": "light",
		"engines": map[string]any{"themeApi": "^1.0.0"}, "tokens": "tokens.json", "permissions": []string{}})
	tk, _ := json.Marshal(map[string]any{"base": "tiimi.notebook", "tokens": map[string]any{"surface.paper": "#ffffff"}})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, d := range map[string][]byte{"manifest.json": m, "tokens.json": tk} {
		w, _ := zw.Create(n)
		w.Write(d)
	}
	zw.Close()
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// workspaceWithChosenTheme makes a stopped workspace whose person has chosen an installed theme.
func workspaceWithChosenTheme(t *testing.T, dir string) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(dir, "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := app.New(db)
	id, err := s.Bootstrap()
	if err != nil {
		t.Fatal(err)
	}
	c := domain.Context{WorkspaceID: id.WorkspaceID, Actor: id.Actor}
	if _, err = s.InstallTheme(context.Background(), c, domain.InstallTheme{OperationID: "reset-install-0001", Archive: themeB64(t, "acme.reset")}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActivateTheme(context.Background(), c, domain.ActivateTheme{OperationID: "reset-activate-0001", ID: "acme.reset", Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func rawDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(dir, "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestResetWithTheServiceStoppedNeverLoadsTheThemeThatIsBreakingEverything(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	dir := t.TempDir()
	workspaceWithChosenTheme(t, dir)
	// Make the stored theme unreadable: this is the case the command exists for.
	db := rawDB(t, dir)
	db.Exec("DROP TRIGGER theme_package_immutable")
	if _, err := db.Exec("UPDATE theme_package SET archive=?", []byte("garbage, not a zip")); err != nil {
		t.Fatal(err)
	}
	db.Close()

	n, via, err := ResetAppearance(context.Background(), dir)
	if err != nil || n != 1 || via {
		t.Fatalf("%d %v %v", n, via, err)
	}
	db = rawDB(t, dir)
	defer db.Close()
	var id, prev sql.NullString
	if err = db.QueryRow("SELECT theme_id,prev_id FROM theme_choice").Scan(&id, &prev); err != nil || id.String != domain.BuiltinThemeID || prev.Valid {
		t.Fatalf("%v %v %v", id, prev, err)
	}
	var packages, events int
	db.QueryRow("SELECT count(*) FROM theme_package").Scan(&packages)
	db.QueryRow("SELECT count(*) FROM theme_event WHERE kind='reset'").Scan(&events)
	if packages != 1 || events != 1 {
		t.Fatalf("installed themes are kept and the reset is on the record: %d %d", packages, events)
	}
	// Done again, there is nothing left to do and nothing is written.
	if n, _, err = ResetAppearance(context.Background(), dir); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	var kinds []string
	rows, _ := db.Query("SELECT kind FROM theme_event ORDER BY id")
	for rows.Next() {
		var k string
		rows.Scan(&k)
		kinds = append(kinds, k)
	}
	rows.Close()
	if len(kinds) != 3 || kinds[2] != "reset" {
		t.Fatalf("a second reset must add nothing: %v", kinds)
	}
}

func TestResetRefusesWhatIsNotAWorkspace(t *testing.T) {
	if _, _, err := ResetAppearance(context.Background(), "relative/dir"); err == nil {
		t.Fatal("a relative path")
	}
	if _, _, err := ResetAppearance(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing folder")
	}
	empty := t.TempDir()
	if _, _, err := ResetAppearance(context.Background(), empty); err == nil {
		t.Fatal("a folder with no database")
	}
	if _, err := os.Stat(filepath.Join(empty, "workspace.db")); err == nil {
		t.Fatal("reset must not create a database where there was none")
	}
}

func TestResetAsksARunningServiceInsteadOfTouchingItsDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket service")
	}
	dir, err := os.MkdirTemp("", "tiimi-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	workspaceWithChosenTheme(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := NewClient(dir)
	for n := 0; ; n++ {
		if _, e := client.Call(context.Background(), Request{Protocol: 1, Method: "hello"}); e == nil {
			break
		} else if n > 300 {
			t.Fatal("service did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	n, via, err := ResetAppearance(context.Background(), dir)
	if err != nil || !via || n != 1 {
		t.Fatalf("%d %v %v", n, via, err)
	}
	hello, _ := client.Call(context.Background(), Request{Protocol: 1, Method: "hello"})
	var h Hello
	json.Unmarshal(hello, &h)
	raw, err := client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: "themes.active", Input: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	var a app.ThemeActive
	json.Unmarshal(raw, &a)
	if !a.Builtin || a.Theme.ID != domain.BuiltinThemeID {
		t.Fatalf("%+v", a)
	}
}

func TestARecoveryLaunchShowsTheDefaultLookAndChangesNothingAboutTheChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket service")
	}
	dir, err := os.MkdirTemp("", "tiimi-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	workspaceWithChosenTheme(t, dir)
	SafeAppearance = true
	defer func() { SafeAppearance = false }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	defer func() { cancel(); <-done }()
	client := NewClient(dir)
	var h Hello
	for n := 0; ; n++ {
		raw, e := client.Call(context.Background(), Request{Protocol: 1, Method: "hello"})
		if e == nil {
			json.Unmarshal(raw, &h)
			break
		} else if n > 300 {
			t.Fatal("service did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw, err := client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: "themes.active", Input: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	var a app.ThemeActive
	json.Unmarshal(raw, &a)
	if !a.Builtin || a.Fallback == "" || a.Compiled.Vars["--surface-paper"] != "#fff8e8" {
		t.Fatalf("%+v", a)
	}
	raw, _ = client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: "themes.list", Input: json.RawMessage(`{}`)})
	var l app.ThemeList
	json.Unmarshal(raw, &l)
	if l.Active.ID != "acme.reset" {
		t.Fatalf("a recovery launch must not change what was chosen: %+v", l.Active)
	}
}
