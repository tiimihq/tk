package theme

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Author tools (B034): start a package, build a reproducible archive, and render a self-contained preview.
// Like the rest of this package they work on bytes and strings; the command that calls them reads and writes files.

// ---- shapes ----

var (
	hexShape  = regexp.MustCompile(`^#[0-9a-f]{6}([0-9a-f]{2})?$`)
	fontShape = regexp.MustCompile(`^(('[A-Za-z ]+', (sans-serif|cursive|monospace))|(system-ui, sans-serif)|(serif)|(ui-monospace, monospace)|(cursive)|("tiimi-theme-[0-9a-f]{10}", (sans-serif|serif|monospace|cursive)))$`)
	urlShape  = regexp.MustCompile(`^url\("data:image/(png|jpeg|webp);base64,[A-Za-z0-9+/=]+"\)$`)
	sizeShape = regexp.MustCompile(`^[0-9]{2,4}px$`)
)

// ValidValue reports whether value is exactly a shape the compiler builds for the custom property name. The
// preview uses it so that nothing it writes into a page could be anything else.
func ValidValue(name, value string) bool {
	for _, t := range Tokens {
		switch {
		case t.Var == name:
			switch t.Kind {
			case KindColor:
				return hexShape.MatchString(value)
			case KindFont:
				return fontShape.MatchString(value)
			case KindTexture:
				return urlShape.MatchString(value)
			}
		case t.Kind == KindTexture && t.Var+"-size" == name:
			return sizeShape.MatchString(value)
		}
	}
	return false
}

// ---- starter ----

// Starter returns the files of a new package: valid as written, small enough to read in a minute.
func Starter(id string) (map[string][]byte, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("the id must look like publisher.name, in lower case letters, digits and hyphens")
	}
	pub := id[:strings.Index(id, ".")]
	if pub == ReservedPublisher {
		return nil, fmt.Errorf("the publisher \"tiimi\" is reserved for the app's own themes")
	}
	name := strings.Title(strings.ReplaceAll(id[strings.Index(id, ".")+1:], "-", " ")) //nolint:staticcheck // ASCII ids only
	manifest := fmt.Sprintf(`{
  "schemaVersion": 1,
  "id": %q,
  "publisher": %q,
  "name": %q,
  "version": "0.1.0",
  "kind": "theme",
  "description": "Describe your theme in a sentence.",
  "author": "Your name",
  "license": "MIT",
  "appearance": "light",
  "engines": { "themeApi": "^%s" },
  "tokens": "tokens.json",
  "permissions": []
}
`, id, pub, name, "1.0.0")
	tokens := `{
  "base": "tiimi.notebook",
  "tokens": {
    "surface.paper": "#fff8e8",
    "surface.cover": "#e5d5b9",
    "action.primary": "#afd7df"
  }
}
`
	readme := fmt.Sprintf("# %s\n\nA Tiimi appearance package. Edit `tokens.json`, then:\n\n```sh\ntk theme validate .          # not needed if you package: package validates first\ntk theme package .           # writes %s-0.1.0.tiimi-theme next to where you run it\ntk theme preview <file>      # writes a self-contained preview page you can open in a browser\n```\n\nIn Tiimi: the Aa button in the header, then Import a theme, Preview, and Keep or Revert.\n\n"+
		"- Colours are `#rgb`, `#rrggbb` or `#rrggbbaa`, nothing else. Surface and text colours must be opaque.\n"+
		"- `text.primary` needs 4.5:1 on every surface and state colour; `text.muted` needs 4.5:1 on paper and cards.\n"+
		"- `\"base\": \"tiimi.notebook\"` fills in every token you leave out. Remove it to set all of them yourself.\n"+
		"- Fonts are one of a fixed list (`{\"builtin\": \"dm-sans\"}`) or a `.woff2` you bundle with its licence under `assets/` (list it in the manifest).\n"+
		"- There is no way to write CSS, a URL, a script or a layout rule, and a theme asks for no permissions.\n", name, id)
	out := map[string][]byte{"manifest.json": []byte(manifest), "tokens.json": []byte(tokens), "README.md": []byte(readme)}
	// The starter must pass its own checks; if this ever fails the starter is wrong, not the author.
	pk, err := Pack(map[string][]byte{"manifest.json": out["manifest.json"], "tokens.json": out["tokens.json"]})
	if err != nil {
		return nil, err
	}
	if rep := Inspect(pk, Options{}); !rep.OK {
		return nil, fmt.Errorf("the starter package does not validate: %s", rep.Findings[0].Message)
	}
	return out, nil
}

// ---- packing ----

// Pack builds a package archive from files, deterministically: entries sorted by name, one fixed timestamp,
// no extra fields, so the same files always give the same bytes and the same digest. It does not judge the
// contents: call Inspect on the result.
func Pack(f map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(f))
	for n := range f {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	stamp := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate, Modified: stamp})
		if err != nil {
			return nil, err
		}
		if _, err = w.Write(f[n]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReferencedFiles lists the files a manifest uses, in a stable order: the manifest, its token file, its
// previews and its assets. Packing only these keeps a README or a source folder out of the package.
func ReferencedFiles(manifestJSON []byte) ([]string, error) {
	var m Manifest
	if err := strictJSON(manifestJSON, &m); err != nil {
		return nil, fmt.Errorf("manifest.json is not valid: %s", printable(err.Error()))
	}
	out := []string{"manifest.json"}
	if m.Tokens != "" {
		out = append(out, m.Tokens)
	}
	out = append(out, m.Previews...)
	for _, a := range m.Assets {
		out = append(out, a.Path)
	}
	seen := map[string]bool{}
	uniq := out[:0]
	for _, n := range out {
		if !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	return uniq, nil
}

// ---- preview ----

// PreviewHTML renders a compiled theme on sample screens, as one self-contained page. stylesheet is the app's
// own stylesheet; the theme contributes only the custom properties in c, each checked with ValidValue, and the
// fonts it bundles. The page has no script and a policy that forbids loading anything, so opening a hostile
// package's preview cannot do anything but show colours.
func PreviewHTML(c Compiled, stylesheet string) (string, error) {
	names := make([]string, 0, len(c.Vars))
	for k := range c.Vars {
		names = append(names, k)
	}
	sort.Strings(names)
	var style strings.Builder
	for _, k := range names {
		v := c.Vars[k]
		if !ValidValue(k, v) {
			return "", fmt.Errorf("refusing to preview: %s is not a value the compiler builds", k)
		}
		style.WriteString(k + ":" + v + ";")
	}
	var faces strings.Builder
	for _, f := range c.Fonts {
		if !fontFamilyShape.MatchString(f.Family) || f.Format != "woff2" || !base64Shape.MatchString(f.Data) {
			return "", fmt.Errorf("refusing to preview: a bundled font is not in the form the compiler builds")
		}
		fmt.Fprintf(&faces, "@font-face{font-family:\"%s\";src:url(data:font/woff2;base64,%s) format(\"woff2\")}\n", f.Family, f.Data)
	}
	if strings.Contains(stylesheet, "</style") {
		return "", fmt.Errorf("the stylesheet contains a closing style tag")
	}
	return fmt.Sprintf(previewPage, html.EscapeString(c.ID+" "+c.Version), html.EscapeString(style.String()), faces.String(), stylesheet, html.EscapeString(c.ID+" "+c.Version)), nil
}

var (
	fontFamilyShape = regexp.MustCompile(`^tiimi-theme-[0-9a-f]{10}$`)
	base64Shape     = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

// previewPage has five %s: title, the theme's properties, @font-face rules, the stylesheet, and the label in the banner.
const previewPage = `<!doctype html>
<html lang="en" style="%[2]s">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; font-src data:; img-src data:">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Preview: %[1]s</title>
<!-- Generated by "tk theme preview". It loads nothing and runs nothing. Built-in fonts (DM Sans, Caveat, Space Mono) show only if they are installed on this computer; the app bundles them. -->
<style>
%[3]s%[4]s
</style>
</head>
<body>
<div class="preview-banner" role="status"><span><strong>Preview of %[5]s.</strong> Sample screens with sample text, drawn with the app's own stylesheet.</span></div>
<header><span class="logo">tiimi.</span><span>Engineering notebook <small>/ Local workspace</small></span><span class="local">● Local</span></header>
<nav aria-label="Workspace navigation"><button aria-current="page">Issues</button><button>Inbox (3)</button><button>Projects</button><button>Sprints</button><button>Reviews</button></nav>
<main>
<p class="eyebrow">ENGINEERING / ISSUES</p>
<h1>Work in motion.</h1>
<div class="actions"><button class="raised primary">NEW ISSUE</button><button class="raised">FILTER</button><button class="raised danger">DELETE</button></div>
<div class="board" style="margin-top:20px">
<div><div class="colhead">Ready <span class="muted">2</span></div>
<div class="card"><span class="mono">TI-12</span><strong>Persist drafts across restarts</strong><div class="meta inline"><span class="badge tone-sage">Ready</span><span class="badge tone-note">High</span></div></div>
<div class="card"><span class="mono">TI-14</span><strong>Reviewer cannot be the executor</strong><div class="meta inline"><span class="badge tone-blue">Agent</span><span class="badge">Medium</span></div></div></div>
<div><div class="colhead">In progress <span class="muted">1</span></div>
<div class="card"><span class="mono">TI-9</span><strong>Budget warnings reach the inbox</strong><div class="meta inline"><span class="badge tone-note">Approaching</span></div></div></div>
<div><div class="colhead">Blocked <span class="muted">1</span></div>
<div class="card"><span class="mono">TI-3</span><strong>Import fails on a long title</strong><div class="meta inline"><span class="badge tone-rose">Exceeded</span></div></div></div>
</div>
<div class="section-title">States</div>
<div class="notice">A notice: something worth reading, with <span class="muted">secondary text</span> inside it.</div>
<div class="notice alert" role="alert">An error: this could not be saved.</div>
<div class="bar ok"><span style="width:40%%"></span></div><div class="bar approaching"><span style="width:82%%"></span></div><div class="bar exceeded"><span style="width:100%%"></span></div>
<div class="section-title">Project covers</div>
<div class="cover-row"><span class="cover tone-sand">TI</span><span class="cover tone-sage">PL</span><span class="cover tone-sky">OP</span><span class="cover tone-rose">QA</span></div>
<div class="sheet" style="margin-top:20px"><h2>A sheet with a form</h2>
<div class="grid2"><label>Title<input value="Persist drafts"></label><label>Owner<input value="Sam" aria-label="Owner"></label></div>
<p class="muted">Secondary text on a card. Muted text must stay readable here.</p>
<table class="plain-table"><thead><tr><th>Field</th><th>Value</th></tr></thead><tbody><tr><td>Status</td><td>Ready</td></tr><tr><td>Points</td><td>3</td></tr></tbody></table></div>
</main>
<footer><span>Private on this Mac · preview</span><span>Issues · Inbox · Projects · Sprints · Reviews</span></footer>
</body>
</html>
`
