package app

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
	case strings.ContainsAny(code, "U") || code == "AA" || code == "DD":
		// Unmerged entries are the emergency state; color them before the D/A
		// shortcuts below would hide them as an ordinary delete/add.
		return a.ui.Warn
	case strings.Contains(code, "D"):
		return a.ui.Err
	case strings.Contains(code, "A"), strings.Contains(code, "?"):
		return a.ui.Ok
	case strings.Contains(code, "M"), strings.Contains(code, "R"):
		return a.ui.Accent
	default:
		return a.ui.TextDim
	}
}

// gitFeedbackColor picks a color from the message shape; gitFinish formats
// failures as "失败: …" and in-progress labels end with an ellipsis.
func gitFeedbackColor(a *App, msg string) color.NRGBA {
	switch {
	case strings.HasPrefix(msg, "失败"), strings.HasPrefix(msg, "存在未解决"),
		strings.HasPrefix(msg, "请先"), strings.Contains(msg, "不是 Git 仓库"):
		return a.ui.Err
	case strings.HasPrefix(msg, "正在执行"), strings.HasSuffix(msg, "…"):
		return a.ui.Accent
	default:
		return a.ui.TextFaint
	}
}

type gitListRow struct {
	header        bool
	label         string
	count         int
	actionLabel   string
	actionEnabled bool
	action        func()
	change        gitChange
	staged        bool
	conflict      bool
	index         int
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
	loading := a.gitIsLoading()
	ahead, behind, busy, feedback := a.gitMeta()
	local, remote := a.gitBranches()
	if a.gitTakeClearPending() {
		a.gitSubject.SetText("")
		a.gitBody.SetText("")
	}
	if !repo {
		if loading {
			// The first load is still running; claiming the workspace is clean
			// (or missing a repository) here would be a lie.
			return layout.Center.Layout(gtx, a.txt("正在读取 Git 状态…", 12, a.ui.TextDim, 400).Layout)
		}
		msg := "未检测到 Git 仓库"
		if errText != "" {
			msg = errText
		}
		return a.emptyState(gtx, "git", msg, a.root, "重新检测", a.refreshGitStatus)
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
			return a.gitMainPanel(gtx, root, branch, ahead, behind, changes, errText, busy, loading, feedback)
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
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("分支", 11.5, a.ui.TextDim, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.gitSmallButton(gtx, "git.branch.new", "+", !busy, a.openGitNewBranch)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.gitSmallButton(gtx, "git.branch.refresh", "刷新", !busy, a.refreshGitStatus)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return a.gitBranchListStack(gtx, rows)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(5), Bottom: unit.Dp(7)}.Layout(gtx,
					a.txt(fmt.Sprintf("%d 本地 · %d 远程", len(local), len(remote)), 10, a.ui.TextFaint, 400).Layout)
			}),
		)
	}
	return a.withGitBranchMenu(gtx, gtx.Dp(unit.Dp(24)), content)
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
		} else if a.gitBranchSelected == b.Name {
			bg = a.ui.Surface2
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

func (a *App) gitMainPanel(gtx C, root, branch string, ahead, behind int, changes []gitChange, errText string, busy, loading bool, feedback string) D {
	var staged, unstaged, conflicted []gitChange
	for _, ch := range changes {
		if ch.Conflicted() {
			// An unmerged path belongs to its own group; counting it as staged
			// hid broken merges and offered a commit that git would reject.
			conflicted = append(conflicted, ch)
			continue
		}
		if ch.Staged() {
			staged = append(staged, ch)
		}
		if ch.Unstaged() {
			unstaged = append(unstaged, ch)
		}
	}
	rows := a.gitRows(conflicted, staged, unstaged, busy)
	canCommit := !busy && len(conflicted) == 0 && strings.TrimSpace(a.gitSubject.Text()) != "" && len(staged) > 0
	// The list starts below the branch header, optional feedback block and a
	// divider. These are fixed-height rows, so the menu can be anchored in
	// panel-local coordinates without guessing from the pointer position.
	listTop := gtx.Dp(unit.Dp(19))
	if feedback != "" || errText != "" || a.gitChangesTruncated() {
		listTop += gtx.Dp(unit.Dp(15))
	}
	content := func(gtx C) D {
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
						layout.Rigid(func(gtx C) D {
							if !loading {
								return D{}
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, a.txt("读取中…", 10, a.ui.TextFaint, 400).Layout)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.gitSmallButton(gtx, "git.scm.history", "历史", !busy, func() {
								a.gitHistoryMode = true
								a.refreshGitHistory(true)
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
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
				truncated := a.gitChangesTruncated()
				if feedback == "" && errText == "" && !truncated {
					return D{}
				}
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(12), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							if feedback == "" {
								return D{}
							}
							return a.txt(feedback, 10, gitFeedbackColor(a, feedback), 400).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if errText == "" {
								return D{}
							}
							return a.txt(errText, 10, a.ui.Err, 400).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if !truncated {
								return D{}
							}
							return a.txt("变更超过 500 项，此处仅显示前 500 项；“全部暂存”仍作用于整个仓库", 10, a.ui.Warn, 400).Layout(gtx)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				if len(rows) == 0 {
					msg := "工作区干净，可以提交了"
					if loading {
						msg = "正在读取 Git 状态…"
					}
					return layout.Center.Layout(gtx, a.txt(msg, 12, a.ui.TextFaint, 400).Layout)
				}
				return a.gitListStack(gtx, rows, root, busy)
			}),
			layout.Rigid(func(gtx C) D {
				if len(conflicted) == 0 {
					return D{}
				}
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(12), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
					a.txt("冲突：右键选择合并编辑器 / 本地 / 远程 / 标记已解决", 9.5, a.ui.Warn, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D { return a.gitCommitBox(gtx, staged, len(conflicted), busy, canCommit) }),
		)
	}
	return a.withGitMenu(gtx, listTop, content)
}
func (a *App) gitCommitBox(gtx C, staged []gitChange, conflicts int, busy, canCommit bool) D {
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
						return a.gitActionButton(gtx, "git.commitPush", "提交并推送", false, canCommit,
							func() { a.gitCommit(true) })
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						switch {
						case busy:
							return a.txt("执行中…", 10.5, a.ui.Accent, 500).Layout(gtx)
						case conflicts > 0:
							return a.txt("存在未解决的冲突", 10.5, a.ui.Warn, 500).Layout(gtx)
						case len(staged) > 0:
							return a.txt(fmt.Sprintf("%d 个已暂存", len(staged)), 10.5, a.ui.TextFaint, 400).Layout(gtx)
						}
						return D{}
					}),
				)
			}),
		)
	})
}

func (a *App) gitRows(conflicted, staged, unstaged []gitChange, busy bool) []gitListRow {
	rows := make([]gitListRow, 0, len(conflicted)+len(staged)+len(unstaged)+3)
	if len(conflicted) > 0 {
		// No "stage all" here: `git add -A` would silently mark the conflicts as
		// resolved and let a broken merge be committed.
		rows = append(rows, gitListRow{header: true, label: "冲突", count: len(conflicted)})
		for _, ch := range conflicted {
			rows = append(rows, gitListRow{change: ch, conflict: true})
		}
	}
	if len(staged) > 0 {
		rows = append(rows, gitListRow{
			header: true, label: "已暂存", count: len(staged),
			actionLabel: "全部取消", actionEnabled: !busy && len(conflicted) == 0, action: func() { a.gitStageAll(false) },
		})
		for _, ch := range staged {
			rows = append(rows, gitListRow{change: ch, staged: true})
		}
	}
	if len(unstaged) > 0 {
		rows = append(rows, gitListRow{
			header: true, label: "更改", count: len(unstaged),
			actionLabel: "全部暂存", actionEnabled: !busy && len(conflicted) == 0, action: func() { a.gitStageAll(true) },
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

func (a *App) gitListRow(gtx C, row gitListRow, repoRoot string, busy bool) D {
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
					if row.actionLabel == "" {
						return D{}
					}
					return a.gitSmallButton(gtx, fmt.Sprintf("git.section.%d", row.index), row.actionLabel, row.actionEnabled, row.action)
				}),
			)
		})
	}
	ch := row.change
	clk := a.ensurePalClick(6000 + row.index)
	return clickable(gtx, clk, 0, func(gtx C) D {
		if clickedState(clk) {
			a.gitMenu = false
			a.gitBranchMenu = false
			a.openFile(filepath.Join(repoRoot, ch.Path))
			a.showDrawer = false
		}
		bg := color.NRGBA{}
		if a.gitSelectedPath == ch.Path {
			bg = a.ui.Surface2
		} else if clk.Hovered() {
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
					return a.txt(ch.DisplayPath(), 11, a.ui.TextDim, 400).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					// Conflict rows are resolved through the context menu; a
					// raw `git add` here would mark them resolved without the
					// marker check.
					if row.conflict {
						return D{}
					}
					if row.staged {
						return a.gitSmallButton(gtx, fmt.Sprintf("git.unstage.%d", row.index), "−", !busy,
							func() { a.gitStage(ch.Path, ch.OrigPath, false) })
					}
					return a.gitSmallButton(gtx, fmt.Sprintf("git.stage.%d", row.index), "+", !busy,
						func() { a.gitStage(ch.Path, "", true) })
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
