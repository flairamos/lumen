package app

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/unit"
	"gioui.org/widget/material"

	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// Default accent presets. The legacy amber default is only kept so existing
// settings files can be migrated to the new jade default on load.
const (
	defaultAccent       = "#5fd9c8"
	legacyDefaultAccent = "#f0b03c"
)

// accentPresets are the swatches offered in Settings → Appearance.
var accentPresets = []string{"#5fd9c8", "#8ea2ff", "#f5a38f", "#f0c37f", "#e9a0c3"}

// UI carries the design tokens of the Aurora design language. Material widgets
// get a matching palette in newMaterialTheme; surfaces, gradients and shadows
// are painted by hand from these tokens.
type UI struct {
	// Canvas and elevation levels. BgDeep is the app canvas behind floating
	// islands; Bg is the editor surface; Surface..Surface3 step up from cards
	// to hover/active fills; SurfaceHi is the modal/overlay card surface.
	Bg, BgDeep, CanvasEnd                        color.NRGBA
	Surface, Surface2, Surface3, SurfaceHi       color.NRGBA
	Line, LineSoft                               color.NRGBA
	Text, TextDim, TextFaint, Muted              color.NRGBA
	Accent, Accent2, AccentAlt                   color.NRGBA
	AccentSoft, AccentLine, AccentGlow           color.NRGBA
	GradFrom, GradTo, GradHoverFrom, GradHoverTo color.NRGBA
	OnAccent                                     color.NRGBA
	SelectionBg, Grid, CurrentLine               color.NRGBA
	Ok, Warn, Err, Info                          color.NRGBA
	FocusRing, Hover                             color.NRGBA
	Shadow                                       color.NRGBA
}

// Syntax is the editor token palette.
type Syntax struct {
	Keyword, Str, Num, Fn, Ty, Comment, Op, Punct, Var, Prop, Key, Link color.NRGBA
	// Builtin/BuiltinTy/Constant separate Go's predeclared identifiers from
	// user symbols, and Package colours import aliases, the way GoLand's Go
	// scheme does.
	Builtin, BuiltinTy, Constant, Package color.NRGBA
}

var (
	uiFace   = font.Typeface("Outfit, Microsoft YaHei UI, Microsoft YaHei, PingFang SC, Noto Sans CJK SC, sans-serif")
	monoFace = font.Typeface("JetBrains Mono, Consolas, Cascadia Code, Microsoft YaHei UI, Microsoft YaHei, Noto Sans Mono CJK SC, monospace")
)

// uiFont takes the CSS-style weight used by the design (400/500/600), while
// Gio weights are CSS weight minus 400.
func uiFont(weight font.Weight) font.Font {
	return font.Font{Typeface: uiFace, Weight: weight - 400}
}
func monoFont() font.Font { return font.Font{Typeface: monoFace} }

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// relativeLuminance is the WCAG luminance of an opaque sRGB triplet.
func relativeLuminance(r, g, b uint8) float64 {
	linear := func(v uint8) float64 {
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// contrastAgainst returns the WCAG contrast ratio of an opaque color against
// another opaque color.
func contrastAgainst(r, g, b, br, bg, bb uint8) float64 {
	l1, l2 := relativeLuminance(r, g, b), relativeLuminance(br, bg, bb)
	if l2 > l1 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// lightBgRef is the canvas colour the light theme's readable-accent check is
// calibrated against (kept in sync with the light Bg token).
var lightBgRef = [3]uint8{0xf9, 0xfa, 0xfc}

// lightSurface2Ref mirrors the light Surface2 token, the base the soft accent
// tint is mixed on. Kept in sync with newUI.
var lightSurface2Ref = [3]uint8{0xf2, 0xf5, 0xf9}

// lightAccentContrast returns the worst contrast an accent reaches on the
// light theme: directly on the canvas and as text on its own AccentSoft tint
// (15% accent mixed over Surface2). The soft tint was the failing case: a
// preset clamped to 4.5:1 on Bg dropped below 4:1 on AccentSoft.
func lightAccentContrast(r, g, b uint8) float64 {
	onBg := contrastAgainst(r, g, b, lightBgRef[0], lightBgRef[1], lightBgRef[2])
	soft := mixOpaque(
		color.NRGBA{R: lightSurface2Ref[0], G: lightSurface2Ref[1], B: lightSurface2Ref[2], A: 0xff},
		color.NRGBA{R: r, G: g, B: b, A: 0xff},
		0.15,
	)
	onSoft := contrastAgainst(r, g, b, soft.R, soft.G, soft.B)
	if onSoft < onBg {
		return onSoft
	}
	return onBg
}

// readableAccentOnLight darkens any accent (preset or user supplied) until it
// reaches 4.5:1 against both the light editor background and its own
// AccentSoft tint, so accent text stays legible regardless of the swatch.
func readableAccentOnLight(r, g, b uint8) (uint8, uint8, uint8) {
	for i := 0; i < 64 && lightAccentContrast(r, g, b) < 4.5; i++ {
		r = uint8(float64(r) * 0.94)
		g = uint8(float64(g) * 0.94)
		b = uint8(float64(b) * 0.94)
	}
	return r, g, b
}

// parseAccent accepts "#rrggbb" (or "rrggbb") and returns components.
func parseAccent(s string) (r, g, b uint8, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v), true
}

// newUI builds the UI and syntax palettes for the given theme.
//
// Dark  — "Midnight Aurora": deep blue-ink canvas, soft pastel syntax, jade and
//
//	periwinkle accents. It avoids pure black and saturated primaries so
//	long sessions stay comfortable.
//
// Light — "Porcelain Mist": misty off-white canvas with pure white islands,
//
//	deep slate ink text and deep teal/indigo accents instead of harsh
//	blue-black on pure white.
func newUI(dark bool, accentHex string) (UI, Syntax) {
	var ui UI
	var syn Syntax
	if dark {
		ui = UI{
			Bg: rgb(0x0f141d), BgDeep: rgb(0x0a0e15), CanvasEnd: rgb(0x0d1422),
			Surface: rgb(0x141b26), Surface2: rgb(0x1a2230), Surface3: rgb(0x232d3f), SurfaceHi: rgb(0x1a2232),
			Line: rgb(0x2a3548), LineSoft: rgb(0x1d2635),
			Text: rgb(0xe8eef7), TextDim: rgb(0xa9b5c9), TextFaint: rgb(0x8492a8), Muted: rgb(0x8e9bb1),
			Accent: rgb(0x5fd9c8), Accent2: rgb(0x8aeee2), AccentAlt: rgb(0x8ea2ff),
			Ok: rgb(0x74d9a4), Warn: rgb(0xf2b482), Err: rgb(0xf58e9e), Info: rgb(0x8cc1f8),
			Grid:     withAlpha(color.NRGBA{R: 0xff, G: 0xff, B: 0xff}, 6),
			Shadow:   withAlpha(color.NRGBA{R: 0x01, G: 0x03, B: 0x08}, 64),
			OnAccent: rgb(0x071119),
		}
		// Soft pastel syntax on ink: lavender keywords, mint strings, sky
		// functions, aqua types, peach numbers, warm constants and lilac
		// fields — distinct hues at similar perceived lightness.
		syn = Syntax{
			Keyword: rgb(0xc3a8fa), Str: rgb(0x9fdcb2), Num: rgb(0xf3b88f), Fn: rgb(0x8ac9f9),
			Ty: rgb(0x7ddcd6), Comment: rgb(0x7d8ba4), Op: rgb(0xaeb9cc), Punct: rgb(0xaeb9cc),
			Var: rgb(0xe8eef7), Prop: rgb(0xe2a9d8), Key: rgb(0xe2a9d8), Link: rgb(0x8ac9f9),
			Builtin: rgb(0xf3c481), BuiltinTy: rgb(0xc3a8fa), Constant: rgb(0xf2ad98),
			Package: rgb(0xe4d39b),
		}
	} else {
		ui = UI{
			Bg: rgb(0xf9fafc), BgDeep: rgb(0xe9edf3), CanvasEnd: rgb(0xeff2f7),
			Surface: rgb(0xffffff), Surface2: rgb(0xf2f5f9), Surface3: rgb(0xe7ecf3), SurfaceHi: rgb(0xffffff),
			Line: rgb(0xd7dfe9), LineSoft: rgb(0xe6ebf2),
			Text: rgb(0x1c2430), TextDim: rgb(0x4b586c), TextFaint: rgb(0x617085), Muted: rgb(0x66758a),
			Accent: rgb(0x076b64), Accent2: rgb(0x075f59), AccentAlt: rgb(0x4659d8),
			Ok: rgb(0x1b7a57), Warn: rgb(0x8f5a12), Err: rgb(0xb03a4c), Info: rgb(0x2f63ad),
			Grid:     withAlpha(color.NRGBA{R: 0x1c, G: 0x24, B: 0x30}, 8),
			Shadow:   withAlpha(color.NRGBA{R: 0x1b, G: 0x2a, B: 0x44}, 30),
			OnAccent: rgb(0xffffff),
		}
		// Ink-on-paper syntax: muted violet keywords, forest strings, slate
		// blue functions, deep teal types, terracotta numbers and plum fields.
		syn = Syntax{
			Keyword: rgb(0x6a4cc7), Str: rgb(0x2e7d4f), Num: rgb(0xb25a24), Fn: rgb(0x2a5cb3),
			Ty: rgb(0x0b7a73), Comment: rgb(0x627083), Op: rgb(0x2b3442), Punct: rgb(0x2b3442),
			Var: rgb(0x1c2430), Prop: rgb(0x8a3f9e), Key: rgb(0x8a3f9e), Link: rgb(0x2a5cb3),
			Builtin: rgb(0xa04b21), BuiltinTy: rgb(0x6a4cc7), Constant: rgb(0x8a3f9e),
			Package: rgb(0x7a5a12),
		}
	}

	// Explicit accent override. Invalid values fall back to the theme default.
	ar, ag, ab, ok := parseAccent(accentHex)
	if !ok {
		if dark {
			ar, ag, ab = 0x5f, 0xd9, 0xc8
		} else {
			ar, ag, ab = 0x0b, 0x7a, 0x72
			ar, ag, ab = readableAccentOnLight(ar, ag, ab)
		}
	} else if !dark {
		ar, ag, ab = readableAccentOnLight(ar, ag, ab)
	}
	ui.Accent = color.NRGBA{R: ar, G: ag, B: ab, A: 0xff}
	if dark {
		ui.Accent2 = mixOpaque(ui.Accent, rgb(0xffffff), 0.18)
	} else {
		ui.Accent2 = mixOpaque(ui.Accent, rgb(0x000000), 0.12)
	}

	// Duotone brand gradient: accent → accent blended toward the iris alt.
	blend := float32(0.58)
	if !dark {
		blend = 0.46
	}
	ui.GradFrom = ui.Accent
	ui.GradTo = mixOpaque(ui.Accent, ui.AccentAlt, blend)
	if dark {
		ui.GradHoverFrom = mixOpaque(ui.GradFrom, rgb(0xffffff), 0.14)
		ui.GradHoverTo = mixOpaque(ui.GradTo, rgb(0xffffff), 0.14)
		ui.OnAccent = rgb(0x071119)
	} else {
		ui.GradHoverFrom = mixOpaque(ui.GradFrom, rgb(0x000000), 0.07)
		ui.GradHoverTo = mixOpaque(ui.GradTo, rgb(0x000000), 0.07)
		ui.OnAccent = rgb(0xffffff)
	}
	if relativeLuminance(ar, ag, ab) < 0.36 {
		ui.OnAccent = rgb(0xffffff)
	}

	// Gio composites in linear space: a 14%-alpha light accent turns into a
	// muddy, over-saturated surface. Use explicit opaque mixes instead so the
	// same tokens read consistently in both themes.
	base := ui.Surface2
	if dark {
		base = ui.Surface
	}
	ui.AccentSoft = mixOpaque(base, ui.Accent, 0.15)
	ui.AccentLine = mixOpaque(base, ui.Accent, 0.38)
	ui.AccentGlow = mixOpaque(base, ui.Accent, 0.26)
	ui.SelectionBg = mixOpaque(ui.Bg, ui.Accent, 0.26)
	ui.CurrentLine = mixOpaque(ui.Bg, ui.Text, 0.022)
	if !dark {
		ui.CurrentLine = mixOpaque(ui.Bg, ui.Accent, 0.03)
	}
	ui.FocusRing = mixOpaque(base, ui.Accent, 0.68)
	ui.Hover = mixOpaque(ui.Surface, ui.Text, 0.055)
	if !dark {
		ui.Hover = mixOpaque(ui.Surface3, ui.Text, 0.03)
	}
	return ui, syn
}

// newMaterialTheme maps the design tokens onto material.Theme (used for
// labels, editors and text fields; most surfaces are painted by hand).
func newMaterialTheme(ui UI) *material.Theme {
	th := material.NewTheme()
	th.Shaper = appTextShaper()
	th.TextSize = unit.Sp(13)
	th.Palette.Bg = ui.Bg
	th.Palette.Fg = ui.Text
	th.Palette.ContrastBg = ui.Accent
	th.Palette.ContrastFg = ui.OnAccent
	th.Face = uiFace
	return th
}

// colorScheme converts the token palette into gvcode's syntax scheme.
func colorScheme(ui UI, syn Syntax) syntax.ColorScheme {
	cs := syntax.ColorScheme{Name: "lumen"}
	cs.Foreground = gvcolor.MakeColor(ui.Text)
	cs.Background = gvcolor.MakeColor(ui.Bg)
	cs.SelectColor = gvcolor.MakeColor(ui.SelectionBg)
	// A faint line highlight low enough not to wash out the gutter number.
	cs.LineColor = gvcolor.MakeColor(ui.CurrentLine)
	cs.LineNumberColor = gvcolor.MakeColor(mixOpaque(ui.Bg, ui.TextFaint, 0.86))
	add := func(scope string, style syntax.TextStyle, c color.NRGBA) {
		cs.AddStyle(syntax.StyleScope(scope), style, gvcolor.MakeColor(c), gvcolor.Color{})
	}
	emphasis := syntax.TextStyle(0)
	commentStyle := syntax.TextStyle(0)
	if ui.Bg.R > 180 {
		// On the porcelain theme the regular-weight mono face reads light at
		// 13px, so structural tokens get a little extra weight and comments
		// turn italic.
		emphasis = syntax.Bold
		commentStyle = syntax.Italic
	}
	add("keyword", emphasis, syn.Keyword)
	add("string", 0, syn.Str)
	add("importPath", 0, syn.Str)
	add("number", 0, syn.Num)
	add("function", emphasis, syn.Fn)
	add("type", 0, syn.Ty)
	add("comment", commentStyle, syn.Comment)
	add("operator", 0, syn.Op)
	add("punctuation", 0, syn.Punct)
	add("variable", 0, syn.Var)
	add("property", 0, syn.Prop)
	add("constant", 0, syn.Constant)
	add("builtin", emphasis, syn.Builtin)
	add("builtinType", 0, syn.BuiltinTy)
	add("constantName", 0, syn.Prop)
	add("package", 0, syn.Package)
	add("key", 0, syn.Key)
	add("link", 0, syn.Link)
	return cs
}

// mixOpaque blends fg into bg by pct and returns an opaque colour. Unlike a
// low-alpha token it renders identically across Gio's linear-space paint.
func mixOpaque(bg, fg color.NRGBA, pct float32) color.NRGBA {
	if pct <= 0 {
		return bg
	}
	if pct > 1 {
		pct = 1
	}
	mix := func(a, b uint8) uint8 {
		return uint8(float32(a)*(1-pct) + float32(b)*pct + 0.5)
	}
	return color.NRGBA{R: mix(bg.R, fg.R), G: mix(bg.G, fg.G), B: mix(bg.B, fg.B), A: 0xff}
}
