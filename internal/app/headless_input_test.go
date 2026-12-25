package app

import (
	"image"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// routedContext is headlessContext with a live input router: a test can queue
// pointer and key events and lay out once more to have them delivered. The
// metric is 1 px per dp/sp, so dp values can be used as pixel coordinates.
func routedContext(w, h int) (layout.Context, *input.Router) {
	var ops op.Ops
	var r input.Router
	return layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Constraints: layout.Exact(image.Pt(w, h)),
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}, &r
}

// layOutIn draws w into gtx at the context's full size and commits the frame
// to the router. Events queued before the call are delivered to the handlers
// of the previous frame while w lays out.
func layOutIn(gtx *layout.Context, r *input.Router, w layout.Widget) {
	size := gtx.Constraints.Max
	gtx.Ops.Reset()
	gtx.Constraints = layout.Exact(size)
	w(*gtx)
	r.Frame(gtx.Ops)
}

// layOutSettled is layOutIn followed by one more frame. A widget that runs a
// command while it handles an event (a click that focuses an editor) makes the
// router defer the rest of that frame's event delivery to the next frame; the
// extra frame lets that replay finish, so the layout and the hit areas a test
// observes match what the window would show. Real input has frames in between
// anyway; a test that clicks right after a layout-changing click has not.
func layOutSettled(gtx *layout.Context, r *input.Router, w layout.Widget) {
	layOutIn(gtx, r, w)
	layOutIn(gtx, r, w)
}

// pointerButton presses and releases one mouse button at p with mods held.
func pointerButton(r *input.Router, kind pointer.Buttons, p image.Point, mods key.Modifiers) {
	pos := f32.Point{X: float32(p.X), Y: float32(p.Y)}
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: kind, Position: pos, Modifiers: mods},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos, Modifiers: mods},
	)
}

// clickAt presses and releases the primary button at p.
func clickAt(r *input.Router, p image.Point, mods key.Modifiers) {
	pointerButton(r, pointer.ButtonPrimary, p, mods)
}

// rightClickAt presses and releases the secondary button at p.
func rightClickAt(r *input.Router, p image.Point) {
	pointerButton(r, pointer.ButtonSecondary, p, 0)
}
