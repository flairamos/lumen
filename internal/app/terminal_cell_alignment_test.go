package app

import (
	"image"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// TestVTRowCellAlignmentMixedScripts lays out a grid that mixes ASCII and CJK
// and asserts the render path completes. The per-cell renderer must draw a
// double-width glyph across two cell columns instead of clipping it to one
// (which used to garble CJK output); this test pins that the mixed-script row
// still lays out without panicking.
func TestVTRowCellAlignmentMixedScripts(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()

	// "abc中def" then move the cursor home so it sits on a real cell.
	p.feedOutput([]byte("abc\xe4\xb8\xaddef"))
	p.feedOutput([]byte("\x1b[1;1H"))

	gtx := headlessContext(800, 500)
	if d := p.Layout(gtx, a); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("layout size = %v, want a non-empty grid", d.Size)
	}

	p.mu.Lock()
	view := p.view
	version := view.version.Load()
	p.mu.Unlock()
	if version == 0 {
		t.Fatal("feed output never reached the view")
	}
}

// TestTerminalCellNeverTruncates pins the per-cell render contract: a glyph
// laid out inside one measured cell must never be replaced by Gio's "…"
// truncator.
//
// The cell advance used to be rounded down (32×M measured 250px → 7px/cell
// while a glyph advances 8px), so every cell was a pixel narrower than its
// glyph. Gio's label then treated each glyph as overflowing and substituted
// the truncator — an empty Truncator does NOT disable it, the shaper falls back
// to "…" — which rendered whole terminal rows as rows of dots.
func TestTerminalCellNeverTruncates(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	gtx := headlessContext(900, 500)

	cellW := p.cellWidth(gtx, a)
	lineH := p.lineHeightPx(gtx)
	shaper := a.th.Shaper

	measure := func(s string, maxW, maxLines int) (layout.Dimensions, widget.TextInfo) {
		gtx2 := gtx
		gtx2.Constraints = layout.Constraints{Max: image.Pt(maxW, lineH)}
		macro := op.Record(gtx2.Ops)
		paint.ColorOp{Color: a.ui.Text}.Add(gtx2.Ops)
		mat := macro.Stop()
		lbl := widget.Label{MaxLines: maxLines, Truncator: "", LineHeight: p.lineHeightSp()}
		return lbl.LayoutDetailed(gtx2, shaper, terminalMonoFont(), p.fontSize, s, mat)
	}

	// A narrow glyph must fit inside one cell.
	for _, s := range []string{"M", "a", "i", "W", "0", "#", "█", "─", "│"} {
		nat, _ := measure(s, 1<<20, 0)
		if nat.Size.X > cellW {
			t.Errorf("glyph %q advance %d exceeds cell width %d", s, nat.Size.X, cellW)
		}
	}

	// A double-width rune must fit inside two cells.
	for _, s := range []string{"中", "版", "权", "，", "Ａ"} {
		nat, _ := measure(s, 1<<20, 0)
		if nat.Size.X > cellW*2 {
			t.Errorf("wide glyph %q advance %d exceeds two cells (%d)", s, nat.Size.X, cellW*2)
		}
	}

	// The production path shapes with MaxLines 0, so nothing may be truncated
	// even when the box is exactly one cell wide.
	for _, s := range []string{"M", "a", "中", "版"} {
		_, info := measure(s, cellW, 0)
		if info.Truncated != 0 {
			t.Errorf("glyph %q in a %dpx cell was truncated (%d runes)", s, cellW, info.Truncated)
		}
	}

	// The measured advance must be rounded up, never down.
	nat32, _ := measure(strings.Repeat("M", 32), 1<<20, 0)
	if want := (nat32.Size.X + 31) / 32; cellW != want {
		t.Errorf("cellW = %d, want ceil(%d/32) = %d", cellW, nat32.Size.X, want)
	}
}
