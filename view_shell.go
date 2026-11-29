package main

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// header is the 52dp light axis: brand + workspace (left), centered beam, chips.
func (a *App) header(gtx C) D {
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(52))
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.Line, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(ww, h)}.Op())

	beamW := min(gtx.Dp(unit.Dp(420)), ww*42/100)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.brandButton),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(a.workspaceChip),
					layout.Flexed(1, a.dragArea),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(beamW, h))
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Stacked(func(gtx C) D { return a.beam(gtx) }),
			)
		}),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Right: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkTreeToggle, a.drawTreeIcon, func() {
							a.showTree = !a.showTree
							if a.showTree {
								a.treeQuery = ""
								a.treeInput.SetText("")
								a.rebuildTreeRows()
							}
						}, a.ui.TextFaint)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(func(gtx C) D {
						errs, warns := a.problemCounts()
						n := errs
						col := a.ui.Err
						if n == 0 {
							n = warns
							col = a.ui.Warn
						}
						if n == 0 {
							col = a.ui.TextFaint
						}
						return clickable(gtx, &a.clkProblems, pointer.CursorPointer, func(gtx C) D {
							if clickedState(&a.clkProblems) {
								a.showDrawer = true
								a.drawerTab = 0
							}
							hh := gtx.Dp(unit.Dp(28))
							sz := image.Pt(gtx.Dp(unit.Dp(48)), hh)
							gtx.Constraints = layout.Exact(sz)
							bg := color.NRGBA{}
							if a.clkProblems.Hovered() {
								bg = a.ui.Surface3
							}
							fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(9))))
							layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
								gtx.Constraints.Min.Y = hh
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										d := gtx.Dp(unit.Dp(14))
										gtx.Constraints = layout.Exact(image.Pt(d, d))
										a.drawAlertIcon(gtx, image.Pt(d, d), col)
										return D{Size: image.Pt(d, d)}
									}),
									layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(5), 0)} }),
									layout.Rigid(func(gtx C) D {
										return a.txt(fmt.Sprintf("%d", n), 11.5, col, 500).Layout(gtx)
									}),
								)
							})
							return D{Size: sz}
						})
					}), layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkGit, a.drawGitIcon, func() {
							a.showDrawer = true
							a.drawerTab = 1
							a.gitRequestRefresh()
						}, a.ui.TextFaint)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkSettings, a.drawGearIcon, func() { a.showSettings = true }, a.ui.TextFaint)
					}),
					layout.Rigid(func(gtx C) D {
						// Thin divider between app actions and window controls.
						pad := gtx.Dp(unit.Dp(10))
						w := max(1, gtx.Dp(unit.Dp(1)))
						h := gtx.Dp(unit.Dp(22))
						gtx.Constraints = layout.Exact(image.Pt(pad+w, h))
						x := pad
						paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+w, h)}.Op())
						return D{Size: image.Pt(pad+w, h)}
					}),
					layout.Rigid(a.windowMinButton),
					layout.Rigid(a.windowMaxButton),
					layout.Rigid(a.windowCloseButton),
				)
			})
		}),
	)
}

func (a *App) brandButton(gtx C) D {
	return clickable(gtx, &a.clkBrand, pointer.CursorPointer, func(gtx C) D {
		if clickedState(&a.clkBrand) {
			a.showLogoMenu = !a.showLogoMenu
		}
		sz := gtx.Dp(unit.Dp(32))
		gtx.Constraints = layout.Exact(image.Pt(sz, sz))
		if a.clkBrand.Hovered() {
			fillRRect(gtx, image.Rect(0, 0, sz, sz), a.ui.AccentSoft, float32(gtx.Dp(unit.Dp(10))))
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			d := gtx.Dp(unit.Dp(21))
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			a.drawLogomark(gtx, image.Pt(d, d))
			return D{Size: image.Pt(d, d)}
		})
	})
}

func (a *App) workspaceChip(gtx C) D {
	name := "打开文件夹"
	if a.root != "" {
		name = filepathBase(a.root)
	}
	return clickable(gtx, &a.clkWorkspace, pointer.CursorPointer, func(gtx C) D {
		if clickedState(&a.clkWorkspace) {
			a.showLogoMenu = false
			if a.root == "" {
				a.openWorkspacePicker()
			} else {
				a.showWorkspace = false
				a.showTree = !a.showTree
				if a.showTree {
					a.treeQuery = ""
					a.treeInput.SetText("")
					a.rebuildTreeRows()
				}
			}
		}
		bg := color.NRGBA{}
		if a.clkWorkspace.Hovered() {
			bg = a.ui.Surface3
		}
		hh := gtx.Dp(unit.Dp(30))
		content := func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
				children := make([]layout.FlexChild, 0, 6)
				if a.anyDirty() {
					children = append(children,
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(unit.Dp(6))
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(sz, sz)}.Op(gtx.Ops))
							return D{Size: image.Pt(sz, sz)}
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
					)
				}
				children = append(children,
					layout.Rigid(func(gtx C) D {
						l := a.txt(name, 12.5, a.ui.TextDim, 400)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(10))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawChevron(gtx, image.Pt(d, d), a.ui.TextFaint)
						return D{Size: image.Pt(d, d)}
					}),
				)
				gtx.Constraints.Min.Y = hh
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		}
		rec := op.Record(gtx.Ops)
		dims := content(gtx)
		call := rec.Stop()
		sz := dims.Size
		if sz.X < gtx.Dp(unit.Dp(80)) {
			sz.X = gtx.Dp(unit.Dp(80))
		}
		if sz.Y < hh {
			sz.Y = hh
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(9))))
		dy := (sz.Y - dims.Size.Y) / 2
		if dy != 0 {
			off := op.Offset(image.Pt(0, dy)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
		} else {
			call.Add(gtx.Ops)
		}
		return D{Size: sz}
	})
}
func (a *App) beam(gtx C) D {
	return clickable(gtx, &a.clkBeam, pointer.CursorPointer, func(gtx C) D {
		if clickedState(&a.clkBeam) {
			a.openPalette()
		}
		bw := gtx.Constraints.Max.X
		bh := gtx.Dp(unit.Dp(28))
		fillRRect(gtx, image.Rect(0, 0, bw, bh), a.ui.Surface2, float32(bh)/2)
		strokeRRect(gtx, image.Rect(0, 0, bw, bh), a.ui.Line, float32(bh)/2)
		layout.Inset{Left: unit.Dp(11), Right: unit.Dp(7)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = bh, bh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(13))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawSearchIcon(gtx, image.Pt(d, d), a.ui.TextFaint)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					l := a.txt("搜索文件、命令或跳转…", 12, a.ui.TextFaint, 400)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					w, hh := gtx.Dp(unit.Dp(24)), gtx.Dp(unit.Dp(18))
					gtx.Constraints = layout.Exact(image.Pt(w, hh))
					fillRRect(gtx, image.Rect(0, 0, w, hh), a.ui.Surface, float32(gtx.Dp(unit.Dp(5))))
					return layout.Center.Layout(gtx, a.txt("F1", 10, a.ui.TextFaint, 500).Layout)
				}),
			)
		})
		return D{Size: image.Pt(bw, bh)}
	})
}

// tabBar is the 38dp pill row. Tabs scroll horizontally when they no longer
// fit; the previous Row of Rigid children simply overflowed the window and
// pushed every later tab (and the drag area) off-screen.
func (a *App) tabBar(gtx C) D {
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(38))
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(ww, h)}.Op())
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = h
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				if len(a.tabs) == 0 {
					return a.dragArea(gtx)
				}
				gtx.Constraints.Min.Y = h
				return a.tabList.Layout(gtx, len(a.tabs), func(gtx C, i int) D {
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
						return a.tabPill(gtx, i, a.tabs[i], i == a.active)
					})
				})
			}),
			layout.Rigid(func(gtx C) D {
				crumb := ""
				if tab := a.activeTab(); tab != nil {
					rel := a.rel(tab.Path)
					dir := filepath.ToSlash(filepath.Dir(rel))
					if dir != "." {
						crumb = dir
					}
				}
				if crumb == "" {
					return D{Size: image.Pt(0, 0)}
				}
				return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, a.txt(crumb, 11, a.ui.TextFaint, 400).Layout)
			}),
		)
	})
}

func (a *App) tabPill(gtx C, idx int, tab *Tab, active bool) D {
	openClk, closeClk := a.ensureTabMaps(tab)
	return clickable(gtx, openClk, pointer.CursorPointer, func(gtx C) D {
		closed := false
		macro := op.Record(gtx.Ops)
		inner := layout.Inset{Left: unit.Dp(11), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				// Reserve a stable slot for the dirty dot so the label does not
				// shift sideways when a tab becomes dirty. The dot is painted
				// afterwards, centered on the pill instead of participating in
				// the text baseline layout.
				layout.Rigid(func(gtx C) D {
					return D{Size: image.Pt(gtx.Dp(unit.Dp(12)), 0)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					l := a.txt(tab.Name(), 12, tabColor(a.ui, active), 400)
					l.MaxLines = 1
					// Cap long file names so one file cannot occupy the strip.
					if max := gtx.Dp(unit.Dp(180)); gtx.Constraints.Max.X > max {
						gtx.Constraints.Max.X = max
					}
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					return clickable(gtx, closeClk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(closeClk) {
							// clickedState is cleared when the inner clickable
							// returns, so record the close for the outer handler.
							closed = true
							a.closeTab(idx)
						}
						return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx C) D {
							return a.txt("×", 13, a.ui.TextFaint, 400).Layout(gtx)
						})
					})
				}),
			)
		})
		call := macro.Stop()
		// Activate only when the close button was not the target: clicking ×
		// must not also select the tab (and a stale index could blank the editor
		// after the tab list shrank).
		if clickedState(openClk) && !closed {
			a.active = idx
			if tab.Large != nil {
				a.focusTag = &tab.Large.keyTag
			} else {
				a.focusTag = tab.Editor
			}
			a.tabList.ScrollTo(idx)
		}
		hh := gtx.Dp(unit.Dp(26))
		sz := image.Pt(inner.Size.X, hh)
		bg := color.NRGBA{}
		if active {
			bg = a.ui.Surface2
		} else if openClk.Hovered() {
			bg = a.ui.Surface3
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(hh)/2)
		if active {
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Line, float32(hh)/2)
		}
		// The recorded content is laid out at its natural height; replay it
		// vertically centered inside the pill instead of top-aligned.
		dy := (sz.Y - inner.Size.Y) / 2
		if dy > 0 {
			off := op.Offset(image.Pt(0, dy)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
		} else {
			call.Add(gtx.Ops)
		}
		if tab.Dirty {
			dot := gtx.Dp(unit.Dp(6))
			off := op.Offset(image.Pt(gtx.Dp(unit.Dp(11)), (sz.Y-dot)/2)).Push(gtx.Ops)
			paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(dot, dot)}.Op(gtx.Ops))
			off.Pop()
		}
		return D{Size: sz}
	})
}

func (a *App) iconChip(gtx C, clk *widget.Clickable, draw func(C, image.Point, color.NRGBA), fn func(), col color.NRGBA) D {
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		bg := color.NRGBA{}
		if clk.Hovered() {
			bg = a.ui.Surface3
		}
		sz := gtx.Dp(unit.Dp(30))
		gtx.Constraints = layout.Exact(image.Pt(sz, sz))
		fillRRect(gtx, image.Rect(0, 0, sz, sz), bg, float32(gtx.Dp(unit.Dp(8))))
		return layout.Center.Layout(gtx, func(gtx C) D {
			d := gtx.Dp(unit.Dp(15))
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			draw(gtx, image.Pt(d, d), col)
			return D{Size: image.Pt(d, d)}
		})
	})
}
