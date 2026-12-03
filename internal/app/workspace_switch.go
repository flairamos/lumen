package app

import (
	"fmt"
	"image"

	"gioui.org/layout"
	"gioui.org/unit"
)

// workspaceConfirmOverlay asks what to do with dirty buffers when the user
// opens another folder. The old path refused the switch with a status line and
// the only alternative (welcome screen) silently closed all tabs.
func (a *App) workspaceConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(540)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(196))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	n := 0
	for _, tab := range a.allTabs() {
		if tab != nil && tab.Dirty {
			n++
		}
	}
	name := a.pendingWorkspace
	if name == "" {
		name = "新工作区"
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(15), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("切换工作区", 14, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(4)}.Layout(gtx,
					a.txt(fmt.Sprintf("还有 %d 个文件未保存。切换到", n), 12, a.ui.TextDim, 400).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					l := a.txt(name, 10.5, a.ui.TextFaint, 400)
					l.MaxLines = 2
					return l.Layout(gtx)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "workspace.switch.cancel", "取消", false, a.cancelWorkspaceSwitch)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "workspace.switch.discard", "放弃更改", true, a.confirmWorkspaceSwitchDiscard)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "workspace.switch.save", "保存全部并切换", false, a.confirmWorkspaceSwitchSave)
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
