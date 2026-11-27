package main

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// gitCodeColor maps a porcelain status code to the palette's semantic colors.
func gitCodeColor(a *App, code string) color.NRGBA {
	switch {
	case strings.Contains(code, "D"):
		return a.ui.Err
	case strings.Contains(code, "A"), strings.Contains(code, "?"):
		return a.ui.Ok
	case strings.Contains(code, "M"), strings.Contains(code, "R"):
		return a.ui.Accent
	case strings.Contains(code, "U"):
		return a.ui.Warn
	default:
		return a.ui.TextDim
	}
}

type gitListRow struct {
	header      bool
	label       string
	count       int
	actionLabel string
	action      func()
	change      gitChange
	staged      bool
	index       int
}

type gitBranchRow struct {
	header bool
	title  string
	count  int
	branch gitBranch
	index  int
}

func (a *App) gitOverlayView(gtx C) D {
	a.ensureGitLoaded()
	repo, root, branch, changes, errText := a.gitSnapshot()
	ahead, behind, busy, feedback := a.gitMeta()
	local, remote := a.gitBranches()
	if a.gitTakeClearPending() {
		a.gitSubject.SetText("")
		a.gitBody.SetText("")
	}
	if !repo {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(22))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawGitIcon(gtx, image.Pt(d, d), a.ui.TextFaint)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, a.txt("未检测到 Git 仓库", 12, a.ui.TextDim, 500).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					if a.root == "" {
						return D{}
					}
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, a.txt(a.root, 10.5, a.ui.TextFaint, 400).Layout)
				}),
			)
		})
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.gitSidebar(gtx, local, remote, busy) }),
		layout.Rigid(func(gtx C) D {
			w := max(1, gtx.Dp(unit.Dp(1)))
			h := gtx.Constraints.Max.Y
			gtx.Constraints = layout.Exact(image.Pt(w, h))
			fillMax(gtx, a.ui.LineSoft)
			return D{Size: image.Pt(w, h)}
		}),
		layout.Flexed(1, func(gtx C) D {
			return a.gitMainPanel(gtx, root, branch, ahead, behind, changes, errText, busy, feedback)
		}),
	)
}

// --- branch sidebar -------------------------------------------------------

func (a *App) gitSidebar(gtx C, local, remote []gitBranch, busy bool) D {
	w := min(gtx.Dp(unit.Dp(226)), gtx.Constraints.Max.X/3)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	fillMax(gtx, a.ui.Surface)
	rows := make([]gitBranchRow, 0, len(local)+len(remote)+2)
	rows = append(rows, gitBranchRow{header: true, title: "本地分支", count: len(local)})
	for _, b := range local {
		rows = append(rows, gitBranchRow{branch: b})
	}
	rows = append(rows, gitBranchRow{header: true, title: "远程分支", count: len(remote)})
	for _, b := range remote {
		rows = append(rows, gitBranchRow{branch: b})
	}
	for i := range rows {
		rows[i].index = i
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.txt("分支", 11.5, a.ui.TextDim, 600).Layout),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.branch.refresh", "刷新", !busy, a.refreshGitStatus)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			return a.gitBranchList.Layout(gtx, len(rows), func(gtx C, i int) D {
				return a.gitBranchRow(gtx, rows[i])
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(7)}.Layout(gtx,
				a.txt(fmt.Sprintf("%d 本地 · %d 远程", len(local), len(remote)), 10, a.ui.TextFaint, 400).Layout)
		}),
	)
}

func (a *App) gitBranchRow(gtx C, row gitBranchRow) D {
	if row.header {
		h := gtx.Dp(unit.Dp(24))
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt(row.title, 10, a.ui.TextFaint, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Rigid(a.txt(itoa(row.count), 10, a.ui.TextFaint, 400).Layout),
			)
		})
	}
	b := row.branch
	h := gtx.Dp(unit.Dp(26))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	canSwitch := !b.Remote && !b.Current && !a.gitIsBusy()
	clk := a.overlayAction("git.branch." + b.Name)
	draw := func(gtx C) D {
		if canSwitch && clickedState(clk) {
			a.gitCheckout(b.Name)
		}
		bg := color.NRGBA{}
		if b.Current {
			bg = a.ui.AccentSoft
		} else if clk.Hovered() {
			bg = a.ui.Surface3
		}
		fillRRect(gtx, image.Rect(5, 1, gtx.Constraints.Max.X-5, h-1), bg, float32(gtx.Dp(unit.Dp(5))))
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(9)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(6))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					col := a.ui.TextFaint
					if b.Current {
						col = a.ui.Accent
					}
					paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					col := a.ui.TextDim
					if b.Current {
						col = a.ui.Text
					} else if b.Remote {
						col = a.ui.TextFaint
					}
					return a.txt(b.Name, 11, col, 500).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if b.Ahead == 0 && b.Behind == 0 {
						return D{}
					}
					s := ""
					if b.Ahead > 0 {
						s = "↑" + itoa(b.Ahead)
					}
					if b.Behind > 0 {
						if s != "" {
							s += " "
						}
						s += "↓" + itoa(b.Behind)
					}
					return a.txt(s, 9.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
			)
		})
	}
	if canSwitch {
		return clickable(gtx, clk, 0, draw)
	}
	return draw(gtx)
}

// --- changes and commit ---------------------------------------------------

func (a *App) gitMainPanel(gtx C, root, branch string, ahead, behind int, changes []gitChange, errText string, busy bool, feedback string) D {
	var staged, unstaged []gitChange
	for _, ch := range changes {
		if ch.Staged() {
			staged = append(staged, ch)
		}
		if ch.Unstaged() {
			unstaged = append(unstaged, ch)
		}
	}
	rows := a.gitRows(staged, unstaged)
	canCommit := !busy && strings.TrimSpace(a.gitSubject.Text()) != "" && len(staged) > 0
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(4), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawGitIcon(gtx, image.Pt(d, d), a.ui.Accent)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
					layout.Rigid(a.txt(branch, 12.5, a.ui.Text, 500).Layout),
					layout.Rigid(func(gtx C) D {
						if ahead == 0 && behind == 0 {
							return D{}
						}
						sync := ""
						if ahead > 0 {
							sync += "↑" + itoa(ahead)
						}
						if behind > 0 {
							if sync != "" {
								sync += " "
							}
							sync += "↓" + itoa(behind)
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, a.txt(sync, 10.5, a.ui.Accent, 500).Layout)
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.fetch", "获取", !busy, a.gitFetch)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.pull", "拉取", !busy, a.gitPull)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.push", "推送", !busy, a.gitPush)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			msg := feedback
			if errText != "" {
				msg = errText
			}
			if msg == "" {
				return D{}
			}
			col := a.ui.TextFaint
			if strings.HasPrefix(msg, "失败") || strings.HasPrefix(msg, "Git ") || strings.Contains(msg, "未检测到") {
				col = a.ui.Err
			}
			return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(12), Bottom: unit.Dp(2)}.Layout(gtx,
				a.txt(msg, 10, col, 400).Layout)
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			if len(rows) == 0 {
				return layout.Center.Layout(gtx, a.txt("工作区干净，可以提交了", 12, a.ui.TextFaint, 400).Layout)
			}
			return a.gitList.Layout(gtx, len(rows), func(gtx C, i int) D {
				return a.gitListRow(gtx, rows[i], root)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(func(gtx C) D { return a.gitCommitBox(gtx, staged, busy, canCommit) }),
	)
}

func (a *App) gitCommitBox(gtx C, staged []gitChange, busy, canCommit bool) D {
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(5), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.textField(gtx, &a.gitSubject, "主题行：一句话概括本次改动（必填）", 30, 7)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(4))} }),
			layout.Rigid(func(gtx C) D { return a.gitBodyField(gtx) }),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(6))} }),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.gitActionButton(gtx, "git.commit", "提交", true, canCommit, func() { a.gitCommit(false) })
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.gitActionButton(gtx, "git.commitPush", "提交并推送", false, canCommit && !busy,
							func() { a.gitCommit(true) })
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						if busy {
							return a.txt("执行中…", 10.5, a.ui.Accent, 500).Layout(gtx)
						}
						if len(staged) > 0 {
							return a.txt(fmt.Sprintf("%d 个已暂存", len(staged)), 10.5, a.ui.TextFaint, 400).Layout(gtx)
						}
						return D{}
					}),
				)
			}),
		)
	})
}

func (a *App) gitRows(staged, unstaged []gitChange) []gitListRow {
	rows := make([]gitListRow, 0, len(staged)+len(unstaged)+2)
	if len(staged) > 0 {
		rows = append(rows, gitListRow{
			header: true, label: "已暂存", count: len(staged),
			actionLabel: "全部取消", action: func() { a.gitStageAll(false) },
		})
		for _, ch := range staged {
			rows = append(rows, gitListRow{change: ch, staged: true})
		}
	}
	if len(unstaged) > 0 {
		rows = append(rows, gitListRow{
			header: true, label: "更改", count: len(unstaged),
			actionLabel: "全部暂存", action: func() { a.gitStageAll(true) },
		})
		for _, ch := range unstaged {
			rows = append(rows, gitListRow{change: ch})
		}
	}
	for i := range rows {
		rows[i].index = i
	}
	return rows
}

func (a *App) gitListRow(gtx C, row gitListRow, repoRoot string) D {
	rowH := gtx.Dp(unit.Dp(26))
	if row.header {
		rowH = gtx.Dp(unit.Dp(24))
	}
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
	if row.header {
		return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.txt(row.label, 10.5, a.ui.TextDim, 600).Layout),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Rigid(a.txt(itoa(row.count), 10, a.ui.TextFaint, 400).Layout),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.gitSmallButton(gtx, fmt.Sprintf("git.section.%d", row.index), row.actionLabel, true, row.action)
				}),
			)
		})
	}
	ch := row.change
	clk := a.ensurePalClick(6000 + row.index)
	return clickable(gtx, clk, 0, func(gtx C) D {
		if clickedState(clk) {
			a.openFile(filepath.Join(repoRoot, ch.Path))
			a.showDrawer = false
		}
		bg := color.NRGBA{}
		if clk.Hovered() {
			bg = a.ui.Surface3
		}
		fillRRect(gtx, image.Rect(5, 1, gtx.Constraints.Max.X-6, rowH-1), bg, float32(gtx.Dp(unit.Dp(5))))
		return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(22)), gtx.Constraints.Max.Y))
					return a.txt(ch.Code(), 10.5, gitCodeColor(a, ch.Code()), 600).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					return a.txt(ch.Path, 11, a.ui.TextDim, 400).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if row.staged {
						return a.gitSmallButton(gtx, fmt.Sprintf("git.unstage.%d", row.index), "−", true, func() { a.gitStage(ch.Path, false) })
					}
					return a.gitSmallButton(gtx, fmt.Sprintf("git.stage.%d", row.index), "+", true, func() { a.gitStage(ch.Path, true) })
				}),
			)
		})
	})
}

func (a *App) gitIsBusy() bool {
	_, _, busy, _ := a.gitMeta()
	return busy
}

func (a *App) gitSmallButton(gtx C, id, label string, enabled bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, 0, func(gtx C) D {
		if enabled && clickedState(clk) && fn != nil {
			fn()
		}
		col := a.ui.TextDim
		if enabled && clk.Hovered() {
			col = a.ui.Text
		}
		if !enabled {
			col = a.ui.TextFaint
		}
		l := a.txt(label, 10.5, col, 500)
		size, call := gitRecord(gtx, l.Layout)
		padX := gtx.Dp(unit.Dp(7))
		h := gtx.Dp(unit.Dp(22))
		sz := image.Pt(size.X+padX*2, h)
		gtx.Constraints = layout.Exact(sz)
		if enabled && clk.Hovered() {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			call.Add(gtx.Ops)
			return D{Size: size}
		})
	})
}

func (a *App) gitActionButton(gtx C, id, label string, primary, enabled bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, 0, func(gtx C) D {
		if enabled && clickedState(clk) && fn != nil {
			fn()
		}
		bg := a.ui.Surface3
		col := a.ui.TextDim
		if primary {
			bg = a.ui.Accent
			col = a.ui.BgDeep
		}
		if !enabled {
			bg = a.ui.Surface2
			col = a.ui.TextFaint
		}
		l := a.txt(label, 11, col, 600)
		size, call := gitRecord(gtx, l.Layout)
		padX := gtx.Dp(unit.Dp(14))
		h := gtx.Dp(unit.Dp(28))
		sz := image.Pt(size.X+padX*2, h)
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(6))))
		return layout.Center.Layout(gtx, func(gtx C) D {
			call.Add(gtx.Ops)
			return D{Size: size}
		})
	})
}

func (a *App) gitBodyField(gtx C) D {
	h := gtx.Dp(unit.Dp(46))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, h), a.ui.Surface3, float32(gtx.Dp(unit.Dp(7))))
	return layout.Inset{Left: unit.Dp(9), Right: unit.Dp(9), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx C) D {
		st := material.Editor(a.th, &a.gitBody, trText("补充说明（可选）"))
		st.TextSize = unit.Sp(11)
		st.Font = uiFont(400)
		return st.Layout(gtx)
	})
}

func gitRecord(gtx C, w layout.Widget) (image.Point, op.CallOp) {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	return dims.Size, macro.Stop()
}
