package app

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// listScrollbar paints a thin, non-interactive scroll indicator over a
// layout.List. It is deliberately passive: the wheel/trackpad remains the
// primary scroll mechanism, but long panels no longer look like they end
// abruptly behind the card edge.
func (a *App) listScrollbar(gtx C, list *layout.List, total, rowH int) D {
	sz := gtx.Constraints.Max
	if total <= 0 || rowH <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	totalH := total * rowH
	if totalH <= sz.Y {
		return D{Size: sz}
	}
	first := list.Position.First
	if first < 0 {
		first = 0
	}
	offset := list.Position.Offset
	if offset < 0 {
		offset = 0
	}
	top := (first*rowH + offset) * sz.Y / totalH
	thumbH := sz.Y * sz.Y / totalH
	if thumbH < gtx.Dp(unit.Dp(24)) {
		thumbH = gtx.Dp(unit.Dp(24))
	}
	if top+thumbH > sz.Y {
		top = sz.Y - thumbH
	}
	if top < 0 {
		top = 0
	}
	w := max(2, gtx.Dp(unit.Dp(3)))
	x := sz.X - w - gtx.Dp(unit.Dp(3))
	r := image.Rect(x, top, x+w, top+thumbH)
	area := clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+w, sz.Y)}.Push(gtx.Ops)
	paint.FillShape(gtx.Ops, withAlpha(a.ui.TextFaint, 40), clip.RRect{Rect: image.Rect(x, 0, x+w, sz.Y), NE: w / 2, SE: w / 2}.Op(gtx.Ops))
	area.Pop()
	thumb := clip.RRect{Rect: r, NE: w / 2, SE: w / 2}.Op(gtx.Ops)
	paint.FillShape(gtx.Ops, withAlpha(a.ui.TextFaint, 150), thumb)
	return D{Size: sz}
}

// layoutListWithScrollbar paints a passive scrollbar behind a widget list.
// It is used by overlays whose row heights are stable enough for the indicator.
func (a *App) layoutListWithScrollbar(gtx C, list *layout.List, children []layout.Widget, rowH int) D {
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return list.Layout(gtx, len(children), func(gtx C, i int) D { return children[i](gtx) })
		}),
		layout.Stacked(func(gtx C) D {
			return a.listScrollbar(gtx, list, len(children), rowH)
		}),
	)
}
