package app

import (
	"image"
	"image/color"

	"gioui.org/gesture"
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
	h := gtx.Dp(unit.Dp(44))
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.Line, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(ww, h)}.Op())

	beamW := min(gtx.Dp(unit.Dp(420)), ww*42/100)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.brandButton),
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
				children := []layout.FlexChild{
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkTreeToggle, a.drawTreeIcon, func() {
							a.showSidebar = !a.showSidebar
						}, a.ui.TextFaint)
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.iconChip(gtx, &a.clkPanelToggle, a.drawPanelIcon, func() {
							a.showDrawer = !a.showDrawer
						}, a.ui.TextFaint)
					}),
				}
				children = append(children,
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
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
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
	h := gtx.Dp(unit.Dp(35))
	gtx.Constraints = layout.Exact(image.Pt(ww, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(ww, h)}.Op())
	layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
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
							a.tabHits = make(map[string]image.Rectangle, len(a.tabs))
						}
						cursorX := -list.Position.Offset
						return list.Layout(gtx, len(a.tabs), func(gtx C, i int) D {
							if i < 0 || i >= len(a.tabs) {
								return D{}
							}
							d := layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
								return a.tabPill(gtx, i, a.tabs[i], i == a.active && a.renderingGroup == a.activeGroup)
							})
							if activeGroup {
								a.tabHits[a.tabs[i].Path] = image.Rect(cursorX, 0, cursorX+d.Size.X, h)
							}
							cursorX += d.Size.X + gtx.Dp(unit.Dp(6))
							return d
						})
					}),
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

func (a *App) tabPill(gtx C, idx int, tab *Tab, active bool) D {
	openClk, closeClk := a.ensureTabMaps(tab)
	drag := a.tabDragFor(tab.Path)
	a.handleTabDrag(gtx, tab, drag)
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
							// Never shrink a.tabs from inside the virtualized tab
							// list callback: subsequent visible rows still index
							// the old slice and can panic. Close on the next UI
							// task, after this frame has finished its tab layout.
							closed = true
							idx := idx
							a.post(func() { a.closeTab(idx) })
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
		// VSCode tabs are flat: the active tab blends into the editor and
		// carries a hairline accent on top instead of a rounded pill.
		hh := gtx.Dp(unit.Dp(34))
		sz := image.Pt(inner.Size.X, hh)
		bg := color.NRGBA{}
		if active {
			bg = a.ui.Bg
		} else if openClk.Hovered() {
			bg = a.ui.Surface3
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, 0)
		if active {
			accentH := max(1, gtx.Dp(unit.Dp(1)))
			paint.FillShape(gtx.Ops, a.ui.Accent, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(sz.X, accentH)}.Op())
		}
		paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(sz.X-1, 0), Max: image.Pt(sz.X, sz.Y)}.Op())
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
