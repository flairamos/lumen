package main

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// Lumen is a Go editor, so the mark is a Gopher: two ears, a round cyan head,
// big eyes and the two Gopher buck teeth. It reads at 18dp in the header and
// scales up for the welcome screen, About card and the application icon.
const (
	goCyanDark  = 0x00add8 // official Go light blue, used on dark surfaces
	goCyanLight = 0x00758f // darkened for contrast on the light theme
)

// goMarkCyan returns the Gopher cyan for the current theme.
func (a *App) goMarkCyan() color.NRGBA {
	if a.ui.Bg.R > 180 {
		return rgb(goCyanLight)
	}
	return rgb(goCyanDark)
}

// fillEllipsePx paints an ellipse given its center and radii in pixels.
func fillEllipsePx(gtx C, cx, cy, rx, ry float32, col color.NRGBA) {
	if rx <= 0 || ry <= 0 || col.A == 0 {
		return
	}
	e := clip.Ellipse{
		Min: image.Pt(int(cx-rx), int(cy-ry)),
		Max: image.Pt(int(cx+rx+0.5), int(cy+ry+0.5)),
	}
	paint.FillShape(gtx.Ops, col, e.Op(gtx.Ops))
}

// fillRoundRectPx paints a small rounded rectangle in pixel space.
func fillRoundRectPx(gtx C, x, y, w, h, r float32, col color.NRGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	rr := clip.RRect{
		Rect: image.Rect(int(x), int(y), int(x+w+0.5), int(y+h+0.5)),
		NW:   int(r), NE: int(r), SW: int(r), SE: int(r),
	}
	paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
}

// drawLogomark paints the Gopher mark into the sz rectangle.
func (a *App) drawLogomark(gtx C, sz image.Point) {
	s := float32(min(sz.X, sz.Y))
	if s <= 0 {
		return
	}
	cx, cy := float32(sz.X)/2, float32(sz.Y)/2
	cyan := a.goMarkCyan()
	cream := rgb(0xffe8cf)
	dark := rgb(0x0b2a33)
	white := rgb(0xffffff)

	// Ears sit behind the head.
	fillEllipsePx(gtx, cx-s*0.255, cy-s*0.245, s*0.145, s*0.145, cyan)
	fillEllipsePx(gtx, cx+s*0.255, cy-s*0.245, s*0.145, s*0.145, cyan)
	// Round head.
	fillEllipsePx(gtx, cx, cy+s*0.055, s*0.355, s*0.335, cyan)
	// Muzzle.
	fillEllipsePx(gtx, cx, cy+s*0.155, s*0.205, s*0.145, cream)
	// Eyes with pupils and a small highlight.
	fillEllipsePx(gtx, cx-s*0.125, cy-s*0.055, s*0.112, s*0.122, white)
	fillEllipsePx(gtx, cx+s*0.125, cy-s*0.055, s*0.112, s*0.122, white)
	fillEllipsePx(gtx, cx-s*0.105, cy-s*0.045, s*0.052, s*0.058, dark)
	fillEllipsePx(gtx, cx+s*0.145, cy-s*0.045, s*0.052, s*0.058, dark)
	if s >= 22 {
		fillEllipsePx(gtx, cx-s*0.088, cy-s*0.072, s*0.017, s*0.017, white)
		fillEllipsePx(gtx, cx+s*0.162, cy-s*0.072, s*0.017, s*0.017, white)
	}
	// Nose.
	fillEllipsePx(gtx, cx, cy+s*0.115, max(1.0, s*0.042), max(0.9, s*0.032), dark)
	// The two iconic Gopher teeth.
	toothW := max(1.2, s*0.026)
	toothH := max(1.2, s*0.072)
	fillRoundRectPx(gtx, cx-s*0.032, cy+s*0.175, toothW, toothH, max(0.6, s*0.008), white)
	fillRoundRectPx(gtx, cx+s*0.032-toothW, cy+s*0.175, toothW, toothH, max(0.6, s*0.008), white)
}

// drawLogomarkBadge paints the mark inside a white rounded badge; it is used by
// the welcome screen and About card where a plain floating face looks unfinished.
// The light background keeps the Go cyan readable in both themes; a hairline
// border separates it from the near-white light-theme surfaces.
func (a *App) drawLogomarkBadge(gtx C, sz image.Point) {
	s := float32(min(sz.X, sz.Y))
	if s <= 0 {
		return
	}
	fillRoundRectPx(gtx, 0, 0, float32(sz.X), float32(sz.Y), s*0.26, rgb(0xffffff))
	strokeRRectPx(gtx, image.Rect(0, 0, int(s), int(s)), int(s*0.26), withAlpha(a.ui.Line, 200), 1)
	inset := int(s * 0.17)
	inner := int(s) - 2*inset
	if inner <= 0 {
		return
	}
	gtx.Constraints = layout.Exact(image.Pt(inner, inner))
	off := op.Offset(image.Pt(inset, inset)).Push(gtx.Ops)
	a.drawLogomark(gtx, image.Pt(inner, inner))
	off.Pop()
}
