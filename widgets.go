package main

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// textOpticalShift returns the downward optical correction material.Label
// needs so the glyph ink, rather than the font line box, sits centered in its
// row. Latin/CJK line boxes carry most leading below the ink, which made text
// look 2–4px high in pills, chips and the status band.
func textOpticalShift(gtx C, size unit.Sp) int {
	return int(float32(gtx.Sp(size)) * 0.28)
}

// uiLabel wraps material.LabelStyle and applies that optical correction while
// keeping the reported dimensions unchanged for the surrounding layout.
type uiLabel struct {
	material.LabelStyle
}

func (l uiLabel) Layout(gtx C) D {
	// Keep the material label dimensions (parents rely on them for row height)
	// but nudge the painted glyphs down by the optical leading correction so the
	// ink, not the font ascent/descent box, is centered.
	macro := op.Record(gtx.Ops)
	dims := l.LabelStyle.Layout(gtx)
	call := macro.Stop()
	shift := textOpticalShift(gtx, l.TextSize)
	if shift != 0 {
		off := op.Offset(image.Pt(0, shift)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	} else {
		call.Add(gtx.Ops)
	}
	return dims
}

// txt styles a single line of UI text with the design's font faces.
func (a *App) txt(s string, size unit.Sp, col color.NRGBA, weight font.Weight) uiLabel {
	l := material.Label(a.th, size, trText(s))
	l.Font = uiFont(weight)
	l.Color = col
	l.MaxLines = 1
	l.Truncator = "…"
	return uiLabel{LabelStyle: l}
}

// txtRaw is txt without the optical ink correction, for rows where the
// surrounding Flex already centers the font box against a control's text.
func (a *App) txtRaw(s string, size unit.Sp, col color.NRGBA, weight font.Weight) material.LabelStyle {
	l := material.Label(a.th, size, trText(s))
	l.Font = uiFont(weight)
	l.Color = col
	l.MaxLines = 1
	l.Truncator = "…"
	return l
}

// mono styles a single line of monospace text.
func (a *App) mono(s string, size unit.Sp, col color.NRGBA) material.LabelStyle {
	l := material.Label(a.th, size, s)
	l.Font = monoFont()
	l.Color = col
	l.MaxLines = 1
	l.Truncator = "…"
	return l
}

// fillMax paints the whole constraint area.
func fillMax(gtx C, col color.NRGBA) {
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

// fillRRect paints a rounded rectangle at r.
func fillRRect(gtx C, r image.Rectangle, col color.NRGBA, radius float32) {
	if r.Empty() || col.A == 0 {
		return
	}
	rr := clip.UniformRRect(r, int(radius))
	paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
}

// strokeRRect paints a one-pixel border around r.
func strokeRRect(gtx C, r image.Rectangle, col color.NRGBA, radius float32) {
	if r.Empty() {
		return
	}
	rr := clip.UniformRRect(r, int(radius))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
}

// card paints surface2 with a rounded border and lays out its content inside
// the given padding. The content is clipped to the rounded card so a list that
// is taller than its card can never paint over the scrim beneath it.
func (a *App) card(gtx C, w layout.Widget, pad layout.Inset, radius unit.Dp, col, border color.NRGBA) D {
	sz := gtx.Constraints.Max
	r := image.Rect(0, 0, sz.X, sz.Y)
	fillRRect(gtx, r, col, float32(gtx.Dp(radius)))
	if border.A != 0 {
		strokeRRect(gtx, r, border, float32(gtx.Dp(radius)))
	}
	rr := clip.UniformRRect(r, int(gtx.Dp(radius)))
	defer rr.Push(gtx.Ops).Pop()
	return pad.Layout(gtx, w)
}

// frameClicked carries the click computed by clickable into the widget body.
// Gio processes Clickable events in Clickable.Layout before the child runs, so
// child code that calls Clicked itself always sees false; this map lets the
// callback observe the click for the current frame.
var frameClicked = map[*widget.Clickable]bool{}

func clickedState(clk *widget.Clickable) bool { return clk != nil && frameClicked[clk] }

// clickable lays out w and reports clicks, with a pointing-hand cursor.
func clickable(gtx C, clk *widget.Clickable, cursor pointer.Cursor, w layout.Widget) D {
	if clk == nil {
		return w(gtx)
	}
	if clk.Clicked(gtx) {
		frameClicked[clk] = true
		// A click often changes visibility/state during layout; schedule one
		// follow-up frame so the result is actually painted.
		gtx.Execute(op.InvalidateCmd{})
	}
	defer delete(frameClicked, clk)
	return clk.Layout(gtx, func(gtx C) D {
		defer cursor.Add(gtx.Ops)
		return w(gtx)
	})
}

// hline paints a 1px horizontal rule.
func (a *App) hline(gtx C, col color.NRGBA) D {
	h := gtx.Dp(unit.Dp(1))
	if h < 1 {
		h = 1
	}
	fillMax(gtx, color.NRGBA{})
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: sz}.Op())
	return D{Size: sz}
}

// flexFill is a spacer for layout.Flexed: Gio flex does not force a flexed
// child to fill its share, so returning the full max width is what actually
// pushes following Rigid children to the right edge.
func flexFill(gtx C) D {
	return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)}
}

// offset runs w at the given offset inside the current layer.
func offset(gtx C, p image.Point, w layout.Widget) D {
	defer op.Offset(p).Push(gtx.Ops).Pop()
	return w(gtx)
}

// fixedSize constrains w to exactly wDp x hDp.
func fixedSize(gtx C, w, h unit.Dp, fn layout.Widget) D {
	sz := image.Pt(gtx.Dp(w), gtx.Dp(h))
	gtx.Constraints = layout.Exact(sz)
	return fn(gtx)
}

// toolbarIcon is a small clickable glyph used in headers/drawers.
func (a *App) iconButton(gtx C, clk *widget.Clickable, glyph string, size unit.Sp, col color.NRGBA, onClick func()) D {
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && onClick != nil {
			onClick()
		}
		bg := color.NRGBA{}
		if clk.Hovered() {
			bg = a.ui.Surface3
		}
		if clk.Pressed() {
			bg = withAlpha(a.ui.Accent, 40)
		}
		// The button lives in a Flex header whose Max.Y is the whole remaining
		// card height. Painting from Max.Y produced a tall rectangle below the
		// glyph; measure the inset content and paint only its real bounds.
		macro := op.Record(gtx.Ops)
		d := layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx C) D {
			return a.txt(glyph, size, col, font.Normal).Layout(gtx)
		})
		call := macro.Stop()
		if bg.A != 0 && d.Size.X > 0 && d.Size.Y > 0 {
			fillRRect(gtx, image.Rect(0, 0, d.Size.X, d.Size.Y), bg, float32(gtx.Dp(unit.Dp(5))))
		}
		call.Add(gtx.Ops)
		return d
	})
}

// hstack builds a horizontal row with fixed spacing.
func hstack(sp unit.Dp, children ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		children := children
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceEnd}.Layout(gtx,
			func() []layout.FlexChild {
				out := make([]layout.FlexChild, 0, len(children)*2)
				for i, c := range children {
					if i > 0 {
						out = append(out, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(sp), 0)} }))
					}
					cc := c
					out = append(out, layout.Rigid(cc))
				}
				return out
			}()...)
	}
}
