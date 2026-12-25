package app

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// contextMenuEntry is one row in a lightweight right-click menu.
type contextMenuEntry struct {
	id, label string
	run       func()
}

// contextMenuView draws a card at local (x,y), clamped into the current
// panel. The caller owns the boolean state and the snapshot captured in run
// closures; ids are fixed strings, never per-row generated.
func (a *App) contextMenuView(gtx C, entries []contextMenuEntry, x, y int) D {
	if len(entries) == 0 {
		return D{}
	}
	w := gtx.Dp(unit.Dp(212))
	rowH := gtx.Dp(unit.Dp(31))
	h := len(entries)*rowH + gtx.Dp(unit.Dp(8))
	maxX, maxY := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	// The card is drawn on panels with rounded corners: keep it clear of the
	// edge instead of clamping it flush against it.
	margin := gtx.Dp(unit.Dp(4))
	if x+w > maxX-margin {
		x = maxX - w - margin
	}
	if y+h > maxY-margin {
		y = maxY - h - margin
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(4)))} }),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					contextMenuChildren(a, entries, rowH)...,
				)
			}),
		)
	}
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		rect := image.Rect(0, 0, w, h)
		radius := float32(gtx.Dp(unit.Dp(12)))
		a.island(gtx, rect, radius, a.ui.SurfaceHi, a.ui.Line, true)
		stack := clip.UniformRRect(rect, int(radius)).Push(gtx.Ops)
		defer stack.Pop()
		dims := content(gtx)
		// Registered after the rows so it sits above them: a row's clickable is
		// a blocking area and would otherwise keep a press on the row from ever
		// reaching this tag. Pass-through keeps the row itself clickable, so the
		// dismiss layer can tell "the press landed on the menu" (leave it open —
		// the row still needs the matching release) from "the press landed
		// outside" (close it).
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.menuCardTag)
		pass.Pop()
		return dims
	})
}

func contextMenuChildren(a *App, entries []contextMenuEntry, rowH int) []layout.FlexChild {
	out := make([]layout.FlexChild, 0, len(entries))
	for _, entry := range entries {
		entry := entry
		out = append(out, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
			clk := a.overlayAction(entry.id)
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					entry.run()
					return D{Size: image.Pt(gtx.Constraints.Max.X, rowH)}
				}
				col := a.ui.TextDim
				if clk.Hovered() {
					fillRRect(gtx, image.Rect(4, 1, gtx.Constraints.Max.X-4, rowH-1), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(8))))
					col = a.ui.Text
				}
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.Y = rowH
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.txt(entry.label, textSmall, col, 500).Layout(gtx)
						}),
					)
				})
			})
		}))
	}
	return out
}
