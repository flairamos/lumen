package main

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"time"
)

// dragArea registers a system move gesture (HTCAPTION) on blank title-bar
// space, so the frameless window can be dragged there without interfering with
// the interactive widgets painted later.
func (a *App) dragArea(gtx C) D {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	area.Pop()
	return D{Size: sz}
}

// window buttons replace the native Windows title-bar controls. They are
// direct children of the header Flex so their input areas line up with the
// painted glyphs.

func (a *App) windowMinButton(gtx C) D {
	h := gtx.Constraints.Max.Y
	if h <= 0 {
		h = gtx.Dp(unit.Dp(52))
	}
	return a.windowButton(gtx, &a.clkWinMin, winGlyphMinimize, h, false, func() {
		if a.hwnd != 0 {
			minimizeWindow(a.hwnd)
		}
	})
}

func (a *App) windowMaxButton(gtx C) D {
	h := gtx.Constraints.Max.Y
	if h <= 0 {
		h = gtx.Dp(unit.Dp(52))
	}
	kind := winGlyphMaximize
	if a.maximized {
		kind = winGlyphRestore
	}
	return a.windowButton(gtx, &a.clkWinMax, kind, h, false, a.toggleMaximize)
}

// toggleMaximize resizes the frameless window to the monitor work area and
// back. Gio implements custom decorations but its Windows backend does not
// route SW_MAXIMIZE through this event loop, so the geometry is applied
// directly with SetWindowPos.
func (a *App) toggleMaximize() {
	if a.hwnd == 0 {
		return
	}
	if a.maximized {
		x, y, w, h := a.restoreX, a.restoreY, a.restoreW, a.restoreH
		a.maximized = false
		go resizeLater(a.hwnd, x, y, w, h)
		return
	}
	outer, _, ok := windowRects(a.hwnd)
	if !ok {
		return
	}
	a.restoreX, a.restoreY = int(outer.Left), int(outer.Top)
	a.restoreW, a.restoreH = int(outer.Right-outer.Left), int(outer.Bottom-outer.Top)
	d := currentDisplay()
	if !d.Valid {
		return
	}
	a.maximized = true
	go resizeLater(a.hwnd, d.WorkX, d.WorkY, d.WorkW, d.WorkH)
}

func (a *App) windowCloseButton(gtx C) D {
	h := gtx.Constraints.Max.Y
	if h <= 0 {
		h = gtx.Dp(unit.Dp(52))
	}
	return a.windowButton(gtx, &a.clkWinClose, winGlyphClose, h, true, func() {
		if a.win != nil {
			a.win.Perform(system.ActionClose)
		}
	})
}

type winGlyph int

const (
	winGlyphMinimize winGlyph = iota
	winGlyphMaximize
	winGlyphRestore
	winGlyphClose
)

func (a *App) windowButton(gtx C, clk *widget.Clickable, kind winGlyph, h int, danger bool, fn func()) D {
	w := gtx.Dp(unit.Dp(46))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		var bg color.NRGBA
		fg := a.ui.TextDim
		if clk.Hovered() {
			if danger {
				bg = rgb(0xc42b1c)
				fg = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			} else {
				bg = a.ui.Surface3
				fg = a.ui.Text
			}
		}
		fillMax(gtx, bg)
		cx := float32(w) / 2
		cy := float32(h) / 2
		const arm = 5
		switch kind {
		case winGlyphMinimize:
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-5, cy))
			p.LineTo(f32.Pt(cx+5, cy))
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: p.End(), Width: 1.3}.Op())
		case winGlyphMaximize:
			drawSquareGlyph(gtx, cx, cy, 10, fg)
		case winGlyphRestore:
			drawSquareGlyph(gtx, cx-1, cy-1, 9, fg)
			drawSquareGlyph(gtx, cx+1.5, cy+1.5, 8, fg)
		case winGlyphClose:
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-arm, cy-arm))
			p.LineTo(f32.Pt(cx+arm, cy+arm))
			p.MoveTo(f32.Pt(cx+arm, cy-arm))
			p.LineTo(f32.Pt(cx-arm, cy+arm))
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: p.End(), Width: 1.35}.Op())
		}
		return D{Size: image.Pt(w, h)}
	})
}

// resizeLater applies a window geometry outside the current input/frame
// callback; resizing synchronously there is reverted by the platform frame
// bookkeeping.
func resizeLater(hwnd uintptr, x, y, w, h int) {
	time.Sleep(20 * time.Millisecond)
	resizeWindow(hwnd, x, y, w, h)
}

func drawSquareGlyph(gtx C, cx, cy, size float32, col color.NRGBA) {
	half := size / 2
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(cx-half, cy-half))
	p.LineTo(f32.Pt(cx+half, cy-half))
	p.LineTo(f32.Pt(cx+half, cy+half))
	p.LineTo(f32.Pt(cx-half, cy+half))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.15}.Op())
}
