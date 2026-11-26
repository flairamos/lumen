package main

import (
	"image/color"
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
			Text: rgb(0xe2e6ee), TextDim: rgb(0x99a2b4), TextFaint: rgb(0x6a7386), Muted: rgb(0x8b93a7),
			Accent: rgb(0xf0b03c), Accent2: rgb(0xf7ca77),
			Ok: rgb(0x6ecb8e), Warn: rgb(0xe08b4c), Err: rgb(0xef6b73), Info: rgb(0x6fa8dc),
			Grid: withAlpha(color.NRGBA{R: 0xff, G: 0xff, B: 0xff}, 6),
		}
		syn = Syntax{
			Keyword: rgb(0x8fb4e8), Str: rgb(0xa9c98a), Num: rgb(0xe0a878), Fn: rgb(0x6fc4bf),
			Ty: rgb(0xd9b3e3), Comment: rgb(0x5d6678), Op: rgb(0xa3adc0), Punct: rgb(0x7e8799),
			Var: rgb(0xe4e7ef), Prop: rgb(0xb6c3db), Key: rgb(0xf0b03c), Link: rgb(0x6fa8dc),
		}
	} else {
		ui = UI{
			Bg: rgb(0xeceef3), BgDeep: rgb(0xe2e5ec),
			Surface: rgb(0xf7f8fb), Surface2: rgb(0xffffff), Surface3: rgb(0xeef0f6),
			Line: rgb(0xd8dde7), LineSoft: rgb(0xe4e8f0),
			Text: rgb(0x161a22), TextDim: rgb(0x5a6376), TextFaint: rgb(0x8c95a8), Muted: rgb(0x6b7487),
			Accent: rgb(0xb57a17), Accent2: rgb(0x8a5c0d),
			Ok: rgb(0x2f8a52), Warn: rgb(0xb3652a), Err: rgb(0xc8434c), Info: rgb(0x2f6ea8),
			Grid: withAlpha(color.NRGBA{R: 0x14, G: 0x1e, B: 0x37}, 8),
		}
		syn = Syntax{
			Keyword: rgb(0x1e4fae), Str: rgb(0x2f6f2f), Num: rgb(0x9a4a05), Fn: rgb(0x0b6663),
			Ty: rgb(0x6b2d96), Comment: rgb(0x687384), Op: rgb(0x3c4656), Punct: rgb(0x5a6476),
			Var: rgb(0x11151d), Prop: rgb(0x3f5277), Key: rgb(0xa05a10), Link: rgb(0x1e4fae),
		}
	}
	if r, g, b, ok := parseAccent(accentHex); ok {
		if !dark {
			if accentHex == "" || strings.EqualFold(strings.TrimPrefix(accentHex, "#"), "f0b03c") {
				// The prototype uses a darker amber for the light theme.
				r, g, b = 0xb5, 0x7a, 0x17
			}
		}
		ui.Accent = color.NRGBA{R: r, G: g, B: b, A: 0xff}
		ui.Accent2 = color.NRGBA{R: r, G: g, B: b, A: 0xff}
	}
	ui.AccentSoft = withAlpha(ui.Accent, 36)
	ui.AccentLine = withAlpha(ui.Accent, 87)
	ui.AccentGlow = withAlpha(ui.Accent, 58)
	ui.SelectionBg = withAlpha(ui.Accent, 66)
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
	// No full-line highlight: it painted over the current line number in the
	// gutter. The run/breakpoint gutter draws a slim current-line bar instead.
	// Nearly transparent rather than unset: gvcode falls back to a strong
	// foreground tint when LineColor is unset, which hid the current line number.
	cs.LineColor = gvcolor.MakeColor(color.NRGBA{R: 1, G: 1, B: 1, A: 1})
	cs.LineNumberColor = gvcolor.MakeColor(ui.TextFaint)
	add := func(scope string, style syntax.TextStyle, c color.NRGBA) {
		cs.AddStyle(syntax.StyleScope(scope), style, gvcolor.MakeColor(c), gvcolor.Color{})
	}
	emphasis := syntax.TextStyle(0)
	if ui.Bg.R > 180 {
		// On the paper-white theme the regular-weight mono face reads faint at
		// 13px, so give structural tokens a little extra weight.
		emphasis = syntax.Bold
	}
	add("keyword", emphasis, syn.Keyword)
	add("string", 0, syn.Str)
	add("number", 0, syn.Num)
	add("function", emphasis, syn.Fn)
	add("type", 0, syn.Ty)
	add("comment", 0, syn.Comment)
	add("operator", 0, syn.Op)
	add("punctuation", 0, syn.Punct)
	add("variable", 0, syn.Var)
	add("property", 0, syn.Prop)
	add("constant", 0, syn.Num)
	add("builtin", emphasis, syn.Fn)
	add("key", 0, syn.Key)
	add("link", 0, syn.Link)
	return cs
}
