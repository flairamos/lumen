package app

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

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

// Source-control sub-pages. The drawer keeps its single "源代码管理" tab; the
// page itself switches between the change list, the commit history and the
// stash list (S0).
const (
	gitViewChanges = iota
	gitViewHistory
	gitViewStash
)

// gitOverlayView is the whole source-control page: the view switch on top and
// the selected page below it.
func (a *App) gitOverlayView(gtx C) D {
	a.ensureGitLoaded()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.gitViewSwitch(gtx) }),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			switch a.gitView {
			case gitViewHistory:
				return a.gitHistoryPanel(gtx)
			case gitViewStash:
				return a.gitStashPanel(gtx)
			default:
				return a.gitChangesView(gtx)
			}
		}),
	)
}

// gitViewSwitch is the 变更 | 历史 | 贮藏 segmented control. It reuses the
// shared segment widget so it looks like the rest of the settings UI.
func (a *App) gitViewSwitch(gtx C) D {
	labels := []string{"变更", "历史", "贮藏"}
	views := []int{gitViewChanges, gitViewHistory, gitViewStash}
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
		children := make([]layout.FlexChild, 0, len(labels)*2+2)
		for i, label := range labels {
			i, label := i, label
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }))
			}
			children = append(children, layout.Rigid(func(gtx C) D {
				return a.segment(gtx, a.overlayAction(fmt.Sprintf("git.view.%d", views[i])), label,
					a.gitView == views[i], func() { a.switchGitView(views[i]) })
			}))
		}
		children = append(children, layout.Flexed(1, flexFill))
		children = append(children, layout.Rigid(func(gtx C) D {
			return a.gitSmallButton(gtx, "git.view.refresh", "刷新", !a.gitIsBusy(), func() {
				switch a.gitView {
				case gitViewHistory:
					a.gitHistoryAt = time.Time{}
					a.refreshGitHistory(true)
				case gitViewStash:
					a.refreshGitStash(true)
				default:
					a.gitRequestRefresh()
				}
			})
		}))
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// switchGitView changes the source-control page and starts its first load.
func (a *App) switchGitView(view int) {
	if a.gitView == view {
		return
	}
	a.gitView = view
	a.gitMenu = false
	a.gitBranchMenu = false
	a.gitHunkMenu = false
	a.gitHeaderMenu = false
	a.gitStashMenu = false
	a.gitHistoryMenu = false
	if a.gitInlinePath != "" && view != gitViewChanges {
		// Keep the 4 MB patch buffer only while the change list is visible.
		a.clearGitInline()
	}
	a.clearGitSel()
	switch view {
	case gitViewHistory:
		a.gitHistoryAt = time.Time{}
		a.refreshGitHistory(true)
	case gitViewStash:
		a.refreshGitStash(true)
	default:
		a.gitRequestRefresh()
	}
}

// gitChangesView is the working-tree page: branch sidebar + change list.
func (a *App) gitChangesView(gtx C) D {
	repo, root, branch, changes, errText := a.gitSnapshot()
	loading := a.gitIsLoading()
	ahead, behind, busy, feedback := a.gitMeta()
	local, remote := a.gitBranches()
	if a.gitTakeClearPending() {
		a.gitSubject.SetText("")
		a.gitBody.SetText("")
		a.gitAmend = false
		a.gitAmendSeq++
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
				d := layout.Inset{Left: unit.Dp(14), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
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
				a.gitBranchHeaderPx = d.Size.Y
				return d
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
	// The context menu is drawn at panel level, so this offset converts a
	// list-local click Y into a panel-local one; a too-small value anchored the
	// menu over the header.
	return a.withGitBranchMenu(gtx, a.gitBranchListTop(gtx), content)
}

// gitBranchListTop returns the panel-local y of the branch list's top edge: the
// sidebar's "分支" header plus the divider under it. The header is measured
// while it lays out (see gitSidebar) and reused on the next frame, so a
// taller button row or a different font cannot leave the menu anchored to a
// stale, hard-coded offset.
func (a *App) gitBranchListTop(gtx C) int {
	header := a.gitBranchHeaderPx
	if header <= 0 {
		// First frame, before the header could be measured: its Inset 6+4
		// around the 22dp button row.
		header = gtx.Dp(unit.Dp(32))
	}
	return header + gtx.Dp(unit.Dp(1)) // divider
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
	// The rows of this frame. A Shift+Click reads them to turn the range
	// between two indexes into row keys; nothing may modify them below.
	a.gitListRows = rows
	canCommit := !busy && len(conflicted) == 0 && strings.TrimSpace(a.gitSubject.Text()) != "" &&
		(len(staged) > 0 || a.gitAmend)
	// The list starts below the branch header, the divider and the optional
	// feedback block. The context menus are drawn at panel level, so this offset
	// is the anchor that turns a list-local click position into a panel-local
	// menu position. The header height is measured while it lays out and reused
	// on the next frame, so a header that changes height (taller button row,
	// different font) cannot leave the menus anchored to a stale offset.
	listTop := a.gitHeaderPx
	if listTop <= 0 {
		listTop = gtx.Dp(unit.Dp(29))
	} else {
		listTop += gtx.Dp(unit.Dp(1)) // divider
	}
	feedbackLines := 0
	if feedback != "" {
		feedbackLines++
	}
	if errText != "" {
		feedbackLines++
	}
	if a.gitChangesTruncated() {
		feedbackLines++
	}
	if feedbackLines > 0 {
		// One 10sp line plus the block's bottom padding.
		listTop += gtx.Dp(unit.Dp(2 + 15*feedbackLines))
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				d := a.gitHeaderSecondary(gtx, func(gtx C) D {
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
				})
				a.gitHeaderPx = d.Size.Y
				return d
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
				n := a.gitSelCount()
				if n == 0 {
					return D{}
				}
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(12), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
					a.txt(fmt.Sprintf("已选择 %d 项：右键可批量暂存 / 取消暂存 / 丢弃；单击任意行取消选择", n), 9.5, a.ui.Accent, 400).Layout)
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
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(4))} }),
			layout.Rigid(func(gtx C) D { return a.gitAmendToggle(gtx) }),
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
	if row.header {
		rowH := gtx.Dp(unit.Dp(24))
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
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
					return a.gitSmallButton(gtx, fmt.Sprintf("git.section.%s\x00%d", row.label, row.count), row.actionLabel, row.actionEnabled, row.action)
				}),
			)
		})
	}
	ch := row.change
	baseH := gtx.Dp(unit.Dp(26))
	rowWidget := func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, baseH))
		clk := a.overlayAction(gitRowKey(ch, row.staged))
		return clickable(gtx, clk, 0, func(gtx C) D {
			if clickedState(clk) {
				a.gitMenu = false
				a.gitBranchMenu = false
				a.gitHunkMenu = false
				a.gitHeaderMenu = false
				a.gitStashMenu = false
				// A plain click expands the row's diff in place (S1); the floating
				// overlay stays available from the row's context menu. Ctrl/Shift
				// build the multi-selection instead (see git_multiselect.go).
				a.gitRowClicked(row.index, ch, row.staged, clickedModifiers(clk))
			}
			hovered := clk.Hovered()
			bg := color.NRGBA{}
			switch {
			case a.gitRowSelected(ch, row.staged):
				bg = withAlpha(a.ui.Accent, 42)
			case a.gitSelectedPath == ch.Path:
				bg = a.ui.Surface2
			case hovered:
				bg = a.ui.Surface3
			}
			fillRRect(gtx, image.Rect(5, 1, gtx.Constraints.Max.X-6, baseH-1), bg, float32(gtx.Dp(unit.Dp(5))))
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(13))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawTreeFileIcon(gtx, ch.Path, image.Pt(d, d), gitCodeColor(a, ch.Code()))
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
					layout.Rigid(func(gtx C) D { return a.gitStatusBadge(gtx, ch.Code()) }),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
					layout.Flexed(1, func(gtx C) D {
						l := a.txt(ch.DisplayPath(), 11, a.ui.TextDim, 400)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						// Exactly one hover action (S0): stage/unstage. Every
						// other operation stays in the right-click menu.
						// Conflict rows are resolved through that menu; a raw
						// `git add` would mark them resolved without the marker
						// check.
						if row.conflict || !hovered {
							return D{}
						}
						if row.staged {
							return a.gitSmallButton(gtx, "git.unstage."+ch.Path, "取消暂存", !busy,
								func() { a.gitStage(ch.Path, ch.OrigPath, false) })
						}
						return a.gitSmallButton(gtx, "git.stage."+ch.Path, "暂存", !busy,
							func() { a.gitStage(ch.Path, ch.OrigPath, true) })
					}),
				)
			})
		})
	}
	if !a.gitInlineOpen(ch.Path, row.staged) {
		return rowWidget(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(rowWidget),
		layout.Rigid(func(gtx C) D { return a.gitInlineDiffBlock(gtx, ch, row.staged) }),
	)
}

// gitStatusBadge renders the porcelain status code as a small tinted pill.
func (a *App) gitStatusBadge(gtx C, code string) D {
	w := gtx.Dp(unit.Dp(24))
	h := gtx.Dp(unit.Dp(17))
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	if code != "" && code != "?" {
		col := gitCodeColor(a, code)
		fillRRect(gtx, image.Rect(1, 0, w-1, h), withAlpha(col, 30), float32(gtx.Dp(unit.Dp(4))))
	}
	return layout.Center.Layout(gtx, func(gtx C) D {
		return a.txt(code, 9.5, gitCodeColor(a, code), 600).Layout(gtx)
	})
}

// gitAmendToggle is the "amend last commit" checkbox of the commit box. When
// it turns on, the previous commit message is fetched and prefilled (S3).
func (a *App) gitAmendToggle(gtx C) D {
	clk := a.overlayAction("git.amend")
	return clickable(gtx, clk, 0, func(gtx C) D {
		if clickedState(clk) {
			a.toggleGitAmend()
		}
		box := gtx.Dp(unit.Dp(14))
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(box, box))
				fillRRect(gtx, image.Rect(0, 0, box, box), a.ui.Surface3, float32(gtx.Dp(unit.Dp(3))))
				if a.gitAmend {
					fillRRect(gtx, image.Rect(0, 0, box, box), a.ui.Accent, float32(gtx.Dp(unit.Dp(3))))
					layout.Center.Layout(gtx, a.txt("✓", 9.5, a.ui.BgDeep, 700).Layout)
				}
				return D{Size: image.Pt(box, box)}
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
			layout.Rigid(func(gtx C) D {
				col := a.ui.TextDim
				if a.gitAmend {
					col = a.ui.Text
				}
				return a.txt("修订上次提交", 10.5, col, 500).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if !a.gitAmend {
					return D{}
				}
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
					a.txt("将回填上次提交信息", 9.5, a.ui.TextFaint, 400).Layout)
			}),
		)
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
