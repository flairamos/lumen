package app

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/key"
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

// eventTag is the type of every Gio event tag the app owns.
//
// It must never be a zero-size type. Gio keys its handler table by the tag
// pointer, and Go is free to give two zero-size variables the same address —
// two struct{} fields of one struct do, and so do two &struct{}{} literals.
// Colliding tags collapse into a single handler: their hit areas merge,
// addHandler de-duplicates them, an event is delivered once and consumed, and
// every other filter on that address silently never fires. That is what made
// a press on a context-menu card read as an outside press. A one-byte type
// gives each field and each new() a distinct address.
type eventTag byte

// uiLabel wraps material.LabelStyle for single-line UI text.
//
// Alignment contract: Gio's widget.Label reports the shaped glyphs' logical
// ascent/descent box and paints glyphs from the top of that box. When a row
// (Flex with a fixed Min.Y height) passes its height down, a plain label
// stretches to the full row height and its glyphs stick to the top — which is
// what made text sit above icons and pill centres. uiLabel deliberately clears
// the minimum height so the text keeps its natural box height; the enclosing
// Flex{Middle} or centring macro can then align text, icons and pills on one
// shared horizontal axis. The natural box centre already matches the optical
// ink centre of Latin capitals and CJK ideographs within ~1px, so no glyph
// offset is applied.
type uiLabel struct {
	material.LabelStyle
}

func (l uiLabel) Layout(gtx C) D {
	gtx.Constraints.Min.Y = 0
	return l.LabelStyle.Layout(gtx)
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

// txtRaw is txt without the optical wrapper; it is now the same implementation
// and kept for call-site readability where a material.LabelStyle was expected.
func (a *App) txtRaw(s string, size unit.Sp, col color.NRGBA, weight font.Weight) uiLabel {
	return a.txt(s, size, col, weight)
}

// mono styles a single line of monospace text.
func (a *App) mono(s string, size unit.Sp, col color.NRGBA) uiLabel {
	l := material.Label(a.th, size, s)
	l.Font = monoFont()
	l.Color = col
	l.MaxLines = 1
	l.Truncator = "…"
	return uiLabel{LabelStyle: l}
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

// frameClicked carries the click computed by clickable into the widget body.
// Gio processes Clickable events in Clickable.Layout before the child runs, so
// child code that calls Clicked itself always sees false; this map lets the
// callback observe the click for the current frame.
var frameClicked = map[*widget.Clickable]bool{}

// frameClickMods holds the keyboard modifiers of the click frameClicked just
// reported, so a body can tell a Ctrl+Click from a plain one.
var frameClickMods = map[*widget.Clickable]key.Modifiers{}

func clickedState(clk *widget.Clickable) bool { return clk != nil && frameClicked[clk] }

// clickedModifiers returns the modifiers held during the frame's click on clk.
// It is only meaningful while clickedState(clk) is true.
func clickedModifiers(clk *widget.Clickable) key.Modifiers {
	if clk == nil {
		return 0
	}
	return frameClickMods[clk]
}

// clickable lays out w and reports clicks, with a pointing-hand cursor.
func clickable(gtx C, clk *widget.Clickable, cursor pointer.Cursor, w layout.Widget) D {
	if clk == nil {
		return w(gtx)
	}
	if c, ok := clk.Update(gtx); ok {
		frameClicked[clk] = true
		frameClickMods[clk] = c.Modifiers
		// A click often changes visibility/state during layout; schedule one
		// follow-up frame so the result is actually painted.
		gtx.Execute(op.InvalidateCmd{})
	}
	defer delete(frameClicked, clk)
	defer delete(frameClickMods, clk)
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

// countPill renders a compact numeric pill used for sidebar counts, activity
// bar badges and status chips. It sizes to its label so callers can place it
// in flex rows without manual padding.
func (a *App) countPill(gtx C, label string, fg, bg color.NRGBA) D {
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints.Min = image.Point{}
	dims := a.txt(label, textMicro, fg, 600).Layout(measure)
	call := macro.Stop()
	padX := gtx.Dp(unit.Dp(6))
	h := gtx.Dp(unit.Dp(16))
	w := max(dims.Size.X+padX*2, h)
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillRRect(gtx, image.Rect(0, 0, w, h), bg, float32(h)/2)
	off := op.Offset(image.Pt((w-dims.Size.X)/2, (h-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: image.Pt(w, h)}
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
