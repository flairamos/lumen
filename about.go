package main

import (
	"image"

	"gioui.org/layout"
	"gioui.org/unit"
)

const lumenVersion = "1.0.0"

// aboutOverlay is the About Lumen card. It stays a normal modal overlay so it
// participates in the same backdrop/Esc/close handling as the other panels.
func (a *App) aboutOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(480)), sz.X-gtx.Dp(unit.Dp(60)))
	h := min(gtx.Dp(unit.Dp(430)), sz.Y-gtx.Dp(unit.Dp(100)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(8), Top: unit.Dp(8), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("关于", 12, a.ui.TextDim, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkAboutClose, "×", 14, a.ui.TextFaint, func() { a.showAbout = false })
						}),
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Center.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return fixedSize(gtx, 54, 54, func(gtx C) D {
								a.drawDiamond(gtx, image.Pt(gtx.Dp(54), gtx.Dp(54)), a.ui.Accent)
								return D{Size: image.Pt(gtx.Dp(54), gtx.Dp(54))}
							})
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, a.txt("Lumen", 24, a.ui.Text, 600).Layout)
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, a.txt("一束光被整形之后，只需要照亮正在发生的那一处。", 11.5, a.ui.TextFaint, 400).Layout)
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, a.txt("轻量、专注的 Go 桌面代码编辑器", 11, a.ui.TextDim, 400).Layout)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(24), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(a.aboutRow("版本", "v"+lumenVersion)),
						layout.Rigid(a.aboutRow("构建", "Go + Gio")),
						layout.Rigid(a.aboutRow("平台", "Windows")),
						layout.Rigid(a.aboutRow("仓库", "github.com/flairamos/lumen")),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(24), Top: unit.Dp(4), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("© 2026 Lumen", 10.5, a.ui.TextFaint, 400).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(a.txt("为正在发生的那一处而做", 10.5, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) aboutRow(label, value string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(68))
					return a.txt(label, 11.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Rigid(a.txt(value, 11.5, a.ui.TextDim, 400).Layout),
			)
		})
	}
}
