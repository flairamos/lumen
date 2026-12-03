package app

import (
	"image"

	"gioui.org/io/pointer"
	"gioui.org/layout"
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
	w := gtx.Dp(unit.Dp(196))
	rowH := gtx.Dp(unit.Dp(27))
	h := len(entries)*rowH + gtx.Dp(unit.Dp(8))
	maxX, maxY := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x+w > maxX {
		x = maxX - w
	}
	if y+h > maxY {
		y = maxY - h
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
		return a.card(gtx, content, layout.UniformInset(0), unit.Dp(9), a.ui.Surface, a.ui.LineSoft)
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
				if clk.Hovered() {
					fillMax(gtx, a.ui.Surface3)
				}
				return layout.Inset{Left: unit.Dp(11), Right: unit.Dp(9)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.txt(entry.label, 10.5, a.ui.Text, 500).Layout(gtx)
						}),
					)
				})
			})
		}))
	}
	return out
}
