package app

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// statusBar is the 28dp band along the bottom edge of the canvas. It carries
// the branch pill, document path, transient message and compact chips
// (problems, blame, cursor position, language, debug, LSP).
func (a *App) statusBar(gtx C) D {
	a.refreshBlame(a.activeTab())
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(statusBarHeight)
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	a.statusProgressLine(gtx, ww)
	mode := a.mode(gtx)

	children := []layout.FlexChild{
		// Left: branch pill + workspace-relative path. The branch is laid out
		// first and the path flexes so a long path truncates instead of pushing
		// the branch out of the reserved box.
		layout.Rigid(func(gtx C) D {
			path := "无打开的文件"
			if tab := a.activeTab(); tab != nil {
				path = a.rel(tab.Path)
			}
			showBranch := !mode.Compact || mode.WidthDp >= 620
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, ww*36/100)
			var children []layout.FlexChild
			if showBranch {
				if repo, _, branch, _, _ := a.gitSnapshot(); repo && branch != "" {
					children = append(children,
						layout.Rigid(func(gtx C) D { return a.gitBranchLabel(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					)
				}
			}
			children = append(children, layout.Flexed(1, func(gtx C) D {
				return a.txt(path, textSmall, a.ui.TextFaint, 400).Layout(gtx)
			}))
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		}),
		// Middle: transient status message, flexes and truncates.
		layout.Flexed(1, func(gtx C) D {
			if a.status == "" {
				return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10)}.Layout(gtx,
				a.txt(a.status, textSmall, a.ui.TextFaint, 400).Layout)
		}),
		layout.Rigid(func(gtx C) D { return a.statusProblemsChip(gtx) }),
		// Secondary chips collapse in the compact layout so the message and
		// cursor position always keep room.
		layout.Rigid(func(gtx C) D {
			if mode.Compact {
				return D{}
			}
			return a.blameChip(gtx)
		}),
		layout.Rigid(func(gtx C) D { return a.busyChip(gtx) }),
		layout.Rigid(func(gtx C) D {
			line, col := 1, 1
			if tab := a.activeTab(); tab != nil {
				line, col = sourceLineOf(tab, tab.CursorLine)+1, tab.CursorCol+1
			}
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				return a.statusPositionChip(gtx, line, col)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if mode.Compact {
				return D{}
			}
			lang := ""
			if tab := a.activeTab(); tab != nil {
				lang = langForPath(tab.Path)
			}
			return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
				return hstack(unit.Dp(10),
					a.txt("空格 "+itoa(a.settings.TabSize), textSmall, a.ui.TextFaint, 400).Layout,
					a.txt(lang, textSmall, a.ui.TextFaint, 400).Layout,
				)(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D {
			text := a.debugStatusText()
			if text == "" {
				return D{Size: image.Pt(0, 0)}
			}
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				return a.statusTag(gtx, text, a.ui.Accent)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if mode.Compact {
				return D{}
			}
			text := a.lspStatusText()
			if text == "" {
				return D{Size: image.Pt(0, 0)}
			}
			// The full failure text (with the exec error tail) stays
			// available in the tool card; the band only has room for a
			// short summary.
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, ww*24/100)
			return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
				a.txt(text, textSmall, a.ui.TextFaint, 400).Layout)
		}),
	}
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// statusProblemsChip is the clickable error/warning counter in the status bar.
// It opens the Problems drawer.
func (a *App) statusProblemsChip(gtx C) D {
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
		bg := mixOpaque(a.ui.Surface, iconCol, 0.16)
		border := mixOpaque(a.ui.Surface, iconCol, 0.36)
		if clk.Hovered() {
			bg = mixOpaque(a.ui.Surface, iconCol, 0.26)
		}
		hh := gtx.Dp(unit.Dp(20))
		measure := gtx
		measure.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(7), Right: unit.Dp(8)}.Layout(measure, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(11))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoAlert, image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.txt(label, textTiny, iconCol, 600).Layout(gtx)
				}),
			)
		})
		call := macro.Stop()
		sz := image.Pt(dims.Size.X, hh)
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(sz.Y)/2)
		strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, float32(sz.Y)/2)
		off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// statusPositionChip shows the caret's line/column. Clicking it opens the
// Go-to-Line overlay.
func (a *App) statusPositionChip(gtx C, line, col int) D {
	clk := a.overlayAction("status.position")
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.post(func() { a.openFind(true) })
		}
		fg := a.ui.TextDim
		bg := color.NRGBA{}
		if clk.Hovered() {
			fg, bg = a.ui.Text, a.ui.Surface
		}
		label := fmtLineCol(line, col)
		hh := gtx.Dp(unit.Dp(20))
		macro := op.Record(gtx.Ops)
		measure := gtx
		measure.Constraints.Min = image.Point{}
		dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(measure, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt(label, textSmall, fg, 500).Layout),
			)
		})
		call := macro.Stop()
		sz := image.Pt(dims.Size.X, hh)
		gtx.Constraints = layout.Exact(sz)
		if bg.A != 0 {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(sz.Y)/2)
		}
		off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// statusTag is a read-only tinted pill label (debug status).
func (a *App) statusTag(gtx C, label string, col color.NRGBA) D {
	hh := gtx.Dp(unit.Dp(20))
	measure := gtx
	measure.Constraints.Min = image.Point{}
	bg := mixOpaque(a.ui.Surface, col, 0.16)
	border := mixOpaque(a.ui.Surface, col, 0.36)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(measure, func(gtx C) D {
		gtx.Constraints.Min.Y = hh
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(a.txt(label, textTiny, col, 600).Layout),
		)
	})
	call := macro.Stop()
	sz := image.Pt(dims.Size.X, hh)
	gtx.Constraints = layout.Exact(sz)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(sz.Y)/2)
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, float32(sz.Y)/2)
	off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: sz}
}

// textField lays out a single-line widget.Editor inside a rounded surface
// with a hairline border and an accent focus ring.
func (a *App) textField(gtx C, ed *widget.Editor, hint string, height unit.Dp, radius unit.Dp) D {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	gtx.Constraints = layout.Exact(sz)
	rect := image.Rect(0, 0, sz.X, sz.Y)
	r := float32(gtx.Dp(radius))
	fillRRect(gtx, rect, a.ui.Surface2, r)
	if gtx.Focused(ed) {
		strokeRRect(gtx, rect, a.ui.FocusRing, r)
	} else {
		strokeRRect(gtx, rect, a.ui.LineSoft, r)
	}
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		style := material.Editor(a.th, ed, trText(hint))
		style.TextSize = textSmall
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

var _ = filepath.Base
var _ = strings.TrimSpace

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
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(380)))
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(11))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoGit, image.Pt(d, d), col)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Rigid(func(gtx C) D {
					l := a.txt(label, textTiny, col, 400)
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

// gitBranchLabel is the branch pill in the status bar.
func (a *App) gitBranchLabel(gtx C) D {
	repo, _, branch, _, _ := a.gitSnapshot()
	if !repo || branch == "" {
		return D{}
	}
	hh := gtx.Dp(unit.Dp(20))
	measure := gtx
	measure.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(7), Right: unit.Dp(8)}.Layout(measure, func(gtx C) D {
		gtx.Constraints.Min.Y = hh
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				d := gtx.Dp(unit.Dp(11))
				gtx.Constraints = layout.Exact(image.Pt(d, d))
				a.drawIcon(gtx, icoGit, image.Pt(d, d), a.ui.Accent)
				return D{Size: image.Pt(d, d)}
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
			layout.Rigid(func(gtx C) D {
				l := a.txt(branch, textTiny, a.ui.Accent, 600)
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
	})
	call := macro.Stop()
	sz := image.Pt(dims.Size.X, hh)
	gtx.Constraints = layout.Exact(sz)
	fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, float32(sz.Y)/2)
	strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentLine, float32(sz.Y)/2)
	off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: sz}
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
