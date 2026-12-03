package app

import (
	"image"
	"image/color"
	"math"
	"path/filepath"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// statusBar is the 28dp light band.
//
// Layout: file path and branch on the left, a truncating status message in the
// middle, and the fixed cursor/language/LSP chips on the right. The previous
// version put every chip and the whole status message in one unconstrained Row,
// so a long message (for example a gopls startup error) ran past the window
// edge and pushed the cursor position off-screen.
func (a *App) statusBar(gtx C) D {
	a.refreshBlame(a.activeTab())
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(28))
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Max: image.Pt(ww, 1)}.Op())
	a.statusProgressLine(gtx, ww)
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				path := "无打开的文件"
				if tab := a.activeTab(); tab != nil {
					path = a.rel(tab.Path)
				}
				// Give the document path at most a third of the band so the
				// centre message and the cursor chips always keep room.
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, ww*32/100)
				return hstack(unit.Dp(8),
					a.txt(path, 11, a.ui.TextFaint, 400).Layout,
					func(gtx C) D { return a.gitBranchLabel(gtx) },
				)(gtx)
			}),
			layout.Flexed(1, func(gtx C) D {
				if a.status == "" {
					return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
				}
				// a.txt applies trText; translating here again would be a no-op
				// for English but re-scan every frame.
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx,
					a.txt(a.status, 11, a.ui.TextFaint, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				errs, warns := a.problemCounts()
				if errs == 0 && warns == 0 && !a.qualityFailed {
					return D{}
				}
				clk := a.overlayAction("status.problems")
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						a.showDrawer = true
						a.drawerTab = 0
					}
					d := gtx.Dp(unit.Dp(12))
					iconCol := a.ui.Err
					if errs == 0 {
						iconCol = a.ui.Warn
					}
					count := errs
					if count == 0 {
						count = warns
					}
					label := itoa(count)
					if errs == 0 && warns == 0 {
						label = "!"
					}
					return layout.Inset{Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints = layout.Exact(image.Pt(d, d))
								a.drawAlertIcon(gtx, image.Pt(d, d), iconCol)
								return D{Size: image.Pt(d, d)}
							}),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, a.txt(label, 10.5, iconCol, 600).Layout)
							}),
						)
					})
				})
			}),
			layout.Rigid(func(gtx C) D {
				return a.blameChip(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				return a.busyChip(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				line, col, lang := 1, 1, ""
				if tab := a.activeTab(); tab != nil {
					line, col = sourceLineOf(tab, tab.CursorLine)+1, tab.CursorCol+1
					lang = langForPath(tab.Path)
				}
				return hstack(unit.Dp(12),
					a.txt(fmtLineCol(line, col), 11, a.ui.TextDim, 400).Layout,
					a.txt("空格 "+itoa(a.settings.TabSize), 11, a.ui.TextFaint, 400).Layout,
					a.txt(lang, 11, a.ui.TextFaint, 400).Layout,
				)(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				text := a.debugStatusText()
				if text == "" {
					return D{Size: image.Pt(0, 0)}
				}
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
					a.txt(text, 11, a.ui.Accent, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				text := a.lspStatusText()
				if text == "" {
					return D{Size: image.Pt(0, 0)}
				}
				// The full failure text (with the exec error tail) stays
				// available in the tool card; the band only has room for a
				// short summary.
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, ww*28/100)
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
					a.txt(text, 11, a.ui.TextFaint, 400).Layout)
			}),
		)
	})
}

// textField lays out a single-line widget.Editor inside a rounded surface.
func (a *App) textField(gtx C, ed *widget.Editor, hint string, height unit.Dp, radius unit.Dp) D {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	gtx.Constraints = layout.Exact(sz)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(gtx.Dp(radius)))
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		style := material.Editor(a.th, ed, trText(hint))
		style.TextSize = unit.Sp(12)
		style.Color = a.ui.Text
		style.HintColor = a.ui.TextFaint
		style.SelectionColor = a.ui.SelectionBg
		return style.Layout(gtx)
	})
}

func tabColor(ui UI, active bool) color.NRGBA {
	if active {
		return ui.Text
	}
	return ui.TextDim
}

func (a *App) drawChevron(gtx C, sz image.Point, col color.NRGBA) {
	cx, cy := float32(sz.X)/2, float32(sz.Y)/2
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(cx-3, cy-1.5))
	p.LineTo(f32.Pt(cx, cy+1.5))
	p.LineTo(f32.Pt(cx+3, cy-1.5))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
}

func (a *App) drawSearchIcon(gtx C, sz image.Point, col color.NRGBA) {
	cx, cy := float32(sz.X)*0.42, float32(sz.Y)*0.42
	r := float32(sz.X) * 0.28
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(cx+r*0.7, cy+r*0.7))
	p.LineTo(f32.Pt(cx+r*1.35, cy+r*1.35))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
	ring := clip.Ellipse{Min: image.Pt(int(cx-r), int(cy-r)), Max: image.Pt(int(cx+r), int(cy+r))}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.4}.Op())
}

var _ = filepath.Base
var _ = strings.TrimSpace

// drawGitIcon paints a small branch glyph: two nodes joined to a trunk.
func (a *App) drawGitIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	r := float32(sz.X) * 0.14
	// trunk
	var trunk clip.Path
	trunk.Begin(gtx.Ops)
	trunk.MoveTo(f32.Pt(w*0.32, h*0.18))
	trunk.LineTo(f32.Pt(w*0.32, h*0.82))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: trunk.End(), Width: 1.4}.Op())
	// branch to upper right node
	var branch clip.Path
	branch.Begin(gtx.Ops)
	branch.MoveTo(f32.Pt(w*0.32, h*0.55))
	branch.CubeTo(f32.Pt(w*0.55, h*0.55), f32.Pt(w*0.7, h*0.5), f32.Pt(w*0.7, h*0.3))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: branch.End(), Width: 1.4}.Op())
	for _, c := range []f32.Point{{X: w * 0.32, Y: h * 0.18}, {X: w * 0.32, Y: h * 0.82}, {X: w * 0.7, Y: h * 0.25}} {
		e := clip.Ellipse{
			Min: image.Pt(int(c.X-r), int(c.Y-r)),
			Max: image.Pt(int(c.X+r), int(c.Y+r)),
		}
		paint.FillShape(gtx.Ops, col, e.Op(gtx.Ops))
	}
}

// drawGearIcon paints a simple gear: a ring plus eight radial teeth.
func (a *App) drawGearIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	cx, cy := w/2, h/2
	outer := w * 0.3
	inner := w * 0.13
	ring := clip.Ellipse{Min: image.Pt(int(cx-outer), int(cy-outer)), Max: image.Pt(int(cx+outer), int(cy+outer))}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.4}.Op())
	hole := clip.Ellipse{Min: image.Pt(int(cx-inner), int(cy-inner)), Max: image.Pt(int(cx+inner), int(cy+inner))}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: hole.Path(gtx.Ops), Width: 1.2}.Op())
	for i := 0; i < 8; i++ {
		ang := float64(i) * 3.1415926 / 4
		var sin, cos float32
		sin = float32(math.Sin(float64(ang)))
		cos = float32(math.Cos(float64(ang)))
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(cx+cos*outer, cy+sin*outer))
		p.LineTo(f32.Pt(cx+cos*(outer+w*0.1), cy+sin*(outer+w*0.1)))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
	}
}

// blameChip is the GitLens-style current-line blame in the status bar. Clicking
// it opens the full commit diff.
func (a *App) blameChip(gtx C) D {
	tab := a.activeTab()
	if tab == nil || tab.Editor == nil || a.gitBlamePath != tab.Path {
		return D{}
	}
	if a.gitBlame.Hash == "" && !a.gitBlame.Uncommitted {
		return D{}
	}
	line := sourceLineOf(tab, tab.CursorLine)
	if a.gitBlameLine != line+1 {
		return D{}
	}
	b := a.gitBlame
	label := b.Author
	if b.Uncommitted {
		label = "未提交"
	} else {
		if label == "" {
			label = b.Short
		}
		if when := humanTime(b.Date); when != "" {
			label += " · " + when
		}
		if b.Summary != "" {
			label += " · " + b.Summary
		}
	}
	draw := func(gtx C, col color.NRGBA) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(420)))
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(10))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawGitIcon(gtx, image.Pt(d, d), col)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Rigid(func(gtx C) D {
					l := a.txt(label, 10.5, col, 400)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
	}
	if b.Uncommitted {
		return draw(gtx, a.ui.TextFaint)
	}
	clk := a.overlayAction("blame.commit.open")
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.openCommitDiff(b.Hash, b.Summary)
		}
		col := a.ui.TextFaint
		if clk.Hovered() {
			col = a.ui.Accent
		}
		return draw(gtx, col)
	})
}

func (a *App) gitBranchLabel(gtx C) D {
	repo, _, branch, _, _ := a.gitSnapshot()
	if !repo || branch == "" {
		return D{}
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := gtx.Dp(unit.Dp(11))
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			a.drawGitIcon(gtx, image.Pt(d, d), a.ui.Accent)
			return D{Size: image.Pt(d, d)}
		}),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
		layout.Rigid(a.txt(branch, 11, a.ui.Accent, 400).Layout),
	)
}

// drawChevronRight paints a collapsed-tree chevron.
func (a *App) drawChevronRight(gtx C, sz image.Point, col color.NRGBA) {
	cx, cy := float32(sz.X)/2, float32(sz.Y)/2
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(cx-1.5, cy-3))
	p.LineTo(f32.Pt(cx+1.5, cy))
	p.LineTo(f32.Pt(cx-1.5, cy+3))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
}

func (a *App) problemCounts() (errs, warns int) {
	for _, p := range a.problems {
		if p.Severity == "error" {
			errs++
		} else {
			warns++
		}
	}
	return errs, warns
}

// drawAlertIcon paints the problems chip: a ring with an exclamation mark.
func (a *App) drawAlertIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	ring := clip.Ellipse{Min: image.Pt(int(w*0.12), int(h*0.12)), Max: image.Pt(int(w*0.88), int(h*0.88))}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.3}.Op())
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w*0.5, h*0.30))
	p.LineTo(f32.Pt(w*0.5, h*0.56))
	p.MoveTo(f32.Pt(w*0.5, h*0.70))
	p.LineTo(f32.Pt(w*0.5, h*0.71))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.5}.Op())
}

// drawTreeIcon paints a small folder/file-tree glyph for the header button.
func (a *App) drawTreeIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w*0.10, h*0.30))
	p.LineTo(f32.Pt(w*0.40, h*0.30))
	p.LineTo(f32.Pt(w*0.48, h*0.42))
	p.LineTo(f32.Pt(w*0.90, h*0.42))
	p.LineTo(f32.Pt(w*0.90, h*0.86))
	p.LineTo(f32.Pt(w*0.10, h*0.86))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
	var q clip.Path
	q.Begin(gtx.Ops)
	q.MoveTo(f32.Pt(w*0.10, h*0.48))
	q.LineTo(f32.Pt(w*0.90, h*0.48))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: q.End(), Width: 1.3}.Op())
}
