package app

import (
	"image/color"
	"testing"
)

func TestAccentPresetsReadableOnLightTheme(t *testing.T) {
	for _, hex := range accentPresets {
		r, g, b, ok := parseAccent(hex)
		if !ok {
			t.Fatalf("parseAccent(%q) failed", hex)
		}
		r, g, b = readableAccentOnLight(r, g, b)
		if got := contrastAgainst(r, g, b, lightBgRef[0], lightBgRef[1], lightBgRef[2]); got < 4.5 {
			t.Errorf("accent %s darkened to %02x%02x%02x has only %.2f:1 on Bg", hex, r, g, b, got)
		}
		// The soft tint is derived from the accent itself, so each preset
		// must stay readable on its own AccentSoft surface too.
		ui, _ := newUI(false, hex)
		if got := contrastAgainst(ui.Accent.R, ui.Accent.G, ui.Accent.B, ui.AccentSoft.R, ui.AccentSoft.G, ui.AccentSoft.B); got < 4.5 {
			t.Errorf("accent %s has only %.2f:1 on AccentSoft", hex, got)
		}
	}
}

// TestThemeTextTokensMeetContrast pins WCAG AA contrast for every text token in
// both themes so a palette tweak cannot silently make code or chrome unreadable.
func TestThemeTextTokensMeetContrast(t *testing.T) {
	dark, darkSyn := newUI(true, defaultAccent)
	light, lightSyn := newUI(false, defaultAccent)
	checks := []struct {
		name        string
		fg, bg      [3]uint8
		minContrast float64
	}{
		{"dark text on editor", rgba(dark.Text), rgba(dark.Bg), 7},
		{"dark dim on surface", rgba(dark.TextDim), rgba(dark.Surface), 4.5},
		{"dark faint on surface", rgba(dark.TextFaint), rgba(dark.Surface), 4.5},
		{"dark button text on gradient start", rgba2(dark.OnAccent), rgba(dark.GradFrom), 4.5},
		{"dark button text on gradient end", rgba2(dark.OnAccent), rgba(dark.GradTo), 4.5},
		{"dark button text on hover start", rgba2(dark.OnAccent), rgba(dark.GradHoverFrom), 4.5},
		{"dark button text on hover end", rgba2(dark.OnAccent), rgba(dark.GradHoverTo), 4.5},
		{"dark comment", rgba(darkSyn.Comment), rgba(dark.Bg), 4.5},
		{"dark line number", rgba(dark.TextFaint), rgba(dark.Bg), 4.5},
		{"dark link", rgba(darkSyn.Link), rgba(dark.Bg), 4.5},
		{"dark keyword", rgba(darkSyn.Keyword), rgba(dark.Bg), 4.5},
		{"dark string", rgba(darkSyn.Str), rgba(dark.Bg), 4.5},
		{"dark number", rgba(darkSyn.Num), rgba(dark.Bg), 4.5},
		{"dark function", rgba(darkSyn.Fn), rgba(dark.Bg), 4.5},
		{"dark type", rgba(darkSyn.Ty), rgba(dark.Bg), 4.5},
		{"dark property", rgba(darkSyn.Prop), rgba(dark.Bg), 4.5},
		{"dark key", rgba(darkSyn.Key), rgba(dark.Bg), 4.5},
		{"dark package", rgba(darkSyn.Package), rgba(dark.Bg), 4.5},
		{"dark builtin", rgba(darkSyn.Builtin), rgba(dark.Bg), 4.5},
		{"dark constant", rgba(darkSyn.Constant), rgba(dark.Bg), 4.5},
		{"dark accent on surface", rgba(dark.Accent), rgba(dark.Surface), 4.5},
		{"dark ok", rgba2(dark.Ok), rgba(dark.Surface), 4.5},
		{"dark warn", rgba2(dark.Warn), rgba(dark.Surface), 4.5},
		{"dark err", rgba2(dark.Err), rgba(dark.Surface), 4.5},
		{"dark info", rgba2(dark.Info), rgba(dark.Surface), 4.5},
		{"light text on editor", rgba(light.Text), rgba(light.Bg), 7},
		{"light dim on surface", rgba(light.TextDim), rgba(light.Surface), 4.5},
		{"light faint on surface", rgba(light.TextFaint), rgba(light.Surface), 4.5},
		{"light button text on gradient start", rgba2(light.OnAccent), rgba(light.GradFrom), 4.5},
		{"light button text on gradient end", rgba2(light.OnAccent), rgba(light.GradTo), 4.5},
		{"light button text on hover start", rgba2(light.OnAccent), rgba(light.GradHoverFrom), 4.5},
		{"light button text on hover end", rgba2(light.OnAccent), rgba(light.GradHoverTo), 4.5},
		{"light comment", rgba(lightSyn.Comment), rgba(light.Bg), 4.5},
		{"light line number", rgba(light.TextFaint), rgba(light.Bg), 4.5},
		{"light accent", rgba(light.Accent), rgba(light.Bg), 4.5},
		{"light accent on soft tint (default)", rgba(light.Accent), rgba(light.AccentSoft), 4.5},
		{"light accent2 on soft tint", rgba(light.Accent2), rgba(light.AccentSoft), 4.5},
		{"light ok", rgba2(light.Ok), rgba(light.Bg), 4.5},
		{"light warn", rgba2(light.Warn), rgba(light.Bg), 4.5},
		{"light err", rgba2(light.Err), rgba(light.Bg), 4.5},
		{"light info", rgba2(light.Info), rgba(light.Bg), 4.5},
		{"light link", rgba(lightSyn.Link), rgba(light.Bg), 4.5},
		{"light keyword", rgba(lightSyn.Keyword), rgba(light.Bg), 4.5},
		{"light string", rgba(lightSyn.Str), rgba(light.Bg), 4.5},
		{"light number", rgba(lightSyn.Num), rgba(light.Bg), 4.5},
		{"light function", rgba(lightSyn.Fn), rgba(light.Bg), 4.5},
		{"light type", rgba(lightSyn.Ty), rgba(light.Bg), 4.5},
		{"light property", rgba(lightSyn.Prop), rgba(light.Bg), 4.5},
		{"light key", rgba(lightSyn.Key), rgba(light.Bg), 4.5},
		{"light package", rgba(lightSyn.Package), rgba(light.Bg), 4.5},
		{"light builtin", rgba(lightSyn.Builtin), rgba(light.Bg), 4.5},
		{"light constant", rgba(lightSyn.Constant), rgba(light.Bg), 4.5},
	}
	for _, c := range checks {
		got := contrastAgainst(c.fg[0], c.fg[1], c.fg[2], c.bg[0], c.bg[1], c.bg[2])
		if got < c.minContrast {
			t.Errorf("%s contrast = %.2f:1, want >= %.1f", c.name, got, c.minContrast)
		}
	}
}

func rgba(c color.NRGBA) [3]uint8 {
	return [3]uint8{c.R, c.G, c.B}
}

// rgba2 is rgba for tokens that may be specified via rgb() or color.NRGBA.
func rgba2(c color.NRGBA) [3]uint8 { return rgba(c) }
