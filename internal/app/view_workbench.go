package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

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
// sidebar, editor column and status bar. On compact windows the sidebar is
// presented as an overlay drawer so the editor keeps the full width.
// workbenchColumn is the floating-island workbench: title bar, activity rail,
// sidebar card, editor card and the status band. On compact windows the
// sidebar is an overlay drawer so the editor keeps the full width.
func (a *App) workbenchColumn(gtx C) D {
	sz := gtx.Constraints.Max
	gtx.Constraints = layout.Exact(sz)
	mode := a.mode(gtx)
	a.layoutCompact = mode.Compact
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.header(gtx) }),
		layout.Flexed(1, func(gtx C) D {
			if mode.Compact {
				return layout.Stack{Alignment: layout.NW}.Layout(gtx,
					layout.Stacked(func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return a.activityBar(gtx) }),
							layout.Flexed(1, func(gtx C) D { return a.editorColumn(gtx) }),
						)
					}),
					layout.Stacked(func(gtx C) D { return a.compactSidebar(gtx) }),
				)
			}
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

// compactSidebar draws the overlay sidebar used below breakpointCompactDp. A
// translucent scrim covers the editor (clicking it dismisses the drawer) while
// the activity bar stays uncovered so section switches keep working.
// compactSidebar draws the overlay sidebar used below breakpointCompactDp: a
// translucent scrim over the editor plus a floating sidebar card anchored
// after the activity rail. The rail stays uncovered so switching sections or
// toggling the sidebar closed keeps working without dismissing the drawer.
func (a *App) compactSidebar(gtx C) D {
	sz := gtx.Constraints.Max
	if !a.showSidebar {
		return D{Size: sz}
	}
	actW := gtx.Dp(activityBarWidth)
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	winDp := int(float32(sz.X) / pxPerDp)
	drawerDp := compactSidebarWidth(a.settings.SidebarWidth, winDp)
	drawerPx := gtx.Dp(unit.Dp(float32(drawerDp)))
	drawer, scrim := sidebarOverlayRect(image.Rect(0, 0, sz.X, sz.Y), actW, drawerPx)

	// Inset the floating card from the rail and canvas edges; the scrim then
	// starts at the card's right edge.
	padL, padT, padB, padR := gtx.Dp(unit.Dp(2)), gtx.Dp(unit.Dp(2)), gtx.Dp(unit.Dp(4)), gtx.Dp(unit.Dp(6))
	card := image.Rect(drawer.Min.X+padL, drawer.Min.Y+padT, drawer.Max.X-padR, drawer.Max.Y-padB)
	if card.Dx() < 140 {
		card = image.Rect(drawer.Min.X+padL, drawer.Min.Y+padT, drawer.Max.X, drawer.Max.Y-padB)
	}
	drawer = card
	if drawer.Max.X < sz.X {
		scrim = image.Rect(drawer.Max.X, scrim.Min.Y, sz.X, scrim.Max.Y)
	}

	scrimLayout := func(gtx C) {
		if scrim.Dx() <= 0 || scrim.Dy() <= 0 {
			return
		}
		clk := a.overlayAction("sidebar.scrim")
		off := op.Offset(scrim.Min).Push(gtx.Ops)
		defer off.Pop()
		gtx.Constraints = layout.Exact(scrim.Size())
		clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
			if clickedState(clk) {
				a.showSidebar = false
			}
			fillMax(gtx, withAlpha(uiScrim(a.ui), 132))
			return D{Size: gtx.Constraints.Max}
		})
	}
	paneLayout := func(gtx C) {
		off := op.Offset(drawer.Min).Push(gtx.Ops)
		defer off.Pop()
		gtx.Constraints = layout.Exact(drawer.Size())
		a.sidebarPane(gtx, drawer.Dx(), false)
	}
	return layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx C) D { scrimLayout(gtx); return D{Size: sz} }),
		layout.Stacked(func(gtx C) D { paneLayout(gtx); return D{Size: sz} }),
	)
}

// uiScrim is the base colour of overlay scrims: deep ink for the dark theme,
// a slate for the light theme.
func uiScrim(ui UI) color.NRGBA {
	if ui.Bg.R > 180 {
		return color.NRGBA{R: 0x1a, G: 0x24, B: 0x38, A: 0xff}
	}
	return color.NRGBA{R: 0x02, G: 0x04, B: 0x0a, A: 0xff}
}

// editorColumn lays out the editor as a floating island card: rounded corners,
// ambient shadow, hairline border, with the bottom drawer nested inside the
// same card so the editor and its problems/terminal share one surface.
func (a *App) editorColumn(gtx C) D {
	a.ensureGroups()
	a.syncGroups()
	a.releaseInactiveLayouts()
	full := gtx.Constraints.Max
	if full.X < 48 || full.Y < 48 {
		return D{Size: full}
	}
	padR := gtx.Dp(islandPad)
	padT := gtx.Dp(unit.Dp(2))
	padB := gtx.Dp(unit.Dp(4))
	card := image.Rect(0, padT, full.X-padR, full.Y-padB)
	if card.Dx() <= 0 || card.Dy() <= 0 {
		return D{Size: full}
	}
	radius := float32(gtx.Dp(radiusLg))
	a.island(gtx, card, radius, a.ui.Bg, a.ui.LineSoft, true)
	clipStack := clip.UniformRRect(card, int(radius)).Push(gtx.Ops)
	defer clipStack.Pop()
	off := op.Offset(card.Min).Push(gtx.Ops)
	defer off.Pop()
	gtx.Constraints = layout.Exact(card.Size())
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
	if splitAxisFor(a.splitVertical, a.mode(gtx).WidthDp) {
		axis = layout.Vertical
	}
	children := make([]layout.FlexChild, 0, len(a.groups)*2)
	for i := range a.groups {
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx C) D {
				w, h := gtx.Dp(unit.Dp(1)), gtx.Dp(unit.Dp(1))
				if axis == layout.Horizontal {
					gtx.Constraints = layout.Exact(image.Pt(w+8, gtx.Constraints.Max.Y))
					fillMax(gtx, a.ui.Bg)
					fillRRect(gtx, image.Rect(4, 12, 5, gtx.Constraints.Max.Y-12), a.ui.LineSoft, 0)
				} else {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
					fillMax(gtx, a.ui.Bg)
					paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(12, 0), Max: image.Pt(gtx.Constraints.Max.X-12, h)}.Op())
				}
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
	h := gtx.Dp(breadcrumbHeight)
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fillMax(gtx, a.ui.Bg)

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
	// Keep the trail short enough that the trailing Go action buttons always
	// fit; compact panes drop more ancestors.
	maxCrumbs := 5
	if a.layoutCompact {
		maxCrumbs = 3
	}
	if len(crumbs) > maxCrumbs {
		crumbs = append([]crumb{{label: "…"}}, crumbs[len(crumbs)-(maxCrumbs-1):]...)
	}
	children := make([]layout.FlexChild, 0, len(crumbs)*2+4)
	for i, c := range crumbs {
		c := c
		if i > 0 {
			children = append(children, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx C) D {
					d := gtx.Dp(unit.Dp(11))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoChevronRight, image.Pt(d, d), withAlpha(a.ui.TextFaint, 190))
					return D{Size: image.Pt(d, d)}
				})
			}))
		}
		last := i == len(crumbs)-1
		col := a.ui.TextFaint
		weight := font.Weight(400)
		if last {
			col = a.ui.Text
			weight = 500
		}
		draw := func(gtx C, col color.NRGBA) D {
			l := a.txt(c.label, textSmall, col, weight)
			l.MaxLines = 1
			return l.Layout(gtx)
		}
		if c.pos == nil && c.path == "" {
			children = append(children, layout.Rigid(func(gtx C) D {
				return draw(gtx, col)
			}))
			continue
		}
		clk := a.overlayAction("crumb." + itoa(a.renderingGroup) + "." + itoa(i))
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
	// The right edge of the breadcrumb row hosts contextual Go actions
	// (run/test the active package) and, for split panes, the close-pane button.
	if actions := a.editorGoActions(gtx, tab); actions != nil {
		children = append(children,
			layout.Flexed(1, flexFill),
			layout.Rigid(actions),
		)
	} else if closable {
		children = append(children, layout.Flexed(1, flexFill))
	}
	if closable {
		children = append(children,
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
					sz := image.Pt(gtx.Dp(unit.Dp(24)), gtx.Dp(unit.Dp(24)))
					gtx.Constraints = layout.Exact(sz)
					if clk.Hovered() {
						fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Hover, float32(gtx.Dp(unit.Dp(7))))
					}
					col := a.ui.TextFaint
					if clk.Hovered() {
						col = a.ui.Text
					}
					d := gtx.Dp(unit.Dp(12))
					off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
					a.drawIcon(gtx, icoX, image.Pt(d, d), col)
					off.Pop()
					return D{Size: sz}
				})
			}),
		)
	}
	return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// editorGoActions returns the contextual run/test buttons for a Go tab, or nil
// for files that are not runnable Go sources.
// editorGoActions returns the contextual run/test buttons for a Go tab, or nil
// for files that are not runnable Go sources.
func (a *App) editorGoActions(gtx C, tab *Tab) layout.Widget {
	if tab == nil || tab.Editor == nil || tab.Preview || tab.Large != nil || !isGoSource(tab.Path) {
		return nil
	}
	iconOnly := a.layoutCompact
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return a.goActionButton(gtx, "editor.run", "运行", true, iconOnly, func() { a.runCurrentPackage() })
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(6)), 0)} }),
			layout.Rigid(func(gtx C) D {
				return a.goActionButton(gtx, "editor.test", "测试", false, iconOnly, func() { a.testCurrentPackage() })
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(2)), 0)} }),
		)
	}
}

// goActionButton is the compact pill used for contextual Go actions. The
// primary action uses the accent tint; the secondary uses a neutral surface.
// goActionButton is the pill action used for contextual Go actions. Primary
// actions wear the brand gradient with a soft glow; secondary actions use a
// neutral surface pill.
func (a *App) goActionButton(gtx C, id, label string, primary, iconOnly bool, fn func()) D {
	// Split panes render the same tab buttons in parallel; a bare id would
	// make every pane share one Clickable and route clicks to the wrong pane.
	clk := a.overlayAction(id + "@g" + itoa(a.renderingGroup))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			// Running a package mutates tabs/drawer state; defer to the next
			// UI task so the layout pass stays side-effect free.
			a.post(fn)
		}
		hh := gtx.Dp(unit.Dp(24))
		from, to, fg, border := a.ui.Surface2, a.ui.Surface2, a.ui.TextDim, a.ui.LineSoft
		if primary {
			from, to, fg, border = a.ui.GradFrom, a.ui.GradTo, a.ui.OnAccent, color.NRGBA{}
		}
		if clk.Hovered() {
			if primary {
				from, to = a.ui.GradHoverFrom, a.ui.GradHoverTo
			} else {
				from, to, fg, border = a.ui.Surface3, a.ui.Surface3, a.ui.Text, a.ui.Line
			}
		}
		macro := op.Record(gtx.Ops)
		inner := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			gtx.Constraints.Max.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(11))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					if primary {
						a.drawIcon(gtx, icoPlay, image.Pt(d, d), fg)
					} else {
						a.drawIcon(gtx, icoCheckCircle, image.Pt(d, d), fg)
					}
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D {
					if iconOnly {
						return D{}
					}
					return layout.Inset{Left: unit.Dp(5), Right: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
						return a.txt(label, textTiny, fg, 600).Layout(gtx)
					})
				}),
			)
		})
		call := macro.Stop()
		sz := image.Pt(inner.Size.X, hh)
		gtx.Constraints = layout.Exact(sz)
		radius := float32(sz.Y) / 2
		if primary {
			if clk.Hovered() {
				fillGlow(gtx, image.Rect(1, 2, sz.X-1, sz.Y-2), radius, a.ui.Accent, 3, 0.35)
			}
			fillGradientRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), radius, from, to, true)
		} else {
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), from, radius)
			if border.A != 0 {
				strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
			}
		}
		off := op.Offset(image.Pt(0, (sz.Y-inner.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return D{Size: sz}
	})
}

// drawCheckIcon paints a small check glyph (used by the "test" action).

// --- activity bar ---------------------------------------------------------

func (a *App) activityBar(gtx C) D {
	a.tipText = ""
	w := gtx.Dp(activityBarWidth)
	h := gtx.Constraints.Max.Y
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	_, _, _, changes, _ := a.gitSnapshot()
	changeCount := len(changes)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(w, gtx.Dp(unit.Dp(6)))} }),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.explorer", 0, a.iconFunc(icoExplorer), 0, color.NRGBA{})
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.search", 1, a.iconFunc(icoSearch), 0, color.NRGBA{})
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.scm", 2, a.iconFunc(icoGit), changeCount, a.ui.Accent)
		}),
		layout.Rigid(func(gtx C) D {
			return a.activityButton(gtx, "activity.debug", 3, a.iconFunc(icoDebug), 0, color.NRGBA{})
		}),
		layout.Flexed(1, flexFill),
		layout.Rigid(func(gtx C) D {
			return a.activityIconButton(gtx, "activity.settings", a.iconFunc(icoSliders), a.openSettingsPanel)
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
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(activityRowH))
		gtx.Constraints = layout.Exact(sz)
		selected := a.showSidebar && a.sidebarTab == tab
		if clk.Hovered() {
			labels := []string{"资源管理器", "搜索", "源代码管理", "运行和调试"}
			if tab >= 0 && tab < len(labels) {
				a.tipText = labels[tab]
				a.tipTab = tab
			}
		}
		tsz := gtx.Dp(unit.Dp(38))
		tile := image.Rect((sz.X-tsz)/2, (sz.Y-tsz)/2, (sz.X+tsz)/2, (sz.Y+tsz)/2)
		radius := float32(gtx.Dp(unit.Dp(12)))
		switch {
		case selected:
			fillRRect(gtx, tile, a.ui.AccentSoft, radius)
			strokeRRect(gtx, tile, a.ui.AccentLine, radius)
		case clk.Hovered():
			fillRRect(gtx, tile, a.ui.Surface, radius)
			strokeRRect(gtx, tile, a.ui.LineSoft, radius)
		}
		col := a.ui.TextFaint
		if selected {
			col = a.ui.Accent
		} else if clk.Hovered() {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(20))
		off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
		draw(gtx, image.Pt(d, d), col)
		off.Pop()
		if badge > 0 {
			a.activityBadge(gtx, sz, badge)
		}
		return D{Size: sz}
	})
}

// activityBadge paints the numeric change counter over an activity-bar icon.
func (a *App) activityBadge(gtx C, sz image.Point, count int) {
	label := itoa(count)
	if count > 99 {
		label = "99+"
	}
	measure := gtx
	measure.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := a.txt(label, unit.Sp(8.5), a.ui.BgDeep, 700).Layout(measure)
	call := macro.Stop()
	bh := gtx.Dp(unit.Dp(14))
	bw := max(dims.Size.X+gtx.Dp(unit.Dp(6)), bh)
	x := min(sz.X/2+gtx.Dp(unit.Dp(1)), sz.X-bw-gtx.Dp(unit.Dp(2)))
	y := sz.Y/2 - gtx.Dp(unit.Dp(17))
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	fillRRect(gtx, image.Rect(0, 0, bw, bh), a.ui.Accent, float32(bh)/2)
	inner := op.Offset(image.Pt((bw-dims.Size.X)/2, (bh-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	inner.Pop()
	off.Pop()
}

func (a *App) activityIconButton(gtx C, id string, draw func(C, image.Point, color.NRGBA), fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			fn()
		}
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(activityRowH))
		gtx.Constraints = layout.Exact(sz)
		tsz := gtx.Dp(unit.Dp(38))
		tile := image.Rect((sz.X-tsz)/2, (sz.Y-tsz)/2, (sz.X+tsz)/2, (sz.Y+tsz)/2)
		radius := float32(gtx.Dp(unit.Dp(12)))
		if clk.Hovered() {
			fillRRect(gtx, tile, a.ui.Surface, radius)
			strokeRRect(gtx, tile, a.ui.LineSoft, radius)
		}
		col := a.ui.TextFaint
		if clk.Hovered() {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(19))
		off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
		draw(gtx, image.Pt(d, d), col)
		off.Pop()
		return D{Size: sz}
	})
}

// --- sidebar --------------------------------------------------------------

func (a *App) sidebar(gtx C) D {
	gapPx := gtx.Dp(islandGap)
	w := gtx.Dp(unit.Dp(a.settings.SidebarWidth))
	minW := gtx.Dp(unit.Dp(190))
	maxW := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(360)) - gapPx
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

	// A thin handle just right of the card resizes the sidebar. The drag is
	// processed before the final width is committed so the editor reflows in
	// the same frame.
	handle := image.Rect(w-4, 0, w+max(8, gtx.Dp(unit.Dp(10))), h)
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
	d := a.sidebarPane(gtx, w, a.sidebarResizing)
	d.Size.X += gapPx
	return d
}

// sidebarPane paints the sidebar surface at an explicit width. It is shared by
// the docked sidebar and the compact overlay drawer so both render the exact
// same content, header and scroll behaviour.
// sidebarPane paints the sidebar as a floating island card at an explicit
// width. It is shared by the docked sidebar and the compact overlay drawer.
func (a *App) sidebarPane(gtx C, w int, resizing bool) D {
	h := gtx.Constraints.Max.Y
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	padT := gtx.Dp(unit.Dp(2))
	padB := gtx.Dp(unit.Dp(4))
	card := image.Rect(0, padT, w, h-padB)
	if card.Dx() <= 0 || card.Dy() <= 0 {
		return D{Size: image.Pt(w, h)}
	}
	radius := float32(gtx.Dp(radiusLg))
	a.island(gtx, card, radius, a.ui.Surface, a.ui.LineSoft, true)
	if resizing {
		strokeRRect(gtx, card, a.ui.AccentLine, radius)
	}
	clipStack := clip.UniformRRect(card, int(radius)).Push(gtx.Ops)
	a.contentSidebar(gtx, card)
	clipStack.Pop()
	return D{Size: image.Pt(w, h)}
}

// contentSidebar lays out the sidebar content inside an already-painted card.
func (a *App) contentSidebar(gtx C, card image.Rectangle) {
	gtx.Constraints = layout.Exact(card.Size())
	off := op.Offset(card.Min).Push(gtx.Ops)
	defer off.Pop()
	a.sidebarContent(gtx)
}

func (a *App) sidebarContent(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return a.sidebarHeader(gtx) }),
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
	h := gtx.Dp(sidebarHeaderH)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: unit.Dp(14)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.Y = h
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						tw, th := gtx.Dp(unit.Dp(3)), gtx.Dp(unit.Dp(15))
						gtx.Constraints = layout.Exact(image.Pt(tw, th))
						fillGradientRRect(gtx, image.Rect(0, 0, tw, th), float32(tw)/2, a.ui.GradFrom, a.ui.GradTo, false)
						return D{Size: image.Pt(tw, th)}
					}),
					layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(9), 0)} }),
					layout.Rigid(func(gtx C) D {
						return a.txt(a.sidebarTitle(), textBody, a.ui.Text, 600).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if a.sidebarTab != 0 || a.root == "" || a.workspaceFileCount <= 0 {
							return D{}
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
							return a.countPill(gtx, itoa(a.workspaceFileCount), a.ui.TextDim, a.ui.Surface2)
						})
					}),
				)
			})
		}),
	}
	gap := func() layout.FlexChild {
		return layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(1)), 0)} })
	}
	switch a.sidebarTab {
	case 0:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.newfile", icoNewFile, func() {
					a.openTreePrompt("file", a.root, "")
				})
			}),
			gap(),
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.newdir", icoNewFolder, func() {
					a.openTreePrompt("dir", a.root, "")
				})
			}),
			gap(),
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.refresh", icoRefresh, a.refreshExplorer)
			}),
		)
	case 1:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.search.refresh", icoRefresh, func() {
					a.scheduleSearch()
				})
			}),
		)
	case 2:
		children = append(children,
			layout.Rigid(func(gtx C) D {
				return a.sidebarIconAction(gtx, "sidebar.scm.refresh", icoRefresh, a.refreshGitStatus)
			}),
		)
	}
	children = append(children,
		gap(),
		layout.Rigid(func(gtx C) D {
			return a.sidebarIconAction(gtx, "sidebar.close", icoX, func() { a.showSidebar = false })
		}),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (a *App) sidebarIconAction(gtx C, id string, icon iconID, fn func()) D {
	clk := a.overlayAction(id)
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) && fn != nil {
			fn()
		}
		sz := image.Pt(gtx.Dp(unit.Dp(28)), gtx.Dp(unit.Dp(28)))
		gtx.Constraints = layout.Exact(sz)
		bg := color.NRGBA{}
		if clk.Hovered() {
			bg = a.ui.Surface2
		}
		fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, float32(gtx.Dp(unit.Dp(8))))
		col := a.ui.TextFaint
		if clk.Hovered() {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(15))
		off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
		a.drawIcon(gtx, icon, image.Pt(d, d), col)
		off.Pop()
		return D{Size: sz}
	})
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
				layout.Rigid(func(gtx C) D { return a.explorerFilter(gtx) }),
				layout.Flexed(1, func(gtx C) D {
					if len(a.treeRows) == 0 {
						if a.root == "" {
							return a.sidebarEmpty(gtx,
								"未打开工作区", "从本地文件夹打开一个项目", "打开文件夹", a.pickFolderAsync)
						}
						if strings.TrimSpace(a.treeQuery) != "" {
							return a.sidebarEmpty(gtx,
								"没有匹配的文件", "换个关键词，或清空筛选条件", "清空筛选", func() {
									a.treeInput.SetText("")
									a.treeQuery = ""
									a.rebuildTreeRows()
								})
						}
						return a.sidebarEmpty(gtx,
							"工作区是空的", "没有可显示的文件或文件夹", "重新扫描", a.rebuildTreeRows)
					}
					return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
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
								return a.listScrollbar(gtx, &a.treeList, len(a.treeRows), gtx.Dp(treeRowHeight))
							}),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					if a.root == "" {
						return D{}
					}
					showHint := gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(300))
					return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(12), Top: unit.Dp(4), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(a.txt(fmt.Sprintf("%d 个文件", a.workspaceFileCount), textMicro, a.ui.TextFaint, 400).Layout),
							layout.Flexed(1, flexFill),
							layout.Rigid(func(gtx C) D {
								if !showHint {
									return D{}
								}
								return a.txt("右键：新建 / 重命名 / 删除", unit.Sp(10), a.ui.TextFaint, 400).Layout(gtx)
							}),
						)
					})
				}),
			)
		}),
		layout.Stacked(func(gtx C) D { return a.treeMenuView(gtx) }),
	)
}

// explorerFilter is the filename filter above the workspace tree. It reuses
// the flat workspace file list built by the background scan, so typing never
// touches the disk.
// explorerFilter is the filename filter above the workspace tree. It reuses
// the flat workspace file list built by the background scan, so typing never
// touches the disk.
func (a *App) explorerFilter(gtx C) D {
	if a.root == "" {
		return D{}
	}
	if got := strings.TrimSpace(a.treeInput.Text()); got != a.treeQuery {
		a.treeQuery = got
		a.treeList.Position = layout.Position{}
		a.rebuildTreeRows()
	}
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		hh := gtx.Dp(unit.Dp(32))
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, hh))
		fillRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, hh), a.ui.Surface2, float32(gtx.Dp(unit.Dp(10))))
		if gtx.Focused(&a.treeInput) {
			strokeRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, hh), a.ui.FocusRing, float32(gtx.Dp(unit.Dp(10))))
		} else {
			strokeRRect(gtx, image.Rect(0, 0, gtx.Constraints.Max.X, hh), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(10))))
		}
		return layout.Inset{Left: unit.Dp(9), Right: unit.Dp(6)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = hh
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(unit.Dp(13))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawIcon(gtx, icoSearch, image.Pt(d, d), a.ui.TextFaint)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(7), 0)} }),
				layout.Flexed(1, func(gtx C) D {
					style := material.Editor(a.th, &a.treeInput, trText("按文件名筛选…"))
					style.TextSize = textSmall
					style.Color = a.ui.Text
					style.HintColor = a.ui.TextFaint
					style.SelectionColor = a.ui.SelectionBg
					return style.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if a.treeInput.Text() == "" {
						return D{}
					}
					clk := a.overlayAction("explorer.filter.clear")
					return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
						if clickedState(clk) {
							a.treeInput.SetText("")
							a.treeQuery = ""
							a.rebuildTreeRows()
						}
						sz := image.Pt(gtx.Dp(unit.Dp(20)), gtx.Dp(unit.Dp(20)))
						gtx.Constraints = layout.Exact(sz)
						if clk.Hovered() {
							fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), a.ui.Surface3, float32(sz.Y)/2)
						}
						d := gtx.Dp(unit.Dp(10))
						off := op.Offset(image.Pt((sz.X-d)/2, (sz.Y-d)/2)).Push(gtx.Ops)
						a.drawIcon(gtx, icoX, image.Pt(d, d), a.ui.TextFaint)
						off.Pop()
						return D{Size: sz}
					})
				}),
			)
		})
	})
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
		h := gtx.Dp(unit.Dp(24))
		runeCount := len([]rune(label))
		w := max(gtx.Dp(unit.Dp(28)), gtx.Dp(unit.Dp(float32(14+runeCount*7))))
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		radius := float32(gtx.Dp(unit.Dp(7)))
		bg := a.ui.Surface2
		border := color.NRGBA{}
		col := a.ui.TextDim
		if on {
			bg = a.ui.AccentSoft
			border = a.ui.AccentLine
			col = a.ui.Accent
		} else if clk.Hovered() {
			bg = a.ui.Surface3
			col = a.ui.Text
		}
		fillRRect(gtx, image.Rect(0, 0, w, h), bg, radius)
		if border.A != 0 {
			strokeRRect(gtx, image.Rect(0, 0, w, h), border, radius)
		}
		l := a.txt(label, textTiny, col, 600)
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
					d := gtx.Dp(unit.Dp(13))
					gtx.Constraints = layout.Exact(image.Pt(d, d))
					a.drawTreeFileIcon(gtx, row.Path, image.Pt(d, d), a.ui.TextFaint)
					return D{Size: image.Pt(d, d)}
				}),
				layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(6), 0)} }),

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
			// A pending cherry-pick, revert or merge blocks every other git
			// operation. Without a banner the user has no way out of it.
			state := a.gitSequencerPending()
			if state == "" {
				return D{}
			}
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx,
				a.txt("有未完成的"+gitSequencerLabel(state)+"，请先继续或中止", 10.5, a.ui.Warn, 500).Layout)
		}),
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
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(32)))
		gtx.Constraints = layout.Exact(sz)
		radius := float32(gtx.Dp(unit.Dp(10)))
		fg := a.ui.TextDim
		if primary {
			from, to := a.ui.GradFrom, a.ui.GradTo
			if clk.Hovered() {
				from, to = a.ui.GradHoverFrom, a.ui.GradHoverTo
			}
			fillGradientRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), radius, from, to, true)
			fg = a.ui.OnAccent
		} else {
			bg, border := a.ui.Surface2, a.ui.LineSoft
			if clk.Hovered() {
				bg, border, fg = a.ui.Surface3, a.ui.Line, a.ui.Text
			}
			fillRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), bg, radius)
			strokeRRect(gtx, image.Rect(0, 0, sz.X, sz.Y), border, radius)
		}
		weight := font.Weight(500)
		if primary {
			weight = 600
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			return a.txt(label, textSmall, fg, weight).Layout(gtx)
		})
	})
}

// --- bottom panel ---------------------------------------------------------

func (a *App) vscodePanel(gtx C) D {
	width := gtx.Constraints.Max.X
	minH := gtx.Dp(unit.Dp(140))
	if a.mode(gtx).Short {
		// Short windows give the editor more vertical room.
		minH = gtx.Dp(unit.Dp(104))
	}
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	// maxPanelHeight works in device pixels; gtx.Dp(1) was only a coarse
	// approximation at fractional DPI scaling.
	maxH := maxPanelHeight(gtx.Constraints.Max.Y, minH, int(pxPerDp+0.5))
	h := gtx.Dp(unit.Dp(a.panelHeightDp))
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	handleH := max(6, gtx.Dp(unit.Dp(6)))
	handle := image.Rect(0, 0, width, handleH)
	func() {
		defer clip.Rect(handle).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &a.panelResizeTag)
		pointer.CursorNorthSouthResize.Add(gtx.Ops)
	}()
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
	paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(width, 1)}.Op())
	if a.panelResizing {
		fillGradient(gtx, image.Rect(0, 0, width, 2), a.ui.GradFrom, a.ui.GradTo, true)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(width, handleH))
			return D{Size: image.Pt(width, handleH)}
		}),
		layout.Flexed(1, func(gtx C) D { return a.drawerContent(gtx) }),
	)
}

// --- icons ----------------------------------------------------------------

// activityTipLayer draws a small label next to the hovered activity-bar icon.
// It is not a modal overlay; the card takes no pointer input so clicking still
// reaches the activity button underneath.
// activityTipLayer draws a floating label next to the hovered activity-rail
// icon. It takes no pointer input, so clicks still reach the button beneath.
func (a *App) activityTipLayer(gtx C) D {
	if a.tipText == "" || a.showLogoMenu || a.hasModalOverlay() {
		return D{}
	}
	label := trText(a.tipText)
	paddingX := gtx.Dp(unit.Dp(10))
	height := gtx.Dp(unit.Dp(26))
	measure := gtx
	measure.Constraints.Min.X = 0
	measure.Constraints.Min.Y = 0
	macro := op.Record(gtx.Ops)
	dims := a.txt(label, textTiny, a.ui.Text, 500).Layout(measure)
	call := macro.Stop()
	width := dims.Size.X + paddingX*2
	x := gtx.Dp(unit.Dp(58))
	y := gtx.Dp(headerHeight) + gtx.Dp(unit.Dp(6)) + gtx.Dp(activityRowH)*a.tipTab + (gtx.Dp(activityRowH)-height)/2
	if x+width > gtx.Constraints.Max.X-gtx.Dp(unit.Dp(8)) {
		return D{}
	}
	rect := image.Rect(x, y, x+width, y+height)
	fillRRect(gtx, image.Rect(x-1, y, x+width+1, y+height+2), withAlpha(a.ui.Shadow, 40), float32(height+2)/2)
	fillRRect(gtx, rect, a.ui.SurfaceHi, float32(height)/2)
	strokeRRect(gtx, rect, a.ui.Line, float32(height)/2)
	off := op.Offset(image.Pt(x+paddingX, y+(height-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: image.Pt(width, height)}
}
