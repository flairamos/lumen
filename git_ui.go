package main

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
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

func (a *App) gitOverlayView(gtx C) D {
	a.ensureGitLoaded()
	repo, root, branch, changes, errText := a.gitSnapshot()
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
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawGitIcon(gtx, image.Pt(d, d), a.ui.Accent)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
					layout.Rigid(a.txt(branch, 12, a.ui.Text, 500).Layout),
					layout.Flexed(1, flexFill),
					layout.Rigid(a.txt(fmt.Sprintf("%d 个更改", len(changes)), 10.5, a.ui.TextFaint, 400).Layout),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if errText == "" {
				return D{}
			}
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(4)}.Layout(gtx,
				a.txt(errText, 10.5, a.ui.Warn, 400).Layout)
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			if len(changes) == 0 {
				return layout.Center.Layout(gtx, a.txt("工作区干净", 12, a.ui.TextFaint, 400).Layout)
			}
			return a.treeList.Layout(gtx, len(changes), func(gtx C, i int) D {
				ch := changes[i]
				clk := a.ensurePalClick(5000 + i)
				return clickable(gtx, clk, 0, func(gtx C) D {
					if clickedState(clk) {
						full := filepath.Join(root, ch.Path)
						a.openFile(full)
						a.showDrawer = false
					}
					sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(28)))
					gtx.Constraints = layout.Exact(sz)
					bg := color.NRGBA{}
					if clk.Hovered() {
						bg = a.ui.Surface3
					}
					fillRRect(gtx, image.Rect(4, 1, sz.X-4, sz.Y-1), bg, float32(gtx.Dp(unit.Dp(6))))
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.Y = sz.Y
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								code := strings.TrimSpace(ch.Code)
								if code == "" {
									code = "?"
								}
								return a.txt(code, 10.5, gitCodeColor(a, ch.Code), 600).Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
							layout.Flexed(1, func(gtx C) D {
								return a.txt(ch.Path, 11.5, a.ui.TextDim, 400).Layout(gtx)
							}),
						)
					})
				})
			})
		}),
	)
}
