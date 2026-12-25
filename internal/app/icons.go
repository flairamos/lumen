package app

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// iconID identifies one glyph in the Aurora icon set.
type iconID string

const (
	icoExplorer     iconID = "explorer"
	icoFiles        iconID = "files"
	icoSearch       iconID = "search"
	icoGit          iconID = "git"
	icoDebug        iconID = "debug"
	icoSliders      iconID = "sliders"
	icoPanelBottom  iconID = "panel-bottom"
	icoPanelLeft    iconID = "panel-left"
	icoX            iconID = "x"
	icoMinus        iconID = "minus"
	icoSquare       iconID = "square"
	icoRestore      iconID = "restore"
	icoChevronDown  iconID = "chevron-down"
	icoChevronRight iconID = "chevron-right"
	icoChevronUp    iconID = "chevron-up"
	icoChevronLeft  iconID = "chevron-left"
	icoPlay         iconID = "play"
	icoCheck        iconID = "check"
	icoCheckCircle  iconID = "check-circle"
	icoPlus         iconID = "plus"
	icoNewFile      iconID = "new-file"
	icoNewFolder    iconID = "new-folder"
	icoFolder       iconID = "folder"
	icoFolderOpen   iconID = "folder-open"
	icoFolderGit    iconID = "folder-git"
	icoRefresh      iconID = "refresh"
	icoAlert        iconID = "alert"
	icoInfo         iconID = "info"
	icoSave         iconID = "save"
	icoSun          iconID = "sun"
	icoMoon         iconID = "moon"
	icoCode         iconID = "code"
	icoTerminal     iconID = "terminal"
	icoDot          iconID = "dot"
	icoTrash        iconID = "trash"
	icoSparkle      iconID = "sparkle"
	icoBug          iconID = "bug"
	icoShieldCheck  iconID = "shield-check"
	icoKeyboard     iconID = "keyboard"
	icoArrowRight   iconID = "arrow-right"
	icoSplitH       iconID = "split-h"
	icoSplitV       iconID = "split-v"
	icoClosePane    iconID = "close-pane"
	icoFile         iconID = "file"
)

// iconCanvas maps a 16×16 grid onto the requested square, centring the grid
// inside non-square bounds. Every glyph stays inside 2..14 so the optical
// centre of every icon is exactly (8, 8) on the grid — the same geometric
// centre that Gio's text boxes use — which is what keeps icons and labels
// sitting on one horizontal axis inside Flex{Middle} rows.
type iconCanvas struct {
	gtx    C
	s      float32
	ox, oy float32
}

func newIconCanvas(gtx C, sz image.Point) iconCanvas {
	side := min(sz.X, sz.Y)
	if side <= 0 {
		side = 1
	}
	s := float32(side) / 16
	return iconCanvas{gtx: gtx, s: s, ox: float32(sz.X-side) / 2, oy: float32(sz.Y-side) / 2}
}

func (ic iconCanvas) pt(x, y float32) f32.Point {
	return f32.Pt(ic.ox+x*ic.s, ic.oy+y*ic.s)
}

// width converts a stroke width in grid units to pixels (at least 1px so tiny
// icons never fall below a hairline).
func (ic iconCanvas) width(units float32) float32 {
	w := units * ic.s
	if w < 1 {
		w = 1
	}
	return w
}

func (ic iconCanvas) fillCircle(cx, cy, r float32, col color.NRGBA) {
	c := ic.pt(cx, cy)
	rr := r * ic.s
	e := clip.Ellipse{
		Min: image.Pt(int(math.Floor(float64(c.X-rr))), int(math.Floor(float64(c.Y-rr)))),
		Max: image.Pt(int(math.Ceil(float64(c.X+rr))), int(math.Ceil(float64(c.Y+rr)))),
	}
	paint.FillShape(ic.gtx.Ops, col, e.Op(ic.gtx.Ops))
}

// ring draws a stroked circle.
func (ic iconCanvas) ring(cx, cy, r float32, col color.NRGBA, widthUnits float32) {
	c := ic.pt(cx, cy)
	rr := r * ic.s
	w := ic.width(widthUnits)
	e := clip.Ellipse{
		Min: image.Pt(int(math.Floor(float64(c.X-rr))), int(math.Floor(float64(c.Y-rr)))),
		Max: image.Pt(int(math.Ceil(float64(c.X+rr))), int(math.Ceil(float64(c.Y+rr)))),
	}
	paint.FillShape(ic.gtx.Ops, col, clip.Stroke{Path: e.Path(ic.gtx.Ops), Width: w}.Op())
}

// rrect draws a rounded rectangle outline or fill.
func (ic iconCanvas) rrect(x0, y0, x1, y1, r float32, col color.NRGBA, widthUnits float32, filled bool) {
	a, b := ic.pt(x0, y0), ic.pt(x1, y1)
	rect := image.Rect(int(math.Round(float64(a.X))), int(math.Round(float64(a.Y))), int(math.Round(float64(b.X))), int(math.Round(float64(b.Y))))
	rr := float32(0)
	if filled {
		rr = max(r*ic.s, ic.s*0.5)
		fillRRect(ic.gtx, image.Rect(0, 0, rect.Dx(), rect.Dy()).Add(rect.Min), col, rr)
		return
	}
	rr = max(r*ic.s, ic.s*0.5)
	rrPath := clip.UniformRRect(rect, int(rr))
	paint.FillShape(ic.gtx.Ops, col, clip.Stroke{Path: rrPath.Path(ic.gtx.Ops), Width: ic.width(widthUnits)}.Op())
}

// iconPen builds a stroked path with optional round caps and joints. Gio's
// clip.Stroke has square ends, so round caps are painted as small filled
// circles at the marked vertices — this is what gives the icon set its soft,
// modern line quality.
type iconPen struct {
	ic      iconCanvas
	p       clip.Path
	col     color.NRGBA
	w       float32
	started bool
	caps    []f32.Point
}

func (ic iconCanvas) pen(col color.NRGBA, widthUnits float32) *iconPen {
	pn := &iconPen{ic: ic, col: col, w: widthUnits}
	pn.p.Begin(ic.gtx.Ops)
	return pn
}

// Move starts a new sub-path at grid coordinates. It marks a round cap at the
// start point when capStart is true.
func (pn *iconPen) Move(x, y float32, capStart bool) *iconPen {
	pt := pn.ic.pt(x, y)
	pn.p.MoveTo(pt)
	pn.started = true
	if capStart {
		pn.caps = append(pn.caps, pt)
	}
	return pn
}

// Line continues the current sub-path. capEnd marks a round cap here.
func (pn *iconPen) Line(x, y float32, capEnd bool) *iconPen {
	pt := pn.ic.pt(x, y)
	if !pn.started {
		pn.Move(x, y, capEnd)
		return pn
	}
	pn.p.LineTo(pt)
	if capEnd {
		pn.caps = append(pn.caps, pt)
	}
	return pn
}

func (pn *iconPen) Quad(cx, cy, x, y float32) *iconPen {
	pn.p.QuadTo(pn.ic.pt(cx, cy), pn.ic.pt(x, y))
	return pn
}

func (pn *iconPen) Cube(c1x, c1y, c2x, c2y, x, y float32) *iconPen {
	pn.p.CubeTo(pn.ic.pt(c1x, c1y), pn.ic.pt(c2x, c2y), pn.ic.pt(x, y))
	return pn
}

func (pn *iconPen) Close() *iconPen {
	pn.p.Close()
	return pn
}

// Arc appends a circular arc from a0 to a1 (degrees, screen coordinates where
// positive Y is down). It starts a new sub-path at the first point when the
// pen has none, and never marks caps automatically.
func (pn *iconPen) Arc(cx, cy, r, a0, a1 float32) *iconPen {
	steps := int(math.Abs(float64(a1-a0))/9) + 2
	for i := 0; i <= steps; i++ {
		ang := (a0 + (a1-a0)*float32(i)/float32(steps)) * math.Pi / 180
		x := cx + r*float32(math.Cos(float64(ang)))
		y := cy + r*float32(math.Sin(float64(ang)))
		if i == 0 {
			if pn.started {
				pn.p.LineTo(pn.ic.pt(x, y))
			} else {
				pn.Move(x, y, false)
			}
		} else {
			pn.p.LineTo(pn.ic.pt(x, y))
		}
	}
	return pn
}

// ArcCap is Arc plus explicit round caps at both ends.
func (pn *iconPen) ArcCap(cx, cy, r, a0, a1 float32) *iconPen {
	p0x := cx + r*float32(math.Cos(float64(a0*math.Pi/180)))
	p0y := cy + r*float32(math.Sin(float64(a0*math.Pi/180)))
	p1x := cx + r*float32(math.Cos(float64(a1*math.Pi/180)))
	p1y := cy + r*float32(math.Sin(float64(a1*math.Pi/180)))
	pn.caps = append(pn.caps, pn.ic.pt(p0x, p0y), pn.ic.pt(p1x, p1y))
	return pn.Arc(cx, cy, r, a0, a1)
}

// arrowHead draws an open V arrowhead at tip pointing along (dx, dy).
func (pn *iconPen) arrowHead(tipX, tipY, dx, dy, size float32) *iconPen {
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 {
		return pn
	}
	dx, dy = dx/l, dy/l
	const spread = 0.62 // ~35 degrees
	c, s := float32(math.Cos(spread)), float32(math.Sin(spread))
	// Two wings rotated ±spread from the reverse heading.
	w1x := tipX + size*(-dx*c+dy*s)
	w1y := tipY + size*(-dy*c-dx*s)
	w2x := tipX + size*(-dx*c-dy*s)
	w2y := tipY + size*(-dy*c+dx*s)
	pn.Move(w1x, w1y, true)
	pn.Line(tipX, tipY, true)
	pn.Line(w2x, w2y, true)
	return pn
}

// Stroke finishes the pen and paints the stroke plus all round caps.
func (pn *iconPen) Stroke() {
	w := pn.ic.width(pn.w)
	if pn.started {
		paint.FillShape(pn.ic.gtx.Ops, pn.col, clip.Stroke{Path: pn.p.End(), Width: w}.Op())
	} else {
		pn.p.End()
	}
	r := w * 0.5
	for _, c := range pn.caps {
		e := clip.Ellipse{
			Min: image.Pt(int(math.Floor(float64(c.X-r))), int(math.Floor(float64(c.Y-r)))),
			Max: image.Pt(int(math.Ceil(float64(c.X+r))), int(math.Ceil(float64(c.Y+r)))),
		}
		paint.FillShape(pn.ic.gtx.Ops, pn.col, e.Op(pn.ic.gtx.Ops))
	}
}

// Fill finishes the pen as a filled shape (with optional rounded vertices via
// fillCircle before calling).
func (pn *iconPen) Fill() {
	if !pn.started {
		pn.p.End()
		return
	}
	paint.FillShape(pn.ic.gtx.Ops, pn.col, clip.Outline{Path: pn.p.End()}.Op())
}

// fillRoundedPoly paints a filled polygon with round joins (circles at each
// vertex), used for play triangles.
func (ic iconCanvas) fillRoundedPoly(col color.NRGBA, joinR float32, pts ...[2]float32) {
	pn := ic.pen(col, 1)
	pn.Move(pts[0][0], pts[0][1], false)
	for _, pt := range pts[1:] {
		pn.Line(pt[0], pt[1], false)
	}
	pn.Close()
	pn.Fill()
	for _, pt := range pts {
		ic.fillCircle(pt[0], pt[1], joinR, col)
	}
}

// drawIcon dispatches one icon from the Aurora set.
func (a *App) drawIcon(gtx C, id iconID, sz image.Point, col color.NRGBA) {
	ic := newIconCanvas(gtx, sz)
	switch id {
	case icoSearch:
		ic.ring(7, 7, 4.0, col, 1.6)
		pn := ic.pen(col, 1.7)
		pn.Move(10.1, 10.1, true).Line(13.4, 13.4, true).Stroke()

	case icoExplorer, icoFolder:
		// Rounded folder outline.
		pn := ic.pen(col, 1.5)
		pn.Move(2.4, 6.6, false).
			Cube(2.4, 5.4, 3.3, 4.5, 4.5, 4.5).
			Line(6.0, 4.5, false).
			Cube(6.6, 4.5, 7.2, 4.7, 7.6, 5.2).
			Line(8.2, 5.9, false).
			Line(11.5, 5.9, false).
			Cube(12.7, 5.9, 13.6, 6.8, 13.6, 8.0).
			Line(13.6, 11.0, false).
			Cube(13.6, 12.2, 12.7, 13.1, 11.5, 13.1).
			Line(4.5, 13.1, false).
			Cube(3.3, 13.1, 2.4, 12.2, 2.4, 11.0).
			Close()
		pn.Stroke()

	case icoFolderOpen:
		pn := ic.pen(col, 1.5)
		pn.Move(2.4, 11.4, false).
			Line(2.4, 6.5, false).
			Cube(2.4, 5.4, 3.3, 4.5, 4.4, 4.5).
			Line(6.0, 4.5, false).
			Cube(6.6, 4.5, 7.2, 4.7, 7.6, 5.2).
			Line(8.2, 5.8, false).
			Line(11.4, 5.8, false).
			Cube(12.5, 5.8, 13.4, 6.6, 13.5, 7.7).
			Stroke()
		pn2 := ic.pen(col, 1.5)
		pn2.Move(2.5, 11.4, false).
			Line(4.1, 8.2, false).
			Cube(4.4, 7.5, 5.0, 7.1, 5.8, 7.1).
			Line(13.3, 7.1, false).
			Cube(14.2, 7.1, 14.7, 7.9, 14.3, 8.8).
			Line(13.0, 11.6, false).
			Cube(12.7, 12.3, 12.1, 12.7, 11.3, 12.7).
			Line(4.0, 12.7, false).
			Cube(3.0, 12.7, 2.3, 12.1, 2.5, 11.4).
			Close()
		pn2.Stroke()

	case icoFolderGit:
		a.drawIcon(gtx, icoFolder, sz, col)
		pn := ic.pen(col, 1.5)
		pn.Move(7.2, 8.0, true).Line(7.2, 11.4, true).Stroke()
		ic.fillCircle(7.2, 8.0, 1.3, col)
		ic.fillCircle(7.2, 11.4, 1.3, col)
		ic.fillCircle(10.2, 8.6, 1.3, col)
		pn2 := ic.pen(col, 1.4)
		pn2.Move(10.2, 9.9, false).Cube(10.2, 11.0, 9.2, 11.4, 8.5, 11.4).Stroke()

	case icoGit:
		ic.ring(5, 3.8, 1.7, col, 1.5)
		ic.ring(5, 12.2, 1.7, col, 1.5)
		ic.ring(11.2, 5.2, 1.7, col, 1.5)
		pn := ic.pen(col, 1.5)
		pn.Move(5, 5.5, true).Line(5, 10.5, true).Stroke()
		pn2 := ic.pen(col, 1.5)
		pn2.Move(11.2, 6.9, false).
			Line(11.2, 8.3, false).
			Cube(11.2, 9.9, 9.8, 11.0, 8.2, 11.2).
			Line(6.6, 11.5, false)
		pn2.Stroke()

	case icoDebug:
		ic.ring(8, 8, 5.6, col, 1.5)
		ic.fillRoundedPoly(col, 0.75, [2]float32{6.5, 5.25}, [2]float32{11.1, 8}, [2]float32{6.5, 10.75})

	case icoPlay:
		ic.fillRoundedPoly(col, 0.9, [2]float32{5.3, 3.9}, [2]float32{12.3, 8}, [2]float32{5.3, 12.1})

	case icoSliders:
		pn := ic.pen(col, 1.5)
		pn.Move(2.8, 4.4, true).Line(5.9, 4.4, true).Move(10.1, 4.4, true).Line(13.2, 4.4, true).Stroke()
		ic.ring(8, 4.4, 1.9, col, 1.5)
		pn2 := ic.pen(col, 1.5)
		pn2.Move(2.8, 8.0, true).Line(3.7, 8.0, true).Move(7.3, 8.0, true).Line(13.2, 8.0, true).Stroke()
		ic.ring(5.5, 8.0, 1.9, col, 1.5)
		pn3 := ic.pen(col, 1.5)
		pn3.Move(2.8, 11.6, true).Line(8.3, 11.6, true).Move(12.1, 11.6, true).Line(13.2, 11.6, true).Stroke()
		ic.ring(10.2, 11.6, 1.9, col, 1.5)

	case icoPanelBottom:
		ic.rrect(2.5, 3.0, 13.5, 13.0, 2.8, col, 1.5, false)
		pn := ic.pen(col, 1.4)
		pn.Move(3.4, 9.2, true).Line(12.6, 9.2, true).Stroke()

	case icoPanelLeft:
		ic.rrect(2.5, 3.0, 13.5, 13.0, 2.8, col, 1.5, false)
		pn := ic.pen(col, 1.4)
		pn.Move(6.2, 3.4, true).Line(6.2, 12.6, true).Stroke()

	case icoMinus:
		pn := ic.pen(col, 1.6)
		pn.Move(4.0, 8.0, true).Line(12.0, 8.0, true).Stroke()

	case icoSquare:
		ic.rrect(3.5, 3.5, 12.5, 12.5, 2.4, col, 1.5, false)

	case icoRestore:
		ic.rrect(2.8, 5.2, 10.4, 12.8, 2.2, col, 1.5, false)
		pn := ic.pen(col, 1.5)
		pn.Move(5.6, 5.2, false).
			Line(5.6, 4.4, false).
			Cube(5.6, 3.6, 6.2, 3.0, 7.0, 3.0).
			Line(11.6, 3.0, false).
			Cube(12.4, 3.0, 13.0, 3.6, 13.0, 4.4).
			Line(13.0, 9.0, false).
			Cube(13.0, 9.8, 12.4, 10.4, 11.6, 10.4).
			Line(10.8, 10.4, false)
		pn.Stroke()

	case icoChevronDown:
		pn := ic.pen(col, 1.7)
		pn.Move(4.4, 6.3, true).Line(8.0, 9.9, true).Line(11.6, 6.3, true).Stroke()

	case icoChevronRight:
		pn := ic.pen(col, 1.7)
		pn.Move(6.3, 4.4, true).Line(9.9, 8.0, true).Line(6.3, 11.6, true).Stroke()

	case icoChevronUp:
		pn := ic.pen(col, 1.7)
		pn.Move(4.4, 9.7, true).Line(8.0, 6.1, true).Line(11.6, 9.7, true).Stroke()

	case icoChevronLeft:
		pn := ic.pen(col, 1.7)
		pn.Move(9.7, 4.4, true).Line(6.1, 8.0, true).Line(9.7, 11.6, true).Stroke()

	case icoX:
		pn := ic.pen(col, 1.6)
		pn.Move(4.5, 4.5, true).Line(11.5, 11.5, true).
			Move(11.5, 4.5, true).Line(4.5, 11.5, true).Stroke()

	case icoCheck:
		pn := ic.pen(col, 1.9)
		pn.Move(3.6, 8.4, true).Line(6.6, 11.4, true).Line(12.4, 4.8, true).Stroke()

	case icoCheckCircle:
		ic.ring(8, 8, 5.6, col, 1.5)
		pn := ic.pen(col, 1.6)
		pn.Move(5.4, 8.2, true).Line(7.2, 10.0, true).Line(10.7, 6.2, true).Stroke()

	case icoPlus:
		pn := ic.pen(col, 1.7)
		pn.Move(8.0, 3.8, true).Line(8.0, 12.2, true).
			Move(3.8, 8.0, true).Line(12.2, 8.0, true).Stroke()

	case icoNewFile:
		pn := ic.pen(col, 1.5)
		pn.Move(12.6, 8.2, false).
			Line(12.6, 4.2, false).
			Cube(12.6, 3.2, 11.8, 2.4, 10.8, 2.4).
			Line(5.2, 2.4, false).
			Cube(4.2, 2.4, 3.4, 3.2, 3.4, 4.2).
			Line(3.4, 11.8, false).
			Cube(3.4, 12.8, 4.2, 13.6, 5.2, 13.6).
			Line(7.4, 13.6, false)
		pn.Stroke()
		pn2 := ic.pen(col, 1.6)
		pn2.Move(8.2, 8.4, true).Line(8.2, 13.2, true).Move(5.8, 10.8, true).Line(10.6, 10.8, true).Stroke()

	case icoNewFolder:
		pn := ic.pen(col, 1.5)
		pn.Move(2.4, 10.8, false).
			Line(2.4, 6.4, false).
			Cube(2.4, 5.3, 3.3, 4.4, 4.4, 4.4).
			Line(6.0, 4.4, false).
			Cube(6.6, 4.4, 7.2, 4.6, 7.6, 5.1).
			Line(8.2, 5.8, false).
			Line(11.5, 5.8, false).
			Cube(12.7, 5.8, 13.6, 6.7, 13.6, 7.9).
			Line(13.6, 9.4, false)
		pn.Stroke()
		pn2 := ic.pen(col, 1.6)
		pn2.Move(8.0, 8.6, true).Line(8.0, 13.0, true).Move(5.8, 10.8, true).Line(10.2, 10.8, true).Stroke()

	case icoRefresh:
		// 300° arc with an arrow head so the glyph reads as "reload".
		pn := ic.pen(col, 1.5)
		pn.ArcCap(8, 8, 4.5, -48, 222)
		// Tangent at the arc end (222°) points up-right; place the arrow tip
		// just past the end of the arc.
		ex := 8 + 4.5*float32(math.Cos(222*math.Pi/180))
		ey := 8 + 4.5*float32(math.Sin(222*math.Pi/180))
		dx := -float32(math.Sin(222 * math.Pi / 180))
		dy := float32(math.Cos(222 * math.Pi / 180))
		pn.arrowHead(ex+dx*0.9, ey+dy*0.9, dx, dy, 2.6)
		pn.Stroke()

	case icoAlert:
		ic.ring(8, 8, 5.6, col, 1.5)
		pn := ic.pen(col, 1.7)
		pn.Move(8, 4.9, true).Line(8, 8.7, true).Stroke()
		ic.fillCircle(8, 11.2, 0.95, col)

	case icoInfo:
		ic.ring(8, 8, 5.6, col, 1.5)
		ic.fillCircle(8, 5.1, 0.95, col)
		pn := ic.pen(col, 1.7)
		pn.Move(8, 7.4, true).Line(8, 11.2, true).Stroke()

	case icoSave:
		ic.rrect(2.8, 2.8, 13.2, 13.2, 2.6, col, 1.5, false)
		pn := ic.pen(col, 1.4)
		pn.Move(5.2, 2.8, false).Line(5.2, 6.4, false).Line(10.2, 6.4, false).Line(10.2, 2.8, false).Stroke()
		ic.rrect(5.0, 9.0, 11.0, 13.2, 1.4, col, 1.4, false)

	case icoSun:
		ic.ring(8, 8, 2.7, col, 1.6)
		for i := 0; i < 8; i++ {
			ang := float32(i) * math.Pi / 4
			cx, sy := float32(math.Cos(float64(ang))), float32(math.Sin(float64(ang)))
			pn := ic.pen(col, 1.5)
			pn.Move(8+cx*4.4, 8+sy*4.4, true).Line(8+cx*5.9, 8+sy*5.9, true).Stroke()
		}

	case icoMoon:
		pn := ic.pen(col, 1)
		pn.Move(10.2, 2.9, false).
			Cube(6.6, 3.2, 4.3, 6.3, 5.1, 9.4).
			Cube(5.9, 12.4, 9.1, 13.6, 12.0, 12.3).
			Cube(9.7, 11.8, 8.2, 9.8, 8.3, 7.4).
			Cube(8.4, 5.5, 9.2, 3.9, 10.2, 2.9).
			Close()
		pn.Fill()

	case icoCode:
		pn := ic.pen(col, 1.6)
		pn.Move(5.8, 4.6, true).Line(2.6, 8.0, true).Line(5.8, 11.4, true).
			Move(10.2, 4.6, true).Line(13.4, 8.0, true).Line(10.2, 11.4, true).Stroke()

	case icoTerminal:
		ic.rrect(2.4, 3.2, 13.6, 12.8, 2.8, col, 1.5, false)
		pn := ic.pen(col, 1.5)
		pn.Move(4.9, 6.4, true).Line(7.2, 8.4, true).Line(4.9, 10.4, true).
			Move(8.6, 10.4, true).Line(11.0, 10.4, true).Stroke()

	case icoDot:
		ic.fillCircle(8, 8, 2.6, col)

	case icoTrash:
		pn := ic.pen(col, 1.5)
		pn.Move(3.2, 4.6, true).Line(12.8, 4.6, true).Stroke()
		pn2 := ic.pen(col, 1.5)
		pn2.Move(6.0, 4.6, false).
			Line(6.0, 3.6, false).
			Cube(6.0, 3.1, 6.4, 2.8, 6.9, 2.8).
			Line(9.1, 2.8, false).
			Cube(9.6, 2.8, 10.0, 3.1, 10.0, 3.6).
			Line(10.0, 4.6, false)
		pn2.Stroke()
		pn3 := ic.pen(col, 1.5)
		pn3.Move(4.6, 4.9, false).
			Line(5.3, 12.4, false).
			Cube(5.4, 13.1, 5.9, 13.5, 6.6, 13.5).
			Line(9.4, 13.5, false).
			Cube(10.1, 13.5, 10.6, 13.1, 10.7, 12.4).
			Line(11.4, 4.9, false).
			Stroke()
		pn4 := ic.pen(col, 1.4)
		pn4.Move(6.9, 7.2, true).Line(6.9, 10.8, true).Move(9.1, 7.2, true).Line(9.1, 10.8, true).Stroke()

	case icoSparkle:
		pn := ic.pen(col, 1)
		pn.Move(8, 2.2, false).
			Cube(8.6, 5.6, 10.4, 7.4, 13.8, 8).
			Cube(10.4, 8.6, 8.6, 10.4, 8, 13.8).
			Cube(7.4, 10.4, 5.6, 8.6, 2.2, 8).
			Cube(5.6, 7.4, 7.4, 5.6, 8, 2.2).
			Close()
		pn.Fill()

	case icoBug:
		ic.rrect(5.4, 5.0, 10.6, 12.6, 2.5, col, 1.5, false)
		pn := ic.pen(col, 1.5)
		pn.Move(6.4, 5.0, false).Cube(6.4, 3.4, 9.6, 3.4, 9.6, 5.0).Stroke()
		pn2 := ic.pen(col, 1.4)
		pn2.Move(5.4, 7.6, true).Line(3.2, 6.8, true).
			Move(5.4, 9.6, true).Line(2.8, 9.8, true).
			Move(5.6, 11.6, true).Line(3.4, 12.8, true).
			Move(10.6, 7.6, true).Line(12.8, 6.8, true).
			Move(10.6, 9.6, true).Line(13.2, 9.8, true).
			Move(10.4, 11.6, true).Line(12.6, 12.8, true).Stroke()
		pn3 := ic.pen(col, 1.4)
		pn3.Move(8, 5.4, false).Line(8, 12.0, false).Stroke()

	case icoShieldCheck:
		pn := ic.pen(col, 1.5)
		pn.Move(8, 2.2, false).
			Line(12.8, 4.1, false).
			Line(12.8, 8.0, false).
			Cube(12.8, 10.9, 10.8, 12.8, 8, 13.8).
			Cube(5.2, 12.8, 3.2, 10.9, 3.2, 8.0).
			Line(3.2, 4.1, false).
			Close()
		pn.Stroke()
		pn2 := ic.pen(col, 1.6)
		pn2.Move(5.9, 8.0, true).Line(7.4, 9.5, true).Line(10.2, 6.4, true).Stroke()

	case icoKeyboard:
		ic.rrect(2.2, 4.2, 13.8, 11.8, 2.4, col, 1.5, false)
		for _, p := range [][2]float32{{4.8, 6.6}, {6.9, 6.6}, {9.1, 6.6}, {11.2, 6.6}, {4.8, 9.2}, {11.2, 9.2}} {
			ic.fillCircle(p[0], p[1], 0.65, col)
		}
		pn := ic.pen(col, 1.6)
		pn.Move(6.8, 9.2, true).Line(9.2, 9.2, true).Stroke()

	case icoArrowRight:
		pn := ic.pen(col, 1.6)
		pn.Move(3.6, 8.0, true).Line(12.0, 8.0, true).
			Move(8.8, 4.8, true).Line(12.0, 8.0, true).Line(8.8, 11.2, true).Stroke()

	case icoSplitH:
		ic.rrect(2.4, 3.0, 13.6, 13.0, 2.6, col, 1.5, false)
		pn := ic.pen(col, 1.4)
		pn.Move(8, 3.4, true).Line(8, 12.6, true).Stroke()

	case icoSplitV:
		ic.rrect(2.4, 3.0, 13.6, 13.0, 2.6, col, 1.5, false)
		pn := ic.pen(col, 1.4)
		pn.Move(3.4, 8, true).Line(12.6, 8, true).Stroke()

	case icoClosePane:
		ic.rrect(2.4, 3.0, 13.6, 13.0, 2.6, col, 1.5, false)
		pn := ic.pen(col, 1.5)
		pn.Move(6.2, 6.2, true).Line(9.8, 9.8, true).
			Move(9.8, 6.2, true).Line(6.2, 9.8, true).Stroke()

	case icoFile:
		pn := ic.pen(col, 1.5)
		pn.Move(4.2, 2.6, false).
			Line(9.0, 2.6, false).
			Line(12.0, 5.6, false).
			Line(12.0, 13.4, false).
			Line(4.2, 13.4, false).
			Close()
		pn.Stroke()
		pn2 := ic.pen(col, 1.4)
		pn2.Move(9.0, 2.8, false).Line(9.0, 5.8, false).Line(12.0, 5.8, false).Stroke()
	}
}

// iconAdapter turns an icon ID into the func(C, image.Point, color.NRGBA)
// signature used by clickable helpers and legacy call sites.
func (a *App) iconFunc(id iconID) func(C, image.Point, color.NRGBA) {
	return func(gtx C, sz image.Point, col color.NRGBA) {
		a.drawIcon(gtx, id, sz, col)
	}
}

// --- file-type badges ------------------------------------------------------

// drawFileBadge paints a rounded tile tinted by file type with a crisp glyph
// inside. It is the modern replacement for the old outlined document glyph and
// is shared by tabs, the explorer and recent-file lists.
func (a *App) drawFileBadge(gtx C, path string, sz image.Point, tint color.NRGBA, active bool) {
	side := min(sz.X, sz.Y)
	if side <= 0 {
		return
	}
	rect := image.Rect(0, 0, side, side)
	strength := float32(0.20)
	if !active {
		strength = 0.11
	}
	bg := mixOpaque(a.ui.Surface, tint, strength)
	border := mixOpaque(bg, tint, 0.42)
	if !active {
		border = mixOpaque(bg, tint, 0.28)
	}
	fillRRect(gtx, rect, bg, float32(side)*0.30)
	strokeRRect(gtx, rect, border, float32(side)*0.30)
	// Inner glyph is drawn on a 12-unit sub-grid mapped to 2..14 of the tile.
	ic := newIconCanvas(gtx, image.Pt(side, side))
	glyph := mixOpaque(bg, tint, 0.92)
	if !active {
		glyph = mixOpaque(bg, tint, 0.66)
	}
	switch fileIconKind(path) {
	case "go":
		pn := ic.pen(glyph, 1.9)
		pn.ArcCap(8, 8, 3.1, 42, 318)
		pn.Move(11.4, 8.0, true).Line(8.4, 8.0, true)
		pn.Stroke()
	case "json":
		pn := ic.pen(glyph, 1.6)
		pn.Move(6.7, 4.4, true).
			Cube(5.8, 4.4, 5.7, 5.0, 5.7, 5.9).
			Cube(5.7, 7.0, 5.3, 7.6, 4.6, 8.0).
			Cube(5.3, 8.4, 5.7, 9.0, 5.7, 10.1).
			Cube(5.7, 11.0, 5.8, 11.6, 6.7, 11.6)
		pn.Stroke()
		pn2 := ic.pen(glyph, 1.6)
		pn2.Move(9.3, 4.4, true).
			Cube(10.2, 4.4, 10.3, 5.0, 10.3, 5.9).
			Cube(10.3, 7.0, 10.7, 7.6, 11.4, 8.0).
			Cube(10.7, 8.4, 10.3, 9.0, 10.3, 10.1).
			Cube(10.3, 11.0, 10.2, 11.6, 9.3, 11.6)
		pn2.Stroke()
		ic.fillCircle(8, 8, 0.85, glyph)
	case "yaml":
		for _, y := range []float32{5.4, 8.0, 10.6} {
			ic.fillCircle(5.5, y, 0.9, glyph)
			pn := ic.pen(glyph, 1.6)
			pn.Move(7.4, y, true).Line(11.2, y, true).Stroke()
		}
	case "md":
		pn := ic.pen(glyph, 1.9)
		pn.Move(4.9, 11.2, true).Line(4.9, 4.9, true).Line(8.0, 8.3, true).Line(11.1, 4.9, true).Line(11.1, 11.2, true).Stroke()
	case "image":
		ic.fillCircle(10.4, 6.0, 0.95, glyph)
		pn := ic.pen(glyph, 1.6)
		pn.Move(4.7, 11.3, true).Line(7.0, 8.3, true).Line(8.8, 10.3, true).Line(10.0, 9.0, true).Line(11.4, 11.3, true).Stroke()
	case "lock":
		ic.rrect(5.0, 7.4, 11.0, 12.2, 1.8, glyph, 1.5, false)
		pn := ic.pen(glyph, 1.6)
		pn.Move(6.4, 7.4, false).Line(6.4, 6.4, false).Cube(6.4, 4.6, 9.6, 4.6, 9.6, 6.4).Line(9.6, 7.4, false).Stroke()
		ic.fillCircle(8, 9.8, 0.9, glyph)
	default:
		pn := ic.pen(glyph, 1.6)
		pn.Move(5.4, 6.4, true).Line(10.6, 6.4, true).
			Move(5.4, 9.4, true).Line(9.0, 9.4, true).Stroke()
	}
}

// --- legacy icon methods used by existing call sites -----------------------

func (a *App) drawGitIcon(gtx C, sz image.Point, col color.NRGBA) { a.drawIcon(gtx, icoGit, sz, col) }
func (a *App) drawChevron(gtx C, sz image.Point, col color.NRGBA) {
	a.drawIcon(gtx, icoChevronDown, sz, col)
}
func (a *App) drawChevronRight(gtx C, sz image.Point, col color.NRGBA) {
	a.drawIcon(gtx, icoChevronRight, sz, col)
}
func (a *App) drawFolderIcon(gtx C, sz image.Point, col color.NRGBA, open bool) {
	if open {
		a.drawIcon(gtx, icoFolderOpen, sz, col)
	} else {
		a.drawIcon(gtx, icoFolder, sz, col)
	}
}

func (a *App) drawTreeFileIcon(gtx C, path string, sz image.Point, col color.NRGBA) {
	a.drawFileBadge(gtx, path, sz, fileIconTintForCol(a.ui, path, col), true)
}

// fileIconTintForCol mirrors fileIconTint but keeps the call-site colour for
// neutral (TextFaint/Text) requests so legacy callers stay predictable.
func fileIconTintForCol(ui UI, path string, col color.NRGBA) color.NRGBA {
	if col == ui.TextFaint || col == ui.TextDim || col == ui.Text {
		return fileIconTint(ui, path, true)
	}
	return col
}

// drawMenuIcon maps the string icon names used by the brand menu and command
// palette onto the Aurora icon set.
func (a *App) drawMenuIcon(gtx C, kind string, sz image.Point, col color.NRGBA) {
	var id iconID
	switch kind {
	case "search":
		id = icoSearch
	case "debug":
		id = icoDebug
	case "git":
		id = icoGit
	case "plus", "new":
		id = icoPlus
	case "files", "folder":
		id = icoFolder
	case "terminal":
		id = icoTerminal
	case "alert":
		id = icoAlert
	case "save":
		id = icoSave
	case "moon":
		id = icoMoon
	case "sun":
		id = icoSun
	case "sliders":
		id = icoSliders
	case "panel":
		id = icoPanelBottom
	case "x":
		id = icoX
	case "code":
		id = icoCode
	case "check":
		id = icoCheck
	case "dot":
		id = icoDot
	case "info":
		id = icoInfo
	case "keys":
		id = icoKeyboard
	case "folder-open":
		id = icoFolderOpen
	case "new-file":
		id = icoNewFile
	case "new-folder":
		id = icoNewFolder
	case "refresh":
		id = icoRefresh
	case "trash":
		id = icoTrash
	case "sparkle":
		id = icoSparkle
	case "split-h":
		id = icoSplitH
	case "split-v":
		id = icoSplitV
	default:
		id = icoFile
	}
	a.drawIcon(gtx, id, sz, col)
}
