package main

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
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
	// The bottom drawer is a panel, not a modal: when it is the only overlay,
	// leave the editor clickable and typeable above it. A full-screen backdrop
	// used to turn every click above the drawer into "close the drawer", which
	// made the code area unusable while the terminal was open.
	if a.showDrawer && !a.floatingOverlayOpen() {
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D { return a.overlayCards(gtx) }),
		)
	}
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			if clickedState(&a.clkBackdrop) {
				a.closeTopOverlay()
			}
			dim := a.showPalette || a.showSettings || a.showKeys || a.showWorkspace || a.showAbout || a.showCloseConfirm || a.showPicker || a.showRename || a.showDiff || a.showToolSetup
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

// floatingOverlayOpen reports whether a modal/floating overlay (anything but
// the bottom drawer) is open.
func (a *App) floatingOverlayOpen() bool {
	return a.showFind || a.showTree || a.showPalette || a.showSearch || a.showSettings ||
		a.showKeys || a.showWorkspace || a.showAbout || a.showHover ||
		a.showCloseConfirm || a.showPicker || a.showRename || a.showDiff || a.showToolSetup
}

func (a *App) anyOverlay() bool {
	return a.showFind || a.showTree || a.showPalette || a.showSearch || a.showSettings || a.showKeys || a.showWorkspace || a.showAbout || a.showHover || a.showDrawer || a.showCloseConfirm || a.showPicker || a.showRename || a.showDiff || a.showToolSetup
}

func (a *App) overlayCards(gtx C) D {
	sz := gtx.Constraints.Max
	switch {
	case a.showToolSetup:
		return a.toolSetupOverlay(gtx)
	case a.showDiff:
		return a.diffOverlay(gtx)
	case a.showCloseConfirm:
		return a.closeConfirmOverlay(gtx)
	case a.showRename:
		return a.renameOverlay(gtx)
	case a.treePrompt:
		return a.treePromptOverlay(gtx)
	case a.treeConfirm:
		return a.treeConfirmOverlay(gtx)
	case a.showPicker:
		return a.pickerOverlay(gtx)
	case a.showFind:
		return a.findOverlay(gtx)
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
	// Hug the actual header + list + footer. The old +26 was left over from a
	// removed search row and showed up as permanent blank space under the last
	// tree row.
	cardH := gtx.Dp(unit.Dp(77)) + len(a.treeRows)*gtx.Dp(unit.Dp(26))
	if len(a.treeRows) == 0 || a.root == "" {
		cardH = gtx.Dp(unit.Dp(150))
	}
	if cardH > gtx.Dp(unit.Dp(440)) {
		cardH = gtx.Dp(unit.Dp(440))
	}
	if maxH := sz.Y - gtx.Dp(unit.Dp(162)); cardH > maxH {
		cardH = maxH
	}
	if cardH < gtx.Dp(unit.Dp(80)) {
		cardH = gtx.Dp(unit.Dp(80))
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
						return a.iconButton(gtx, a.overlayAction("tree.newfile"), "＋文件", 9, a.ui.TextDim, func() {
							a.openTreePrompt("file", a.root, "")
						})
					}),
					layout.Rigid(func(gtx C) D {
						return a.iconButton(gtx, a.overlayAction("tree.newdir"), "＋目录", 9, a.ui.TextDim, func() {
							a.openTreePrompt("dir", a.root, "")
						})
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
							return a.iconButton(gtx, &a.clkTreeClose, "×", 14, a.ui.TextFaint, func() {
								a.showTree = false
								a.treeMenu = false
								a.treePrompt = false
								a.treeConfirm = false
							})
						})
					}),
				)
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					if len(a.treeRows) == 0 {
						if a.root == "" {
							return a.emptyState(gtx, "folder",
								"未打开工作区", "打开一个 Go 项目开始编辑", "打开文件夹", a.pickFolderAsync)
						}
						if strings.TrimSpace(a.treeQuery) != "" {
							return a.emptyState(gtx, "search",
								"没有匹配的文件", "换个关键词，或清除筛选", "清除筛选", func() {
									a.treeQuery = ""
									a.treeInput.SetText("")
									a.rebuildTreeRows()
								})
						}
						return a.emptyState(gtx, "folder",
							"工作区是空的", "没有可显示的文件或文件夹", "重新扫描", a.rebuildTreeRows)
					}
					d := a.treeList.Layout(gtx, len(a.treeRows), func(gtx C, i int) D {
						return a.treeRow(gtx, a.treeRows[i])
					})
					a.treeListSecondary(gtx, d.Size)
					return d
				})
			}),
			layout.Rigid(func(gtx C) D {
				if a.root == "" {
					return D{}
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Left: unit.Dp(12), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return a.txt("右键：新建 / 重命名 / 删除", 9, a.ui.TextFaint, 400).Layout(gtx)
				})
			}),
		)
	}
	x, y := gtx.Dp(unit.Dp(12)), gtx.Dp(unit.Dp(100))
	w := gtx.Dp(unit.Dp(300))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	d := offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, cardH))
		return a.card(gtx, func(gtx C) D {
			return layout.Stack{Alignment: layout.NW}.Layout(gtx,
				layout.Stacked(content),
				layout.Stacked(func(gtx C) D { return a.treeMenuView(gtx) }),
			)
		}, layout.UniformInset(0), unit.Dp(14), a.ui.Surface, a.ui.Line)
	})
	if a.treeRebuildPending {
		a.treeRebuildPending = false
		a.rebuildTreeRows()
	}
	return d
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
	selected := a.treeSelected == r.Path
	d := clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.treeRowClicked(r)
		}
		bg := color.NRGBA{}
		if active {
			bg = a.ui.AccentSoft
		} else if selected {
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
			} else if selected {
				col = a.ui.Text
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
					} else if selected {
						iconCol = a.ui.Text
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
	// a.treeRowSecondary(gtx, r)
	return d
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
	if a.searchInput.Text() != a.searchRaw {
		a.scheduleSearch()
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
					switch {
					case a.searchPending && a.searchQuery != "":
						return a.emptyState(gtx, "dots",
							"搜索中…", "正在扫描工作区，请稍候", "", nil)
					case a.searchQuery != "":
						return a.emptyState(gtx, "search",
							"没有匹配结果", "换个关键词，或检查 .gitignore 过滤", "", nil)
					default:
						return a.emptyState(gtx, "search",
							"输入关键词开始搜索", "支持纯文本、正则与大写匹配；优先使用 ripgrep", "", nil)
					}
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
	h := min(int(float32(sz.Y)*0.9), gtx.Dp(unit.Dp(820)))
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
					a.persistSettings()
				})
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
			layout.Rigid(func(gtx C) D {
				return a.segment(gtx, lightClk, "浅色", a.settings.Theme == "light", func() {
					a.settings.Theme = "light"
					a.applyTheme()
					a.persistSettings()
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
						a.persistSettings()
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
						a.persistSettings()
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
				a.persistSettings()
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
							a.persistSettings()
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
							a.persistSettings()
						}
					})
				}),
			)
		}),
		row("显示行号", a.settingsSwitch("lineNumbers", &a.settings.LineNumbers, func() { a.rebuildEditors() })),
		row("自动换行", a.settingsSwitch("wordWrap", &a.settings.WordWrap, a.applyEditorSettings)),
		row("保存时格式化", a.settingsSwitch("formatOnSave", &a.settings.FormatOnSave, nil)),
		row("保存时质量检测", a.settingsSwitch("qualityOnSave", &a.settings.QualityOnSave, nil)),
		row("启动时检查工具", a.settingsSwitch("checkTools", &a.settings.CheckTools, func() {
			if a.settings.CheckTools {
				a.refreshToolChecks()
			} else {
				a.showToolSetup = false
			}
		})),
		row("自动安装缺失工具", a.settingsSwitch("autoInstallTools", &a.settings.AutoInstall, func() {
			if a.settings.AutoInstall {
				a.autoInstallMissing()
			}
		})),
		section("工具"),
		func(gtx C) D {
			if len(a.toolChecks) == 0 {
				a.refreshToolChecks()
				return layout.Inset{Left: unit.Dp(20), Top: unit.Dp(4)}.Layout(gtx,
					a.txt("检测中…", 11, a.ui.TextFaint, 400).Layout)
			}
			a.startToolVersionCheck()
			return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		},
		row("go", a.settingsToolRow(0)),
		row("gopls", a.settingsToolRow(1)),
		row("dlv", a.settingsToolRow(2)),
		row("staticcheck", a.settingsToolRow(3)),
		row("ripgrep", a.settingsToolRow(4)),
		row("GOBIN", a.settingsLinkRow(goBinDir(), func() { shellOpen(goBinDir()) })),
		row("GOPATH", a.settingsLinkRow(goPathRoot(), func() { shellOpen(goPathRoot()) })),
		row("状态缓存", a.settingsLinkRow(lumenStateDir(), func() { shellOpen(lumenStateDir()) })),
		row("检测更新", func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if a.toolInstallLog == "" {
						return D{Size: image.Pt(0, 0)}
					}
					return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, a.txt(a.toolInstallLog, 10, a.ui.TextFaint, 400).Layout)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.iconButton(gtx, a.overlayAction("tools.recheckSettings"), "重新检测", 11, a.ui.TextDim, a.recheckDevTools)
				}),
			)
		}),
		row("终端 shell", func(gtx C) D { return a.txtRaw(a.settings.TerminalShell, 12, ui.TextFaint, 400).Layout(gtx) }),
		section("配置"),
		row("settings.json", func(gtx C) D {
			return layout.Inset{Left: unit.Dp(20)}.Layout(gtx, a.txtRaw(a.rel(a.setPath)+" · 自动同步", 11, ui.TextFaint, 400).Layout)
		}),
		// Bottom breathing room: scrolled lists otherwise end flush with the
		// card's rounded corner and clip the last row in half.
		func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(12)))} },
	}
}

// settingsLinkRow shows a managed path (GOBIN/GOPATH/state) with an "open"
// action. Paths are long, so the text gets the flexible slot and truncates.
func (a *App) settingsLinkRow(value string, open func()) layout.Widget {
	return func(gtx C) D {
		if value == "" {
			value = "未配置"
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(44)))
				return a.txtRaw(value, 11, a.ui.TextFaint, 400).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
			layout.Rigid(func(gtx C) D { return a.linkButton(gtx, "open:"+value, "打开", open) }),
		)
	}
}

// linkButton is a compact accent text button used for secondary actions.
func (a *App) linkButton(gtx C, id, label string, fn func()) D {
	clk := a.overlayAction("link:" + id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		col := a.ui.Accent
		if clk.Hovered() {
			col = a.ui.Accent2
		}
		return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
			a.txt(label, 11, col, 500).Layout)
	})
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
							a.persistSettings()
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

// closeConfirmOverlay guards against silently dropping unsaved edits when a
// tab is closed (Ctrl+W or the tab's × button).
func (a *App) closeConfirmOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(440)), sz.X-gtx.Dp(unit.Dp(40)))
	h := gtx.Dp(unit.Dp(158))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	name := ""
	if a.closeConfirmIdx >= 0 && a.closeConfirmIdx < len(a.tabs) {
		name = a.tabs[a.closeConfirmIdx].Name()
	}
	content := func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(16), Bottom: unit.Dp(6)}.Layout(gtx,
					a.txt("未保存的改动", 14, a.ui.Text, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(14)}.Layout(gtx,
					a.txt(fmt.Sprintf("%s 尚未保存，确定要关闭吗？", name), 12, a.ui.TextDim, 400).Layout)
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.cancel", "取消", false, func() { a.showCloseConfirm = false })
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.save", "保存并关闭", false, func() {
								a.active = a.closeConfirmIdx
								a.saveActive()
								a.showCloseConfirm = false
								a.forceCloseTab(a.closeConfirmIdx)
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
						layout.Rigid(func(gtx C) D {
							return a.confirmButton(gtx, "close.discard", "不保存", true, func() {
								a.showCloseConfirm = false
								a.forceCloseTab(a.closeConfirmIdx)
							})
						}),
					)
				})
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

func (a *App) confirmButton(gtx C, id, label string, danger bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(88)), gtx.Dp(unit.Dp(32)))
		gtx.Constraints = layout.Exact(sz)
		bg := a.ui.Surface3
		col := a.ui.Text
		if danger {
			bg = withAlpha(a.ui.Err, 48)
			col = a.ui.Err
		}
		if clk.Hovered() {
			bg = withAlpha(a.ui.Accent, 32)
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(7))))
		layout.Center.Layout(gtx, a.txtRaw(label, 11.5, col, 500).Layout)
		return D{Size: sz}
	})
}

// --- keys -----------------------------------------------------------------

func (a *App) keysOverlay(gtx C) D {
	sz := gtx.Constraints.Max
	w := min(gtx.Dp(unit.Dp(720)), sz.X-gtx.Dp(unit.Dp(60)))
	h := min(gtx.Dp(unit.Dp(640)), sz.Y-gtx.Dp(unit.Dp(110)))
	x, y := (sz.X-w)/2, (sz.Y-h)/2
	type keyGroup struct {
		title string
		rows  [][2]string
	}
	groups := []keyGroup{
		{"文件与编辑", [][2]string{
			{"命令面板 / 快速打开", "F1 / Ctrl+P / Ctrl+Shift+P"},
			{"打开文件夹 / 切换工作区", "Ctrl+O / Ctrl+Shift+O"},
			{"保存 / 保存全部 / 关闭标签页", "Ctrl+S / Ctrl+Alt+S / Ctrl+W"},
			{"文件内查找 / 替换 / 转到行", "Ctrl+F / Ctrl+H / Ctrl+G"},
			{"下一个 / 上一个查找结果", "F3 / Shift+F3"},
			{"格式化文档（gopls）", "Shift+Alt+F"},
			{"折叠 / 展开代码块", "Ctrl+Shift+[ / Ctrl+Shift+]"},
		}},
		{"Go 导航", [][2]string{
			{"跳转定义", "F12"},
			{"悬停信息", "Alt+H"},
			{"重命名符号", "F2"},
			{"查找引用", "Shift+F12"},
			{"代码操作（Quick Fix）", "Ctrl+."},
			{"文件符号列表", "Ctrl+F12"},
			{"下一个 / 上一个问题", "F8 / Shift+F8"},
			{"质量检测（go vet / staticcheck）", "Ctrl+Shift+Q"},
		}},
		{"视图与面板", [][2]string{
			{"工作区文件树", "Ctrl+Shift+E"},
			{"跨文件搜索", "Ctrl+Shift+F"},
			{"问题面板", "Ctrl+J"},
			{"终端 / 底部抽屉", "Ctrl+`"},
			{"设置 / 键盘快捷键", "Ctrl+, / Ctrl+Alt+K"},
			{"关闭浮层", "Esc"},
		}},
		{"调试", [][2]string{
			{"启动 / 继续调试", "F5"},
			{"停止调试", "Shift+F5"},
			{"切换断点", "F9"},
			{"步过 / 步入 / 步出", "F10 / F11 / Shift+F11"},
		}},
	}
	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(10), Top: unit.Dp(9), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(a.txt("键盘快捷键", 13, a.ui.Text, 600).Layout),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Top: unit.Dp(2)}.Layout(gtx,
										a.txt("所有操作都可以从命令面板（F1）运行", 10, a.ui.TextFaint, 400).Layout)
								}),
							)
						}),
						layout.Flexed(1, flexFill),
						layout.Rigid(func(gtx C) D {
							return a.iconButton(gtx, &a.clkKeysClose, "×", 14, a.ui.TextFaint, func() { a.showKeys = false })
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
			layout.Flexed(1, func(gtx C) D {
				children := make([]layout.Widget, 0, 48)
				for _, group := range groups {
					group := group
					children = append(children, func(gtx C) D {
						return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Top: unit.Dp(12), Bottom: unit.Dp(3)}.Layout(gtx,
							a.txt(group.title, 10, a.ui.Accent, 600).Layout)
					})
					for _, r := range group.rows {
						label, key := r[0], r[1]
						children = append(children, func(gtx C) D {
							sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(31)))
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
				}
				children = append(children, func(gtx C) D {
					return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(12)))}
				})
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
				recents := a.recentWorkspaces(12)
				if len(recents) == 0 {
					return layout.Inset{Left: unit.Dp(14), Top: unit.Dp(4)}.Layout(gtx,
						a.txt("暂无最近工作区", 11.5, a.ui.TextFaint, 400).Layout)
				}
				return a.recentsList.Layout(gtx, len(recents), func(gtx C, i int) D {
					path := recents[i]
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
	if w < gtx.Dp(unit.Dp(320)) {
		w = max(gtx.Dp(unit.Dp(320)), sz.X-gtx.Dp(unit.Dp(8)))
	}
	minH := gtx.Dp(unit.Dp(220))
	maxH := sz.Y - gtx.Dp(unit.Dp(120))
	if maxH < minH {
		maxH = minH
	}
	if a.drawerHeightDp <= 0 {
		a.drawerHeightDp = 400
	}
	h := gtx.Dp(unit.Dp(a.drawerHeightDp))
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	x := gtx.Dp(unit.Dp(12))
	y := sz.Y - h - gtx.Dp(unit.Dp(40))

	// A thin band just above the sheet resizes it. It is deliberately outside
	// the card so it never competes with the tab buttons.
	handleH := gtx.Dp(unit.Dp(10))
	handleRect := image.Rect(x, y-handleH, x+w, y)
	func() {
		defer clip.Rect(handleRect).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &a.drawerResizeTag)
		pointer.CursorNorthSouthResize.Add(gtx.Ops)
	}()
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.drawerResizeTag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			a.drawerResizing = true
			a.drawerResizeFrom = int(pe.Position.Y)
			a.drawerResizeH = h
		case pointer.Drag:
			if !a.drawerResizing {
				continue
			}
			nh := a.drawerResizeH - (int(pe.Position.Y) - a.drawerResizeFrom)
			if nh < minH {
				nh = minH
			}
			if nh > maxH {
				nh = maxH
			}
			a.drawerHeightDp = float32(nh) / pxPerDp
		case pointer.Release:
			a.drawerResizing = false
		}
	}
	// Recompute after a drag in this same frame.
	h = gtx.Dp(unit.Dp(a.drawerHeightDp))
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	y = sz.Y - h - gtx.Dp(unit.Dp(40))

	// Grip pill above the sheet.
	gripW := min(gtx.Dp(unit.Dp(44)), w)
	gripH := max(2, gtx.Dp(unit.Dp(3)))
	gx := x + (w-gripW)/2
	gy := y - gripH - gtx.Dp(unit.Dp(3))
	gripCol := withAlpha(a.ui.TextFaint, 150)
	if a.drawerResizing {
		gripCol = a.ui.Accent
	}
	fillRRect(gtx, image.Rect(gx, gy, gx+gripW, gy+gripH), gripCol, float32(gripH)/2)

	content := func(gtx C) D {
		gtx.Constraints.Min = image.Pt(w, h)
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			// Swallow clicks on empty card background so they do not fall
			// through to the editor behind the sheet.
			layout.Stacked(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				return clickable(gtx, &a.drawerSurfaceClk, pointer.CursorDefault, func(gtx C) D {
					return D{Size: image.Pt(w, h)}
				})
			}),
			layout.Stacked(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				return a.drawerContent(gtx)
			}),
		)
	}
	return a.cardAtPx(gtx, x, y, w, h, content)
}

// drawerContent is the tab strip plus the active page; it is shared by every
// tab so all pages have exactly the same size.
func (a *App) drawerContent(gtx C) D {
	tabs := []string{"问题", "源代码管理", "终端", "调试"}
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

func (a *App) drawerTabButton(gtx C, idx int, label string) D {
	active := a.drawerTab == idx
	clk := a.overlayAction(fmt.Sprintf("drawer.%d", idx))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.drawerTab = idx
			if idx == 1 {
				a.gitRequestRefresh()
			}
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
			if a.qualityRunning {
				return a.emptyState(gtx, "dots", "正在检测…", "go vet / staticcheck 运行中", "", nil)
			}
			return a.emptyState(gtx, "check",
				"没有发现问题", "保存文件或按 Ctrl+Shift+Q 运行质量检测", "", nil)
		}
		return a.problemList.Layout(gtx, len(a.problems), func(gtx C, i int) D {
			d := a.problems[i]
			clk := a.ensurePalClick(2000 + i)
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					a.openProblem(d)
				}
				icon, col := "⚠", a.ui.Warn
				switch d.Severity {
				case "error":
					icon, col = "✕", a.ui.Err
				case "info", "hint":
					icon, col = "i", a.ui.Info
				}
				if clk.Hovered() {
					fillMax(gtx, withAlpha(a.ui.Accent, 20))
				}
				sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(26)))
				gtx.Constraints = layout.Exact(sz)
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx C) D {
					// The message gets the flexible slot so a long diagnostic
					// never pushes the position off the drawer.
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return a.txt(icon, 11, col, 600).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Rigid(func(gtx C) D { return a.txt(a.rel(d.Path), 11, a.ui.Accent, 400).Layout(gtx) }),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
						layout.Flexed(1, func(gtx C) D {
							return a.txt(d.Message, 12, a.ui.TextDim, 400).Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
								a.txt(fmt.Sprintf("%d:%d", d.Line, d.Col), 10.5, a.ui.TextFaint, 400).Layout)
						}),
					)
				})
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
			// Ask the pane for its cell metrics so the PTY width matches the
			// rendered monospace advance instead of a hard-coded /8 guess.
			cols := a.terminalPane.CellCols(gtx, a, max(1, w-gtx.Dp(unit.Dp(32))))
			rows := a.terminalPane.CellRows(gtx, max(1, h-gtx.Dp(unit.Dp(60))))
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

func fmtLineCol(line, col int) string {
	if uiLang == "en" {
		return fmt.Sprintf("Ln %d, Col %d", line, col)
	}
	return fmt.Sprintf("行 %d, 列 %d", line, col)
}

func itoa(v int) string { return fmt.Sprintf("%d", v) }

func langForPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".go":
		return "GO"
	case ".mod", ".sum":
		return "GO"
	case ".md", ".markdown":
		return "MARKDOWN"
	case ".json", ".jsonc":
		return "JSON"
	case ".yaml", ".yml":
		return "YAML"
	case ".toml":
		return "TOML"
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
				a.persistSettings()
				if after != nil {
					after()
				}
			}
			return D{Size: sz}
		})
	}
}

// emptyState is the shared "nothing here yet" panel: a drawn icon, a title, a
// one-line explanation and an optional action. Drawn icons avoid missing-glyph
// tofu and look intentional next to the rest of the UI.
func (a *App) emptyState(gtx C, kind, title, subtitle, action string, fn func()) D {
	return layout.Center.Layout(gtx, func(gtx C) D {
		w := min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(320)))
		gtx.Constraints.Min.X = w
		gtx.Constraints.Max.X = w
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D { return a.emptyIcon(gtx, kind, unit.Dp(46)) }),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, a.txt(title, 12.5, a.ui.TextDim, 600).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				if subtitle == "" {
					return D{}
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, w-gtx.Dp(unit.Dp(24)))
					return a.txt(subtitle, 10.5, a.ui.TextFaint, 400).Layout(gtx)
				})
			}),
		}
		if action != "" && fn != nil {
			children = append(children, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
					return a.linkButton(gtx, "empty:"+title+":"+action, action, fn)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// emptyIcon draws a 46dp circular badge with a vector glyph.
func (a *App) emptyIcon(gtx C, kind string, d unit.Dp) D {
	size := gtx.Dp(d)
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	cx, cy := float32(size)/2, float32(size)/2
	s := float32(size)
	fillEllipsePx(gtx, cx, cy, s/2, s/2, a.ui.Surface3)
	col := withAlpha(a.ui.TextFaint, 230)
	accent := a.ui.Accent
	switch kind {
	case "check":
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(cx-s*0.18, cy+s*0.01))
		p.LineTo(f32.Pt(cx-s*0.05, cy+s*0.14))
		p.LineTo(f32.Pt(cx+s*0.19, cy-s*0.13))
		paint.FillShape(gtx.Ops, accent, clip.Stroke{Path: p.End(), Width: s * 0.055}.Op())
	case "search":
		// Lens: outer disc + inner cut-out + handle.
		lx, ly := cx-s*0.08, cy-s*0.08
		fillEllipsePx(gtx, lx, ly, s*0.20, s*0.20, col)
		fillEllipsePx(gtx, lx, ly, s*0.14, s*0.14, a.ui.Surface3)
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(lx+s*0.16, ly+s*0.16))
		p.LineTo(f32.Pt(cx+s*0.24, cy+s*0.24))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: s * 0.055}.Op())
	case "folder":
		fillRoundRectPx(gtx, cx-s*0.26, cy-s*0.17, s*0.52, s*0.34, s*0.05, col)
		fillRoundRectPx(gtx, cx-s*0.26, cy-s*0.22, s*0.24, s*0.10, s*0.04, col)
		fillRoundRectPx(gtx, cx-s*0.22, cy-s*0.12, s*0.44, s*0.25, s*0.03, a.ui.Surface3)
		fillRoundRectPx(gtx, cx-s*0.22, cy-s*0.12, s*0.44, s*0.05, s*0.03, col)
	case "dots":
		phase := (gtx.Now.UnixMilli() / 320) % 3
		for i := 0; i < 3; i++ {
			r := s * 0.055
			c := withAlpha(accent, 90)
			if int64(i) == phase {
				c = accent
			}
			fillEllipsePx(gtx, cx+(float32(i)-1)*s*0.13, cy, r, r, c)
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(320 * time.Millisecond)})
	case "git":
		// Branch: trunk with two nodes and a curved branch to a third node.
		lw := s * 0.045
		var trunk clip.Path
		trunk.Begin(gtx.Ops)
		trunk.MoveTo(f32.Pt(cx-s*0.12, cy-s*0.20))
		trunk.LineTo(f32.Pt(cx-s*0.12, cy+s*0.20))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: trunk.End(), Width: lw}.Op())
		var branch clip.Path
		branch.Begin(gtx.Ops)
		branch.MoveTo(f32.Pt(cx-s*0.12, cy+s*0.08))
		branch.CubeTo(f32.Pt(cx+s*0.06, cy+s*0.08), f32.Pt(cx+s*0.18, cy+s*0.02), f32.Pt(cx+s*0.18, cy-s*0.14))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: branch.End(), Width: lw}.Op())
		r := s * 0.06
		for _, p := range []f32.Point{
			{X: cx - s*0.12, Y: cy - s*0.20},
			{X: cx - s*0.12, Y: cy + s*0.20},
			{X: cx + s*0.18, Y: cy - s*0.16},
		} {
			fillEllipsePx(gtx, p.X, p.Y, r, r, a.ui.Surface3)
			fillEllipsePx(gtx, p.X, p.Y, r*0.66, r*0.66, col)
		}
	default:
		fillEllipsePx(gtx, cx, cy, s*0.05, s*0.05, col)
	}
	return D{Size: image.Pt(size, size)}
}
