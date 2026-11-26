// Package theme validates and compiles Tiimi appearance packages (B033).
//
// A theme is data, never code. A package is a zip of a manifest, a token file, previews and a few asset
// kinds; this package turns it into a flat set of typed values (colours as hex, fonts as one of a fixed
// list or a bundled font file, one optional texture image) and nothing else. There is no way in the
// format to express a stylesheet, a selector, a URL to fetch, a script or a layout rule, and the parser
// is strict: an unknown field in the manifest or token file is an error, not an ignored extra.
//
// The package has no file system, network or database access of its own. Callers hand it bytes.
package theme

// APIVersion is the theme API this build implements. A package says which versions it supports.
const APIVersion = "1.1.0"

// Limits. Every one is a hard cap: nothing in this package reads without a bound.
const (
	MaxArchiveBytes   = 4 << 20  // the zip itself
	MaxEntries        = 40       // files in the zip
	MaxTotalBytes     = 8 << 20  // all files, uncompressed
	MaxJSONBytes      = 64 << 10 // manifest.json and tokens.json
	MaxImageBytes     = 1 << 20  // one preview or texture
	MaxFontBytes      = 1 << 20  // one font file
	MaxImageDim       = 2048     // pixels per side
	MaxImagePixels    = 2 << 20  // width x height
	MaxPreviews       = 4
	MaxAssets         = 8
	MaxRatio          = 100 // uncompressed / compressed for any larger entry: beyond this is treated as a bomb
	ratioFloor        = 256 << 10
	MaxNameLen        = 60
	MaxDescriptionLen = 500
	MaxAuthorLen      = 80
	MaxURLLen         = 300
	MaxLicenseLen     = 64
)

// Kind of a token's value.
const (
	KindColor   = "color"
	KindFont    = "font"
	KindTexture = "texture"
)

// Token describes one themeable value.
type Token struct {
	ID string
	// Var is the CSS custom property the compiled value is set on. It is derived from the id and is the
	// only thing a theme can ever set: the app's own stylesheet decides what each property does.
	Var         string
	Kind        string
	Required    bool
	Description string
	// AllowAlpha is true only for values that are not a surface or text colour: those must be opaque so a
	// contrast ratio against them means something.
	AllowAlpha bool
}

func tk(id, kind, desc string, required, alpha bool) Token {
	v := "--"
	for _, r := range id {
		if r == '.' {
			r = '-'
		}
		v += string(r)
	}
	return Token{ID: id, Var: v, Kind: kind, Required: required, Description: desc, AllowAlpha: alpha}
}

// Tokens is the whole themeable surface of API 1.0, in a fixed order.
var Tokens = []Token{
	tk("surface.paper", KindColor, "The page behind everything.", true, false),
	tk("surface.cover", KindColor, "The header, tab strip and selected controls.", true, false),
	tk("surface.card", KindColor, "Cards, sheets and form fields.", true, false),
	tk("text.primary", KindColor, "Body text and headings. Must be readable on every surface and state colour.", true, false),
	tk("text.muted", KindColor, "Secondary text and labels. Must be readable on paper and cards.", true, false),
	tk("border.default", KindColor, "Dividers and outlines.", true, false),
	tk("action.primary", KindColor, "The main button and links to act on.", true, false),
	tk("state.notice", KindColor, "Highlights, notices and hover rows.", true, false),
	tk("state.alert", KindColor, "Errors, danger and refused actions.", true, false),
	tk("state.ok", KindColor, "Success and healthy.", true, false),
	tk("state.info", KindColor, "Information.", true, false),
	tk("elevation.shadow", KindColor, "The shade under cards. May be translucent.", true, true),
	tk("chart.ok", KindColor, "Bars and marks for healthy values.", true, false),
	tk("chart.warn", KindColor, "Bars and marks for values nearing a limit.", true, false),
	tk("chart.over", KindColor, "Bars and marks for values over a limit.", true, false),
	// Added in theme API 1.1. Optional, so a 1.0 package stays valid: it inherits the value from its base theme, and
	// a package with no base leaves charts on the stylesheet's default.
	tk("chart.series", KindColor, "Bars and marks that show an amount (analytics). One hue, never a status.", false, false),
	tk("decoration.cover-sage", KindColor, "A project cover tone.", true, false),
	tk("decoration.cover-rose", KindColor, "A project cover tone.", true, false),
	tk("font.body", KindFont, "Body text.", true, false),
	tk("font.heading", KindFont, "Headings and the wordmark.", true, false),
	tk("font.mono", KindFont, "Labels, identifiers and numbers.", true, false),
	tk("decoration.paper-texture", KindTexture, "An optional image tiled behind the header, tabs and footer. Never behind content.", false, false),
}

// TokenByID looks a token up.
func TokenByID(id string) (Token, bool) {
	for _, t := range Tokens {
		if t.ID == id {
			return t, true
		}
	}
	return Token{}, false
}

// BuiltinFonts are the families a theme may name without bundling a font. The first three ship with the
// app; the rest are the platform's generic families. The value is exactly what is set on the property.
var BuiltinFonts = map[string]string{
	"dm-sans":      "'DM Sans', sans-serif",
	"caveat":       "'Caveat', cursive",
	"space-mono":   "'Space Mono', monospace",
	"system-sans":  "system-ui, sans-serif",
	"system-serif": "serif",
	"system-mono":  "ui-monospace, monospace",
	"cursive":      "cursive",
}

// FontFallbacks are the generic families a bundled font falls back to.
var FontFallbacks = map[string]string{"sans": "sans-serif", "serif": "serif", "mono": "monospace", "cursive": "cursive"}

// ContrastPair is a text colour that must be readable on a background colour.
type ContrastPair struct {
	Text, On string
	// Required pairs are errors when they fail; the others are warnings, because the approved built-in
	// theme itself falls short of them and a stricter rule would reject the default.
	Required bool
	Min      float64
}

// textMin is WCAG AA for normal text.
const textMin = 4.5

// ContrastPairs lists every text-on-background pair the app puts on screen.
var ContrastPairs = func() []ContrastPair {
	var out []ContrastPair
	for _, on := range []string{"surface.paper", "surface.cover", "surface.card", "action.primary", "state.notice", "state.alert", "state.ok", "state.info"} {
		out = append(out, ContrastPair{"text.primary", on, true, textMin})
	}
	for _, on := range []string{"surface.paper", "surface.card"} {
		out = append(out, ContrastPair{"text.muted", on, true, textMin})
	}
	for _, on := range []string{"surface.cover", "state.notice", "state.alert", "state.ok", "state.info", "action.primary"} {
		out = append(out, ContrastPair{"text.muted", on, false, textMin})
	}
	// A mark must stand out from the card it is drawn on (WCAG non-text contrast). Advice, so an older theme is not refused.
	out = append(out, ContrastPair{"chart.series", "surface.card", false, markMin}, ContrastPair{"chart.series", "surface.paper", false, markMin})
	return out
}()

// markMin is WCAG 2.2 non-text contrast, for chart marks.
const markMin = 3.0
