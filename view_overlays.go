package main

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// overlayLayer draws the scrim and the active floating card, above the editor.
func (a *App) overlayLayer(gtx C) D {
	if !a.anyOverlay() {
		return D{Size: gtx.Constraints.Max}
	}
	sz := gtx.Constraints.Max
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			if clickedState(&a.clkBackdrop) {
				a.closeTopOverlay()
			}
			dim := a.showPalette || a.showSettings || a.showKeys || a.showWorkspace || a.showAbout
			return a.clkBackdrop.Layout(gtx, func(gtx C) D {
				if dim {
					fillMax(gtx, color.NRGBA{A: 70})
				}
				return D{Size: sz}
			})
		}),
		layout.Stacked(func(gtx C) D { return a.overlayCards(gtx) }),
	)
}

func (a *App) anyOverlay() bool {
	return a.showTree || a.showPalette || a.showSearch || a.showSettings || a.showKeys || a.showWorkspace || a.showAbout || a.showHover || a.showDrawer
}

func (a *App) overlayCards(gtx C) D {
	sz := gtx.Constraints.Max
	switch {
	case a.showPalette:
		return a.paletteOverlay(gtx)
	case a.showTree:
		return a.treeOverlay(gtx)
	case a.showSearch:
		return a.searchOverlay(gtx)
	case a.showSettings:
		return a.settingsOverlay(gtx)
	case a.showKeys:
		return a.keysOverlay(gtx)
	case a.showWorkspace:
		return a.workspaceOverlay(gtx)
	case a.showAbout:
		return a.aboutOverlay(gtx)
	case a.showHover:
		return a.hoverOverlayView(gtx)
	case a.showDrawer:
		return a.drawerOverlay(gtx)
	}
	return D{Size: sz}
}

// --- tree -----------------------------------------------------------------

func (a *App) treeOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	// Like the prototype, the card hugs its content and only caps at 440dp.
	cardH := gtx.Dp(unit.Dp(40)) + gtx.Dp(unit.Dp(26)) + len(a.treeRows)*gtx.Dp(unit.Dp(26))
	if cardH > gtx.Dp(unit.Dp(440)) {
		cardH = gtx.Dp(unit.Dp(440))
	}
	if maxH := sz.Y - gtx.Dp(unit.Dp(162)); cardH > maxH {
		cardH = maxH
	}
	if cardH < gtx.Dp(unit.Dp(120)) {
		cardH = gtx.Dp(unit.Dp(120))
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(40))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.Y = 0
						return layout.Inset{Left: unit.Dp(15)}.Layout(gtx, a.txt("工作区", 10.5, a.ui.TextFaint, 600).Layout)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(9), 0)} }),
					layout.Rigid(func(gtx C) D { return a.treeCountBadge(gtx) }),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
							return a.iconButton(gtx, &a.clkTreeClose, "×", 14, a.ui.TextFaint, func() { a.showTree = false })
						})
					}),
				)
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					if len(a.treeRows) == 0 {
						return layout.Center.Layout(gtx, a.txt("未打开工作区", 12, a.ui.TextFaint, 400).Layout)
					}
					return a.treeList.Layout(gtx, len(a.treeRows), func(gtx C, i int) D {
						return a.treeRow(gtx, a.treeRows[i])
					})
				})
			}),
		)
	}
	x, y := gtx.Dp(unit.Dp(12)), gtx.Dp(unit.Dp(100))
	w := gtx.Dp(unit.Dp(300))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, cardH))
		return a.card(gtx, content, layout.UniformInset(0), unit.Dp(14), a.ui.Surface, a.ui.Line)
	})
}

// treeCountBadge paints the small "N 个文件" pill in the tree header.
func (a *App) treeCountBadge(gtx C) D {
	label := fmt.Sprintf("%d 个文件", a.workspaceFileCount)
	if a.workspaceFileCount == 0 {
		label = "0 个文件"
	}
	orig := gtx.Constraints
	gtx.Constraints.Min = image.Point{}
	rec := op.Record(gtx.Ops)
	dims := a.txt(label, 10.5, a.ui.TextFaint, 400).Layout(gtx)
	call := rec.Stop()
	gtx.Constraints = orig
	padX, padY := gtx.Dp(unit.Dp(7)), gtx.Dp(unit.Dp(1))
	w, h := dims.Size.X+2*padX, dims.Size.Y+2*padY
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillRRect(gtx, image.Rect(0, 0, w, h), a.ui.Surface3, float32(h)/2)
	st := op.Offset(image.Pt(padX, (h-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	return D{Size: image.Pt(w, h)}
}

func (a *App) treeRow(gtx C, r treeRow) D {
	clk := a.treeClick(r.Path)
	active, dirty := false, false
	if !r.Dir {
		for i, tab := range a.tabs {
			if tab.Path == r.Path {
				dirty = tab.Dirty
				active = i == a.active
				break
			}
		}
	}
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.treeRowClicked(r)
		}
		bg := color.NRGBA{}
		if active {
			bg = a.ui.AccentSoft
		} else if clk.Hovered() {
			bg = a.ui.Surface3
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(26)))
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
		indent := r.Depth * 13
		if indent > 260 {
			indent = 260
		}
		layout.Inset{Left: unit.Dp(float32(indent) + 8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = sz.Y
			col := a.ui.TextDim
			if active {
				col = a.ui.Accent
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(12))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					if r.Dir {
						if r.Expanded {
							a.drawChevron(gtx, image.Pt(d, d), a.ui.TextFaint)
						} else {
							a.drawChevronRight(gtx, image.Pt(d, d), a.ui.TextFaint)
						}
					}
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(14))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					iconCol := a.ui.TextFaint
					if active {
						iconCol = a.ui.Accent
					}
					if r.Dir {
						a.drawFolderIcon(gtx, image.Pt(d, d), iconCol, r.Expanded)
					} else {
						a.drawTreeFileIcon(gtx, r.Path, image.Pt(d, d), iconCol)
					}
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.txt(r.Name, 12.5, col, 400).Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					if !dirty {
						return D{Size: image.Pt(0, 0)}
					}
					d := gtx.Dp(unit.Dp(7))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
					return D{Size: image.Pt(d, d)}
				}),
			)
		})
		return D{Size: sz}
	})
}

func (a *App) drawFolderIcon(gtx C, sz image.Point, col color.NRGBA, open bool) {
	w, h := float32(sz.X), float32(sz.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	if open {
		p.MoveTo(f32.Pt(w*0.12, h*0.34))
		p.LineTo(f32.Pt(w*0.38, h*0.34))
		p.LineTo(f32.Pt(w*0.48, h*0.46))
		p.LineTo(f32.Pt(w*0.88, h*0.46))
		p.LineTo(f32.Pt(w*0.82, h*0.80))
		p.LineTo(f32.Pt(w*0.18, h*0.80))
	} else {
		p.MoveTo(f32.Pt(w*0.14, h*0.30))
		p.LineTo(f32.Pt(w*0.40, h*0.30))
		p.LineTo(f32.Pt(w*0.50, h*0.42))
		p.LineTo(f32.Pt(w*0.86, h*0.42))
		p.LineTo(f32.Pt(w*0.86, h*0.80))
		p.LineTo(f32.Pt(w*0.14, h*0.80))
		p.Close()
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.25}.Op())
}

func (a *App) drawTreeFileIcon(gtx C, path string, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w*0.28, h*0.14))
	p.LineTo(f32.Pt(w*0.62, h*0.14))
	p.LineTo(f32.Pt(w*0.76, h*0.30))
	p.LineTo(f32.Pt(w*0.76, h*0.86))
	p.LineTo(f32.Pt(w*0.28, h*0.86))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.25}.Op())
	var fold clip.Path
	fold.Begin(gtx.Ops)
	fold.MoveTo(f32.Pt(w*0.62, h*0.14))
	fold.LineTo(f32.Pt(w*0.62, h*0.30))
	fold.LineTo(f32.Pt(w*0.76, h*0.30))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: fold.End(), Width: 1.15}.Op())
}

// --- palette --------------------------------------------------------------

func (a *App) paletteOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	if a.palInput.Text() != a.palQuery {
		a.palQuery = a.palInput.Text()
		a.refreshPalette()
	}
	w := min(gtx.Dp(unit.Dp(660)), sz.X-gtx.Dp(unit.Dp(48)))
	top := int(float32(sz.Y) * 0.16)
	if top < gtx.Dp(unit.Dp(80)) {
		top = gtx.Dp(unit.Dp(80))
	}
	h := min(gtx.Dp(unit.Dp(560)), sz.Y-top-gtx.Dp(unit.Dp(48)))
	if h < gtx.Dp(unit.Dp(280)) {
		h = gtx.Dp(unit.Dp(280))
	}
	x := (sz.X - w) / 2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(12), Top: unit.Dp(13), Bottom: unit.Dp(13)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(unit.Dp(16))
							gtx.Constraints = layout.Exact(image.Pt(d, d))
							// Optical nudge: the magnifier ring sits a hair high
							// against the editor placeholder baseline.
							st := op.Offset(image.Pt(0, gtx.Dp(unit.Dp(1)))).Push(gtx.Ops)
							a.drawSearchIcon(gtx, image.Pt(d, d), a.ui.Accent)
							st.Pop()
							return D{Size: image.Pt(d, d)}
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(24))
							style := material.Editor(a.th, &a.palInput, trText("搜索文件、命令或设置…"))
							style.TextSize = unit.Sp(14.5)
							style.Color = a.ui.Text
							style.HintColor = a.ui.TextFaint
							style.SelectionColor = a.ui.SelectionBg
							return style.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(unit.Dp(30))
							gtx.Constraints = layout.Exact(image.Pt(d, gtx.Dp(unit.Dp(21))))
							fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
							strokeRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y), a.ui.Line, float32(gtx.Dp(unit.Dp(5))))
							return layout.Center.Layout(gtx, a.txt("Esc", 10, a.ui.TextFaint, 500).Layout)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				if len(a.palItems) == 0 {
					return layout.Center.Layout(gtx, a.txt("没有匹配项", 12.5, a.ui.TextFaint, 400).Layout)
				}
				return layout.Inset{Left: unit.Dp(7), Right: unit.Dp(7), Top: unit.Dp(7), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx C) D {
					return a.palList.Layout(gtx, len(a.palItems), func(gtx C, i int) D {
						return a.paletteGroupedRow(gtx, i)
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(30))
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("↑↓ 选择", 11, a.ui.TextFaint, 400).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(14), 0)} }),
						layout.Rigid(a.txt("Enter 执行", 11, a.ui.TextFaint, 400).Layout),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(14), 0)} }),
						layout.Rigid(a.txt("Esc 关闭", 11, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
		)
	}
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, top), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return a.card(gtx, content, layout.UniformInset(0), unit.Dp(16), a.ui.Surface2, a.ui.Line)
	})
}

func (a *App) paletteGroupedRow(gtx C, i int) D {
	it := a.palItems[i]
	startGroup := i == 0 || a.palItems[i-1].Category != it.Category
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if !startGroup {
				return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Left: unit.Dp(9), Right: unit.Dp(9), Top: unit.Dp(9), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
				return a.txt(it.Category, 10, a.ui.TextFaint, 600).Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.paletteRow(gtx, i, it) }),
	)
}

func (a *App) paletteRow(gtx C, i int, it palItem) D {
	clk := a.ensurePalClick(i)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.palSel = i
			a.runPaletteSelection()
			return D{Size: image.Pt(0, 0)}
		}
		bg := color.NRGBA{}
		if i == a.palSel {
			bg = a.ui.AccentSoft
		} else if clk.Hovered() {
			bg = a.ui.Surface3
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(34)))
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(8))))
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = sz.Y
			col := a.ui.TextDim
			iconCol := a.ui.TextFaint
			if i == a.palSel {
				col = a.ui.Text
				iconCol = a.ui.Accent
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(15))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawMenuIcon(gtx, paletteIconFor(it), image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
				layout.Flexed(1, func(gtx C) D { return a.txt(it.Label, 13, col, 400).Layout(gtx) }),
				layout.Rigid(func(gtx C) D {
					if it.Detail == "" {
						return D{Size: image.Pt(0, 0)}
					}
					return a.txt(it.Detail, 10.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
			)
		})
		return D{Size: sz}
	})
}

func paletteCategoryRank(category string) int {
	switch category {
	case "编辑":
		return 0
	case "视图":
		return 1
	case "文件":
		return 2
	case "工作区":
		return 3
	case "外观":
		return 4
	case "工具":
		return 5
	default:
		return 9
	}
}

func paletteIconFor(it palItem) string {
	switch it.Category {
	case "文件":
		return "files"
	}
	switch it.Label {
	case "新建文件…":
		return "plus"
	case "保存文件":
		return "save"
	case "格式化文档":
		return "code"
	case "关闭当前标签页":
		return "x"
	case "工作区文件树", "工作区菜单", "打开文件夹…", "切换工作区…":
		return "files"
	case "关闭工作区":
		return "x"
	case "跨文件搜索", "在文件中搜索":
		return "search"
	case "打开设置":
		return "sliders"
	case "关于 Lumen":
		return "info"
	case "键盘快捷方式":
		return "panel"
	case "切换深色/浅色主题":
		return "sun"
	case "问题面板":
		return "alert"
	case "Go 质量检测":
		return "check"
	case "终端":
		return "terminal"
	case "悬停信息":
		return "info"
	case "转到定义":
		return "code"
	default:
		return "dot"
	}
}
func (a *App) ensurePalClick(i int) *widget.Clickable {
	for len(a.palClicks) <= i {
		a.palClicks = append(a.palClicks, widget.Clickable{})
	}
	return &a.palClicks[i]
}

func (a *App) cardAtPx(gtx C, x, y, w, h int, content layout.Widget) D {
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return a.card(gtx, content, layout.UniformInset(0), unit.Dp(14), a.ui.Surface2, a.ui.Line)
	})
}

// --- search ---------------------------------------------------------------

func (a *App) searchOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	if a.searchInput.Text() != a.searchQuery {
		a.runSearch()
	}
	w := min(gtx.Dp(unit.Dp(760)), sz.X-gtx.Dp(unit.Dp(60)))
	h := min(gtx.Dp(unit.Dp(560)), sz.Y-gtx.Dp(unit.Dp(140)))
	x := (sz.X - w) / 2
	y := gtx.Dp(unit.Dp(90))
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(10), Top: unit.Dp(10), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return a.txt("搜索", 12, a.ui.TextDim, 600).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
						layout.Flexed(1, func(gtx C) D { return a.textField(gtx, &a.searchInput, "在所有文件中搜索…", 32, 8) }),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkSearchClose, "×", 14, a.ui.TextFaint, func() { a.showSearch = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				if len(a.searchHits) == 0 {
					return layout.Center.Layout(gtx, a.txt("输入关键词开始搜索", 12, a.ui.TextFaint, 400).Layout)
				}
				return a.searchList.Layout(gtx, len(a.searchHits), func(gtx C, i int) D {
					h := a.searchHits[i]
					clk := a.ensurePalClick(1000 + i)
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(clk) {
							a.openSearchHit(h)
						}
						bg := color.NRGBA{}
						if clk.Hovered() {
							bg = a.ui.Surface3
						}
						sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(42)))
						gtx.Constraints = layout.Exact(sz)
						fillRRect(gtx, image.Rect(6, 1, sz.X-6, sz.Y-1), bg, float32(gtx.Dp(unit.Dp(6))))
						return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return hstack(unit.Dp(8),
										a.txt(a.rel(h.Path), 11, a.ui.Accent, 500).Layout,
										a.txt(fmt.Sprintf("%d:%d", h.Line, h.Col), 10.5, a.ui.TextFaint, 400).Layout,
									)(gtx)
								}),
								layout.Rigid(func(gtx C) D {
									return a.mono(strings.TrimSpace(h.Text), 11.5, a.ui.TextDim).Layout(gtx)
								}),
							)
						})
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
					label := fmt.Sprintf("%d 个结果", len(a.searchHits))
					if a.searchEngine != "" {
						label += " · " + a.searchEngine
					}
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(a.txt(label, 10.5, a.ui.TextFaint, 400).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(a.txt("Enter 打开首个结果 · Esc 关闭", 10.5, a.ui.TextFaint, 400).Layout),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// --- settings -------------------------------------------------------------

func (a *App) settingsOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(880)), sz.X-gtx.Dp(unit.Dp(48)))
	h := min(int(float32(sz.Y)*0.82), gtx.Dp(unit.Dp(720)))
	x := (sz.X - w) / 2
	y := (sz.Y - h) / 2
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("设置", 13, a.ui.Text, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkSettingsClose, "×", 14, a.ui.TextFaint, func() { a.showSettings = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return materialList(gtx, &a.settingsList, a.settingsRows())
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// settingsRows builds the read/write settings rows.
func (a *App) settingsRows() []layout.Widget {
	ui := a.ui
	row := func(label string, value layout.Widget) layout.Widget {
		return func(gtx C) D {
			sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(38)))
			gtx.Constraints = layout.Exact(sz)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(140))
					// The row is exactly 40dp tall; do not pass that down as the
					// label minimum or the text sticks to the top of the box.
					gtx.Constraints.Min.Y = 0
					return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, a.txtRaw(label, 12, ui.TextDim, 400).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.Y = 0
					return value(gtx)
				}),
			)
		}
	}
	section := func(title string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: unit.Dp(20), Top: unit.Dp(12), Bottom: unit.Dp(3)}.Layout(gtx,
				a.txt(title, 10.5, ui.TextFaint, 600).Layout)
		}
	}
	darkClk, lightClk := &a.clkThemeDark, &a.clkThemeLight
	themeVal := func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.segment(gtx, darkClk, "深色", a.settings.Theme != "light", func() {
					a.settings.Theme = "dark"
					a.applyTheme()
					_ = saveSettings(a.setPath, a.settings)
				})
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
			layout.Rigid(func(gtx C) D {
				return a.segment(gtx, lightClk, "浅色", a.settings.Theme == "light", func() {
					a.settings.Theme = "light"
					a.applyTheme()
					_ = saveSettings(a.setPath, a.settings)
				})
			}),
		)
	}
	fontVal := func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.stepButton(gtx, "font.minus", "−", func() {
					if a.settings.FontSize > 9 {
						a.settings.FontSize--
						a.applyEditorSettings()
						_ = saveSettings(a.setPath, a.settings)
					}
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx,
					a.txtRaw(fmt.Sprintf("%d px", a.settings.FontSize), 12, a.ui.Text, 500).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return a.stepButton(gtx, "font.plus", "+", func() {
					if a.settings.FontSize < 32 {
						a.settings.FontSize++
						a.applyEditorSettings()
						_ = saveSettings(a.setPath, a.settings)
					}
				})
			}),
		)
	}
	return []layout.Widget{
		section("外观"),
		row("语言", func(gtx C) D {
			langZh := a.settings.Language != "en"
			set := func(lang string) {
				if a.settings.Language == lang {
					return
				}
				a.settings.Language = lang
				setUILanguage(lang)
				_ = saveSettings(a.setPath, a.settings)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.segment(gtx, a.overlayAction("lang.zh"), "中文", langZh, func() { set("zh") })
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.segment(gtx, a.overlayAction("lang.en"), "English", !langZh, func() { set("en") })
				}),
			)
		}),
		row("主题", themeVal),
		row("强调色", a.accentSwatches()),
		section("编辑器"),
		row("字体大小", fontVal),
		row("Tab 宽度", func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.stepButton(gtx, "tab.minus", "−", func() {
						if a.settings.TabSize > 1 {
							a.settings.TabSize--
							a.applyEditorSettings()
							_ = saveSettings(a.setPath, a.settings)
						}
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx,
						a.txtRaw(fmt.Sprintf("%d", a.settings.TabSize), 12, ui.Text, 500).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					return a.stepButton(gtx, "tab.plus", "+", func() {
						if a.settings.TabSize < 8 {
							a.settings.TabSize++
							a.applyEditorSettings()
							_ = saveSettings(a.setPath, a.settings)
						}
					})
				}),
			)
		}),
		row("显示行号", a.settingsSwitch("lineNumbers", &a.settings.LineNumbers, func() { a.rebuildEditors() })),
		row("自动换行", a.settingsSwitch("wordWrap", &a.settings.WordWrap, a.applyEditorSettings)),
		row("保存时格式化", a.settingsSwitch("formatOnSave", &a.settings.FormatOnSave, nil)),
		row("保存时质量检测", a.settingsSwitch("qualityOnSave", &a.settings.QualityOnSave, nil)),
		section("工具"),
		row("gopls", func(gtx C) D {
			return a.txtRaw(emptyAs(a.settings.GoplsPath, "自动探测"), 12, ui.TextFaint, 400).Layout(gtx)
		}),
		row("dlv", func(gtx C) D {
			return a.txtRaw(emptyAs(a.settings.DlvPath, "自动探测"), 12, ui.TextFaint, 400).Layout(gtx)
		}),
		row("ripgrep", func(gtx C) D {
			return a.txtRaw(emptyAs(a.settings.RipgrepPath, "自动探测"), 12, ui.TextFaint, 400).Layout(gtx)
		}),
		row("终端 shell", func(gtx C) D { return a.txtRaw(a.settings.TerminalShell, 12, ui.TextFaint, 400).Layout(gtx) }),
		section("配置"),
		row("settings.json", func(gtx C) D {
			return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, a.txtRaw(a.rel(a.setPath)+" · 自动同步", 11, ui.TextFaint, 400).Layout)
		}),
	}
}

func (a *App) segment(gtx C, clk *widget.Clickable, label string, active bool, fn func()) D {
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(54)), gtx.Dp(unit.Dp(26)))
		gtx.Constraints = layout.Exact(sz)
		bg := a.ui.Surface3
		col := a.ui.TextDim
		if active {
			bg = a.ui.AccentSoft
			col = a.ui.Accent
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
		layout.Center.Layout(gtx, a.txtRaw(label, 11.5, col, 500).Layout)
		return D{Size: sz}
	})
}

func (a *App) accentSwatches() layout.Widget {
	accents := []string{"#f0b03c", "#4fd1c5", "#f2758a", "#7aa2f7", "#8fbf6b"}
	return func(gtx C) D {
		return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, func(gtx C) D {
			clicks := make([]layout.FlexChild, 0, len(accents)*2)
			for i, hex := range accents {
				hex := hex
				idx := i
				if idx > 0 {
					clicks = append(clicks, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }))
				}
				clicks = append(clicks, layout.Rigid(func(gtx C) D {
					clk := a.overlayAction("swatch." + hex)
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(clk) {
							a.settings.Accent = hex
							a.applyTheme()
							_ = saveSettings(a.setPath, a.settings)
						}
						sz := gtx.Dp(unit.Dp(16))
						gtx.Constraints = layout.Exact(image.Pt(sz, sz))
						c, _, _ := nrgbHex(hex)
						paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(sz, sz)}.Op(gtx.Ops))
						if a.settings.Accent == hex {
							strokeRRect(gtx, image.Rect(0, 0, sz, sz), a.ui.Text, float32(sz)/2)
						}
						return D{Size: image.Pt(sz, sz)}
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, clicks...)
		})
	}
}

func (a *App) stepButton(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(26)), gtx.Dp(unit.Dp(26)))
		gtx.Constraints = layout.Exact(sz)
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(7))))
		layout.Center.Layout(gtx, func(gtx C) D {
			l := a.txtRaw(label, 13, a.ui.TextDim, 500)
			l.Font = font.Font{Typeface: uiFace}
			return l.Layout(gtx)
		})
		return D{Size: sz}
	})
}

// --- keys -----------------------------------------------------------------

func (a *App) keysOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(680)), sz.X-gtx.Dp(unit.Dp(60)))
	h := min(gtx.Dp(unit.Dp(560)), sz.Y-gtx.Dp(unit.Dp(120)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	rows := [][2]string{
		{"命令面板", "F1 / Ctrl+Shift+P"},
		{"工作区文件树", "Ctrl+Shift+E"},
		{"跨文件搜索", "Ctrl+Shift+F"},
		{"问题面板", "Ctrl+Shift+J"},
		{"终端 / 底部面板", "Ctrl+`"},
		{"保存 / 关闭标签页", "Ctrl+S / Ctrl+W"},
		{"设置 / 键盘快捷键", "Ctrl+, / Ctrl+Alt+K"},
		{"打开文件夹 / 切换工作区", "Ctrl+O / Ctrl+Shift+O"},
		{"格式化文档", "Shift+Alt+F"},
		{"质量检测", "Ctrl+Shift+Q"},
		{"折叠 / 展开代码块", "Ctrl+Shift+[ / Ctrl+Shift+]"},
		{"跳转定义 / 悬停信息", "F12 / Alt+H"},
		{"启动调试 / 停止调试", "F5 / Shift+F5"},
		{"断点 / 步过 / 步入 / 步出", "F9 / F10 / F11 / Shift+F11"},
		{"关闭浮层", "Esc"},
	}
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("键盘快捷键", 13, a.ui.Text, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkKeysClose, "×", 14, a.ui.TextFaint, func() { a.showKeys = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				children := make([]layout.Widget, 0, len(rows))
				for _, r := range rows {
					label, key := r[0], r[1]
					children = append(children, func(gtx C) D {
						sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(34)))
						gtx.Constraints = layout.Exact(sz)
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, a.txt(label, 12, a.ui.TextDim, 400).Layout)
							}),
							layout.Flexed(1, flexFill),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Right: unit.Dp(20)}.Layout(gtx, a.txt(key, 11, a.ui.TextFaint, 500).Layout)
							}),
						)
					})
				}
				return layoutList(gtx, &a.keysList, children)
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// --- workspace menu -------------------------------------------------------

func (a *App) workspaceOverlay(gtx C) D {
	w, h := gtx.Dp(unit.Dp(340)), gtx.Dp(unit.Dp(380))
	x, y := gtx.Dp(unit.Dp(12)), gtx.Dp(unit.Dp(60))
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.txt("工作区", 12, a.ui.TextDim, 600).Layout),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkWorkspaceClose, "×", 14, a.ui.TextFaint, func() { a.showWorkspace = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return fixedSize(gtx, 7, 7, func(gtx C) D {
								paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(gtx.Dp(7), gtx.Dp(7))}.Op(gtx.Ops))
								return D{Size: image.Pt(gtx.Dp(7), gtx.Dp(7))}
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							path := a.root
							if path == "" {
								path = "未打开工作区"
							}
							return a.txt(path, 11, a.ui.TextDim, 400).Layout(gtx)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							return a.textField(gtx, &a.wsInput, "输入文件夹路径…", 30, 7)
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
						layout.Rigid(func(gtx C) D {
							clk := a.overlayAction("ws.openPath")
							return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
								sz := image.Pt(gtx.Dp(unit.Dp(52)), gtx.Dp(unit.Dp(30)))
								gtx.Constraints = layout.Exact(sz)
								fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(7))))
								d := layout.Center.Layout(gtx, a.txt("打开", 11.5, a.ui.Accent, 500).Layout)
								if clickedState(clk) {
									a.openWorkspace(a.wsInput.Text())
									a.wsInput.SetText("")
								}
								return d
							})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
					smallButton := func(id, label string, fn func()) layout.Widget {
						return func(gtx C) D {
							clk := a.overlayAction(id)
							return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
								if clickedState(clk) {
									fn()
								}
								l := a.txtRaw(label, 11, a.ui.TextDim, 400)
								record := op.Record(gtx.Ops)
								dims := l.Layout(gtx)
								call := record.Stop()
								pad := gtx.Dp(unit.Dp(10))
								sz := image.Pt(dims.Size.X+pad*2, gtx.Dp(unit.Dp(26)))
								gtx.Constraints = layout.Exact(sz)
								fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(7))))
								off := op.Offset(image.Pt(pad, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
								call.Add(gtx.Ops)
								off.Pop()
								return D{Size: sz}
							})
						}
					}
					children := []layout.FlexChild{
						layout.Rigid(smallButton("ws.browse", "浏览文件夹…", a.pickFolderAsync)),
					}
					if a.root != "" {
						children = append(children,
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
							layout.Flexed(1, flexFill),
							layout.Rigid(smallButton("ws.close", "关闭当前工作区", a.closeWorkspace)),
						)
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx,
					a.txt("最近工作区", 10.5, a.ui.TextFaint, 600).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				if len(a.recents) == 0 {
					return layout.Inset{Left: unit.Dp(14), Top: unit.Dp(4)}.Layout(gtx,
						a.txt("暂无最近工作区", 11.5, a.ui.TextFaint, 400).Layout)
				}
				return a.treeList.Layout(gtx, len(a.recents), func(gtx C, i int) D {
					path := a.recents[i]
					clk := a.ensurePalClick(2500 + i)
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						bg := color.NRGBA{}
						if clk.Hovered() {
							bg = a.ui.Surface3
						}
						sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(30)))
						gtx.Constraints = layout.Exact(sz)
						fillRRect(gtx, image.Rect(6, 1, sz.X-6, sz.Y-1), bg, float32(gtx.Dp(unit.Dp(6))))
						d := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.Y = sz.Y
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx C) D { return a.txt(filepathBase(path), 11.5, a.ui.TextDim, 400).Layout(gtx) }),
								layout.Rigid(a.txt(filepath.Dir(path), 10, a.ui.TextFaint, 400).Layout),
							)
						})
						if clickedState(clk) {
							a.openWorkspace(path)
						}
						return d
					})
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(14), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx,
					a.txt("输入路径回车打开 · Esc 关闭", 10.5, a.ui.TextFaint, 400).Layout)
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// --- bottom drawer --------------------------------------------------------

func (a *App) drawerOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := sz.X - gtx.Dp(unit.Dp(24))
	h := min(gtx.Dp(unit.Dp(320)), sz.Y-gtx.Dp(unit.Dp(180)))
	if a.drawerTab == 1 {
		// Source control uses a taller sheet: branches on the left, changes
		// and the commit box on the right.
		h = min(gtx.Dp(unit.Dp(560)), sz.Y-gtx.Dp(unit.Dp(120)))
	}
	x := gtx.Dp(unit.Dp(12))
	y := sz.Y - h - gtx.Dp(unit.Dp(40))
	tabs := []string{"问题", "源代码管理", "终端", "调试"}
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						func() []layout.FlexChild {
							out := make([]layout.FlexChild, 0, len(tabs)*3)
							for i, label := range tabs {
								idx := i
								if i > 0 {
									out = append(out, layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }))
								}
								out = append(out, layout.Rigid(func(gtx C) D {
									return a.drawerTabButton(gtx, idx, label)
								}))
							}
							out = append(out, layout.Flexed(1, flexFill))
							out = append(out, layout.Rigid(func(gtx C) D {
								clk := a.overlayAction("drawer.close")
								return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
									if clickedState(clk) {
										a.showDrawer = false
									}
									sz := gtx.Dp(unit.Dp(32))
									gtx.Constraints = layout.Exact(image.Pt(sz, sz))
									if clk.Hovered() {
										fillRRect(gtx, image.Rect(0, 0, sz, sz), a.ui.Surface3, float32(gtx.Dp(unit.Dp(7))))
									}
									cx, cy, arm := float32(sz)/2, float32(sz)/2, float32(gtx.Dp(unit.Dp(5)))
									var p clip.Path
									p.Begin(gtx.Ops)
									p.MoveTo(f32.Pt(cx-arm, cy-arm))
									p.LineTo(f32.Pt(cx+arm, cy+arm))
									p.MoveTo(f32.Pt(cx+arm, cy-arm))
									p.LineTo(f32.Pt(cx-arm, cy+arm))
									paint.FillShape(gtx.Ops, a.ui.TextFaint, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
									return D{Size: image.Pt(sz, sz)}
								})
							}))
							return out
						}()...,
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D { return a.drawerBody(gtx) }),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) drawerTabButton(gtx C, idx int, label string) D {
	active := a.drawerTab == idx
	clk := a.overlayAction(fmt.Sprintf("drawer.%d", idx))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.drawerTab = idx
		}
		col := a.ui.TextFaint
		if active {
			col = a.ui.Text
		}
		// Width follows the label so the visual text and the clickable area
		// always match; the previous fixed 64dp pill overflowed for
		// multi-character labels such as 源代码管理.
		l := a.txt(label, 12, col, 500)
		record := op.Record(gtx.Ops)
		labelDims := l.Layout(gtx)
		call := record.Stop()
		pad := gtx.Dp(unit.Dp(14))
		sz := image.Pt(labelDims.Size.X+pad*2, gtx.Dp(unit.Dp(36)))
		gtx.Constraints = layout.Exact(sz)
		if active {
			lineW := labelDims.Size.X
			paint.FillShape(gtx.Ops, a.ui.Accent, clip.Rect{Min: image.Pt((sz.X-lineW)/2, sz.Y-2), Max: image.Pt((sz.X+lineW)/2, sz.Y)}.Op())
		}
		off := op.Offset(image.Pt(pad, (sz.Y-labelDims.Size.Y)/2-textOpticalShift(gtx, 12))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

func (a *App) drawerBody(gtx C) D {
	switch a.drawerTab {
	case 0:
		if len(a.problems) == 0 {
			return layout.Center.Layout(gtx, a.txt("没有发现问题", 12, a.ui.TextFaint, 400).Layout)
		}
		return a.treeList.Layout(gtx, len(a.problems), func(gtx C, i int) D {
			d := a.problems[i]
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
				return hstack(unit.Dp(8),
					a.txt("⚠", 11, a.ui.Warn, 400).Layout,
					a.txt(d.Message, 12, a.ui.TextDim, 400).Layout,
					a.txt(fmt.Sprintf("%d:%d", d.Line, d.Col), 10.5, a.ui.TextFaint, 400).Layout,
				)(gtx)
			})
		})
	case 1:
		return a.gitOverlayView(gtx)
	case 3:
		return a.debugOverlayView(gtx)
	default:
		if a.terminalPane != nil {
			w := gtx.Constraints.Max.X
			h := gtx.Constraints.Max.Y
			cols := max(20, (w-gtx.Dp(unit.Dp(32)))/8)
			rows := max(4, (h-gtx.Dp(unit.Dp(60)))/18)
			a.terminalPane.SetSize(cols, rows)
			return a.terminalPane.Layout(gtx, a)
		}
		return layout.Center.Layout(gtx, a.txt("终端: ConPTY 接入中", 12, a.ui.TextFaint, 400).Layout)
	}
}

// --- tiny list wrappers ---------------------------------------------------

func layoutList(gtx C, list *layout.List, children []layout.Widget) D {
	return list.Layout(gtx, len(children), func(gtx C, i int) D { return children[i](gtx) })
}

func materialList(gtx C, list *layout.List, children []layout.Widget) D {
	return list.Layout(gtx, len(children), func(gtx C, i int) D { return children[i](gtx) })
}

// --- helpers --------------------------------------------------------------

func filepathBase(p string) string { return filepath.Base(filepath.Clean(p)) }

func fmtLineCol(line, col int) string { return fmt.Sprintf("Ln %d, Col %d", line, col) }

func itoa(v int) string { return fmt.Sprintf("%d", v) }

func langForPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go":
		return "GO"
	case ".md":
		return "MARKDOWN"
	case ".json":
		return "JSON"
	case ".ts":
		return "TS"
	case ".js":
		return "JS"
	}
	return ""
}

func emptyAs(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func nrgbHex(hex string) (color.NRGBA, bool, bool) {
	r, g, b, ok := parseAccent(hex)
	if !ok {
		return color.NRGBA{}, false, false
	}
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}, true, true
}

// settingsSwitch renders a two-state pill that updates a settings field and
// persists settings.json immediately.
func (a *App) settingsSwitch(id string, value *bool, after func()) layout.Widget {
	return func(gtx C) D {
		clk := a.overlayAction("setting." + id)
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			label := "已关闭"
			bg := a.ui.Surface3
			col := a.ui.TextDim
			if *value {
				label = "已开启"
				bg = a.ui.AccentSoft
				col = a.ui.Accent
			}
			sz := image.Pt(gtx.Dp(unit.Dp(64)), gtx.Dp(unit.Dp(26)))
			gtx.Constraints = layout.Exact(sz)
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
			layout.Center.Layout(gtx, a.txtRaw(label, 11.5, col, 500).Layout)
			if clickedState(clk) {
				*value = !*value
				_ = saveSettings(a.setPath, a.settings)
				if after != nil {
					after()
				}
			}
			return D{Size: sz}
		})
	}
}
