package app

import (
	"image"
	"runtime"

	"gioui.org/layout"
	"gioui.org/unit"
)

const (
	lumenVersion = "1.1.0"
	lumenRepoURL = "https://github.com/flairamos/lumen"
)

// aboutOverlay is the About Lumen card. It is deliberately a normal modal
// overlay so it participates in the same backdrop/Esc/close handling as the
// other panels.
func (a *App) aboutOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(560)), sz.X-gtx.Dp(unit.Dp(60)))
	h := min(gtx.Dp(unit.Dp(448)), sz.Y-gtx.Dp(unit.Dp(64)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(12), Top: unit.Dp(14), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("关于", unit.Sp(15), a.ui.Text, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkAboutClose, "×", 16, a.ui.TextFaint, func() { a.showAbout = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(28), Right: unit.Dp(24), Top: unit.Dp(6), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return fixedSize(gtx, 76, 76, func(gtx C) D {
								a.drawLogomarkBadge(gtx, image.Pt(gtx.Dp(76), gtx.Dp(76)))
								return D{Size: image.Pt(gtx.Dp(76), gtx.Dp(76))}
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(18), 0)} }),
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(a.txt("Lumen", unit.Sp(26), a.ui.Text, 600).Layout),
										layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
										layout.Rigid(func(gtx C) D { return a.badge(gtx, "v"+lumenVersion, a.ui.Accent) }),
									)
								}),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Top: unit.Dp(4)}.Layout(gtx,
										a.txt("Go 语言专用桌面编辑器", 12, a.ui.TextDim, 500).Layout)
								}),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Top: unit.Dp(3)}.Layout(gtx,
										a.txt("一束光被整形之后，只需要照亮正在发生的那一处。", 10, a.ui.TextFaint, 400).Layout)
								}),
							)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(26), Right: unit.Dp(26), Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(a.aboutRow("Go 运行时", runtime.Version())),
						layout.Rigid(a.aboutRow("构建", "Go + Gio · 无 CGO")),
						layout.Rigid(a.aboutRow("平台", runtime.GOOS+" / "+runtime.GOARCH)),
						layout.Rigid(a.aboutPathRow("GOBIN", goBinDir())),
						layout.Rigid(a.aboutPathRow("GOPATH", goPathRoot())),
						layout.Rigid(a.aboutPathRow("状态缓存", lumenStateDir())),
					)
				})
			}),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(w, 0)} }),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22), Top: unit.Dp(6), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.linkButton(gtx, "about.repo", "打开仓库", func() { shellOpen(lumenRepoURL) })
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.linkButton(gtx, "about.gobin", "打开 GOBIN", func() { shellOpen(goBinDir()) })
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(a.txt("为正在发生的那一处而做", 10, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// aboutRow is a label/value line with a fixed label column.
func (a *App) aboutRow(label, value string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(74))
					return a.txt(label, 11.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D {
					return a.txt(value, 11.5, a.ui.TextDim, 500).Layout(gtx)
				}),
			)
		})
	}
}

// aboutPathRow shows a managed directory with an "open" affordance.
func (a *App) aboutPathRow(label, path string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(74))
					return a.txt(label, 11.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D {
					display := path
					if display == "" {
						display = "未配置"
					}
					return a.txt(display, 10.5, a.ui.TextDim, 400).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if path == "" {
						return D{}
					}
					return a.linkButton(gtx, "about.open:"+label, "打开", func() { shellOpen(path) })
				}),
			)
		})
	}
}
