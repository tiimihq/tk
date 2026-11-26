package theme

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Finding is one thing wrong, or worth knowing, about a package. Messages are written for the author.
type Finding struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Path     string   `json:"path,omitempty"`
	Message  string   `json:"message"`
}

// Options are what a check needs to know about the app doing it.
type Options struct {
	// AppVersion is the running app's version, such as "0.1.0". An unparsable one (a development build)
	// skips the app-range check.
	AppVersion string
	// Builtin lets the package use the reserved publisher. Only the app's own embedded theme sets it.
	Builtin bool
}

type AssetRef struct {
	Path    string `json:"path"`
	Type    string `json:"type"`
	License string `json:"license,omitempty"`
}

type Engines struct {
	ThemeAPI string `json:"themeApi"`
	App      string `json:"app,omitempty"`
}

// Manifest is manifest.json. Every field is typed and the decoder rejects any it does not know.
type Manifest struct {
	SchemaVersion int        `json:"schemaVersion"`
	ID            string     `json:"id"`
	Publisher     string     `json:"publisher"`
	Name          string     `json:"name"`
	Version       string     `json:"version"`
	Kind          string     `json:"kind"`
	Description   string     `json:"description,omitempty"`
	Author        string     `json:"author,omitempty"`
	License       string     `json:"license"`
	Homepage      string     `json:"homepage,omitempty"`
	Source        string     `json:"source,omitempty"`
	Appearance    string     `json:"appearance"`
	Engines       Engines    `json:"engines"`
	Tokens        string     `json:"tokens"`
	Previews      []string   `json:"previews,omitempty"`
	Assets        []AssetRef `json:"assets,omitempty"`
	Permissions   []string   `json:"permissions"`
}

// TokenFile is tokens.json.
type TokenFile struct {
	// Base names a built-in theme whose values fill any token this file leaves out. Only "tiimi.notebook".
	Base   string                     `json:"base,omitempty"`
	Tokens map[string]json.RawMessage `json:"tokens"`
}

// Summary is what a list shows about a package.
type Summary struct {
	ID          string `json:"id"`
	Publisher   string `json:"publisher"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Appearance  string `json:"appearance"`
	Description string `json:"description"`
	Author      string `json:"author"`
	License     string `json:"license"`
	Homepage    string `json:"homepage"`
	Source      string `json:"source"`
	// Digest is the SHA-256 of the archive, so two installs of "the same version" can be told apart.
	Digest string `json:"digest"`
	Bytes  int    `json:"bytes"`
}

type ContrastResult struct {
	Text     string  `json:"text"`
	On       string  `json:"on"`
	Ratio    float64 `json:"ratio"`
	Min      float64 `json:"min"`
	Required bool    `json:"required"`
	Pass     bool    `json:"pass"`
}

// CompiledFont is a bundled font to register with the web view under Family.
type CompiledFont struct {
	Role   string `json:"role"`
	Family string `json:"family"`
	Format string `json:"format"`
	// Data is the font file, base64.
	Data string `json:"data"`
}

// Compiled is everything the app needs to show a theme: a flat set of CSS custom properties with app-built,
// validated values, and the fonts to register. It carries no selector and no rule: the app's own stylesheet
// decides what each property means, so a theme can change how the app looks and nothing else.
type Compiled struct {
	ID         string            `json:"id"`
	Version    string            `json:"version"`
	Appearance string            `json:"appearance"`
	Vars       map[string]string `json:"vars"`
	Fonts      []CompiledFont    `json:"fonts"`
}

// Report is the result of checking a package. Compiled is set only when there are no errors.
type Report struct {
	OK       bool             `json:"ok"`
	Summary  *Summary         `json:"summary"`
	Findings []Finding        `json:"findings"`
	Contrast []ContrastResult `json:"contrast"`
	Compiled *Compiled        `json:"compiled"`
	// Incompatible is set when the only thing wrong is that this app or theme API is outside the package's range.
	Incompatible bool `json:"incompatible"`
}

var (
	idRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}\.[a-z0-9][a-z0-9-]{1,40}$`)
	publisherRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)
	licenseRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .+()-]{0,63}$`)
	tokenIDRe   = regexp.MustCompile(`^[a-z]{2,16}(\.[a-z0-9-]{1,32}){1,2}$`)
)

// ReservedPublisher is the publisher of the app's own themes. A package from outside cannot use it.
const ReservedPublisher = "tiimi"

//go:embed builtin/notebook/manifest.json builtin/notebook/tokens.json
var builtinFS embed.FS

func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("there is more than one JSON value")
	}
	return nil
}

func cleanText(s string, max int) bool {
	if s != strings.TrimSpace(s) || len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func httpsURL(s string) bool {
	if len(s) > MaxURLLen || !cleanText(s, MaxURLLen) || strings.ContainsAny(s, " \\") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// Inspect checks a package archive and, if it is valid, compiles it. It reads only the bytes it is given.
func Inspect(archive []byte, opt Options) Report {
	f, findings := readArchive(archive)
	if f == nil {
		return Report{Findings: findings}
	}
	r := inspectFiles(f, opt)
	r.Findings = append(findings, r.Findings...)
	if r.Summary != nil {
		sum := sha256.Sum256(archive)
		r.Summary.Digest = hex.EncodeToString(sum[:])
		r.Summary.Bytes = len(archive)
	}
	return r
}

type adder func(sev Severity, code, path, msg string)

func inspectFiles(f files, opt Options) Report {
	var rep Report
	add := func(sev Severity, code, path, msg string) {
		rep.Findings = append(rep.Findings, Finding{Severity: sev, Code: code, Path: path, Message: msg})
	}
	var m Manifest
	if b, ok := f["manifest.json"]; !ok {
		add(Error, "missing_manifest", "manifest.json", "The package has no manifest.json.")
		return rep
	} else if err := strictJSON(b, &m); err != nil {
		add(Error, "bad_manifest", "manifest.json", "manifest.json is not valid: "+printable(err.Error())+".")
		return rep
	}
	checkManifest(&m, opt, add)
	var tf TokenFile
	if b, ok := f[m.Tokens]; !ok || m.Tokens != "tokens.json" {
		add(Error, "missing_tokens", "tokens.json", "The package has no tokens.json (the manifest must name exactly \"tokens.json\").")
	} else if err := strictJSON(b, &tf); err != nil {
		add(Error, "bad_tokens", "tokens.json", "tokens.json is not valid: "+printable(err.Error())+".")
	}
	rep.Summary = &Summary{ID: m.ID, Publisher: m.Publisher, Name: m.Name, Version: m.Version, Appearance: m.Appearance, Description: m.Description, Author: m.Author, License: m.License, Homepage: m.Homepage, Source: m.Source}
	checkAssets(&m, f, add)
	if tf.Tokens != nil || tf.Base != "" {
		compileTokens(&m, &tf, f, &rep, add)
	}
	sort.SliceStable(rep.Findings, func(i, j int) bool { return rep.Findings[i].Severity == Error && rep.Findings[j].Severity != Error })
	rep.OK = true
	incompat, others := false, false
	for _, x := range rep.Findings {
		if x.Severity != Error {
			continue
		}
		rep.OK = false
		if x.Code == "incompatible_theme_api" || x.Code == "incompatible_app" {
			incompat = true
		} else {
			others = true
		}
	}
	if !rep.OK {
		rep.Compiled = nil
		rep.Incompatible = incompat && !others
	}
	return rep
}

func checkManifest(m *Manifest, opt Options, add adder) {
	if m.SchemaVersion != 1 {
		add(Error, "unsupported_schema", "manifest.json", fmt.Sprintf("schemaVersion %d is not supported; this app reads schemaVersion 1.", m.SchemaVersion))
	}
	if !idRe.MatchString(m.ID) {
		add(Error, "bad_id", "id", "id must look like publisher.name, in lower case letters, digits and hyphens.")
	}
	if !publisherRe.MatchString(m.Publisher) {
		add(Error, "bad_publisher", "publisher", "publisher must be 2–31 lower case letters, digits and hyphens.")
	} else if !strings.HasPrefix(m.ID, m.Publisher+".") {
		add(Error, "id_publisher_mismatch", "id", "id must start with the publisher and a dot.")
	}
	if m.Publisher == ReservedPublisher && !opt.Builtin {
		add(Error, "reserved_publisher", "publisher", "The publisher \"tiimi\" is reserved for the app's own themes.")
	}
	if m.Name == "" || !cleanText(m.Name, MaxNameLen) {
		add(Error, "bad_name", "name", fmt.Sprintf("name is required, plain text, at most %d characters.", MaxNameLen))
	}
	if _, err := parseSemver(m.Version); err != nil {
		add(Error, "bad_version", "version", "version must be like 1.2.3.")
	}
	if m.Kind != "theme" {
		add(Error, "unsupported_kind", "kind", "kind must be \"theme\". Sticker packs and other kinds are not supported yet.")
	}
	switch m.Appearance {
	case "light", "dark", "high-contrast":
	default:
		add(Error, "bad_appearance", "appearance", "appearance must be light, dark or high-contrast.")
	}
	if !cleanText(m.Description, MaxDescriptionLen) {
		add(Error, "bad_description", "description", fmt.Sprintf("description must be plain text of at most %d characters.", MaxDescriptionLen))
	}
	if !cleanText(m.Author, MaxAuthorLen) {
		add(Error, "bad_author", "author", fmt.Sprintf("author must be plain text of at most %d characters.", MaxAuthorLen))
	}
	if m.License == "" || !licenseRe.MatchString(m.License) {
		add(Error, "bad_license", "license", "license is required: an SPDX identifier such as MIT or CC-BY-4.0.")
	}
	for _, u := range []struct{ name, v string }{{"homepage", m.Homepage}, {"source", m.Source}} {
		if u.v != "" && !httpsURL(u.v) {
			add(Error, "bad_url", u.name, u.name+" must be an https address with no login in it. It is shown as text and never fetched.")
		}
	}
	if len(m.Permissions) != 0 {
		add(Error, "permissions_not_supported", "permissions", "A theme cannot ask for permissions: it has no process, network, file or data access to grant.")
	}
	api, _ := parseSemver(APIVersion)
	if m.Engines.ThemeAPI == "" {
		add(Error, "missing_engine", "engines.themeApi", "engines.themeApi is required, for example \"^1.0.0\".")
	} else if ok, err := satisfies(api, m.Engines.ThemeAPI); err != nil {
		add(Error, "bad_engine", "engines.themeApi", "engines.themeApi is not a version range.")
	} else if !ok {
		add(Error, "incompatible_theme_api", "engines.themeApi", "This package needs theme API "+printable(m.Engines.ThemeAPI)+"; this app implements "+APIVersion+".")
	}
	if m.Engines.App != "" {
		if _, err := satisfies(semver{}, m.Engines.App); err != nil {
			add(Error, "bad_engine", "engines.app", "engines.app is not a version range.")
		} else if av, err := parseSemver(strings.SplitN(strings.SplitN(opt.AppVersion, "-", 2)[0], "+", 2)[0]); err == nil {
			if ok, _ := satisfies(av, m.Engines.App); !ok {
				add(Error, "incompatible_app", "engines.app", "This package needs app version "+printable(m.Engines.App)+"; this is "+opt.AppVersion+".")
			}
		}
	}
	if len(m.Previews) > MaxPreviews {
		add(Error, "too_many_previews", "previews", fmt.Sprintf("At most %d previews.", MaxPreviews))
	}
	if len(m.Assets) > MaxAssets {
		add(Error, "too_many_assets", "assets", fmt.Sprintf("At most %d assets.", MaxAssets))
	}
}

func checkAssets(m *Manifest, f files, add adder) {
	declared := map[string]bool{"manifest.json": true, "tokens.json": true}
	for _, p := range m.Previews {
		if !strings.HasPrefix(p, "previews/") || !allowedPath(p) {
			add(Error, "bad_preview", printable(p), "A preview must be an image under previews/.")
			continue
		}
		declared[p] = true
		b, ok := f[p]
		if !ok {
			add(Error, "missing_file", p, "A listed preview is not in the package.")
			continue
		}
		if _, _, _, err := checkImage(p, b); err != nil {
			add(Error, "bad_image", p, "Preview rejected: "+err.Error()+".")
		}
	}
	seen := map[string]bool{}
	for _, a := range m.Assets {
		if seen[a.Path] {
			add(Error, "duplicate_asset", printable(a.Path), "An asset is listed twice.")
			continue
		}
		seen[a.Path] = true
		declared[a.Path] = true
		b, ok := f[a.Path]
		switch {
		case !strings.HasPrefix(a.Path, "assets/") || !allowedPath(a.Path):
			add(Error, "bad_asset", printable(a.Path), "An asset must be a file under assets/.")
			continue
		case !ok:
			add(Error, "missing_file", a.Path, "A listed asset is not in the package.")
			continue
		}
		switch a.Type {
		case "texture":
			if _, _, _, err := checkImage(a.Path, b); err != nil {
				add(Error, "bad_image", a.Path, "Texture rejected: "+err.Error()+".")
			}
		case "font":
			if !strings.HasSuffix(strings.ToLower(a.Path), ".woff2") {
				add(Error, "bad_asset", a.Path, "A font must be a .woff2 file.")
			} else if err := checkFont(b); err != nil {
				add(Error, "bad_font", a.Path, "Font rejected: "+err.Error()+".")
			}
			if a.License == "" || !licenseRe.MatchString(a.License) {
				add(Error, "font_license_missing", a.Path, "A bundled font must name its license (an SPDX identifier): you must have the right to ship it.")
			}
		default:
			add(Error, "bad_asset_type", a.Path, "An asset's type is \"texture\" or \"font\".")
		}
	}
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !declared[name] {
			add(Error, "undeclared_file", name, "This file is in the package but the manifest does not list it.")
		}
	}
}

// compileTokens validates every token value by its kind, fills what the base provides, checks contrast and
// produces the compiled form. A value that is not exactly its kind is an error; nothing is passed through.
func compileTokens(m *Manifest, tf *TokenFile, f files, rep *Report, add adder) {
	effective := map[string]json.RawMessage{}
	switch tf.Base {
	case "":
	case "tiimi.notebook":
		base, err := builtinTokens()
		if err != nil {
			add(Error, "internal", "base", "The built-in base theme could not be read.")
			return
		}
		for k, v := range base.Tokens {
			effective[k] = v
		}
	default:
		add(Error, "unknown_base", "base", "base can only be \"tiimi.notebook\".")
		return
	}
	ids := make([]string, 0, len(tf.Tokens))
	for k := range tf.Tokens {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !tokenIDRe.MatchString(id) {
			add(Error, "bad_token", printable(id), "A token name must look like family.name.")
			continue
		}
		if _, known := TokenByID(id); !known {
			add(Warning, "unknown_token", id, "This token is not part of theme API "+APIVersion+" and is ignored.")
			continue
		}
		effective[id] = tf.Tokens[id]
	}
	vars := map[string]string{}
	colors := map[string]rgba{}
	var fonts []CompiledFont
	declared := map[string]AssetRef{}
	for _, a := range m.Assets {
		declared[a.Path] = a
	}
	used := map[string]bool{}
	for _, t := range Tokens {
		raw, ok := effective[t.ID]
		if !ok {
			if t.Required {
				add(Error, "missing_token", t.ID, "Required token "+t.ID+" is missing. Set it, or name a base theme to inherit from.")
			}
			continue
		}
		switch t.Kind {
		case KindColor:
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				add(Error, "bad_value", t.ID, t.ID+" must be a colour string like \"#fff8e8\".")
				continue
			}
			c, err := parseHex(s)
			if err != nil {
				add(Error, "bad_value", t.ID, t.ID+": "+err.Error()+".")
				continue
			}
			if c.a != 255 && !t.AllowAlpha {
				add(Error, "translucent", t.ID, t.ID+" must be opaque: contrast cannot be checked against a see-through colour.")
				continue
			}
			colors[t.ID] = c
			vars[t.Var] = c.canonical()
		case KindFont:
			var v struct {
				Builtin  string `json:"builtin"`
				Asset    string `json:"asset"`
				Fallback string `json:"fallback"`
			}
			if err := strictJSON(raw, &v); err != nil {
				add(Error, "bad_value", t.ID, t.ID+" must be {\"builtin\": name} or {\"asset\": path, \"fallback\": family}.")
				continue
			}
			switch {
			case v.Builtin != "" && v.Asset == "":
				val, ok := BuiltinFonts[v.Builtin]
				if !ok || v.Fallback != "" {
					add(Error, "bad_value", t.ID, t.ID+": builtin must be one of "+strings.Join(sortedKeys(BuiltinFonts), ", ")+".")
					continue
				}
				vars[t.Var] = val
			case v.Asset != "" && v.Builtin == "":
				a, ok := declared[v.Asset]
				fb, okfb := FontFallbacks[v.Fallback]
				if !ok || a.Type != "font" {
					add(Error, "bad_value", t.ID, t.ID+" names a font that the manifest does not list as an asset of type font.")
					continue
				}
				if !okfb {
					add(Error, "bad_value", t.ID, t.ID+": fallback must be one of "+strings.Join(sortedKeys(FontFallbacks), ", ")+".")
					continue
				}
				used[v.Asset] = true
				fam := fontFamily(m.ID, m.Version, t.ID)
				vars[t.Var] = `"` + fam + `", ` + fb
				fonts = append(fonts, CompiledFont{Role: t.ID, Family: fam, Format: "woff2", Data: base64.StdEncoding.EncodeToString(f[v.Asset])})
			default:
				add(Error, "bad_value", t.ID, t.ID+" must name exactly one of builtin or asset.")
			}
		case KindTexture:
			var v struct {
				Asset string `json:"asset"`
				Size  int    `json:"size"`
			}
			if err := strictJSON(raw, &v); err != nil {
				add(Error, "bad_value", t.ID, t.ID+" must be {\"asset\": path, \"size\": pixels}.")
				continue
			}
			if v.Size == 0 {
				v.Size = 256
			}
			a, ok := declared[v.Asset]
			if !ok || a.Type != "texture" || v.Size < 32 || v.Size > 1024 {
				add(Error, "bad_value", t.ID, t.ID+" must name a texture asset and a size from 32 to 1024 pixels.")
				continue
			}
			kind := imageKind(f[v.Asset])
			if kind == "" {
				continue // already reported by the asset check
			}
			used[v.Asset] = true
			vars[t.Var] = `url("data:` + mimeOf[kind] + `;base64,` + base64.StdEncoding.EncodeToString(f[v.Asset]) + `")`
			vars[t.Var+"-size"] = fmt.Sprintf("%dpx", v.Size)
		}
	}
	for _, a := range m.Assets {
		if !used[a.Path] {
			add(Warning, "unused_asset", a.Path, "This asset is not used by any token.")
		}
	}
	for _, p := range ContrastPairs {
		fg, ok1 := colors[p.Text]
		bg, ok2 := colors[p.On]
		if !ok1 || !ok2 {
			continue
		}
		ratio := contrast(fg, bg)
		res := ContrastResult{Text: p.Text, On: p.On, Ratio: float64(int(ratio*100)) / 100, Min: p.Min, Required: p.Required, Pass: ratio >= p.Min}
		rep.Contrast = append(rep.Contrast, res)
		if !res.Pass {
			sev, code := Warning, "low_contrast_advisory"
			if p.Required {
				sev, code = Error, "low_contrast"
			}
			add(sev, code, p.Text+" on "+p.On, fmt.Sprintf("%s on %s is %.2f:1; at least %.1f:1 is needed to read it.", p.Text, p.On, ratio, p.Min))
		}
	}
	rep.Compiled = &Compiled{ID: m.ID, Version: m.Version, Appearance: m.Appearance, Vars: vars, Fonts: fonts}
	if rep.Compiled.Fonts == nil {
		rep.Compiled.Fonts = []CompiledFont{}
	}
}

func fontFamily(id, version, role string) string {
	sum := sha256.Sum256([]byte(id + "@" + version + ":" + role))
	return "tiimi-theme-" + hex.EncodeToString(sum[:])[:10]
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func builtinTokens() (TokenFile, error) {
	var tf TokenFile
	b, err := builtinFS.ReadFile("builtin/notebook/tokens.json")
	if err != nil {
		return tf, err
	}
	return tf, strictJSON(b, &tf)
}

// Notebook is the app's default theme, read from the same files and checked by the same code as any other.
func Notebook() (Report, error) {
	m, err := builtinFS.ReadFile("builtin/notebook/manifest.json")
	if err != nil {
		return Report{}, err
	}
	t, err := builtinFS.ReadFile("builtin/notebook/tokens.json")
	if err != nil {
		return Report{}, err
	}
	rep := inspectFiles(files{"manifest.json": m, "tokens.json": t}, Options{Builtin: true})
	if !rep.OK {
		return rep, fmt.Errorf("the built-in theme does not validate")
	}
	return rep, nil
}
