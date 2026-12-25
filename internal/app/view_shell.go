package app

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// header is the floating title bar: brand tile + workspace pill on the left,
// a centered command bar, then quick toggles and window controls. It sits
// directly on the canvas gradient (the islands start below it) so the top of
// the window reads as one calm band instead of three stacked toolbars.
func (a *App) header(gtx C) D {
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(headerHeight)
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	mode := a.mode(gtx)

	left := func(gtx C) D {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.brandButton),
				layout.Rigid(func(gtx C) D {
					if a.root == "" || !mode.Wide {
						return D{}
					}
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, a.workspaceChip)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Flexed(1, a.dragArea),
			)
		})
	}

	right := func(gtx C, fill bool) D {
		return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
			var children []layout.FlexChild
			if fill {
				children = append(children, layout.Flexed(1, flexFill))
			}
			if mode.Compact {
				children = append(children,
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkBeam, a.iconFunc(icoSearch), func() {
							a.openPalette()
						}, a.ui.TextFaint)
					}),
				)
			}
			treeCol := a.ui.TextFaint
			if a.showSidebar {
				treeCol = a.ui.Accent
			}
			panelCol := a.ui.TextFaint
			if a.showDrawer {
				panelCol = a.ui.Accent
			}
			children = append(children,
				layout.Rigid(func(gtx C) D {
					return a.iconChip(gtx, &a.clkTreeToggle, a.iconFunc(icoPanelLeft), func() {
						a.showSidebar = !a.showSidebar
					}, treeCol)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.iconChip(gtx, &a.clkPanelToggle, a.iconFunc(icoPanelBottom), func() {
						a.showDrawer = !a.showDrawer
					}, panelCol)
				}),
				layout.Rigid(func(gtx C) D {
					pad := gtx.Dp(unit.Dp(8))
					wt := max(1, gtx.Dp(unit.Dp(1)))
					hh := gtx.Dp(unit.Dp(20))
					gtx.Constraints = layout.Exact(image.Pt(pad+wt, hh))
					paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(pad/2, 0), Max: image.Pt(pad/2+wt, hh)}.Op())
					return D{Size: image.Pt(pad+wt, hh)}
				}),
				layout.Rigid(a.windowMinButton),
				layout.Rigid(a.windowMaxButton),
				layout.Rigid(a.windowCloseButton),
			)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}

	if mode.Compact {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, left),
			layout.Rigid(func(gtx C) D { return right(gtx, false) }),
		)
	}
	beamW := min(gtx.Dp(unit.Dp(440)), ww*36/100)
	center := func(gtx C) D {
		if beamW < gtx.Dp(unit.Dp(260)) {
			return D{}
		}
		gtx.Constraints = layout.Exact(image.Pt(beamW, h))
		return layout.Stack{Alignment: layout.Center}.Layout(gtx,
			layout.Stacked(func(gtx C) D { return a.beam(gtx) }),
		)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, left),
		layout.Rigid(center),
		layout.Flexed(1, func(gtx C) D { return right(gtx, true) }),
	)
}

// workspaceChip shows the current workspace as a pill next to the brand and
// opens the app/workspace menu.
func (a *App) workspaceChip(gtx C) D {
	clk := a.overlayAction("header.workspace")
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.showLogoMenu = !a.showLogoMenu
		}
		hh := gtx.Dp(unit.Dp(30))
		maxW := gtx.Dp(unit.Dp(210))
		measure := gtx
		measure.Constraints = layout.Constraints{Max: image.Pt(maxW, hh)}
		macro := op.Record(gtx.Ops)
		inner := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(measure, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			gtx.Constraints.Max.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(14))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoFolderOpen, image.Pt(d, d), a.ui.Accent)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
				layout.Rigid(func(gtx C) D {
					name := filepathBase(a.root)
					if name == "" {
						name = a.root
					}
					return a.txt(name, textBody, a.ui.Text, 500).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(10))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoChevronDown, image.Pt(d, d), a.ui.TextFaint)
					return D{Size: image.Pt(d, d)}
				}),
			)
		})
		call := macro.Stop()
		sz := image.Pt(min(inner.Size.X, maxW), hh)
		gtx.Constraints = layout.Exact(sz)
		bg, border := a.ui.Surface, a.ui.LineSoft
		if clk.Hovered() {
			bg, border = a.ui.Surface2, a.ui.AccentLine
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(sz.Y)/2)
		strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, float32(sz.Y)/2)
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		off := op.Offset(image.Pt(0, (sz.Y-inner.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// brandButton is the gradient-ringed Gopher tile that opens the app menu.
func (a *App) brandButton(gtx C) D {
	return clickable(gtx, &a.clkBrand, pointer.CursorPointer, func(gtx C) D {
		if clickedState(&a.clkBrand) {
			a.showLogoMenu = !a.showLogoMenu
		}
		sz := gtx.Dp(unit.Dp(36))
		gtx.Constraints = layout.Exact(image.Pt(sz, sz))
		rect := image.Rect(0, 0, sz, sz)
		bg := a.ui.Surface
		if a.clkBrand.Hovered() {
			bg = a.ui.Surface2
		}
		fillGradientRRect(gtx, rect, float32(gtx.Dp(unit.Dp(11))), a.ui.GradFrom, a.ui.GradTo, true)
		fillRRect(gtx, rect.Inset(1), bg, float32(gtx.Dp(unit.Dp(10))))
		d := gtx.Dp(unit.Dp(23))
		off := op.Offset(image.Pt((sz-d)/2, (sz-d)/2)).Push(gtx.Ops)
		a.drawLogomark(gtx, image.Pt(d, d))
		off.Pop()
		return D{Size: image.Pt(sz, sz)}
	})
}

// beam is the centered command-palette launcher.
func (a *App) beam(gtx C) D {
	return clickable(gtx, &a.clkBeam, pointer.CursorPointer, func(gtx C) D {
		if clickedState(&a.clkBeam) {
			a.openPalette()
		}
		bw := gtx.Constraints.Max.X
		bh := gtx.Dp(unit.Dp(32))
		bg, border := a.ui.Surface, a.ui.LineSoft
		iconCol, hintCol := a.ui.TextFaint, a.ui.TextFaint
		if a.clkBeam.Hovered() {
			bg, border = a.ui.Surface2, a.ui.AccentLine
			iconCol, hintCol = a.ui.Accent, a.ui.TextDim
		}
		fillRRect(gtx, image.Rect(0, 0, bw, bh), bg, float32(bh)/2)
		strokeRRect(gtx, image.Rect(0, 0, bw, bh), border, float32(bh)/2)
		layout.Inset{Left: unit.Dp(13), Right: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = bh, bh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(14))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoSearch, image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(9), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					return a.txt("搜索文件、命令或跳转…", textSmall, hintCol, 400).Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					w, hh := gtx.Dp(unit.Dp(30)), gtx.Dp(unit.Dp(20))
					gtx.Constraints = layout.Exact(image.Pt(w, hh))
					fillRRect(gtx, image.Rect(0, 0, w, hh), a.ui.Surface2, float32(gtx.Dp(unit.Dp(6))))
					strokeRRect(gtx, image.Rect(0, 0, w, hh), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(6))))
					return layout.Center.Layout(gtx, a.txt("F1", textMicro, a.ui.TextFaint, 600).Layout)
				}),
			)
		})
		return D{Size: image.Pt(bw, bh)}
	})
}

// tabBar is the tab strip at the top of the editor island. Tabs are rounded
// pills; the active one is lifted onto Surface2 with a gradient underline.
func (a *App) tabBar(gtx C) D {
	ww := gtx.Constraints.Max.X
	h := gtx.Dp(tabBarHeight)
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Bg)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = h
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						if len(a.tabs) == 0 {
							return a.dragArea(gtx)
						}
						gtx.Constraints.Min.Y = h
						list := a.currentTabList()
						activeGroup := a.renderingGroup == a.activeGroup
						if activeGroup {
							if a.tabHits == nil {
								a.tabHits = make(map[int]image.Rectangle, len(a.tabs))
							} else {
								clear(a.tabHits)
							}
						}
						cursorX := -list.Position.Offset
						return list.Layout(gtx, len(a.tabs), func(gtx C, i int) D {
							if i < 0 || i >= len(a.tabs) {
								return D{}
							}
							d := layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
								return a.tabPill(gtx, i, a.tabs[i], i == a.active && a.renderingGroup == a.activeGroup)
							})
							if activeGroup {
								// Keyed by tab index, not path: two tabs opened from
								// the same file must not overwrite each other's hit.
								a.tabHits[i] = image.Rect(cursorX, 0, cursorX+d.Size.X, h)
							}
							cursorX += d.Size.X + gtx.Dp(unit.Dp(4))
							return d
						})
					}),
					layout.Rigid(func(gtx C) D { return a.tabNewButton(gtx) }),
				)
			}),
			layout.Stacked(func(gtx C) D {
				a.tabBarSecondary(gtx, gtx.Constraints.Max)
				return D{}
			}),
		)
	})
	return D{Size: image.Pt(ww, h)}
}

// tabNewButton is the "+" action at the right end of the tab strip.
func (a *App) tabNewButton(gtx C) D {
	if a.root == "" && len(a.tabs) == 0 {
		return D{Size: image.Pt(gtx.Dp(unit.Dp(4)), 0)}
	}
	clk := a.overlayAction("tab.new")
	return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				a.post(func() { a.newFile() })
			}
			sz := image.Pt(gtx.Dp(unit.Dp(28)), gtx.Dp(unit.Dp(28)))
			gtx.Constraints = layout.Exact(sz)
			bg := color.NRGBA{}
			if clk.Hovered() {
				bg = a.ui.Hover
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(8))))
			col := a.ui.TextFaint
			if clk.Hovered() {
				col = a.ui.Text
			}
			d := gtx.Dp(unit.Dp(14))
			off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
			a.drawIcon(gtx, icoPlus, image.Pt(d, d), col)
			off.Pop()
			return D{Size: sz}
		})
	})
}

func (a *App) tabPill(gtx C, idx int, tab *Tab, active bool) D {
	openClk, closeClk := a.ensureTabMaps(tab)
	drag := a.tabDragFor(tab.Path)
	a.handleTabDrag(gtx, tab, drag)
	return clickable(gtx, openClk, pointer.CursorPointer, func(gtx C) D {
		closed := false
		macro := op.Record(gtx.Ops)
		inner := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(15))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawTreeFileIcon(gtx, tab.Path, image.Pt(d, d), fileIconTint(a.ui, tab.Path, active))
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
				layout.Rigid(func(gtx C) D {
					col := tabColor(a.ui, active)
					if !active && openClk.Hovered() {
						col = a.ui.Text
					}
					weight := font.Weight(400)
					if active {
						weight = 500
					}
					l := a.txt(tab.Name(), textBody, col, weight)
					l.MaxLines = 1
					// Cap long file names so one file cannot occupy the strip.
					// The compact cap keeps several tabs visible at once.
					capW := gtx.Dp(unit.Dp(160))
					if a.layoutCompact {
						capW = gtx.Dp(unit.Dp(104))
					}
					if gtx.Constraints.Max.X > capW {
						gtx.Constraints.Max.X = capW
					}
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if !tab.Dirty {
						return D{}
					}
					return layout.Inset{Left: unit.Dp(7)}.Layout(gtx, func(gtx C) D {
						d := gtx.Dp(unit.Dp(6))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						paint.FillShape(gtx.Ops, a.ui.Accent, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
						return D{Size: image.Pt(d, d)}
					})
				}),
				layout.Rigid(func(gtx C) D {
					return clickable(gtx, closeClk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(closeClk) {
							// Never shrink a.tabs from inside the virtualized tab
							// list callback: subsequent visible rows still index
							// the old slice and can panic. Close on the next UI
							// task, after this frame has finished its tab layout.
							closed = true
							idx := idx
							a.post(func() { a.closeTab(idx) })
						}
						sz := image.Pt(gtx.Dp(unit.Dp(20)), gtx.Dp(unit.Dp(20)))
						gtx.Constraints = layout.Exact(sz)
						if closeClk.Hovered() {
							fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(sz.Y)/2)
						}
						col := a.ui.TextFaint
						if closeClk.Hovered() {
							col = a.ui.Text
						}
						d := gtx.Dp(unit.Dp(10))
						off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
						a.drawIcon(gtx, icoX, image.Pt(d, d), col)
						off.Pop()
						return D{Size: sz}
					})
				}),
			)
		})
		call := macro.Stop()
		// Activate only when the close button was not the target: clicking ×
		// must not also select the tab (and a stale index could blank the editor
		// after the tab list shrank).
		if clickedState(openClk) && !closed {
			a.tabMenu = false
			a.active = idx
			if len(a.groups) > 0 {
				a.activeGroup = a.renderingGroup
				a.storeActiveGroup()
			}
			a.syncActiveTreeSelection()
			if tab.Large != nil {
				a.focusTag = &tab.Large.keyTag
			} else {
				a.focusTag = tab.Editor
			}
			a.currentTabList().ScrollTo(idx)
		}
		hh := gtx.Dp(unit.Dp(32))
		sz := image.Pt(inner.Size.X, hh)
		// Active tab: lifted pill on Surface2 with a hairline and a gradient
		// underline. Inactive tabs are transparent with a soft hover pill.
		clipArea := clip.Rect{Max: sz}.Push(gtx.Ops)
		radius := float32(gtx.Dp(radiusMd))
		if active {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface2, radius)
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.LineSoft, radius)
		} else if openClk.Hovered() {
			fillRRect(gtx, image.Rect(0, 1, sz.X, sz.Y-1), a.ui.Hover, radius)
		}
		if active {
			barInset := gtx.Dp(unit.Dp(10))
			if sz.X > barInset*2+6 {
				fillGradientRRect(gtx, image.Rect(barInset, sz.Y-3, sz.X-barInset, sz.Y-1), 1, a.ui.GradFrom, a.ui.GradTo, true)
			}
		}
		// Replay the recorded content vertically centred inside the pill.
		if dy := (sz.Y - inner.Size.Y) / 2; dy > 0 {
			off := op.Offset(image.Pt(0, dy)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
		} else {
			call.Add(gtx.Ops)
		}
		clipArea.Pop()
		// Drag the tab anywhere on the pill. Pass-through keeps the nested
		// close button and the activation click working underneath.
		func() {
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			defer pointer.PassOp{}.Push(gtx.Ops).Pop()
			drag.Add(gtx.Ops)
		}()
		return D{Size: sz}
	})
}

func (a *App) tabDragFor(path string) *gesture.Drag {
	if a.tabDragSeen != nil {
		a.tabDragSeen[path] = struct{}{}
	}
	if a.tabDrags == nil {
		a.tabDrags = map[string]*gesture.Drag{}
	}
	d := a.tabDrags[path]
	if d == nil {
		d = &gesture.Drag{}
		a.tabDrags[path] = d
	}
	return d
}

// handleTabDrag reorders tabs while the pointer is dragged across the strip.
// Reordering changes the tab's local origin, so the first drag event after a
// move only re-baselines the position instead of moving again.
func (a *App) handleTabDrag(gtx C, tab *Tab, drag *gesture.Drag) {
	step := gtx.Dp(unit.Dp(28))
	for {
		ev, ok := drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			return
		}
		switch ev.Kind {
		case pointer.Press:
			a.tabDragPath = tab.Path
			a.tabDragLastX = int(ev.Position.X)
			a.tabDragSuppress = false
		case pointer.Drag:
			if a.tabDragPath != tab.Path {
				continue
			}
			if a.tabDragSuppress {
				a.tabDragLastX = int(ev.Position.X)
				a.tabDragSuppress = false
				continue
			}
			dx := int(ev.Position.X) - a.tabDragLastX
			switch {
			case dx > step:
				if a.moveTabBy(tab, 1) {
					a.tabDragSuppress = true
				} else {
					a.tabDragLastX = int(ev.Position.X)
				}
			case dx < -step:
				if a.moveTabBy(tab, -1) {
					a.tabDragSuppress = true
				} else {
					a.tabDragLastX = int(ev.Position.X)
				}
			}
		case pointer.Release, pointer.Cancel:
			a.tabDragPath = ""
		}
	}
}

func (a *App) moveTabBy(tab *Tab, delta int) bool {
	i := -1
	for j, t := range a.tabs {
		if t == tab {
			i = j
			break
		}
	}
	j := i + delta
	if i < 0 || j < 0 || j >= len(a.tabs) {
		return false
	}
	a.tabs[i], a.tabs[j] = a.tabs[j], a.tabs[i]
	a.active = j
	a.storeActiveGroup()
	a.syncActiveTreeSelection()
	a.currentTabList().ScrollTo(j)
	a.invalidateWindow()
	return true
}

// iconChip is a 32dp ghost icon button used in the header. Passing the accent
// colour marks it as active (soft accent tile).
func (a *App) iconChip(gtx C, clk *widget.Clickable, draw func(C, image.Point, color.NRGBA), fn func(), col color.NRGBA) D {
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := gtx.Dp(unit.Dp(32))
		gtx.Constraints = layout.Exact(image.Pt(sz, sz))
		bg := color.NRGBA{}
		if col == a.ui.Accent {
			bg = a.ui.AccentSoft
		}
		if clk.Hovered() {
			if bg.A == 0 {
				bg = a.ui.Surface2
			}
			if col == a.ui.TextFaint {
				col = a.ui.Text
			}
		}
		fillRRect(gtx, image.Rect(0, 0, sz, sz), bg, float32(gtx.Dp(unit.Dp(9))))
		d := gtx.Dp(unit.Dp(16))
		off := op.Offset(image.Pt((sz-d)/2, (sz-d)/2)).Push(gtx.Ops)
		draw(gtx, image.Pt(d, d), col)
		off.Pop()
		return D{Size: image.Pt(sz, sz)}
	})
}
