package app

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// TestTextAndIconShareOpticalCenter pins the fix for the "icons float above
// the label" bug. Gio's label layout reports the union of the glyphs'
// logical ascent/descent boxes; for Outfit and the CJK fallback the optical
// ink centre (baseline − 0.35em, covering both Latin capitals and CJK
// ideographs) sits within ~1px of the box centre at UI sizes. No glyph shift
// is applied, so icons centred on the same box land on the same horizontal
// axis. The old 0.28em downward shift moved text ~3px below the icons.
func TestTextAndIconShareOpticalCenter(t *testing.T) {
	sh := appTextShaper()
	gtx := headlessContext(300, 60)
	gtx.Constraints.Min = image.Point{}
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}}.Add(gtx.Ops)
	col := rec.Stop()
	cases := []struct {
		name string
		f    font.Font
		sp   unit.Sp
		s    string
	}{
		{"latin-400-12", uiFont(400), 12, "Explorer"},
		{"latin-600-11", uiFont(600), 11, "Run"},
		{"latin-500-13", uiFont(500), 13, "hello-go"},
		{"cjk-600-12.5", uiFont(600), 12.5, "资源管理器"},
		{"cjk-400-11", uiFont(400), 11, "打开文件夹"},
		{"mono-10", monoFont(), 10, "Ctrl+Shift+F"},
		{"mono-12", monoFont(), 12, "package main"},
	}
	for _, tc := range cases {
		wl := widget.Label{MaxLines: 1}
		dims, _ := wl.LayoutDetailed(gtx, sh, tc.f, tc.sp, tc.s, col)
		if dims.Size.Y <= 0 {
			t.Fatalf("%s: empty label height", tc.name)
		}
		baselineFromTop := dims.Size.Y - dims.Baseline
		boxCenter := float64(dims.Size.Y) / 2
		inkCenter := float64(baselineFromTop) - 0.35*float64(gtx.Sp(tc.sp))
		if diff := inkCenter - boxCenter; diff < -1.2 || diff > 1.2 {
			t.Errorf("%s: ink centre %.2f vs box centre %.2f (baseline %d, height %d) — icons would sit %.1fpx off",
				tc.name, inkCenter, boxCenter, baselineFromTop, dims.Size.Y, boxCenter-inkCenter)
		}
	}
}

// TestIconGridIsCentred checks that every glyph's 16×16 design grid maps to the
// exact centre of its layout box, including non-square boxes.
func TestIconGridIsCentred(t *testing.T) {
	gtx := headlessContext(64, 64)
	for _, sz := range []image.Point{{16, 16}, {20, 20}, {18, 14}, {12, 12}, {24, 24}} {
		ic := newIconCanvas(gtx, sz)
		c := ic.pt(8, 8)
		wantX, wantY := float32(sz.X)/2, float32(sz.Y)/2
		if math.Abs(float64(c.X-wantX)) > 0.01 || math.Abs(float64(c.Y-wantY)) > 0.01 {
			t.Errorf("grid centre for %v = (%.2f, %.2f), want (%.2f, %.2f)", sz, c.X, c.Y, wantX, wantY)
		}
	}
}

// TestIconSetRendersWithoutPanic smoke-tests every icon at several sizes so a
// bad path cannot crash a frame.
func TestIconSetRendersWithoutPanic(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	ids := []iconID{
		icoExplorer, icoFiles, icoSearch, icoGit, icoDebug, icoSliders, icoPanelBottom, icoPanelLeft,
		icoX, icoMinus, icoSquare, icoRestore, icoChevronDown, icoChevronRight, icoChevronLeft,
		icoPlay, icoCheck, icoCheckCircle, icoPlus, icoNewFile, icoNewFolder, icoFolder, icoFolderOpen,
		icoFolderGit, icoRefresh, icoAlert, icoInfo, icoSave, icoSun, icoMoon, icoCode, icoTerminal,
		icoDot, icoTrash, icoSparkle, icoBug, icoShieldCheck, icoKeyboard, icoArrowRight, icoSplitH,
		icoSplitV, icoClosePane, icoFile,
	}
	for _, id := range ids {
		for _, side := range []int{10, 16, 20, 24} {
			gtx := headlessContext(48, 48)
			a.drawIcon(gtx, id, image.Pt(side, side), a.ui.Text)
		}
	}
	for _, path := range []string{"main.go", "app.json", "conf.yaml", "README.md", "logo.png", "go.sum", "notes.txt"} {
		for _, active := range []bool{true, false} {
			gtx := headlessContext(48, 48)
			a.drawFileBadge(gtx, path, image.Pt(16, 16), fileIconTint(a.ui, path, active), active)
		}
	}
}

// TestThemeDefaultsAndGradient checks the new Aurora defaults and that the
// brand gradient endpoints are distinguishable while staying text-safe.
func TestThemeDefaultsAndGradient(t *testing.T) {
	for _, dark := range []bool{true, false} {
		ui, _ := newUI(dark, defaultAccent)
		if ui.GradFrom == ui.GradTo {
			t.Errorf("dark=%v: gradient endpoints are identical", dark)
		}
		if contrastAgainst(ui.OnAccent.R, ui.OnAccent.G, ui.OnAccent.B, ui.GradFrom.R, ui.GradFrom.G, ui.GradFrom.B) < 4.5 {
			t.Errorf("dark=%v: OnAccent fails AA on GradFrom", dark)
		}
		if contrastAgainst(ui.OnAccent.R, ui.OnAccent.G, ui.OnAccent.B, ui.GradTo.R, ui.GradTo.G, ui.GradTo.B) < 4.5 {
			t.Errorf("dark=%v: OnAccent fails AA on GradTo", dark)
		}
	}
	// The legacy amber default is migrated to the new jade default.
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark","accent":"#f0b03c"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Accent != defaultAccent {
		t.Fatalf("legacy accent migrated to %q, want %q", s.Accent, defaultAccent)
	}
}
