package app

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// tabBarSecondary maps a right-click on the tab strip to the tab under the
// pointer. The hit rectangles are recorded while the virtualized strip lays out
// its visible tabs, so the mapping respects horizontal scrolling.
func (a *App) tabBarSecondary(gtx C, size image.Point) {
	if a.renderingGroup != a.activeGroup {
		return
	}
	if len(a.tabHits) == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.tabBarTag)
		pass.Pop()
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.tabBarTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || pe.Kind != pointer.Press {
			continue
		}
		if pe.Buttons.Contain(pointer.ButtonPrimary) {
			a.tabMenu = false
			continue
		}
		if !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		path := ""
		for p, r := range a.tabHits {
			if pe.Position.X >= float32(r.Min.X) && pe.Position.X <= float32(r.Max.X) {
				path = p
				break
			}
		}
		if path == "" {
			continue
		}
		a.tabMenu = true
		a.gitMenu = false
		a.gitBranchMenu = false
		a.tabMenuPath = path
		a.tabMenuX = int(pe.Position.X) + gtx.Dp(unit.Dp(12))
		a.tabMenuY = gtx.Dp(unit.Dp(34))
		return
	}
}

func (a *App) tabMenuEntries() []contextMenuEntry {
	path := a.tabMenuPath
	if path == "" {
		return nil
	}
	return []contextMenuEntry{
		{id: "tab.menu.close", label: "关闭", run: func() {
			a.tabMenu = false
			if tab, _, i := a.findTab(path); tab != nil && i >= 0 {
				a.closeTab(i)
			}
		}},
		{id: "tab.menu.closeOthers", label: "关闭其他", run: func() {
			a.tabMenu = false
			a.closeOtherTabs(path)
		}},
		{id: "tab.menu.closeRight", label: "关闭右侧", run: func() {
			a.tabMenu = false
			a.closeTabsRight(path)
		}},
		{id: "tab.menu.copyPath", label: "复制路径", run: func() {
			a.tabMenu = false
			a.clipboardText = path
			a.status = "已复制路径"
		}},
	}
}

func (a *App) tabMenuView(gtx C) D {
	if !a.tabMenu {
		return D{}
	}
	// Let the menu overflow the 35dp tab strip; it is anchored just below the
	// clicked tab and Gio does not clip children to layout constraints.
	g := gtx
	if g.Constraints.Max.Y < gtx.Dp(unit.Dp(320)) {
		g.Constraints.Max.Y = gtx.Dp(unit.Dp(320))
	}
	return a.contextMenuView(g, a.tabMenuEntries(), a.tabMenuX, a.tabMenuY)
}

func (a *App) closeOtherTabs(keepPath string) {
	for i := len(a.tabs) - 1; i >= 0; i-- {
		if a.tabs[i].Path == keepPath {
			continue
		}
		if a.tabs[i].Dirty {
			a.status = "其他标签页有未保存改动，未全部关闭"
			continue
		}
		a.forceCloseTab(i)
	}
}

func (a *App) closeTabsRight(path string) {
	idx := -1
	for i, tab := range a.tabs {
		if tab.Path == path {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	for i := len(a.tabs) - 1; i > idx; i-- {
		if a.tabs[i].Dirty {
			a.status = "右侧标签页有未保存改动，未全部关闭"
			continue
		}
		a.forceCloseTab(i)
	}
}
