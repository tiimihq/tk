package theme

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"regexp"
	"strings"
	"testing"
)

// ---- builders ----

func mkzip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func manifest(mut func(m map[string]any)) []byte {
	m := map[string]any{"schemaVersion": 1, "id": "acme.sunny", "publisher": "acme", "name": "Sunny", "version": "1.0.0", "kind": "theme", "license": "MIT",
		"appearance": "light", "engines": map[string]any{"themeApi": "^1.0.0"}, "tokens": "tokens.json", "permissions": []string{}}
	if mut != nil {
		mut(m)
	}
	b, _ := json.Marshal(m)
	return b
}

func tokens(base string, mut func(t map[string]any)) []byte {
	t := map[string]any{}
	if mut != nil {
		mut(t)
	}
	b, _ := json.Marshal(map[string]any{"base": base, "tokens": t})
	return b
}

// notebookTokens is the complete token set of the built-in theme, as a map to edit.
func notebookTokens(t *testing.T) map[string]any {
	t.Helper()
	b, err := builtinFS.ReadFile("builtin/notebook/tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	var tf struct {
		Tokens map[string]any `json:"tokens"`
	}
	if err = json.Unmarshal(b, &tf); err != nil {
		t.Fatal(err)
	}
	return tf.Tokens
}

func pkg(t *testing.T, m, tk []byte, extra map[string][]byte) []byte {
	t.Helper()
	e := map[string][]byte{"manifest.json": m, "tokens.json": tk}
	for k, v := range extra {
		e[k] = v
	}
	return mkzip(t, e)
}

func inspect(t *testing.T, z []byte) Report {
	t.Helper()
	return Inspect(z, Options{AppVersion: "0.1.0"})
}

func has(r Report, code string) bool {
	for _, f := range r.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func errCodes(r Report) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Severity == Error {
			out = append(out, f.Code)
		}
	}
	return out
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{200, 100, 50, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// woff2 builds a header-valid file of n bytes.
func woff2(n int) []byte {
	b := make([]byte, n)
	copy(b, "wOF2")
	binary.BigEndian.PutUint32(b[8:], uint32(n))
	binary.BigEndian.PutUint16(b[12:], 4)
	binary.BigEndian.PutUint32(b[16:], 1000)
	return b
}

func webp(kind string, w, h int) []byte {
	b := make([]byte, 40)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WEBP")
	switch kind {
	case "VP8 ":
		copy(b[12:], "VP8 ")
		b[23], b[24], b[25] = 0x9d, 0x01, 0x2a
		binary.LittleEndian.PutUint16(b[26:], uint16(w))
		binary.LittleEndian.PutUint16(b[28:], uint16(h))
	case "VP8L":
		copy(b[12:], "VP8L")
		b[20] = 0x2f
		binary.LittleEndian.PutUint32(b[21:], uint32(w-1)|uint32(h-1)<<14)
	case "VP8X":
		copy(b[12:], "VP8X")
		b[24], b[25], b[26] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
		b[27], b[28], b[29] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
	}
	return b
}

// ---- the built-in theme ----

func TestTheBuiltInNotebookValidatesThroughTheSameCodeAsAnyPackage(t *testing.T) {
	r, err := Notebook()
	if err != nil || !r.OK || r.Compiled == nil {
		t.Fatalf("%v %+v", err, r.Findings)
	}
	if len(r.Compiled.Vars) != 21 || r.Compiled.Vars["--chart-series"] != "#0b7aa6" || r.Compiled.Vars["--surface-paper"] != "#fff8e8" || r.Compiled.Vars["--font-heading"] != "'Caveat', cursive" || r.Compiled.Vars["--elevation-shadow"] != "#49342624" {
		t.Fatalf("%v", r.Compiled.Vars)
	}
	// Every required pair passes. The advisory ones are real findings about the approved theme and stay visible.
	for _, c := range r.Contrast {
		if c.Required && !c.Pass {
			t.Errorf("Notebook fails a required pair: %+v", c)
		}
	}
	advisory := map[string]bool{}
	for _, f := range r.Findings {
		if f.Severity == Warning && f.Code == "low_contrast_advisory" {
			advisory[f.Path] = true
		}
	}
	for _, p := range []string{"text.muted on surface.cover", "text.muted on state.alert", "text.muted on action.primary"} {
		if !advisory[p] {
			t.Errorf("the validator must report %q for Notebook", p)
		}
	}
	if r.Summary.ID != "tiimi.notebook" {
		t.Fatal(r.Summary)
	}
}

func TestNotebookAndTheStylesheetDefaultsAreTheSameValues(t *testing.T) {
	css, err := os.ReadFile("../../packages/ui/notebook.css")
	if err != nil {
		t.Skip("stylesheet not found from here")
	}
	decl := regexp.MustCompile(`--([a-z0-9-]+):([^;}]+)[;}]`)
	got := map[string]string{}
	for _, root := range regexp.MustCompile(`:root\{[^}]*\}`).FindAllString(string(css), -1) {
		for _, m := range decl.FindAllStringSubmatch(root, -1) {
			got["--"+m[1]] = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(m[2])), " ", "")
		}
	}
	r, _ := Notebook()
	for _, tok := range Tokens {
		if tok.Kind == KindTexture {
			continue
		}
		want := strings.ReplaceAll(strings.ToLower(r.Compiled.Vars[tok.Var]), " ", "")
		if got[tok.Var] != want {
			t.Errorf("%s: stylesheet default %q, Notebook theme %q", tok.Var, got[tok.Var], want)
		}
	}
}

// ---- good packages ----

func TestAMinimalPackageOnTheBaseCompilesAndKeepsTheBaseForWhatItLeavesOut(t *testing.T) {
	r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["surface.paper"] = "#FFFFFF"; m["action.primary"] = "#abc" }), nil))
	if !r.OK || r.Compiled == nil {
		t.Fatalf("%+v", r.Findings)
	}
	v := r.Compiled.Vars
	if v["--surface-paper"] != "#ffffff" || v["--action-primary"] != "#aabbcc" || v["--text-primary"] != "#493426" {
		t.Fatalf("%v", v)
	}
	if len(r.Summary.Digest) != 64 || r.Summary.Bytes == 0 || r.Summary.Name != "Sunny" {
		t.Fatalf("%+v", r.Summary)
	}
}

func TestAFullPackageWithABundledFontATextureAndPreviewsCompiles(t *testing.T) {
	tk := notebookTokens(t)
	tk["font.body"] = map[string]any{"asset": "assets/body.woff2", "fallback": "sans"}
	tk["decoration.paper-texture"] = map[string]any{"asset": "assets/paper.png", "size": 128}
	m := manifest(func(m map[string]any) {
		m["previews"] = []string{"previews/board.png", "previews/detail.webp"}
		m["assets"] = []map[string]string{{"path": "assets/body.woff2", "type": "font", "license": "OFL-1.1"}, {"path": "assets/paper.png", "type": "texture"}}
		m["description"] = "A sunny look."
		m["homepage"] = "https://example.com/sunny"
	})
	tkb, _ := json.Marshal(map[string]any{"tokens": tk})
	r := inspect(t, mkzip(t, map[string][]byte{"manifest.json": m, "tokens.json": tkb, "assets/body.woff2": woff2(300), "assets/paper.png": pngBytes(t, 64, 64),
		"previews/board.png": pngBytes(t, 40, 30), "previews/detail.webp": webp("VP8L", 40, 30)}))
	if !r.OK {
		t.Fatalf("%+v", r.Findings)
	}
	if len(r.Compiled.Fonts) != 1 || !strings.HasPrefix(r.Compiled.Fonts[0].Family, "tiimi-theme-") || r.Compiled.Fonts[0].Role != "font.body" {
		t.Fatalf("%+v", r.Compiled.Fonts)
	}
	if !strings.HasPrefix(r.Compiled.Vars["--font-body"], `"`+r.Compiled.Fonts[0].Family+`", sans-serif`) {
		t.Fatalf("%s", r.Compiled.Vars["--font-body"])
	}
	if !strings.HasPrefix(r.Compiled.Vars["--decoration-paper-texture"], `url("data:image/png;base64,`) || r.Compiled.Vars["--decoration-paper-texture-size"] != "128px" {
		t.Fatalf("%.80s", r.Compiled.Vars["--decoration-paper-texture"])
	}
	// The same package compiles to the same family names every time.
	r2 := inspect(t, mkzip(t, map[string][]byte{"manifest.json": m, "tokens.json": tkb, "assets/body.woff2": woff2(300), "assets/paper.png": pngBytes(t, 64, 64),
		"previews/board.png": pngBytes(t, 40, 30), "previews/detail.webp": webp("VP8L", 40, 30)}))
	if r2.Compiled.Fonts[0].Family != r.Compiled.Fonts[0].Family {
		t.Fatal("the family name must be stable")
	}
}

// ---- the archive ----

func rawZip(t *testing.T, build func(zw *zip.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	build(zw)
	zw.Close()
	return buf.Bytes()
}

func TestUnsafeArchivesAreRejectedBeforeAnythingIsRead(t *testing.T) {
	good := map[string][]byte{"manifest.json": manifest(nil), "tokens.json": tokens("tiimi.notebook", nil)}
	with := func(name string, data []byte) []byte {
		e := map[string][]byte{}
		for k, v := range good {
			e[k] = v
		}
		e[name] = data
		return mkzip(t, e)
	}
	cases := map[string]struct {
		z    []byte
		code string
	}{
		"path traversal":    {with("../evil.json", []byte("{}")), "unsafe_path"},
		"nested traversal":  {with("assets/../../evil.png", []byte("x")), "unsafe_path"},
		"absolute path":     {with("/etc/passwd", []byte("x")), "unsafe_path"},
		"backslash path":    {with("assets\\x.png", []byte("x")), "unsafe_path"},
		"drive path":        {with("C:/x.png", []byte("x")), "unsafe_path"},
		"dot segment":       {with("assets/./x.png", []byte("x")), "unsafe_path"},
		"control character": {with("assets/x\x01.png", []byte("x")), "unsafe_path"},
		"a script":          {with("install.js", []byte("alert(1)")), "unsupported_file"},
		"a stylesheet":      {with("assets/theme.css", []byte("body{}")), "unsupported_file"},
		"an svg":            {with("assets/icon.svg", []byte("<svg/>")), "unsupported_file"},
		"a deep path":       {with("assets/sub/x.png", []byte("x")), "unsupported_file"},
		"a hidden file":     {with("assets/.hidden.png", []byte("x")), "unsupported_file"},
		"an html page":      {with("previews/index.html", []byte("<html>")), "unsupported_file"},
		"an oversized json": {with("tokens.json", bytes.Repeat([]byte(" "), MaxJSONBytes+10)), "file_too_large"},
		"an empty archive":  {mkzip(t, map[string][]byte{}), "empty_archive"},
		"not a zip":         {[]byte("PK this is not a zip"), "not_a_zip"},
		"nothing":           {nil, "empty_archive"},
		"too large":         {bytes.Repeat([]byte("x"), MaxArchiveBytes+1), "archive_too_large"},
	}
	for name, c := range cases {
		r := inspect(t, c.z)
		if r.OK || r.Compiled != nil || !has(r, c.code) {
			t.Errorf("%s: want %s, got ok=%v %v", name, c.code, r.OK, errCodes(r))
		}
	}
}

func TestDuplicateNamesDifferingOnlyInCaseAreRejected(t *testing.T) {
	z := rawZip(t, func(zw *zip.Writer) {
		for _, n := range []string{"manifest.json", "Manifest.json", "tokens.json"} {
			w, _ := zw.Create(n)
			w.Write([]byte("{}"))
		}
	})
	if r := inspect(t, z); r.OK || !has(r, "duplicate_path") {
		t.Fatalf("%v", errCodes(r))
	}
}

func TestSymlinksFoldersAndEncryptedEntriesAreRejected(t *testing.T) {
	z := rawZip(t, func(zw *zip.Writer) {
		h := &zip.FileHeader{Name: "assets/link.png", Method: zip.Store}
		h.SetMode(os.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		w.Write([]byte("/etc/passwd"))
		w, _ = zw.Create("manifest.json")
		w.Write(manifest(nil))
		w, _ = zw.Create("tokens.json")
		w.Write(tokens("tiimi.notebook", nil))
	})
	if r := inspect(t, z); r.OK || !has(r, "not_a_regular_file") {
		t.Fatalf("%v", errCodes(r))
	}
	z = rawZip(t, func(zw *zip.Writer) {
		zw.Create("assets/")
		w, _ := zw.Create("manifest.json")
		w.Write(manifest(nil))
	})
	if r := inspect(t, z); r.OK || !has(r, "unsafe_path") {
		t.Fatalf("a folder entry: %v", errCodes(r))
	}
	z = rawZip(t, func(zw *zip.Writer) {
		h := &zip.FileHeader{Name: "manifest.json", Method: zip.Store, Flags: 1}
		w, _ := zw.CreateHeader(h)
		w.Write(manifest(nil))
	})
	if r := inspect(t, z); r.OK || !has(r, "encrypted") {
		t.Fatalf("%v", errCodes(r))
	}
}

func TestACompressionBombAndALyingHeaderAreStoppedByTheLimits(t *testing.T) {
	// A real bomb: 900 KiB of zeros inside a font name compresses to a few KiB.
	big := make([]byte, MaxFontBytes)
	z := rawZip(t, func(zw *zip.Writer) {
		w, _ := zw.Create("assets/zeros.woff2")
		w.Write(big)
		w, _ = zw.Create("manifest.json")
		w.Write(manifest(nil))
	})
	if r := inspect(t, z); r.OK || !has(r, "archive_bomb") {
		t.Fatalf("%v", errCodes(r))
	}
	// An entry whose header understates its size: what is actually read is counted, not what is claimed.
	var comp bytes.Buffer
	fw, _ := flate.NewWriter(&comp, flate.BestCompression)
	fw.Write(make([]byte, 3<<20))
	fw.Close()
	z = rawZip(t, func(zw *zip.Writer) {
		h := &zip.FileHeader{Name: "tokens.json", Method: zip.Deflate, CompressedSize64: uint64(comp.Len()), UncompressedSize64: 100}
		w, err := zw.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(comp.Bytes())
		w, _ = zw.Create("manifest.json")
		w.Write(manifest(nil))
	})
	r := inspect(t, z)
	// The standard library notices the mismatch itself (unreadable); if it did not, the byte count would (too large).
	if r.OK || r.Compiled != nil || !(has(r, "file_too_large") || has(r, "unreadable_file")) {
		t.Fatalf("an entry that lies about its size must be refused: %v", errCodes(r))
	}
	// Many small files are refused by count, and many large ones by total.
	e := map[string][]byte{"manifest.json": manifest(nil), "tokens.json": tokens("tiimi.notebook", nil)}
	for i := 0; i <= MaxEntries; i++ {
		e[fmt.Sprintf("assets/f%02d.png", i)] = []byte("x")
	}
	if r = inspect(t, mkzip(t, e)); r.OK || !has(r, "too_many_files") {
		t.Fatalf("%v", errCodes(r))
	}
	e = map[string][]byte{"manifest.json": manifest(nil), "tokens.json": tokens("tiimi.notebook", nil)}
	for i := 0; i < 9; i++ {
		b := make([]byte, 1<<20-5)
		rand.New(rand.NewSource(int64(i))).Read(b)
		e[fmt.Sprintf("previews/p%d.png", i)] = b
	}
	if r = Inspect(mkzip(t, e), Options{}); r.OK {
		t.Fatal("nine megabytes of previews were accepted")
	}
}

// ---- the manifest ----

func TestTheManifestIsStrict(t *testing.T) {
	cases := map[string]struct {
		mut  func(m map[string]any)
		code string
	}{
		"an unknown field":            {func(m map[string]any) { m["onInstall"] = "rm -rf" }, "bad_manifest"},
		"a script field":              {func(m map[string]any) { m["scripts"] = map[string]string{"x": "y"} }, "bad_manifest"},
		"a wrong schema version":      {func(m map[string]any) { m["schemaVersion"] = 2 }, "unsupported_schema"},
		"permissions requested":       {func(m map[string]any) { m["permissions"] = []string{"network"} }, "permissions_not_supported"},
		"the reserved publisher":      {func(m map[string]any) { m["publisher"] = "tiimi"; m["id"] = "tiimi.sunny" }, "reserved_publisher"},
		"an id with capitals":         {func(m map[string]any) { m["id"] = "Acme.Sunny" }, "bad_id"},
		"an id with a path":           {func(m map[string]any) { m["id"] = "acme.../sunny" }, "bad_id"},
		"an id of another publisher":  {func(m map[string]any) { m["id"] = "other.sunny" }, "id_publisher_mismatch"},
		"a sticker pack":              {func(m map[string]any) { m["kind"] = "stickers" }, "unsupported_kind"},
		"an unknown appearance":       {func(m map[string]any) { m["appearance"] = "neon" }, "bad_appearance"},
		"no license":                  {func(m map[string]any) { delete(m, "license") }, "bad_license"},
		"a licence that is a script":  {func(m map[string]any) { m["license"] = "MIT; rm -rf /" }, "bad_license"},
		"a prerelease version":        {func(m map[string]any) { m["version"] = "1.0.0-beta" }, "bad_version"},
		"a short version":             {func(m map[string]any) { m["version"] = "1.0" }, "bad_version"},
		"a javascript homepage":       {func(m map[string]any) { m["homepage"] = "javascript:alert(1)" }, "bad_url"},
		"a plain http source":         {func(m map[string]any) { m["source"] = "http://example.com" }, "bad_url"},
		"a login in a url":            {func(m map[string]any) { m["homepage"] = "https://user:pw@example.com" }, "bad_url"},
		"a file url":                  {func(m map[string]any) { m["homepage"] = "file:///etc/passwd" }, "bad_url"},
		"a name with a control":       {func(m map[string]any) { m["name"] = "Sunny\u0007" }, "bad_name"},
		"a long name":                 {func(m map[string]any) { m["name"] = strings.Repeat("n", 61) }, "bad_name"},
		"a long description":          {func(m map[string]any) { m["description"] = strings.Repeat("d", 501) }, "bad_description"},
		"no engine":                   {func(m map[string]any) { m["engines"] = map[string]any{} }, "missing_engine"},
		"a nonsense engine":           {func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "latest"} }, "bad_engine"},
		"a nonsense app range":        {func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.0.0", "app": "any"} }, "bad_engine"},
		"tokens pointing elsewhere":   {func(m map[string]any) { m["tokens"] = "../tokens.json" }, "missing_tokens"},
		"a preview outside previews":  {func(m map[string]any) { m["previews"] = []string{"assets/x.png"} }, "bad_preview"},
		"a missing preview":           {func(m map[string]any) { m["previews"] = []string{"previews/x.png"} }, "missing_file"},
		"a missing asset":             {func(m map[string]any) { m["assets"] = []map[string]string{{"path": "assets/x.png", "type": "texture"}} }, "missing_file"},
		"an asset of an unknown type": {func(m map[string]any) { m["assets"] = []map[string]string{{"path": "assets/x.png", "type": "script"}} }, "missing_file"},
	}
	for name, c := range cases {
		r := inspect(t, pkg(t, manifest(c.mut), tokens("tiimi.notebook", nil), nil))
		if r.OK || r.Compiled != nil || !has(r, c.code) {
			t.Errorf("%s: want %s, got ok=%v %v", name, c.code, r.OK, errCodes(r))
		}
	}
	// Trailing content after the JSON is refused too.
	z := mkzip(t, map[string][]byte{"manifest.json": append(manifest(nil), []byte(` {"x":1}`)...), "tokens.json": tokens("tiimi.notebook", nil)})
	if r := inspect(t, z); r.OK || !has(r, "bad_manifest") {
		t.Fatalf("%v", errCodes(r))
	}
}

func TestIncompatibleRangesAreSaidApartFromBrokenPackages(t *testing.T) {
	r := inspect(t, pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^2.0.0"} }), tokens("tiimi.notebook", nil), nil))
	if r.OK || !r.Incompatible || !has(r, "incompatible_theme_api") {
		t.Fatalf("%v %v", r.Incompatible, errCodes(r))
	}
	r = Inspect(pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.0.0", "app": ">=0.2.0 <1.0.0"} }), tokens("tiimi.notebook", nil), nil), Options{AppVersion: "0.1.0"})
	if r.OK || !r.Incompatible || !has(r, "incompatible_app") {
		t.Fatalf("%v", errCodes(r))
	}
	if r = Inspect(pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.0.0", "app": ">=0.2.0 <1.0.0"} }), tokens("tiimi.notebook", nil), nil), Options{AppVersion: "0.3.1-beta+x"}); !r.OK {
		t.Fatalf("a prerelease of a compatible version is compatible: %v", errCodes(r))
	}
	// A development build has no version to compare, so the app range is not enforced.
	if r = Inspect(pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.0.0", "app": ">=9.0.0"} }), tokens("tiimi.notebook", nil), nil), Options{AppVersion: "dev"}); !r.OK {
		t.Fatalf("%v", errCodes(r))
	}
	// Broken AND incompatible is just broken.
	r = inspect(t, pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^2.0.0"}; m["license"] = "" }), tokens("tiimi.notebook", nil), nil))
	if r.Incompatible {
		t.Fatal("a package with other faults must not be offered as merely incompatible")
	}
}

// ---- tokens ----

func TestEveryColourThatIsNotExactlyAColourIsRejected(t *testing.T) {
	hostile := []string{"red", "rgb(0,0,0)", "var(--x)", "#fff; background:url(https://evil.example/x)", "#12345", "#ggg", "#fff8e8 !important", "url(https://evil.example/x)",
		"expression(alert(1))", "#fff8e8\n", " #fff8e8", "", "inherit", "transparent", "}body{display:none", "#fff8e8;}", "#ffff8e8ff00"}
	for _, h := range hostile {
		r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["surface.paper"] = h }), nil))
		if r.OK || r.Compiled != nil || !has(r, "bad_value") {
			t.Errorf("%q was accepted: %v", h, errCodes(r))
		}
	}
	for _, v := range []any{12, true, nil, []string{"#fff"}, map[string]string{"a": "b"}} {
		r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["surface.paper"] = v }), nil))
		if r.OK {
			t.Errorf("%#v was accepted as a colour", v)
		}
	}
}

func TestSurfaceAndTextColoursMustBeOpaqueButTheShadowMayNotBe(t *testing.T) {
	r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["surface.card"] = "#fffdf580" }), nil))
	if r.OK || !has(r, "translucent") {
		t.Fatalf("%v", errCodes(r))
	}
	r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["elevation.shadow"] = "#00000040" }), nil))
	if !r.OK || r.Compiled.Vars["--elevation-shadow"] != "#00000040" {
		t.Fatalf("%v", errCodes(r))
	}
}

func TestRequiredTokensCannotBeLeftOutUnlessABaseProvidesThem(t *testing.T) {
	r := inspect(t, pkg(t, manifest(nil), tokens("", func(m map[string]any) { m["surface.paper"] = "#ffffff" }), nil))
	if r.OK || !has(r, "missing_token") {
		t.Fatalf("%v", errCodes(r))
	}
	missing := 0
	for _, f := range r.Findings {
		if f.Code == "missing_token" {
			missing++
		}
	}
	if missing != 19 {
		t.Fatalf("every missing required token is named: %d", missing)
	}
	full := inspect(t, pkg(t, manifest(nil), tokens("", func(m map[string]any) {
		for k, v := range notebookTokens(t) {
			m[k] = v
		}
	}), nil))
	if !full.OK {
		t.Fatalf("a complete token set needs no base: %+v", full.Findings)
	}
	if r = inspect(t, pkg(t, manifest(nil), tokens("someone.else", nil), nil)); r.OK || !has(r, "unknown_base") {
		t.Fatalf("%v", errCodes(r))
	}
}

func TestUnknownTokensAreIgnoredWithAWarningAndMalformedNamesAreRefused(t *testing.T) {
	r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) {
		m["surface.rainbow"] = "#ff0000"
		m["motion.speed"] = map[string]any{"anything": 1}
	}), nil))
	if !r.OK || !has(r, "unknown_token") {
		t.Fatalf("%v %+v", errCodes(r), r.Findings)
	}
	for k := range r.Compiled.Vars {
		if strings.Contains(k, "rainbow") || strings.Contains(k, "motion") {
			t.Fatalf("an unknown token reached the output: %s", k)
		}
	}
	for _, bad := range []string{"SURFACE.paper", "surface", "surface.paper}", "--surface-paper", "surface.paper;color", "a.b.c.d", "surface. paper"} {
		r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m[bad] = "#fff" }), nil))
		if r.OK || !has(r, "bad_token") {
			t.Errorf("%q: %v", bad, errCodes(r))
		}
	}
}

func TestFontValuesAreOneOfAFixedListOrADeclaredFontFile(t *testing.T) {
	check := func(name string, v any, extra map[string][]byte, mutM func(map[string]any), want string) {
		t.Helper()
		r := inspect(t, pkg(t, manifest(mutM), tokens("tiimi.notebook", func(m map[string]any) { m["font.body"] = v }), extra))
		if want == "" {
			if !r.OK {
				t.Errorf("%s: %v", name, errCodes(r))
			}
			return
		}
		if r.OK || !has(r, want) {
			t.Errorf("%s: want %s got %v", name, want, errCodes(r))
		}
	}
	withFont := func(m map[string]any) {
		m["assets"] = []map[string]string{{"path": "assets/f.woff2", "type": "font", "license": "OFL-1.1"}}
	}
	font := map[string][]byte{"assets/f.woff2": woff2(200)}
	check("builtin", map[string]string{"builtin": "system-serif"}, nil, nil, "")
	check("unknown builtin", map[string]string{"builtin": "comic-sans"}, nil, nil, "bad_value")
	check("css as a name", map[string]string{"builtin": "x; background:url(//e.example)"}, nil, nil, "bad_value")
	check("a family stack", "Arial, sans-serif", nil, nil, "bad_value")
	check("both", map[string]string{"builtin": "dm-sans", "asset": "assets/f.woff2", "fallback": "sans"}, font, withFont, "bad_value")
	check("neither", map[string]string{}, nil, nil, "bad_value")
	check("an extra field", map[string]any{"builtin": "dm-sans", "url": "https://e.example/f.woff2"}, nil, nil, "bad_value")
	check("an asset", map[string]string{"asset": "assets/f.woff2", "fallback": "mono"}, font, withFont, "")
	check("an undeclared asset", map[string]string{"asset": "assets/other.woff2", "fallback": "sans"}, font, withFont, "bad_value")
	check("a bad fallback", map[string]string{"asset": "assets/f.woff2", "fallback": "Comic Sans MS"}, font, withFont, "bad_value")
	check("no fallback", map[string]string{"asset": "assets/f.woff2"}, font, withFont, "bad_value")
}

func TestATextureNeedsADeclaredTextureAndASaneSize(t *testing.T) {
	assets := func(m map[string]any) {
		m["assets"] = []map[string]string{{"path": "assets/p.png", "type": "texture"}}
	}
	files := map[string][]byte{"assets/p.png": pngBytes(t, 16, 16)}
	run := func(v any) Report {
		return inspect(t, pkg(t, manifest(assets), tokens("tiimi.notebook", func(m map[string]any) { m["decoration.paper-texture"] = v }), files))
	}
	if r := run(map[string]any{"asset": "assets/p.png"}); !r.OK || r.Compiled.Vars["--decoration-paper-texture-size"] != "256px" {
		t.Fatalf("%v", errCodes(r))
	}
	for name, v := range map[string]any{"too small": map[string]any{"asset": "assets/p.png", "size": 8}, "too big": map[string]any{"asset": "assets/p.png", "size": 5000},
		"a url": map[string]any{"asset": "https://e.example/p.png"}, "undeclared": map[string]any{"asset": "assets/zzz.png"}, "an extra field": map[string]any{"asset": "assets/p.png", "repeat": "no-repeat; position:fixed"}} {
		if r := run(v); r.OK || !has(r, "bad_value") {
			t.Errorf("%s: %v", name, errCodes(r))
		}
	}
	// A theme without a texture simply has no such variable.
	if r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", nil), nil)); !r.OK || r.Compiled.Vars["--decoration-paper-texture"] != "" {
		t.Fatal("no texture, no variable")
	}
}

// ---- assets ----

func TestImagesAreCheckedByWhatTheyAreNotWhatTheyAreCalled(t *testing.T) {
	asTexture := func(name string, data []byte) Report {
		return inspect(t, pkg(t, manifest(func(m map[string]any) { m["assets"] = []map[string]string{{"path": name, "type": "texture"}} }), tokens("tiimi.notebook", nil), map[string][]byte{name: data}))
	}
	cases := map[string]struct {
		name string
		data []byte
	}{
		"a png called jpg":     {"assets/a.jpg", pngBytes(t, 4, 4)},
		"html called png":      {"assets/a.png", []byte("<html><script>alert(1)</script>")},
		"an svg called png":    {"assets/a.png", []byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>")},
		"a truncated png":      {"assets/a.png", pngBytes(t, 64, 64)[:100]},
		"a png that is huge":   {"assets/a.png", pngBytes(t, 3000, 10)},
		"too many pixels":      {"assets/a.png", pngBytes(t, 2048, 1100)},
		"a webp with a lie":    {"assets/a.webp", append(webp("VP8L", 10, 10), 0)},
		"a webp that is huge":  {"assets/a.webp", webp("VP8X", 4000, 100)},
		"a webp with no chunk": {"assets/a.webp", webp("", 10, 10)},
		"an empty png":         {"assets/a.png", nil},
	}
	for name, c := range cases {
		if r := asTexture(c.name, c.data); r.OK || !has(r, "bad_image") {
			t.Errorf("%s: %v", name, errCodes(r))
		}
	}
	for _, kind := range []string{"VP8 ", "VP8L", "VP8X"} {
		if r := asTexture("assets/a.webp", webp(kind, 32, 32)); !r.OK {
			t.Errorf("a valid %s header was rejected: %v", kind, errCodes(r))
		}
	}
	if w, h, err := webpSize(webp("VP8X", 321, 123)); err != nil || w != 321 || h != 123 {
		t.Fatalf("%d %d %v", w, h, err)
	}
}

func TestFontsAreCheckedAndMustCarryALicense(t *testing.T) {
	run := func(font []byte, license string) Report {
		return inspect(t, pkg(t, manifest(func(m map[string]any) {
			m["assets"] = []map[string]string{{"path": "assets/f.woff2", "type": "font", "license": license}}
		}), tokens("tiimi.notebook", func(m map[string]any) {
			m["font.body"] = map[string]string{"asset": "assets/f.woff2", "fallback": "sans"}
		}), map[string][]byte{"assets/f.woff2": font}))
	}
	if r := run(woff2(200), "OFL-1.1"); !r.OK {
		t.Fatalf("%v", errCodes(r))
	}
	if r := run(woff2(200), ""); r.OK || !has(r, "font_license_missing") {
		t.Fatalf("%v", errCodes(r))
	}
	wrongLen := woff2(200)
	binary.BigEndian.PutUint32(wrongLen[8:], 999)
	meta := woff2(200)
	binary.BigEndian.PutUint32(meta[28:], 50)
	huge := woff2(200)
	binary.BigEndian.PutUint32(huge[16:], 100<<20)
	for name, f := range map[string][]byte{"not a font": []byte("OTTO........"), "a ttf": append([]byte{0, 1, 0, 0}, make([]byte, 100)...), "a wrong length": wrongLen, "a metadata block": meta, "an expansion bomb": huge, "tiny": []byte("wOF2")} {
		if r := run(f, "OFL-1.1"); r.OK || !has(r, "bad_font") {
			t.Errorf("%s: %v", name, errCodes(r))
		}
	}
}

func TestEveryFileMustBeListedAndUnusedAssetsAreMentioned(t *testing.T) {
	r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", nil), map[string][]byte{"assets/sneaky.png": pngBytes(t, 4, 4)}))
	if r.OK || !has(r, "undeclared_file") {
		t.Fatalf("%v", errCodes(r))
	}
	r = inspect(t, pkg(t, manifest(func(m map[string]any) { m["assets"] = []map[string]string{{"path": "assets/p.png", "type": "texture"}} }), tokens("tiimi.notebook", nil), map[string][]byte{"assets/p.png": pngBytes(t, 4, 4)}))
	if !r.OK || !has(r, "unused_asset") {
		t.Fatalf("%v %+v", errCodes(r), r.Findings)
	}
	r = inspect(t, pkg(t, manifest(func(m map[string]any) {
		m["assets"] = []map[string]string{{"path": "assets/p.png", "type": "texture"}, {"path": "assets/p.png", "type": "texture"}}
	}), tokens("tiimi.notebook", nil), map[string][]byte{"assets/p.png": pngBytes(t, 4, 4)}))
	if r.OK || !has(r, "duplicate_asset") {
		t.Fatalf("%v", errCodes(r))
	}
}

// ---- contrast ----

func TestReadabilityIsCheckedOnTheRealPairsTheAppDraws(t *testing.T) {
	// Text the same colour as the page.
	r := inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["text.primary"] = "#fff8e8" }), nil))
	if r.OK || !has(r, "low_contrast") {
		t.Fatalf("%v", errCodes(r))
	}
	// Muted text too faint on paper is an error; faint only on the cover is advice.
	r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["text.muted"] = "#d0c0a0" }), nil))
	if r.OK || !has(r, "low_contrast") {
		t.Fatalf("%v", errCodes(r))
	}
	r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["surface.cover"] = "#d9c9a9" }), nil))
	if !r.OK || !has(r, "low_contrast_advisory") {
		t.Fatalf("%v %+v", errCodes(r), r.Findings)
	}
	// A dark theme that is readable passes.
	r = inspect(t, pkg(t, manifest(func(m map[string]any) { m["appearance"] = "dark" }), tokens("tiimi.notebook", func(m map[string]any) {
		for k, v := range map[string]string{"surface.paper": "#1c1a17", "surface.cover": "#2a2723", "surface.card": "#24211d", "text.primary": "#f3ead8", "text.muted": "#c2b59d",
			"action.primary": "#2f5d6b", "state.notice": "#4a4021", "state.alert": "#5a2f22", "state.ok": "#34401f", "state.info": "#26505c"} {
			m[k] = v
		}
	}), nil))
	if !r.OK {
		t.Fatalf("%v %+v", errCodes(r), r.Findings)
	}
	// The ratio is the WCAG ratio.
	if got := contrast(rgba{0, 0, 0, 255}, rgba{255, 255, 255, 255}); got < 20.99 || got > 21.01 {
		t.Fatalf("%f", got)
	}
}

// ---- the guarantee ----

var (
	hexRe  = regexp.MustCompile(`^#[0-9a-f]{6}([0-9a-f]{2})?$`)
	fontRe = regexp.MustCompile(`^(('[A-Za-z ]+', (sans-serif|cursive|monospace))|(system-ui, sans-serif)|(serif)|(ui-monospace, monospace)|(cursive)|("tiimi-theme-[0-9a-f]{10}", (sans-serif|serif|monospace|cursive)))$`)
	urlRe  = regexp.MustCompile(`^url\("data:image/(png|jpeg|webp);base64,[A-Za-z0-9+/=]+"\)$`)
	sizeRe = regexp.MustCompile(`^[0-9]{2,4}px$`)
	varRe  = regexp.MustCompile(`^--[a-z]+(-[a-z0-9]+)+$`)
)

// assertShape fails if a compiled value is anything but one of the shapes the compiler builds itself.
func assertShape(t *testing.T, c *Compiled) {
	t.Helper()
	known := map[string]Token{}
	for _, tok := range Tokens {
		known[tok.Var] = tok
		known[tok.Var+"-size"] = Token{Kind: "size"}
	}
	for k, v := range c.Vars {
		tok, ok := known[k]
		if !ok || !varRe.MatchString(k) {
			t.Fatalf("the output set a property that is not a theme token: %q", k)
		}
		switch tok.Kind {
		case KindColor:
			if !hexRe.MatchString(v) {
				t.Fatalf("%s = %q is not a colour", k, v)
			}
		case KindFont:
			if !fontRe.MatchString(v) {
				t.Fatalf("%s = %q is not a font stack the compiler builds", k, v)
			}
		case KindTexture:
			if !urlRe.MatchString(v) {
				t.Fatalf("%s = %.60q is not a data image", k, v)
			}
		case "size":
			if !sizeRe.MatchString(v) {
				t.Fatalf("%s = %q is not a size", k, v)
			}
		}
	}
}

func TestNothingAnAuthorWritesCanReachTheOutputExceptAsAnExactlyShapedValue(t *testing.T) {
	assertShape(t, mustNotebook(t).Compiled)
	hostile := []string{"red", "#fff;}body{display:none}", "url(https://e.example/x)", "}</style><script>", "\"; background:url(//e.example)", "'; color:red", "var(--x)",
		"calc(1px)", "#fff\\;", "expression(1)", "\u202e#fff", "#ff\u0000f"}
	rng := rand.New(rand.NewSource(7))
	tryValue := func(v any) {
		tk := notebookTokens(t)
		for _, id := range []string{"surface.paper", "text.primary", "elevation.shadow", "chart.ok", "font.body", "font.heading", "decoration.paper-texture"} {
			saved, had := tk[id]
			tk[id] = v
			tkb, _ := json.Marshal(map[string]any{"tokens": tk})
			r := inspect(t, mkzip(t, map[string][]byte{"manifest.json": manifest(nil), "tokens.json": tkb}))
			if r.OK {
				if r.Compiled == nil {
					t.Fatal("ok without output")
				}
				assertShape(t, r.Compiled)
			} else if r.Compiled != nil {
				t.Fatal("an invalid package produced output")
			}
			if had {
				tk[id] = saved
			} else {
				delete(tk, id)
			}
		}
	}
	for _, h := range hostile {
		tryValue(h)
		tryValue(map[string]string{"builtin": h})
		tryValue(map[string]string{"asset": h, "fallback": h})
	}
	for i := 0; i < 400; i++ {
		n := rng.Intn(14)
		b := make([]byte, n)
		for j := range b {
			b[j] = "#0123456789abcdefABCDEF;:(){}'\" \\/<>-"[rng.Intn(37)]
		}
		tryValue(string(b))
		tryValue(map[string]string{"builtin": string(b)})
	}
}

func mustNotebook(t *testing.T) Report {
	t.Helper()
	r, err := Notebook()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVersionsAndRanges(t *testing.T) {
	v := func(s string) semver {
		x, err := parseSemver(s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for rng, want := range map[string]map[string]bool{
		"^1.0.0":         {"1.0.0": true, "1.9.9": true, "2.0.0": false, "0.9.9": false},
		"^0.2.1":         {"0.2.1": true, "0.2.9": true, "0.3.0": false, "0.2.0": false},
		">=0.1.0 <1.0.0": {"0.1.0": true, "0.9.9": true, "1.0.0": false, "0.0.9": false},
		">1.0.0":         {"1.0.1": true, "1.0.0": false},
		"<=1.2.3":        {"1.2.3": true, "1.2.4": false},
		"1.2.3":          {"1.2.3": true, "1.2.4": false},
		"=1.2.3":         {"1.2.3": true},
	} {
		for ver, w := range want {
			if got, err := satisfies(v(ver), rng); err != nil || got != w {
				t.Errorf("%s in %s: got %v %v want %v", ver, rng, got, err, w)
			}
		}
	}
	for _, bad := range []string{"", "latest", "^1", ">=x", "^1.0.0 ^2.0.0 ^3.0.0 ^4.0.0 ^5.0.0", "~1.0.0", "1.0.0-beta"} {
		if _, err := satisfies(v("1.0.0"), bad); err == nil {
			t.Errorf("%q was accepted as a range", bad)
		}
	}
	for _, bad := range []string{"1.0", "01.0.0", "1.0.0.0", "a.b.c", "-1.0.0", "1.0.0-rc1", "99999.0.0"} {
		if _, err := parseSemver(bad); err == nil {
			t.Errorf("%q was accepted as a version", bad)
		}
	}
}

// The front end re-checks every compiled value against its own list. If the two lists drift apart, a theme
// the service accepts would be refused on screen (or worse, the reverse), so the lists are pinned together.
func TestTheFrontEndAllowListIsTheTokenListExactly(t *testing.T) {
	src, err := os.ReadFile("../../packages/ui/theme.ts")
	if err != nil {
		t.Skip("front end source not found from here")
	}
	block := regexp.MustCompile(`(?s)THEME_VARS:readonly string\[\]=\[(.*?)\];`).FindStringSubmatch(string(src))
	if block == nil {
		t.Fatal("THEME_VARS not found")
	}
	got := map[string]bool{}
	for _, m := range regexp.MustCompile(`'(--[a-z0-9-]+)'`).FindAllStringSubmatch(block[1], -1) {
		got[m[1]] = true
	}
	want := map[string]bool{}
	for _, tok := range Tokens {
		want[tok.Var] = true
		if tok.Kind == KindTexture {
			want[tok.Var+"-size"] = true
		}
	}
	for v := range want {
		if !got[v] {
			t.Errorf("the front end does not allow %s", v)
		}
	}
	for v := range got {
		if !want[v] {
			t.Errorf("the front end allows %s, which no token sets", v)
		}
	}
}

// The example package in the docs is what authors copy, so it must stay valid and clean.
func TestTheShippedExampleThemeIsValidWithNoWarnings(t *testing.T) {
	m, err1 := os.ReadFile("../../docs/examples/theme-midnight/manifest.json")
	tk, err2 := os.ReadFile("../../docs/examples/theme-midnight/tokens.json")
	if err1 != nil || err2 != nil {
		t.Skip("example not found from here")
	}
	r := inspect(t, mkzip(t, map[string][]byte{"manifest.json": m, "tokens.json": tk}))
	if !r.OK || len(r.Findings) != 0 {
		t.Fatalf("%+v", r.Findings)
	}
	if r.Compiled.Appearance != "dark" || r.Compiled.Vars["--surface-paper"] != "#1c1a17" {
		t.Fatalf("%v", r.Compiled.Vars)
	}
}

// Theme API 1.1 added one optional token. A 1.0 package must keep working unchanged.
func TestTheChartSeriesTokenIsOptionalAndOnlyAdvised(t *testing.T) {
	// A complete 1.0 package with no base and no chart.series is valid; charts keep the stylesheet's default.
	full := notebookTokens(t)
	delete(full, "chart.series")
	r := inspect(t, pkg(t, manifest(nil), tokens("", func(m map[string]any) {
		for k, v := range full {
			m[k] = v
		}
	}), nil))
	if !r.OK || has(r, "missing_token") {
		t.Fatalf("%v", errCodes(r))
	}
	if _, set := r.Compiled.Vars["--chart-series"]; set {
		t.Fatal("nothing was set, so nothing is compiled")
	}
	// On the base it is inherited.
	r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", nil), nil))
	if !r.OK || r.Compiled.Vars["--chart-series"] != "#0b7aa6" {
		t.Fatalf("%v", r.Compiled.Vars["--chart-series"])
	}
	// A mark too faint against the card is advice, not a refusal, so no existing theme is broken by it.
	r = inspect(t, pkg(t, manifest(nil), tokens("tiimi.notebook", func(m map[string]any) { m["chart.series"] = "#f4f0e0" }), nil))
	if !r.OK || !has(r, "low_contrast_advisory") {
		t.Fatalf("%v %+v", r.OK, r.Findings)
	}
	found := false
	for _, c := range r.Contrast {
		if c.Text == "chart.series" && c.On == "surface.card" && !c.Pass && !c.Required && c.Min == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("%+v", r.Contrast)
	}
	// A package may ask for 1.1, and one asking for a later minor version is refused with the reason.
	if r = inspect(t, pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.1.0"} }), tokens("tiimi.notebook", nil), nil)); !r.OK {
		t.Fatalf("%v", errCodes(r))
	}
	if r = inspect(t, pkg(t, manifest(func(m map[string]any) { m["engines"] = map[string]any{"themeApi": "^1.2.0"} }), tokens("tiimi.notebook", nil), nil)); r.OK || !has(r, "incompatible_theme_api") {
		t.Fatalf("%v", errCodes(r))
	}
	// Notebook's own marks pass on its card and paper.
	nb, _ := Notebook()
	for _, c := range nb.Contrast {
		if c.Text == "chart.series" && !c.Pass {
			t.Fatalf("%+v", c)
		}
	}
}
