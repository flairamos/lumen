package app

import (
	"image"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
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
		h = gtx.Dp(headerHeight)
	}
	return a.windowButton(gtx, &a.clkWinMin, icoMinus, h, false, func() {
		if a.hwnd != 0 {
			minimizeWindow(a.hwnd)
		}
	})
}

func (a *App) windowMaxButton(gtx C) D {
	h := gtx.Constraints.Max.Y
	if h <= 0 {
		h = gtx.Dp(headerHeight)
	}
	id := icoSquare
	if a.maximized {
		id = icoRestore
	}
	return a.windowButton(gtx, &a.clkWinMax, id, h, false, a.toggleMaximize)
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
		h = gtx.Dp(headerHeight)
	}
	return a.windowButton(gtx, &a.clkWinClose, icoX, h, true, a.requestAppClose)
}

func (a *App) windowButton(gtx C, clk *widget.Clickable, id iconID, h int, danger bool, fn func()) D {
	w := gtx.Dp(unit.Dp(42))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		fg := a.ui.TextDim
		radius := float32(gtx.Dp(unit.Dp(9)))
		if clk.Hovered() {
			tile := image.Rect(4, 4, w-4, h-4)
			if danger {
				fillRRect(gtx, tile, mixOpaque(a.ui.BgDeep, a.ui.Err, 0.24), radius)
				fg = a.ui.Err
			} else {
				fillRRect(gtx, tile, a.ui.Surface2, radius)
				fg = a.ui.Text
			}
		}
		d := gtx.Dp(unit.Dp(15))
		off := op.Offset(image.Pt((w-d)/2, (h-d)/2)).Push(gtx.Ops)
		a.drawIcon(gtx, id, image.Pt(d, d), fg)
		off.Pop()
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
