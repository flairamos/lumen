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

// UI carries the design tokens from docs/index.html. Material widgets get a
// matching palette in newMaterialTheme.
type UI struct {
	Bg, BgDeep, Surface, Surface2, Surface3 color.NRGBA
	Line, LineSoft                          color.NRGBA
	Text, TextDim, TextFaint, Muted         color.NRGBA
	Accent, Accent2                         color.NRGBA
	AccentSoft, AccentLine, AccentGlow      color.NRGBA
	SelectionBg, Grid                       color.NRGBA
	Ok, Warn, Err, Info                     color.NRGBA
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

// readableAccentOnLight darkens any accent (preset or user supplied) until it
// reaches 4.5:1 against the light theme background. The old code only handled
// the default amber, so every other preset was unreadable in the light theme.
func readableAccentOnLight(r, g, b uint8) (uint8, uint8, uint8) {
	for i := 0; i < 48 && contrastAgainst(r, g, b, 0xf7, 0xf9, 0xfc) < 4.5; i++ {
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
func newUI(dark bool, accentHex string) (UI, Syntax) {
	var ui UI
	var syn Syntax
	if dark {
		ui = UI{
			Bg: rgb(0x0e1116), BgDeep: rgb(0x0a0d11),
			Surface: rgb(0x141820), Surface2: rgb(0x1a1f29), Surface3: rgb(0x212734),
			Line: rgb(0x242b38), LineSoft: rgb(0x1c222c),
			Text: rgb(0xe2e6ee), TextDim: rgb(0x99a2b4), TextFaint: rgb(0x8a93a5), Muted: rgb(0x939cb0),
			Accent: rgb(0xf0b03c), Accent2: rgb(0xf7ca77),
			Ok: rgb(0x6ecb8e), Warn: rgb(0xe08b4c), Err: rgb(0xef6b73), Info: rgb(0x6fa8dc),
			Grid: withAlpha(color.NRGBA{R: 0xff, G: 0xff, B: 0xff}, 6),
		}
		// GoLand's "Dark" scheme (Go plugin): orange keywords, green strings,
		// cyan numbers, blue function declarations, teal type references and
		// purple fields. Predeclared identifiers (int, len, nil) stay orange.
		syn = Syntax{
			Keyword: rgb(0xcf8e6d), Str: rgb(0x6aab73), Num: rgb(0x2aacb8), Fn: rgb(0x56a8f5),
			Ty: rgb(0x6fafbd), Comment: rgb(0x7a7e85), Op: rgb(0xbcbec4), Punct: rgb(0xbcbec4),
			Var: rgb(0xbcbec4), Prop: rgb(0xc77dbb), Key: rgb(0xc77dbb), Link: rgb(0x56a8f5),
			Builtin: rgb(0xcc7832), BuiltinTy: rgb(0xcc7832), Constant: rgb(0xcc7832),
			Package: rgb(0xafbf7e),
		}
	} else {
		ui = UI{
			Bg: rgb(0xf7f9fc), BgDeep: rgb(0xeceff5),
			Surface: rgb(0xffffff), Surface2: rgb(0xffffff), Surface3: rgb(0xeef1f7),
			Line: rgb(0xd8dde7), LineSoft: rgb(0xe4e8f0),
			Text: rgb(0x161a22), TextDim: rgb(0x5a6376), TextFaint: rgb(0x5f6879), Muted: rgb(0x6b7487),
			Accent: rgb(0x8a5c0d), Accent2: rgb(0x6d4809),
			Ok: rgb(0x1e6f4f), Warn: rgb(0x9a5a06), Err: rgb(0xb3261e), Info: rgb(0x2a5f8f),
			Grid: withAlpha(color.NRGBA{R: 0x14, G: 0x1e, B: 0x37}, 8),
		}
		// GoLand's "IntelliJ Light" scheme: blue keywords, green strings, blue
		// numbers, teal functions, purple fields and purple constants. The
		// comment grey is darkened from GoLand's #8c8c8c to keep 4.5:1 on the
		// paper-white background.
		syn = Syntax{
			Keyword: rgb(0x0033b3), Str: rgb(0x067d17), Num: rgb(0x1750eb), Fn: rgb(0x00627a),
			Ty: rgb(0x336ecc), Comment: rgb(0x6e6e6e), Op: rgb(0x080808), Punct: rgb(0x080808),
			Var: rgb(0x080808), Prop: rgb(0x871094), Key: rgb(0x871094), Link: rgb(0x006dcc),
			Builtin: rgb(0x0033b3), BuiltinTy: rgb(0x0033b3), Constant: rgb(0x0033b3),
			Package: rgb(0x805900),
		}
	}
	if r, g, b, ok := parseAccent(accentHex); ok {
		if !dark {
			r, g, b = readableAccentOnLight(r, g, b)
		}
		ui.Accent = color.NRGBA{R: r, G: g, B: b, A: 0xff}
		ui.Accent2 = color.NRGBA{R: r, G: g, B: b, A: 0xff}
	}
	// Gio composites in linear space: a 14%-alpha light accent turns into a
	// muddy, over-saturated surface. Use explicit opaque mixes instead so the
	// same tokens read consistently in both themes.
	base := ui.Surface2
	if dark {
		base = ui.Surface
	}
	ui.AccentSoft = mixOpaque(base, ui.Accent, 0.14)
	ui.AccentLine = mixOpaque(base, ui.Accent, 0.34)
	ui.AccentGlow = mixOpaque(base, ui.Accent, 0.22)
	ui.SelectionBg = mixOpaque(ui.Bg, ui.Accent, 0.30)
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
	th.Palette.ContrastFg = ui.Bg
	th.Face = uiFace
	return th
}

// colorScheme converts the token palette into gvcode's syntax scheme.
func colorScheme(ui UI, syn Syntax) syntax.ColorScheme {
	cs := syntax.ColorScheme{Name: "lumen"}
	cs.Foreground = gvcolor.MakeColor(ui.Text)
	cs.Background = gvcolor.MakeColor(ui.Bg)
	cs.SelectColor = gvcolor.MakeColor(ui.SelectionBg)
	// A faint full-line highlight. It must stay low-alpha: gvcode paints this
	// color over the gutter too, and the old unset fallback (30% foreground)
	// washed out the current line number. Leaving it unset is not an option
	// because that fallback is exactly what hid the number.
	lineTint := rgb(0x181c23)
	if ui.Bg.R > 180 {
		lineTint = rgb(0xeef1f6)
	}
	cs.LineColor = gvcolor.MakeColor(lineTint)
	cs.LineNumberColor = gvcolor.MakeColor(ui.TextFaint)
	add := func(scope string, style syntax.TextStyle, c color.NRGBA) {
		cs.AddStyle(syntax.StyleScope(scope), style, gvcolor.MakeColor(c), gvcolor.Color{})
	}
	emphasis := syntax.TextStyle(0)
	commentStyle := syntax.TextStyle(0)
	if ui.Bg.R > 180 {
		// On the paper-white theme the regular-weight mono face reads faint at
		// 13px, so give structural tokens a little extra weight. GoLand's
		// light scheme also italicises comments.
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
