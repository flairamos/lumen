package app

import (
	"fmt"

	"gioui.org/layout"
	"gioui.org/unit"
)

// saveConflictOverlay asks before overwriting a file that changed on disk
// after it was opened or last saved. Silent last-writer-wins was a real data
// loss path: an external formatter/checkout could be overwritten by Ctrl+S.
//
// Every conflicting file is listed: "save all" used to report only the first
// one and then overwrite the rest without ever showing them to the user.
func (a *App) saveConflictOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	conflicts := a.saveConflictTabs
	if len(conflicts) == 0 && a.saveConflictTab != nil {
		conflicts = []*Tab{a.saveConflictTab}
	}
	w := min(gtx.Dp(unit.Dp(560)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(190))
	if len(conflicts) > 1 {
		h = gtx.Dp(unit.Dp(190) + unit.Dp(18)*unit.Dp(min(len(conflicts), 6)))
	}
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	name := "当前文件"
	if a.saveConflictTab != nil {
		name = a.saveConflictTab.Name()
	}
	headline := fmt.Sprintf("%s 在 Lumen 之外被修改。覆盖会丢失磁盘上的新内容。", name)
	if len(conflicts) > 1 {
		headline = fmt.Sprintf("%d 个文件在 Lumen 之外被修改。覆盖会丢失磁盘上的新内容。", len(conflicts))
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(15), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("文件已在外部修改", 14, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(8)}.Layout(gtx,
					a.txt(headline, 12, a.ui.TextDim, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				if len(conflicts) == 0 {
					return D{}
				}
				// List the conflicting files so the user can see exactly what
				// the confirmation will overwrite.
				shown := min(len(conflicts), 6)
				rows := make([]layout.FlexChild, 0, shown)
				for _, t := range conflicts[:shown] {
					tab := t
					rows = append(rows, layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(2)}.Layout(gtx,
							a.txt(tab.Path, 10, a.ui.TextFaint, 400).Layout)
					}))
				}
				if len(conflicts) > shown {
					rows = append(rows, layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(2)}.Layout(gtx,
							a.txt(fmt.Sprintf("…另有 %d 个文件", len(conflicts)-shown), 10, a.ui.TextFaint, 400).Layout)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "save.conflict.cancel", "取消", false, func() {
								a.showSaveConflict = false
								a.saveConflictTab = nil
								a.saveConflictTabs = nil
								a.saveConflictAll = false
								a.status = "已取消保存"
								a.focusEditor()
							})
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "save.conflict.overwrite", "覆盖磁盘内容", true, a.confirmSaveConflict)
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
