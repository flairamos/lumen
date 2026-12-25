package app

import (
	"image"

	"gioui.org/layout"
	"gioui.org/unit"
)

// gitCommitDetail is the commit shown in the history panel's detail pane: the
// patch of the selected row, drawn where the floating diff overlay used to
// open. The drawer, and with it the commit list, stays in place.
type gitCommitDetail struct {
	hash    string
	subject string
	lines   []diffLine
	loading bool
}

// openCommitDetail selects a commit in the history list and shows its patch in
// the panel's detail pane. The hash is validated before it reaches git: a row
// is built from `git log` output, but the value travels through state that
// tests and future callers can populate from anywhere.
func (a *App) openCommitDetail(c gitCommit) {
	if c.Hash == "" {
		return
	}
	if !gitHashArgValid(c.Hash) {
		a.gitNotify("无效的提交哈希")
		return
	}
	root := a.gitRepoRoot()
	if root == "" {
		a.status = "当前工作区不是 Git 仓库"
		return
	}
	a.gitHistorySel = c.Hash
	a.gitHistoryMenu = false
	a.gitCommitDetail = gitCommitDetail{
		hash:    c.Hash,
		subject: c.Subject,
		lines:   []diffLine{{Kind: ' ', Text: " 读取提交差异…"}},
		loading: true,
	}
	a.gitCommitDetailSeq++
	seq := a.gitCommitDetailSeq
	a.gitDetailList.ScrollTo(0)
	go func() {
		lines, err := loadCommitDiff(root, c.Hash)
		a.post(func() {
			// Another row was selected while git ran: its answer wins.
			if seq != a.gitCommitDetailSeq {
				return
			}
			if err != nil {
				lines = []diffLine{{Kind: ' ', Text: " 读取失败: " + shortGitError(err)}}
			}
			a.gitCommitDetail.lines = lines
			a.gitCommitDetail.loading = false
			a.invalidateWindow()
		})
	}()
}

// closeCommitDetail hides the detail pane and drops the row selection.
func (a *App) closeCommitDetail() {
	a.resetGitHistorySelection()
}

// resetGitHistorySelection drops the selected row together with its detail
// pane. Every reload that starts the list over (scope, filter, workspace)
// calls it, so the pane can never show a commit the list no longer contains.
func (a *App) resetGitHistorySelection() {
	a.gitHistorySel = ""
	a.gitCommitDetail = gitCommitDetail{}
	a.gitCommitDetailSeq++
}

// gitCommitDetailView is the detail pane: the selected commit's patch, drawn
// with the same rows as the floating diff overlay. "浮层打开" keeps that overlay
// as an explicit action for a patch that needs more room.
func (a *App) gitCommitDetailView(gtx C) D {
	d := a.gitCommitDetail
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8), Top: unit.Dp(5), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						title := "提交 · " + shortCommitHash(d.hash)
						if d.subject != "" {
							title += " · " + d.subject
						}
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(220)))
						return a.txt(title, 11, a.ui.TextDim, 600).Layout(gtx)
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						if !d.loading {
							return D{}
						}
						return a.txt("读取中…", 9.5, a.ui.Accent, 400).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.history.detail.overlay", "浮层打开", true, func() {
							a.openCommitDiff(d.hash, d.subject)
						})
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(4)), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.gitSmallButton(gtx, "git.history.detail.close", "关闭", true, a.closeCommitDetail)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				return a.gitDetailList.Layout(gtx, len(d.lines), func(gtx C, i int) D {
					return a.diffRow(gtx, d.lines[i])
				})
			})
		}),
	)
}
