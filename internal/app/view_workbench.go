package app

import (
	"context"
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

	"lumen/internal/lsp"
)

// toggleSidebar selects a sidebar page, or hides the sidebar when the same
// activity icon is clicked twice (the VSCode behaviour).
func (a *App) toggleSidebar(tab int) {
	if a.showSidebar && a.sidebarTab == tab {
		a.showSidebar = false
		return
	}
	a.showSidebar = true
	a.sidebarTab = tab
	switch tab {
	case 0:
		a.treeQuery = ""
		a.treeInput.SetText("")
		a.rebuildTreeRows()
	case 1:
		a.focusTag = &a.searchInput
	case 2:
		a.ensureGitLoaded()
	}
	a.invalidateWindow()
}

// workbenchColumn is the VSCode-style workbench: title bar, activity bar,
// sidebar, editor column and status bar.
func (a *App) workbenchColumn(gtx C) D {
	sz := gtx.Constraints.Max
	gtx.Constraints = layout.Exact(sz)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.header(gtx) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return a.activityBar(gtx) }),
				layout.Rigid(func(gtx C) D {
					if !a.showSidebar {
						return D{}
					}
					return a.sidebar(gtx)
				}),
				layout.Flexed(1, func(gtx C) D { return a.editorColumn(gtx) }),
			)
		}),
		layout.Rigid(func(gtx C) D { return a.statusBar(gtx) }),
	)
}

func (a *App) editorColumn(gtx C) D {
	a.ensureGroups()
	a.syncGroups()
	a.releaseInactiveLayouts()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D { return a.groupsView(gtx) }),
		layout.Rigid(func(gtx C) D {
			if !a.showDrawer {
				return D{}
			}
			return a.vscodePanel(gtx)
		}),
	)
}

func (a *App) groupsView(gtx C) D {
	if len(a.groups) <= 1 {
		return a.groupView(gtx, 0)
	}
	axis := layout.Horizontal
	if a.splitVertical {
		axis = layout.Vertical
	}
	children := make([]layout.FlexChild, 0, len(a.groups)*2)
	for i := range a.groups {
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx C) D {
				w, h := gtx.Dp(unit.Dp(1)), gtx.Dp(unit.Dp(1))
				if axis == layout.Horizontal {
					gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
				} else {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
				}
				fillMax(gtx, a.ui.LineSoft)
				return D{Size: gtx.Constraints.Max}
			}))
		}
		idx := i
		children = append(children, layout.Flexed(1, func(gtx C) D { return a.groupView(gtx, idx) }))
	}
	return layout.Flex{Axis: axis}.Layout(gtx, children...)
}

func (a *App) groupView(gtx C, idx int) D {
	if idx < 0 || idx >= len(a.groups) {
		return D{Size: gtx.Constraints.Max}
	}
	return a.withGroup(idx, func() D {
		primary := idx == a.activeGroup
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.tabBar(gtx) }),
					layout.Rigid(func(gtx C) D {
						return a.breadcrumbsFor(gtx, a.activeTab(), len(a.groups) > 1)
					}),
					layout.Flexed(1, func(gtx C) D {
						return a.editorAreaFor(gtx, a.activeTab(), primary)
					}),
				)
			}),
			layout.Stacked(func(gtx C) D { return a.groupFocusLayer(gtx, idx) }),
			layout.Stacked(func(gtx C) D {
				if idx != a.activeGroup {
					return D{}
				}
				return a.tabMenuView(gtx)
			}),
		)
	})
}

func (a *App) groupFocusLayer(gtx C, idx int) D {
	if idx < 0 || idx >= len(a.groups) {
		return D{Size: gtx.Constraints.Max}
	}
	g := a.groups[idx]
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, g)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: g, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			a.activeGroup = idx
			a.tabMenu = false
			a.syncGroups()
			a.syncActiveTreeSelection()
		}
	}
	area.Pop()
	return D{Size: gtx.Constraints.Max}
}

func (a *App) splitEditor(vertical bool) {
	a.ensureGroups()
	a.syncGroups()
	if len(a.groups) >= 4 {
		a.status = "最多支持 4 个编辑器分组"
		return
	}
	g := a.groups[a.activeGroup]
	if len(g.tabs) == 0 {
		a.status = "当前分组没有打开的文件"
		return
	}
	tab := g.tabs[g.active]
	g.tabs = append(g.tabs[:g.active], g.tabs[g.active+1:]...)
	if len(g.tabs) == 0 {
		g.active = 0
	} else if g.active >= len(g.tabs) {
		g.active = len(g.tabs) - 1
	}
	ng := &editorGroup{tabs: []*Tab{tab}}
	ng.list.Axis = layout.Horizontal
	a.groups = append(a.groups, ng)
	a.activeGroup = len(a.groups) - 1
	a.splitVertical = vertical
	a.syncGroups()
	a.status = "已拆分编辑器"
}

func (a *App) closeGroup(idx int) {
	if len(a.groups) <= 1 || idx < 0 || idx >= len(a.groups) {
		return
	}
	g := a.groups[idx]
	for _, tab := range g.tabs {
		a.closeInLSP(tab)
		if tab.Large != nil {
			tab.Large.Close()
		}
		delete(a.tabClicks, tab.Path)
		delete(a.tabClose, tab.Path)
	}
	a.groups = append(a.groups[:idx], a.groups[idx+1:]...)
	if a.activeGroup >= len(a.groups) {
		a.activeGroup = len(a.groups) - 1
	}
	a.syncGroups()
	a.stopLSPIfNoGoTabs()
	a.updateProblems()
	a.focusEditor()
}

// --- breadcrumbs ----------------------------------------------------------

// breadcrumbParts returns the workspace-relative path segments shown under the
// tab strip. Keep the helper separate so the path logic is testable without a
// layout context.
func breadcrumbParts(root, path string) []string {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	if root != "" && root != "." {
		if rel, err := filepath.Rel(root, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			parts := strings.Split(filepath.ToSlash(rel), "/")
			return append([]string{filepath.Base(root)}, parts...)
		}
	}
	return strings.Split(filepath.ToSlash(path), "/")
}

// symbolChainAt returns the nested document symbols containing line. Document
// symbol ranges are zero-based and cover the full declaration body, which is
// what VSCode-style breadcrumbs show.
func symbolChainSymbolsAt(symbols []lsp.DocumentSymbol, line int) []lsp.DocumentSymbol {
	for _, sym := range symbols {
		if line < sym.Range.Start.Line || line > sym.Range.End.Line {
			continue
		}
		chain := []lsp.DocumentSymbol{sym}
		return append(chain, symbolChainSymbolsAt(sym.Children, line)...)
	}
	return nil
}

func symbolChainAt(symbols []lsp.DocumentSymbol, line int) []string {
	chain := symbolChainSymbolsAt(symbols, line)
	out := make([]string, 0, len(chain))
	for _, sym := range chain {
		out = append(out, sym.Name)
	}
	return out
}

const symbolBreadcrumbTTL = 2 * time.Second

// refreshSymbolBreadcrumbs keeps the active Go document's symbol tree warm.
// It is called from layout, but the TTL and loading flag make it a cheap no-op
// on most frames.
func (a *App) refreshSymbolBreadcrumbs(tab *Tab) {
	if tab == nil || tab.Path == "" || !isGoSource(tab.Path) || tab.SymbolsLoading {
		return
	}
	if a.lsp == nil || !a.lspReady() {
		return
	}
	if time.Since(tab.SymbolsAt) < symbolBreadcrumbTTL {
		return
	}
	tab.SymbolsLoading = true
	tab.SymbolsSeq++
	seq, path, service := tab.SymbolsSeq, tab.Path, a.lsp
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lspRequestTimeout)
		defer cancel()
		symbols, err := service.DocumentSymbol(ctx, path)
		a.post(func() {
			tab.SymbolsLoading = false
			if err != nil || seq != tab.SymbolsSeq {
				return
			}
			tab.Symbols = symbols
			tab.SymbolsAt = time.Now()
			a.invalidateWindow()
		})
	}()
}

func (a *App) breadcrumbsFor(gtx C, tab *Tab, closable bool) D {
	if tab == nil {
		return D{}
	}
	h := gtx.Dp(unit.Dp(26))
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fillMax(gtx, a.ui.Bg)
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(width, h)}.Op())

	a.refreshSymbolBreadcrumbs(tab)
	type crumb struct {
		label string
		path  string
		pos   *lsp.Position
	}
	crumbs := make([]crumb, 0, 8)
	cur := ""
	for i, part := range breadcrumbParts(a.root, tab.Path) {
		if a.root != "" {
			if i == 0 {
				cur = a.root
			} else {
				cur = filepath.Join(cur, part)
			}
		}
		crumbs = append(crumbs, crumb{label: part, path: cur})
	}
	if tab.Editor != nil {
		line := sourceLineOf(tab, tab.CursorLine)
		for _, sym := range symbolChainSymbolsAt(tab.Symbols, line) {
			pos := sym.SelectionRange.Start
			crumbs = append(crumbs, crumb{label: sym.Name, pos: &pos})
		}
	}
	if len(crumbs) > 5 {
		crumbs = append([]crumb{{label: "…"}}, crumbs[len(crumbs)-4:]...)
	}
	children := make([]layout.FlexChild, 0, len(crumbs)*2)
	for i, c := range crumbs {
		c := c
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx,
					a.txt("›", 10, a.ui.TextFaint, 400).Layout)
			}))
		}
		last := i == len(crumbs)-1
		col := a.ui.TextFaint
		weight := font.Weight(400)
		if last {
			col = a.ui.TextDim
			weight = 500
		}
		draw := func(gtx C, col color.NRGBA) D {
			l := a.txt(c.label, 10.5, col, weight)
			l.MaxLines = 1
			return l.Layout(gtx)
		}
		if c.pos == nil && c.path == "" {
			children = append(children, layout.Rigid(func(gtx C) D {
				return draw(gtx, col)
			}))
			continue
		}
		clk := a.ensurePalClick(4000 + i)
		children = append(children, layout.Rigid(func(gtx C) D {
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					if c.pos != nil {
						a.jumpToPosition(tab.Path, *c.pos)
						a.focusEditor()
					} else if c.path != "" {
						a.revealPathInExplorer(c.path)
					}
				}
				textCol := col
				if clk.Hovered() {
					textCol = a.ui.Accent
				}
				return draw(gtx, textCol)
			})
		}))
	}
	if closable {
		children = append(children,
			layout.Flexed(1, flexFill),
			layout.Rigid(func(gtx C) D {
				groupID := a.renderingGroup
				clk := a.overlayAction("group.close." + itoa(groupID))
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						// Do not shorten a.groups while groupsView is still
						// laying out the remaining panes; groupFocusLayer would
						// index a stale group and panic.
						a.post(func() { a.closeGroup(groupID) })
					}
					col := a.ui.TextFaint
					if clk.Hovered() {
						col = a.ui.Text
					}
					return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx,
						a.txt("×", 12, col, 500).Layout)
				})
			}),
		)
	}
	return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// --- activity bar ---------------------------------------------------------

func (a *App) activityBar(gtx C) D {
	a.tipText = ""
	w := gtx.Dp(unit.Dp(48))
	h := gtx.Constraints.Max.Y
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillMax(gtx, a.ui.BgDeep)
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(w-1, 0), Max: image.Pt(w, h)}.Op())

	_, _, _, changes, _ := a.gitSnapshot()
	changeCount := len(changes)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.explorer", 0, a.drawTreeIcon, 0, color.NRGBA{})
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.search", 1, a.drawSearchIcon, 0, color.NRGBA{})
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.scm", 2, a.drawGitIcon, changeCount, a.ui.Accent)
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.debug", 3, a.drawRunIcon, 0, color.NRGBA{})
		}),
		layout.Flexed(1, flexFill),
		layout.Rigid(func(gtx C) D {
			return a.activityIconButton(gtx, "activity.settings", a.drawGearIcon, a.openSettingsPanel)
		}),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(w, gtx.Dp(unit.Dp(8)))} }),
	)
}

func (a *App) activityButton(gtx C, id string, tab int, draw func(C, image.Point, color.NRGBA), badge int, badgeCol color.NRGBA) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.toggleSidebar(tab)
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(48)))
		gtx.Constraints = layout.Exact(sz)
		selected := a.showSidebar && a.sidebarTab == tab
		if clk.Hovered() {
			labels := []string{"资源管理器", "搜索", "源代码管理", "运行和调试"}
			if tab >= 0 && tab < len(labels) {
				a.tipText = labels[tab]
				a.tipTab = tab
			}
		}
		if selected {
			fillMax(gtx, a.ui.Surface2)
		} else if clk.Hovered() {
			fillMax(gtx, a.ui.Surface3)
		}
		if selected {
			paint.FillShape(gtx.Ops, a.ui.Accent, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(gtx.Dp(unit.Dp(2)), sz.Y)}.Op())
		}
		col := a.ui.TextFaint
		if selected {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(20))
		off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
		draw(gtx, image.Pt(d, d), col)
		off.Pop()
		if badge > 0 {
			d := gtx.Dp(unit.Dp(7))
			x := (sz.X+d)/2 + gtx.Dp(unit.Dp(3))
			y := (sz.Y-d)/2 - gtx.Dp(unit.Dp(4))
			paint.FillShape(gtx.Ops, badgeCol, clip.Ellipse{Min: image.Pt(x, y), Max: image.Pt(x+d, y+d)}.Op(gtx.Ops))
		}
		return D{Size: sz}
	})
}

func (a *App) activityIconButton(gtx C, id string, draw func(C, image.Point, color.NRGBA), fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(48)))
		gtx.Constraints = layout.Exact(sz)
		if clk.Hovered() {
			fillMax(gtx, a.ui.Surface3)
		}
		d := gtx.Dp(unit.Dp(18))
		off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
		draw(gtx, image.Pt(d, d), a.ui.TextFaint)
		off.Pop()
		return D{Size: sz}
	})
}

// --- sidebar --------------------------------------------------------------

func (a *App) sidebar(gtx C) D {
	w := gtx.Dp(unit.Dp(a.settings.SidebarWidth))
	minW := gtx.Dp(unit.Dp(180))
	maxW := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(360))
	if maxW < minW {
		maxW = minW
	}
	if w < minW {
		w = minW
	}
	if w > maxW {
		w = maxW
	}
	h := gtx.Constraints.Max.Y

	// A thin right edge resizes the sidebar. The drag is processed before the
	// final width is committed so the editor reflows in the same frame.
	handleW := max(4, gtx.Dp(unit.Dp(4)))
	handle := image.Rect(w-handleW/2, 0, w+handleW/2, h)
	func() {
		defer clip.Rect(handle).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &a.sidebarResizeTag)
		pointer.CursorEastWestResize.Add(gtx.Ops)
	}()
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.sidebarResizeTag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			a.sidebarResizing = true
			a.sidebarResizeFrom = int(pe.Position.X)
			a.sidebarResizeW = w
		case pointer.Drag:
			if !a.sidebarResizing {
				continue
			}
			nw := a.sidebarResizeW + int(pe.Position.X) - a.sidebarResizeFrom
			if nw < minW {
				nw = minW
			}
			if nw > maxW {
				nw = maxW
			}
			a.settings.SidebarWidth = int(float32(nw) / pxPerDp)
		case pointer.Release:
			if a.sidebarResizing {
				a.sidebarResizing = false
				a.persistSettings()
			}
		}
	}
	w = gtx.Dp(unit.Dp(a.settings.SidebarWidth))
	if w < minW {
		w = minW
	}
	if w > maxW {
		w = maxW
	}

	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.Line, clip.Rect{Min: image.Pt(w-1, 0), Max: image.Pt(w, h)}.Op())
	if a.sidebarResizing {
		paint.FillShape(gtx.Ops, a.ui.Accent, clip.Rect{Min: image.Pt(w-1, 0), Max: image.Pt(w, h)}.Op())
	}
	return a.sidebarContent(gtx)
}

func (a *App) sidebarContent(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.sidebarHeader(gtx) }),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D { return a.sidebarBody(gtx) }),
	)
}

func (a *App) sidebarTitle() string {
	switch a.sidebarTab {
	case 1:
		return "搜索"
	case 2:
		return "源代码管理"
	case 3:
		return "运行和调试"
	default:
		return "资源管理器"
	}
}

func (a *App) sidebarHeader(gtx C) D {
	h := gtx.Dp(unit.Dp(36))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.Y = 0
			return layout.Inset{Left: unit.Dp(14)}.Layout(gtx,
				a.txt(a.sidebarTitle(), 11, a.ui.TextDim, 600).Layout)
		}),
		layout.Flexed(1, flexFill),
	}
	gap := func() layout.FlexChild {
		return layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(2), 0)} })
	}
	switch a.sidebarTab {
	case 0:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.newfile", a.drawNewFileIcon, func() {
					a.openTreePrompt("file", a.root, "")
				})
			}),
			gap(),
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.newdir", func(gtx C, sz image.Point, col color.NRGBA) {
					a.drawFolderIcon(gtx, sz, col, false)
				}, func() {
					a.openTreePrompt("dir", a.root, "")
				})
			}),
			gap(),
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.refresh", a.drawRefreshIcon, a.refreshExplorer)
			}),
		)
	case 1:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.search.refresh", a.drawRefreshIcon, func() {
					a.scheduleSearch()
				})
			}),
		)
	case 2:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.scm.refresh", a.drawRefreshIcon, a.refreshGitStatus)
			}),
		)
	}
	children = append(children,
		gap(),
		layout.Rigid(func(gtx C) D {
			return a.sidebarIconAction(gtx, "sidebar.close", a.drawCloseIcon, func() { a.showSidebar = false })
		}),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (a *App) sidebarIconAction(gtx C, id string, draw func(C, image.Point, color.NRGBA), fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(24)), gtx.Dp(unit.Dp(24)))
		gtx.Constraints = layout.Exact(sz)
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
		}
		col := a.ui.TextFaint
		if clk.Hovered() {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(14))
		layout.Center.Layout(gtx, func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			draw(gtx, image.Pt(d, d), col)
			return D{Size: image.Pt(d, d)}
		})
		return D{Size: sz}
	})
}

func (a *App) drawNewFileIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	strokeRRectPx(gtx, image.Rect(int(w*0.22), int(h*0.12), int(w*0.66), int(h*0.88)), 2, col, 1.3)
	var plus clip.Path
	plus.Begin(gtx.Ops)
	plus.MoveTo(f32.Pt(w*0.72, h*0.62))
	plus.LineTo(f32.Pt(w*0.72, h*0.92))
	plus.MoveTo(f32.Pt(w*0.57, h*0.77))
	plus.LineTo(f32.Pt(w*0.87, h*0.77))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: plus.End(), Width: 1.3}.Op())
}

func (a *App) drawRefreshIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	cx, cy := w/2, h/2
	r := w * 0.30
	ring := clip.Ellipse{Min: image.Pt(int(cx-r), int(cy-r)), Max: image.Pt(int(cx+r), int(cy+r))}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: ring.Path(gtx.Ops), Width: 1.35}.Op())
	var arrow clip.Path
	arrow.Begin(gtx.Ops)
	arrow.MoveTo(f32.Pt(cx+r*0.15, cy-r))
	arrow.LineTo(f32.Pt(cx+r*0.85, cy-r*0.35))
	arrow.LineTo(f32.Pt(cx+r*0.15, cy-r*0.15))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: arrow.End(), Width: 1.3}.Op())
}

func (a *App) drawCloseIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	arm := w * 0.24
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w/2-arm, h/2-arm))
	p.LineTo(f32.Pt(w/2+arm, h/2+arm))
	p.MoveTo(f32.Pt(w/2+arm, h/2-arm))
	p.LineTo(f32.Pt(w/2-arm, h/2+arm))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.3}.Op())
}

func (a *App) sidebarEmpty(gtx C, title, subtitle, actionLabel string, action func()) D {
	return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Top: unit.Dp(26)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				d := gtx.Dp(unit.Dp(26))
				gtx.Constraints = layout.Exact(image.Pt(d, d))
				a.drawFolderIcon(gtx, image.Pt(d, d), withAlpha(a.ui.TextFaint, 160), false)
				return D{Size: image.Pt(d, d)}
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(14)))} }),
			layout.Rigid(func(gtx C) D {
				return a.txt(title, 12.5, a.ui.Text, 500).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(5)))} }),
			layout.Rigid(func(gtx C) D {
				return a.txt(subtitle, 10.5, a.ui.TextFaint, 400).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(10)))} }),
			layout.Rigid(func(gtx C) D {
				return a.linkButton(gtx, "sidebar.empty."+actionLabel, actionLabel, action)
			}),
		)
	})
}

func (a *App) sidebarBody(gtx C) D {
	switch a.sidebarTab {
	case 1:
		return a.sidebarSearch(gtx)
	case 2:
		return a.sidebarSourceControl(gtx)
	case 3:
		return a.sidebarDebug(gtx)
	default:
		return a.sidebarExplorer(gtx)
	}
}

func (a *App) sidebarExplorer(gtx C) D {
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					if len(a.treeRows) == 0 {
						if a.root == "" {
							return a.sidebarEmpty(gtx,
								"未打开工作区", "从本地文件夹打开一个项目", "打开文件夹", a.pickFolderAsync)
						}
						return a.sidebarEmpty(gtx,
							"工作区是空的", "没有可显示的文件或文件夹", "重新扫描", a.rebuildTreeRows)
					}
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
						return layout.Stack{Alignment: layout.NW}.Layout(gtx,
							layout.Stacked(func(gtx C) D {
								d := a.treeList.Layout(gtx, len(a.treeRows), func(gtx C, i int) D {
									return a.treeRow(gtx, a.treeRows[i])
								})
								a.treeListSecondary(gtx, d.Size)
								// Folder expand/collapse must be applied after the list has
								// finished iterating; changing the rows slice from inside
								// its row callback is what previously made folders appear
								// unexpandable (and could panic the list).
								a.applyTreeRebuildPending()
								return d
							}),
							layout.Stacked(func(gtx C) D {
								return a.listScrollbar(gtx, &a.treeList, len(a.treeRows), gtx.Dp(unit.Dp(26)))
							}),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					if a.root == "" {
						return D{}
					}
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10), Top: unit.Dp(2), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(a.txt(fmt.Sprintf("%d 个文件", a.workspaceFileCount), 9.5, a.ui.TextFaint, 400).Layout),
							layout.Flexed(1, flexFill),
							layout.Rigid(a.txt("右键：新建 / 重命名 / 删除", 9, a.ui.TextFaint, 400).Layout),
						)
					})
				}),
			)
		}),
		layout.Stacked(func(gtx C) D { return a.treeMenuView(gtx) }),
	)
}

func (a *App) sidebarSearch(gtx C) D {
	if a.searchInput.Text() != a.searchRaw {
		a.scheduleSearch()
	}
	rows := a.searchResultRows()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return a.textField(gtx, &a.searchInput, "搜索工作区文件…", 30, 8)
					}),
					layout.Rigid(func(gtx C) D {
						if a.searchInput.Text() == "" {
							return D{}
						}
						clk := a.overlayAction("search.clear")
						return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
							if clickedState(clk) {
								a.searchInput.SetText("")
								a.scheduleSearch()
							}
							return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, a.txt("×", 15, a.ui.TextFaint, 400).Layout)
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return a.searchFilterChip(gtx, "search.case", "Aa", "区分大小写", a.searchCase, func() { a.searchFilterToggle("case") })
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(3), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.searchFilterChip(gtx, "search.whole", "W", "全字匹配", a.searchWhole, func() { a.searchFilterToggle("whole") })
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(3), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.searchFilterChip(gtx, "search.regex", ".*", "正则表达式", a.searchRegex, func() { a.searchFilterToggle("regex") })
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						return a.searchFilterChip(gtx, "search.replaceToggle", "替换", "跨文件替换", a.searchReplaceOpen, func() {
							a.searchReplaceOpen = !a.searchReplaceOpen
						})
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),
					layout.Rigid(func(gtx C) D {
						if a.searchQuery == "" {
							return D{}
						}
						label := "0"
						if n := len(a.searchHits); n > 0 {
							label = fmt.Sprintf("%d", n)
						}
						if a.searchPending {
							label = "…"
						}
						return a.txt(label, 10, a.ui.TextFaint, 500).Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if !a.searchReplaceOpen {
				return D{}
			}
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return a.textField(gtx, &a.searchReplaceInput, "替换为…", 30, 8)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
							return a.searchReplaceAction(gtx)
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			if len(rows) == 0 {
				switch {
				case a.searchPending && a.searchQuery != "":
					return a.emptyState(gtx, "dots", "搜索中…", "正在扫描工作区", "", nil)
				case a.searchQuery != "":
					return a.emptyState(gtx, "search", "没有匹配结果", "换个关键词或关闭筛选条件", "", nil)
				default:
					return a.emptyState(gtx, "search", "搜索工作区", "Ctrl+Shift+F · 支持 Aa / W / .* 筛选", "", nil)
				}
			}
			return layout.Stack{Alignment: layout.NW}.Layout(gtx,
				layout.Stacked(func(gtx C) D {
					return a.searchList.Layout(gtx, len(rows), func(gtx C, i int) D {
						return a.searchRowView(gtx, rows[i])
					})
				}),
				layout.Stacked(func(gtx C) D {
					return a.listScrollbar(gtx, &a.searchList, len(rows), gtx.Dp(unit.Dp(27)))
				}),
			)
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
				label := "输入关键词开始搜索"
				if a.searchQuery != "" {
					label = fmt.Sprintf("%d 个结果", len(a.searchHits))
					if a.searchEngine != "" {
						label += " · " + a.searchEngine
					}
				}
				return a.txt(label, 9.5, a.ui.TextFaint, 400).Layout(gtx)
			})
		}),
	)
}

// searchFilterChip is the small Aa / W / .* toggle above the result list.
func (a *App) searchFilterChip(gtx C, id, label, hint string, on bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		h := gtx.Dp(unit.Dp(22))
		w := max(gtx.Dp(unit.Dp(24)), gtx.Dp(unit.Dp(float32(12+len([]rune(label))*6))))
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		bg := a.ui.Surface3
		col := a.ui.TextDim
		if on {
			bg = a.ui.AccentSoft
			col = a.ui.Accent
		} else if clk.Hovered() {
			bg = a.ui.Surface
		}
		fillRRect(gtx, image.Rect(0, 0, w, h), bg, float32(gtx.Dp(unit.Dp(5))))
		l := a.txt(label, 10, col, 600)
		l.MaxLines = 1
		return layout.Center.Layout(gtx, l.Layout)
	})
}

// searchRowView renders one file group header or one matching line.
func (a *App) searchRowView(gtx C, row searchRow) D {
	if row.Group {
		return a.searchGroupRow(gtx, row)
	}
	h := row.Hit
	clk := a.overlayAction(fmt.Sprintf("search.hit:%s:%d:%d", h.Path, h.Line, h.Col))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.openSearchHit(h)
		}
		height := gtx.Dp(unit.Dp(28))
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, height))
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(4, 1, gtx.Constraints.Max.X-4, height-1), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
		}
		return layout.Inset{Left: unit.Dp(30), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = height
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(unit.Dp(34)), height))
					return a.txt(itoa(h.Line), 9.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D {
					return a.searchPreview(gtx, h)
				}),
			)
		})
	})
}

func (a *App) searchGroupRow(gtx C, row searchRow) D {
	clk := a.overlayAction("search.group:" + row.Path)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.toggleSearchGroup(row.Path)
		}
		height := gtx.Dp(unit.Dp(26))
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, height))
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(4, 1, gtx.Constraints.Max.X-4, height-1), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
		}
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = height
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(10))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					if row.Expanded {
						a.drawChevron(gtx, image.Pt(d, d), a.ui.TextFaint)
					} else {
						a.drawChevronRight(gtx, image.Pt(d, d), a.ui.TextFaint)
					}
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(4), 0)} }),

				layout.Rigid(func(gtx C) D {
					l := a.txt(filepathBase(row.Path), 11, a.ui.Text, 500)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Flexed(1, flexFill),
				layout.Rigid(func(gtx C) D {
					return a.txt(itoa(row.Count), 9.5, a.ui.TextFaint, 400).Layout(gtx)
				}),
			)
		})
	})
}

// searchPreview paints the matched line with the match itself emphasized.
func (a *App) searchPreview(gtx C, h searchHit) D {
	text := strings.TrimLeft(h.Text, " \t")
	trimmed := len(h.Text) - len(text)
	from, to := h.MatchFrom-trimmed, h.MatchTo-trimmed
	if from < 0 {
		from = 0
	}
	if to < from || to > len(text) {
		to = len(text)
	}
	parts := []struct {
		text   string
		accent bool
	}{}
	if from > 0 && from <= len(text) {
		parts = append(parts, struct {
			text   string
			accent bool
		}{text[:from], false})
	}
	if to > from {
		parts = append(parts, struct {
			text   string
			accent bool
		}{text[from:to], true})
	}
	if to < len(text) {
		parts = append(parts, struct {
			text   string
			accent bool
		}{text[to:], false})
	}
	if len(parts) == 0 {
		parts = append(parts, struct {
			text   string
			accent bool
		}{text, false})
	}
	children := make([]layout.FlexChild, 0, len(parts))
	for _, part := range parts {
		part := part
		children = append(children, layout.Rigid(func(gtx C) D {
			col := a.ui.TextDim
			weight := font.Weight(400)
			if part.accent {
				col = a.ui.Accent
				weight = 600
			}
			l := a.mono(part.text, 10, col)
			l.Font.Weight = weight
			l.MaxLines = 1
			return l.Layout(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (a *App) sidebarSourceControl(gtx C) D {
	a.ensureGitLoaded()
	repo, _, branch, changes, errText := a.gitSnapshot()
	loading := a.gitIsLoading()
	ahead, behind, busy, _ := a.gitMeta()
	if !repo {
		if loading {
			return layout.Center.Layout(gtx, a.txt("正在读取 Git 状态…", 11, a.ui.TextDim, 400).Layout)
		}
		msg := "未检测到 Git 仓库"
		if errText != "" {
			msg = errText
		}
		return a.emptyState(gtx, "git", msg, "", "重新检测", a.refreshGitStatus)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						a.drawGitIcon(gtx, image.Pt(d, d), a.ui.Accent)
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),
					layout.Rigid(func(gtx C) D {
						l := a.txt(branch, 11.5, a.ui.Text, 500)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexFill),
					layout.Rigid(func(gtx C) D {
						if ahead == 0 && behind == 0 {
							return D{}
						}
						return a.txt(fmt.Sprintf("↑%d ↓%d", ahead, behind), 9.5, a.ui.TextFaint, 400).Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Flexed(1, func(gtx C) D {
			if len(changes) == 0 {
				return a.emptyState(gtx, "check", "没有更改", "工作区是干净的", "", nil)
			}
			return a.sidebarGitList.Layout(gtx, len(changes), func(gtx C, i int) D {
				ch := changes[i]
				clk := a.ensurePalClick(3000 + i)
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) && !busy {
						a.openGitDiffFrom(ch.Path, ch.OrigPath, ch.Staged())
					}
					if clk.Hovered() {
						fillMax(gtx, a.ui.Surface3)
					}
					sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(25)))
					gtx.Constraints = layout.Exact(sz)
					return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return a.txt(ch.Code(), 10, gitCodeColor(a, ch.Code()), 600).Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(8), 0)} }),
							layout.Flexed(1, func(gtx C) D {
								return a.txt(ch.DisplayPath(), 10.5, a.ui.TextDim, 400).Layout(gtx)
							}),
						)
					})
				})
			})
		}),
		layout.Rigid(func(gtx C) D { return a.hline(gtx, a.ui.LineSoft) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx,
				func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return a.sidebarButton(gtx, "sidebar.scm.history", "查看提交历史", false, func() {
								a.openGitHistory("")
							})
						}),
						layout.Rigid(func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(unit.Dp(4)))} }),
						layout.Rigid(func(gtx C) D {
							return a.sidebarButton(gtx, "sidebar.scm.open", "打开源代码管理面板", false, func() {
								a.openSourceControl()
							})
						}),
					)
				})
		}),
	)
}

func (a *App) sidebarDebug(gtx C) D {
	status := a.debugStatusText()
	if status == "" {
		status = "未启动调试"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(10), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
				return a.txt(status, 11, a.ui.TextDim, 400).Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx,
				func(gtx C) D {
					return a.sidebarButton(gtx, "sidebar.debug.start", "启动 / 继续调试", true, a.startOrContinueDebug)
				})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx,
				func(gtx C) D {
					return a.sidebarButton(gtx, "sidebar.debug.stop", "停止调试", false, a.stopDebug)
				})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx,
				func(gtx C) D {
					return a.sidebarButton(gtx, "sidebar.debug.panel", "打开调试面板", false, func() {
						a.showDrawer = true
						a.drawerTab = 3
					})
				})
		}),
		layout.Flexed(1, flexFill),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Bottom: unit.Dp(10)}.Layout(gtx,
				a.txt("F5 启动 · Shift+F5 停止", 9.5, a.ui.TextFaint, 400).Layout)
		}),
	)
}

func (a *App) sidebarButton(gtx C, id, label string, primary bool, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(30)))
		gtx.Constraints = layout.Exact(sz)
		bg := a.ui.Surface3
		col := a.ui.Text
		if primary {
			bg = a.ui.AccentSoft
			col = a.ui.Accent
		}
		if clk.Hovered() {
			bg = withAlpha(a.ui.Accent, 32)
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(6))))
		layout.Center.Layout(gtx, a.txtRaw(label, 11, col, 500).Layout)
		return D{Size: sz}
	})
}

// --- bottom panel ---------------------------------------------------------

func (a *App) vscodePanel(gtx C) D {
	width := gtx.Constraints.Max.X
	minH := gtx.Dp(unit.Dp(140))
	maxH := gtx.Constraints.Max.Y - gtx.Dp(unit.Dp(160))
	if maxH < minH {
		maxH = minH
	}
	h := gtx.Dp(unit.Dp(a.panelHeightDp))
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	handleH := max(5, gtx.Dp(unit.Dp(5)))
	handle := image.Rect(0, 0, width, handleH)
	func() {
		defer clip.Rect(handle).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &a.panelResizeTag)
		pointer.CursorNorthSouthResize.Add(gtx.Ops)
	}()
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.panelResizeTag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			a.panelResizing = true
			a.panelResizeFrom = int(pe.Position.Y)
			a.panelResizeH = h
		case pointer.Drag:
			if !a.panelResizing {
				continue
			}
			nh := a.panelResizeH - (int(pe.Position.Y) - a.panelResizeFrom)
			if nh < minH {
				nh = minH
			}
			if nh > maxH {
				nh = maxH
			}
			a.panelHeightDp = float32(nh) / pxPerDp
		case pointer.Release:
			if a.panelResizing {
				a.panelResizing = false
				a.settings.PanelHeight = int(a.panelHeightDp)
				a.persistSettings()
			}
		}
	}
	h = gtx.Dp(unit.Dp(a.panelHeightDp))
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fillMax(gtx, a.ui.Surface)
	paint.FillShape(gtx.Ops, a.ui.Line, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(width, 1)}.Op())
	if a.panelResizing {
		paint.FillShape(gtx.Ops, a.ui.Accent, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(width, 1)}.Op())
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(width, handleH))
			if a.panelResizing {
				fillMax(gtx, withAlpha(a.ui.Accent, 24))
			}
			return D{Size: image.Pt(width, handleH)}
		}),
		layout.Flexed(1, func(gtx C) D { return a.drawerContent(gtx) }),
	)
}

// --- icons ----------------------------------------------------------------

func (a *App) drawRunIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w*0.32, h*0.22))
	p.LineTo(f32.Pt(w*0.78, h*0.50))
	p.LineTo(f32.Pt(w*0.32, h*0.78))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.4}.Op())
}

func (a *App) drawPanelIcon(gtx C, sz image.Point, col color.NRGBA) {
	w, h := float32(sz.X), float32(sz.Y)
	strokeRRectPx(gtx, image.Rect(int(w*0.16), int(h*0.20), int(w*0.84), int(h*0.80)), 2, col, 1.3)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(w*0.16, h*0.60))
	p.LineTo(f32.Pt(w*0.84, h*0.60))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.3}.Op())
}

// activityTipLayer draws a small label next to the hovered activity-bar icon.
// It is not a modal overlay; the card takes no pointer input so clicking still
// reaches the activity button underneath.
func (a *App) activityTipLayer(gtx C) D {
	if a.tipText == "" || a.showLogoMenu || a.hasModalOverlay() {
		return D{}
	}
	label := a.tipText
	paddingX := gtx.Dp(unit.Dp(9))
	height := gtx.Dp(unit.Dp(24))
	measure := gtx
	measure.Constraints.Min.X = 0
	macro := op.Record(gtx.Ops)
	dims := a.txt(label, 10.5, a.ui.Text, 500).Layout(measure)
	macro.Stop()
	textW := dims.Size.X
	width := textW + paddingX*2
	x := gtx.Dp(unit.Dp(52))
	y := gtx.Dp(unit.Dp(44+8)) + gtx.Dp(unit.Dp(float32(a.tipTab*48)))
	// Keep the tip inside the window on small screens.
	if x+width > gtx.Constraints.Max.X-gtx.Dp(unit.Dp(8)) {
		return D{}
	}
	fillRRect(gtx, image.Rect(x, y, x+width, y+height), a.ui.Surface3, float32(gtx.Dp(unit.Dp(5))))
	strokeRRect(gtx, image.Rect(x, y, x+width, y+height), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(5))))
	return layout.Inset{Left: unit.Dp(0), Right: unit.Dp(0)}.Layout(gtx, func(gtx C) D {
		off := op.Offset(image.Pt(x+paddingX, y+(height-gtx.Dp(unit.Dp(15)))/2)).Push(gtx.Ops)
		defer off.Pop()
		return a.txt(label, 10.5, a.ui.Text, 500).Layout(gtx)
	})
}
