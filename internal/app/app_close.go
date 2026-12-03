package app

import (
	"fmt"
	"image"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/unit"
)

// requestAppClose is the close-button path. Unlike tab close, quitting must
// protect every dirty buffer at once; silently discarding them was the largest
// data-loss risk in the old window shell.
func (a *App) requestAppClose() {
	if a.showAppCloseConfirm {
		return
	}
	if !a.anyDirty() {
		a.closeWindowNow()
		return
	}
	a.showAppCloseConfirm = true
}

func (a *App) closeWindowNow() {
	if a.win != nil {
		a.win.Perform(system.ActionClose)
	}
}

func (a *App) appCloseConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(470)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(172))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	n := 0
	for _, tab := range a.allTabs() {
		if tab != nil && tab.Dirty {
			n++
		}
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(16), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("退出 Lumen", 14, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(14)}.Layout(gtx,
					a.txt(fmt.Sprintf("%s%d%s", trText("还有 "), n, trText("个文件未保存，退出前要保存吗？")), 12, a.ui.TextDim, 400).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "app.close.cancel", "取消", false, func() {
								a.showAppCloseConfirm = false
								a.focusEditor()
							})
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "app.close.discard", "不保存退出", true, func() {
								// The user explicitly discarded the buffers; do not
								// resurrect them as crash drafts on the next launch.
								for _, tab := range a.allTabs() {
									if tab != nil {
										tab.Dirty = false
									}
								}
								a.showAppCloseConfirm = false
								a.closeWindowNow()
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "app.close.save", "保存并退出", false, func() {
								a.saveAll()
								if a.anyDirty() {
									a.status = "保存失败，未退出"
									return
								}
								a.showAppCloseConfirm = false
								a.closeWindowNow()
							})
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}
