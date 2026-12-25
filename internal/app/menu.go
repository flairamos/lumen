package app

import (
	"image"
	"image/color"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// logoMenuItem is one entry of the brand menu shown when clicking the logo.
type logoMenuItem struct {
	id    string
	label string
	icon  string
	run   func()
}

func (a *App) logoMenuItems() []logoMenuItem {
	themeLabel := "切换到浅色主题"
	themeIcon := "sun"
	if !a.dark {
		themeLabel = "切换到深色主题"
		themeIcon = "moon"
	}
	items := []logoMenuItem{
		{"new", "新建文件…", "plus", a.newFile},
		{"openFolder", "打开文件夹…", "files", a.pickFolderAsync},
	}
	if a.root != "" {
		items = append(items,
			logoMenuItem{"switchWorkspace", "切换工作区…", "files", a.openWorkspacePicker},
			logoMenuItem{"closeWorkspace", "关闭工作区", "x", a.closeWorkspace},
		)
	}
	return append(items, []logoMenuItem{
		{"files", "工作区文件", "files", func() {
			a.closeAllOverlays()
			a.showSidebar = true
			a.sidebarTab = 0
			a.rebuildTreeRows()
		}},
		{"search", "在文件中搜索", "search", func() {
			a.closeAllOverlays()
			a.showSidebar = true
			a.sidebarTab = 1
			a.searchInput.SetText("")
			a.focusTag = &a.searchInput
		}},
		{"terminal", "终端", "terminal", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 2
			if a.terminalPane != nil {
				a.terminalPane.Focus()
			}
		}},
		{"git", "源代码管理", "git", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 1
			a.gitView = gitViewChanges
			a.gitRequestRefresh()
		}},
		{"problems", "问题", "alert", func() {
			a.closeAllOverlays()
			a.showDrawer = true
			a.drawerTab = 0
		}},
		{"saveAll", "保存全部", "save", a.saveAll},
		{"theme", themeLabel, themeIcon, a.toggleTheme},
		{"settings", "打开设置", "sliders", func() {
			a.closeAllOverlays()
			a.showSettings = true
		}},
		{"keys", "键盘快捷方式", "panel", func() {
			a.closeAllOverlays()
			a.showKeys = true
		}},
		{"about", "关于 Lumen", "info", func() {
			a.closeAllOverlays()
			a.showLogoMenu = false
			a.showAbout = true
		}},
	}...)
}

func (a *App) closeAllOverlays() {
	a.closeImportPopup()
	a.closeTreeSubOverlays()
	for _, entry := range a.overlayStack() {
		entry.close()
	}
	a.treeMenu = false
	a.tabMenu = false
	a.termShellMenu = false
	a.gitMenu = false
	a.gitBranchMenu = false
	a.gitHeaderMenu = false
	a.gitHunkMenu = false
	a.gitStashMenu = false
	a.gitHistoryMenu = false
	a.showLogoMenu = false
	a.keyCaptureID = ""
	a.clearFocus = false
}

// logoMenuLayer draws the brand dropdown above everything else. The backdrop
// only catches clicks (it does not dim the editor) so the menu feels like a
// lightweight popover rather than a modal.
func (a *App) logoMenuLayer(gtx C) D {
	if !a.showLogoMenu {
		return D{Size: gtx.Constraints.Max}
	}
	sz := gtx.Constraints.Max
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			if a.clkMenuBackdrop.Clicked(gtx) {
				a.showLogoMenu = false
				gtx.Execute(op.InvalidateCmd{})
			}
			return a.clkMenuBackdrop.Layout(gtx, func(gtx C) D {
				return D{Size: sz}
			})
		}),
		layout.Stacked(func(gtx C) D { return a.logoMenuCard(gtx) }),
	)
}

func (a *App) logoMenuCard(gtx C) D {
	items := a.logoMenuItems()
	rowH := gtx.Dp(unit.Dp(32))
	w := gtx.Dp(unit.Dp(232))
	x := gtx.Dp(unit.Dp(12))
	y := gtx.Dp(headerHeight) + gtx.Dp(unit.Dp(4))
	h := rowH*len(items) + gtx.Dp(unit.Dp(16))
	gtx.Constraints = layout.Exact(gtx.Constraints.Max)
	return offset(gtx, image.Pt(x, y), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		rect := image.Rect(0, 0, w, h)
		radius := float32(gtx.Dp(radiusLg))
		a.island(gtx, rect, radius, a.ui.SurfaceHi, a.ui.Line, true)
		stack := clip.UniformRRect(rect, int(radius)).Push(gtx.Ops)
		defer stack.Pop()
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			children := make([]layout.FlexChild, 0, len(items))
			for _, it := range items {
				it := it
				children = append(children, layout.Rigid(func(gtx C) D {
					return a.logoMenuRow(gtx, it, rowH)
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	})
}

func (a *App) logoMenuRow(gtx C, it logoMenuItem, h int) D {
	clk := a.overlayAction("menu." + it.id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.showLogoMenu = false
			it.run()
		}
		hovered := clk.Hovered()
		bg := color.NRGBA{}
		fg := a.ui.TextDim
		iconCol := a.ui.TextFaint
		if hovered {
			bg = a.ui.AccentSoft
			fg = a.ui.Text
			iconCol = a.ui.Accent
		}
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
		fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, h), bg, float32(gtx.Dp(unit.Dp(9))))
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = h
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(15))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawMenuIcon(gtx, it.icon, image.Pt(d, d), iconCol)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(10), 0)} }),
				layout.Rigid(func(gtx C) D {
					return a.txt(it.label, textSmall, fg, 500).Layout(gtx)
				}),
			)
		})
		return D{Size: image.Pt(gtx.Constraints.Max.X, h)}
	})
}

// drawMenuIcon paints the small line icons used by the brand menu.

func strokeRRectPx(gtx C, r image.Rectangle, radius int, col color.NRGBA, width float32) {
	rr := clip.RRect{Rect: r, SE: radius, SW: radius, NE: radius, NW: radius}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: rr.Path(gtx.Ops), Width: width}.Op())
}

var _ = op.Offset
