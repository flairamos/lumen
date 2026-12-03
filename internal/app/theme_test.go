package app

import (
	"image/color"
	"testing"
)

func TestAccentPresetsReadableOnLightTheme(t *testing.T) {
	for _, hex := range []string{"#f0b03c", "#4fd1c5", "#f2758a", "#7aa2f7", "#8fbf6b"} {
		r, g, b, ok := parseAccent(hex)
		if !ok {
			t.Fatalf("parseAccent(%q) failed", hex)
		}
		r, g, b = readableAccentOnLight(r, g, b)
		if got := contrastAgainst(r, g, b, 0xf7, 0xf9, 0xfc); got < 4.5 {
			t.Errorf("accent %s darkened to %02x%02x%02x has only %.2f:1", hex, r, g, b, got)
		}
	}
}

func TestThemeTextTokensMeetContrast(t *testing.T) {
	dark, darkSyn := newUI(true, "#f0b03c")
	light, lightSyn := newUI(false, "#f0b03c")
	checks := []struct {
		name        string
		fg          [3]uint8
		bg          [3]uint8
		minContrast float64
	}{
		{"dark comment", rgba(darkSyn.Comment), rgba(dark.Bg), 4.5},
		{"dark line number", rgba(dark.TextFaint), rgba(dark.Bg), 4.5},
		{"dark link", rgba(darkSyn.Link), rgba(dark.Bg), 4.5},
		{"light comment", rgba(lightSyn.Comment), rgba(light.Bg), 4.5},
		{"light line number", rgba(light.TextFaint), rgba(light.Bg), 4.5},
		{"light accent", rgba(light.Accent), rgba(light.Bg), 4.5},
		{"light ok", rgba(light.Ok), rgba(light.Bg), 4.5},
		{"light warn", rgba(light.Warn), rgba(light.Bg), 4.5},
		{"light err", rgba(light.Err), rgba(light.Bg), 4.5},
		{"light info", rgba(light.Info), rgba(light.Bg), 4.5},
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
