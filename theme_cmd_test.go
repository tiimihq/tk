package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/theme"
)

func writeTheme(t *testing.T, tokens map[string]any, mutate func(m map[string]any)) string {
	t.Helper()
	m := map[string]any{"schemaVersion": 1, "id": "acme.sunny", "publisher": "acme", "name": "Sunny", "version": "1.0.0", "kind": "theme", "license": "MIT", "appearance": "light",
		"engines": map[string]any{"themeApi": "^1.0.0"}, "tokens": "tokens.json", "permissions": []string{}}
	if mutate != nil {
		mutate(m)
	}
	mb, _ := json.Marshal(m)
	tb, _ := json.Marshal(map[string]any{"base": "tiimi.notebook", "tokens": tokens})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, d := range map[string][]byte{"manifest.json": mb, "tokens.json": tb} {
		w, _ := zw.Create(n)
		w.Write(d)
	}
	zw.Close()
	p := filepath.Join(t.TempDir(), "x.tiimi-theme")
	os.WriteFile(p, buf.Bytes(), 0o644)
	return p
}

func TestThemeValidateAcceptsAGoodPackageAndRefusesABadOne(t *testing.T) {
	var out bytes.Buffer
	if err := cmdTheme([]string{"validate", writeTheme(t, map[string]any{"surface.paper": "#ffffff"}, nil)}, map[string]bool{}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "VALID: the app would accept") || !strings.Contains(out.String(), "sha256 ") || !strings.Contains(out.String(), "Sunny 1.0.0") {
		t.Fatal(out.String())
	}
	out.Reset()
	err := cmdTheme([]string{"validate", writeTheme(t, map[string]any{"surface.paper": "red; background:url(x)"}, nil)}, map[string]bool{}, &out)
	if err == nil || !strings.Contains(out.String(), "INVALID") || !strings.Contains(out.String(), "ERROR") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	out.Reset()
	err = cmdTheme([]string{"validate", writeTheme(t, nil, func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^2.0.0"} })}, map[string]bool{}, &out)
	if err == nil || !strings.Contains(out.String(), "INCOMPATIBLE") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestThemeValidateJSONHasNoCompiledValuesAndNeverTouchesTheNetwork(t *testing.T) {
	var out bytes.Buffer
	if err := cmdTheme([]string{"validate", writeTheme(t, map[string]any{"surface.paper": "#ffffff"}, nil)}, map[string]bool{"json": true}, &out); err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep["ok"] != true || rep["compiled"] != nil {
		t.Fatalf("%v %s", err, out.String())
	}
}

func TestThemeValidateGrammarAndMissingOrOversizeFiles(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{}, {"validate"}, {"check", "x"}, {"validate", "a", "b"}} {
		if err := cmdTheme(args, map[string]bool{}, &out); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if err := cmdTheme([]string{"validate", filepath.Join(t.TempDir(), "missing")}, map[string]bool{}, &out); err == nil {
		t.Fatal("a missing file")
	}
	big := filepath.Join(t.TempDir(), "big.tiimi-theme")
	os.WriteFile(big, bytes.Repeat([]byte("x"), 5<<20), 0o644)
	out.Reset()
	if err := cmdTheme([]string{"validate", big}, map[string]bool{}, &out); err == nil || !strings.Contains(out.String(), "archive_too_large") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func runTheme(t *testing.T, flags map[string]bool, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := cmdTheme(args, flags, &out)
	return out.String(), err
}

func started(t *testing.T, id string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mytheme")
	if _, err := runTheme(t, nil, "init", dir, id); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInitStartsAPackageThatValidatesAsWrittenAndRefusesAFullFolder(t *testing.T) {
	dir := started(t, "acme.sunny-day")
	for _, n := range []string{"manifest.json", "tokens.json", "README.md"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	out, err := runTheme(t, nil, "validate", dir) // a folder is packed in memory first
	if err != nil || !strings.Contains(out, "VALID") || !strings.Contains(out, "Sunny Day 0.1.0") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err = runTheme(t, nil, "init", dir, "acme.other"); err == nil {
		t.Fatal("init wrote into a folder that already had a package")
	}
	for _, bad := range []string{"tiimi.mine", "nodot", "Acme.X"} {
		if _, err = runTheme(t, nil, "init", filepath.Join(t.TempDir(), "x"), bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err = runTheme(t, nil, "init", dir); err == nil {
		t.Fatal("init without an id")
	}
}

func TestPackageWritesAReproducibleFileAndNeverReplacesOneByAccident(t *testing.T) {
	dir := started(t, "acme.sunny")
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("my private notes"), 0o644)
	dest := filepath.Join(t.TempDir(), "sunny.tiimi-theme")
	out, err := runTheme(t, nil, "package", dir, dest)
	if err != nil || !strings.Contains(out, "Wrote "+dest) || !strings.Contains(out, "Not packed") || !strings.Contains(out, "notes.txt") || !strings.Contains(out, "README.md") {
		t.Fatalf("%v\n%s", err, out)
	}
	first, _ := os.ReadFile(dest)
	// What was packed is exactly what the app will check.
	if o, err := runTheme(t, nil, "validate", dest); err != nil || !strings.Contains(o, "VALID") {
		t.Fatalf("%v\n%s", err, o)
	}
	rep := theme.Inspect(first, theme.Options{})
	for n := range zipNames(t, first) {
		if n == "notes.txt" || n == "README.md" {
			t.Fatalf("%s was packed", n)
		}
	}
	if !rep.OK {
		t.Fatal(rep.Findings)
	}
	if _, err = runTheme(t, nil, "package", dir, dest); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("%v", err)
	}
	if _, err = runTheme(t, map[string]bool{"force": true}, "package", dir, dest); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(dest); !bytes.Equal(first, second) {
		t.Fatal("packing the same folder twice gave different files")
	}
	// The default name is the id and version, in the folder you run it from.
	cwd, _ := os.Getwd()
	tmp := t.TempDir()
	os.Chdir(tmp)
	defer os.Chdir(cwd)
	if _, err = runTheme(t, nil, "package", dir); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(tmp, "acme.sunny-0.1.0.tiimi-theme")); err != nil {
		t.Fatal(err)
	}
}

func zipNames(t *testing.T, b []byte) map[string]bool {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, f := range zr.File {
		m[f.Name] = true
	}
	return m
}

func TestPackageWritesNothingWhenThePackageWouldBeRefused(t *testing.T) {
	dir := started(t, "acme.sunny")
	os.WriteFile(filepath.Join(dir, "tokens.json"), []byte(`{"base":"tiimi.notebook","tokens":{"surface.paper":"#fff;}body{display:none}"}}`), 0o644)
	dest := filepath.Join(t.TempDir(), "x.tiimi-theme")
	out, err := runTheme(t, nil, "package", dir, dest)
	if err == nil || !strings.Contains(out, "ERROR") || !strings.Contains(out, "bad_value") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err = os.Stat(dest); err == nil {
		t.Fatal("a refused package was written")
	}
	// A folder with no manifest, or an unreadable manifest.
	if _, err = runTheme(t, nil, "package", t.TempDir(), dest); err == nil {
		t.Fatal("a folder with no manifest")
	}
	os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"id":"x","onInstall":"rm -rf"}`), 0o644)
	if _, err = runTheme(t, nil, "package", dir, dest); err == nil {
		t.Fatal("a manifest with an unknown field")
	}
}

func TestPackageNeverFollowsALinkOrAPathOutOfTheFolder(t *testing.T) {
	// A real, valid image: if a link were followed, the package would be perfectly good and only the containment
	// check could stop it.
	var pngBuf bytes.Buffer
	png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	outside := filepath.Join(t.TempDir(), "secret.png")
	os.WriteFile(outside, pngBuf.Bytes(), 0o644)
	dir := started(t, "acme.sunny")
	manifest := func(path string) {
		m, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": "acme.sunny", "publisher": "acme", "name": "S", "version": "1.0.0", "kind": "theme", "license": "MIT", "appearance": "light",
			"engines": map[string]any{"themeApi": "^1.0.0"}, "tokens": "tokens.json", "permissions": []string{}, "previews": []string{path}})
		os.WriteFile(filepath.Join(dir, "manifest.json"), m, 0o644)
	}
	dest := filepath.Join(t.TempDir(), "x.tiimi-theme")
	os.MkdirAll(filepath.Join(dir, "previews"), 0o755)
	if err := os.Symlink(outside, filepath.Join(dir, "previews", "a.png")); err == nil {
		manifest("previews/a.png")
		if _, err = runTheme(t, nil, "package", dir, dest); err == nil || !strings.Contains(err.Error(), "not a plain file") {
			t.Fatalf("a symlink was followed: %v", err)
		}
	}
	for _, p := range []string{"../secret.png", "previews/../../secret.png", "/etc/passwd", "previews\\..\\x.png", "./previews/a.png"} {
		manifest(p)
		if _, err := runTheme(t, nil, "package", dir, dest); err == nil {
			t.Errorf("%q was packed", p)
		}
	}
	// A linked folder inside the package folder that leads outside.
	os.Remove(filepath.Join(dir, "previews", "a.png"))
	os.Remove(filepath.Join(dir, "previews"))
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "previews")); err == nil {
		manifest("previews/secret.png")
		if _, err = runTheme(t, nil, "package", dir, dest); err == nil {
			t.Fatal("a linked folder was followed out of the package")
		}
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("something was written")
	}
}

func TestPreviewWritesOneInertPageAndRefusesABadPackage(t *testing.T) {
	dir := started(t, "acme.sunny")
	pkg := filepath.Join(t.TempDir(), "s.tiimi-theme")
	if _, err := runTheme(t, nil, "package", dir, pkg); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(t.TempDir(), "preview.html")
	out, err := runTheme(t, nil, "preview", pkg, page)
	if err != nil || !strings.Contains(out, "loads nothing and runs nothing") {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(page)
	html := string(b)
	if !strings.Contains(html, "Preview of acme.sunny 0.1.0") || !strings.Contains(html, "default-src 'none'") || !strings.Contains(html, "--surface-paper:#fff8e8") || !strings.Contains(html, ".raised.primary") {
		t.Fatal("the page is missing what it should show")
	}
	for _, bad := range []string{"<script", "<link", "<iframe", "http://", "https://", "javascript:"} {
		if strings.Contains(strings.ToLower(html), bad) {
			t.Errorf("the page contains %q", bad)
		}
	}
	if _, err = runTheme(t, nil, "preview", pkg, page); err == nil {
		t.Fatal("a page was replaced without --force")
	}
	if _, err = runTheme(t, map[string]bool{"force": true}, "preview", pkg, page); err != nil {
		t.Fatal(err)
	}
	bad := writeTheme(t, map[string]any{"surface.paper": "red"}, nil)
	page2 := filepath.Join(t.TempDir(), "p2.html")
	if _, err = runTheme(t, nil, "preview", bad, page2); err == nil {
		t.Fatal("a refused package was previewed")
	}
	if _, err = os.Stat(page2); err == nil {
		t.Fatal("a page was written for a refused package")
	}
}

func TestThemeResetGrammar(t *testing.T) {
	if _, err := runTheme(t, nil, "reset"); err == nil {
		t.Fatal("reset with no folder")
	}
	if _, err := runTheme(t, nil, "reset", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("reset of a folder that is not there")
	}
	if _, err := runTheme(t, nil, "reset", t.TempDir()); err == nil {
		t.Fatal("reset of a folder with no workspace")
	}
	out, err := runTheme(t, nil)
	if err == nil || !strings.Contains(err.Error(), "init") || out != "" {
		t.Fatalf("%v", err)
	}
}
