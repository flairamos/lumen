package app

import (
	"fmt"
	"gioui.org/font"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Terminal tab metrics, in dp.
const (
	termTabBarHeightDp = 28
	termTabBarInsetDp  = 8
	termTabMinDp       = 64
	termTabMaxDp       = 220
	termTabPadDp       = 20
	termTabCloseDp     = 18
)

// newTerminalRenameEditor builds the inline tab-title editor. It must be
// created before use (widget.Editor contains a mutex, so it is never copied
// once it has been used).
func newTerminalRenameEditor() widget.Editor {
	var e widget.Editor
	e.SingleLine = true
	e.InputHint = key.HintText
	return e
}

// Title is the tab label: a user rename wins, then the shell's OSC title, then
// "directory — shell". An exited resident shell gets a "(已退出)" suffix and a
// running one-shot command adds "(运行中)".
func (t *terminalPane) Title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.titleLocked()
}

// titleLocked implements Title. mu must be held.
func (t *terminalPane) titleLocked() string {
	title := strings.TrimSpace(t.customTitle)
	if title == "" && t.shellView != nil {
		// OSC 0/2 window title, which most CLI tools set. conhost also titles a
		// classic console with the executable path; that is not a meaningful
		// title, so it falls through to the "directory — shell" label.
		if osc := strings.TrimSpace(t.shellView.title); meaningfulOSCTitle(osc, t.effectiveShellLocked()) {
			title = osc
		}
	}
	if title == "" {
		title = t.sessionLabelLocked()
	}
	if t.shellStarted && t.shellExited && t.shellSession == nil && !t.shellStarting {
		title += " " + trText("(已退出)")
	}
	if t.oneshotRunning {
		title += " " + trText("(运行中)")
	}
	return title
}

// meaningfulOSCTitle reports whether an OSC window title is more useful than
// the directory/shell fallback. conhost sets the child executable's path as the
// initial title, which would otherwise replace every tab's useful label.
func meaningfulOSCTitle(title, shell string) bool {
	title = strings.TrimSpace(title)
	if title == "" {
		return false
	}
	base := strings.ToLower(pathBase(title))
	shellBase := strings.ToLower(pathBase(strings.TrimSpace(shell)))
	if base == shellBase {
		return false
	}
	switch base {
	case "powershell", "powershell.exe", "pwsh", "pwsh.exe", "cmd", "cmd.exe",
		"bash", "bash.exe", "conhost.exe", "openconsole.exe":
		return false
	}
	return true
}

// sessionLabelLocked is the fallback title: "directory — shell".
func (t *terminalPane) sessionLabelLocked() string {
	dir := ""
	if cwd := strings.TrimSpace(t.cwd); cwd != "" {
		base := pathBase(cwd)
		if base != "." && base != "/" && base != `\` && base != "" {
			dir = base
		}
	}
	shell := shellDisplayName(t.effectiveShellLocked())
	if t.shellLabel != "" {
		shell = t.shellLabel
	}
	if dir != "" {
		return dir + " — " + shell
	}
	return shell
}

// newTerminal creates another interactive shell pane and makes it active.
func (a *App) newTerminal() *terminalPane {
	return a.newTerminalAt(a.root)
}

// newTerminalAt creates an interactive terminal starting in cwd.
func (a *App) newTerminalAt(cwd string) *terminalPane {
	p := newTerminalPane(a)
	if p == nil {
		return nil
	}
	p.SetCwd(cwd)
	a.addTerminal(p)
	return p
}

// newTerminalWithShell creates an interactive terminal that runs shell instead
// of the configured default. The global setting is left untouched, so picking a
// shell for one terminal does not change what the next one starts.
func (a *App) newTerminalWithShell(shell string) *terminalPane {
	p := a.newTerminalAt(a.root)
	if p == nil {
		return nil
	}
	p.SetShell(shell)
	return p
}

// newTaskTerminal creates a pane for one-shot task/debug/test runs. It never
// auto-starts a resident shell, so its output stays on screen after the command
// exits; an explicit Restart turns it into an interactive terminal.
func (a *App) newTaskTerminal() *terminalPane {
	p := newTerminalPane(a)
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.taskOnly = true
	p.mu.Unlock()
	p.SetCwd(a.root)
	a.addTerminal(p)
	return p
}

// addTerminal appends p and makes it the active pane.
func (a *App) addTerminal(p *terminalPane) {
	a.terminals = append(a.terminals, p)
	a.terminalIdx = len(a.terminals) - 1
	a.terminalPane = p
}

// activateTerminal makes p the active pane when it is still open.
func (a *App) activateTerminal(p *terminalPane) {
	for i, q := range a.terminals {
		if q == p {
			a.terminalIdx = i
			a.terminalPane = p
			return
		}
	}
}

func (a *App) selectTerminal(idx int) {
	if idx < 0 || idx >= len(a.terminals) {
		return
	}
	a.terminalIdx = idx
	a.terminalPane = a.terminals[idx]
	a.showDrawer = true
	a.drawerTab = 2
	a.terminalPane.Focus()
}

func (a *App) closeTerminal(idx int) {
	if idx < 0 || idx >= len(a.terminals) || len(a.terminals) <= 1 {
		return
	}
	p := a.terminals[idx]
	p.Close()
	a.terminals = append(a.terminals[:idx], a.terminals[idx+1:]...)
	if idx < a.terminalIdx {
		a.terminalIdx--
	}
	if a.terminalIdx >= len(a.terminals) {
		a.terminalIdx = len(a.terminals) - 1
	}
	a.terminalPane = a.terminals[a.terminalIdx]
}

// closeTerminalPanes closes the panes in drop, keeping at least one terminal
// open. The active pane is preserved by identity, never by index.
func (a *App) closeTerminalPanes(drop []*terminalPane) {
	if len(drop) == 0 {
		return
	}
	dropSet := make(map[*terminalPane]bool, len(drop))
	for _, p := range drop {
		if p != nil {
			dropSet[p] = true
		}
	}
	if len(dropSet) == 0 {
		return
	}
	keep := make([]*terminalPane, 0, len(a.terminals))
	for _, p := range a.terminals {
		if dropSet[p] {
			p.Close()
			continue
		}
		keep = append(keep, p)
	}
	if len(keep) == 0 {
		return // never leave the drawer without a terminal
	}
	active := a.terminalPane
	a.terminals = keep
	a.terminalIdx = 0
	a.terminalPane = keep[0]
	if active != nil {
		for i, p := range keep {
			if p == active {
				a.terminalIdx = i
				a.terminalPane = active
				break
			}
		}
	}
	a.invalidateWindow()
}

// closeOtherTerminals closes every terminal except keep. The caller passes the
// pane list snapshotted when the menu opened.
func (a *App) closeOtherTerminals(keep *terminalPane, panes []*terminalPane) {
	drop := make([]*terminalPane, 0, len(panes))
	for _, p := range panes {
		if p != nil && p != keep {
			drop = append(drop, p)
		}
	}
	a.closeTerminalPanes(drop)
}

// closeTerminalsRightOf closes the terminals to the right of keep in the
// snapshotted tab order.
func (a *App) closeTerminalsRightOf(keep *terminalPane, panes []*terminalPane) {
	drop := make([]*terminalPane, 0, len(panes))
	found := false
	for _, p := range panes {
		if found && p != nil {
			drop = append(drop, p)
		}
		if p == keep {
			found = true
		}
	}
	a.closeTerminalPanes(drop)
}

// runnableTerminal returns the pane one-shot runs (tests, debug, go run, ...)
// should use. A resident interactive shell is never hijacked: the run goes to
// an idle task pane, or a new task pane is created.
func (a *App) runnableTerminal() *terminalPane {
	if len(a.terminals) == 0 {
		if a.terminalPane != nil {
			a.terminals = append(a.terminals, a.terminalPane)
			a.terminalIdx = 0
		} else if p := a.newTerminal(); p != nil {
			return p
		}
	}
	for _, p := range a.terminals {
		if p != nil && p.taskOnly && !p.Busy() {
			a.activateTerminal(p)
			return p
		}
	}
	if p := a.terminalPane; p != nil && p.taskOnly && !p.Busy() {
		return p
	}
	return a.newTaskTerminal()
}

func (a *App) closeAllTerminals() {
	for _, p := range a.terminals {
		if p != nil {
			p.Close()
		}
	}
	a.terminals = nil
	a.terminalPane = nil
}

func (a *App) reloadTerminals(shell string) {
	for _, p := range a.terminals {
		if p != nil {
			p.Reload(shell)
		}
	}
}

func (a *App) terminalsSetCwd(dir string) {
	for _, p := range a.terminals {
		if p != nil {
			p.SetCwd(dir)
		}
	}
}

// displayTitle is the label the tab bar paints.
func (t *terminalPane) displayTitle() string { return t.Title() }

// tabMenuEntries builds the terminal tab's right-click menu. Paths and titles
// are captured now (closures never see a row index), and the pane list is
// snapshotted so "close other/right" cannot act on tabs that moved meanwhile.
func (p *terminalPane) tabMenuEntries(a *App) []contextMenuEntry {
	p.mu.Lock()
	title := p.titleLocked()
	cwd := p.cwd
	exited := p.hadSession && p.shellSession == nil && !p.shellStarting &&
		!p.oneshotRunning && !p.oneshotStarting
	p.mu.Unlock()
	panes := append([]*terminalPane(nil), a.terminals...)
	id := fmt.Sprintf("term.menu.%d.", p.uid)
	entries := []contextMenuEntry{
		{id: id + "rename", label: trText("重命名"), run: func() {
			p.closeTabMenu()
			a.startTerminalRename(p)
		}},
		{id: id + "copytitle", label: trText("复制标题"), run: func() {
			p.closeTabMenu()
			a.clipboardText = title
		}},
		{id: id + "newat", label: trText("在此目录新建终端"), run: func() {
			p.closeTabMenu()
			if np := a.newTerminalAt(cwd); np != nil {
				a.showDrawer = true
				a.drawerTab = 2
				np.Focus()
			}
		}},
		{id: id + "closeothers", label: trText("关闭其他"), run: func() {
			p.closeTabMenu()
			a.closeOtherTerminals(p, panes)
		}},
		{id: id + "closeright", label: trText("关闭右侧"), run: func() {
			p.closeTabMenu()
			a.closeTerminalsRightOf(p, panes)
		}},
	}
	if exited {
		entries = append(entries, contextMenuEntry{id: id + "restart", label: trText("重新启动"), run: func() {
			p.closeTabMenu()
			p.RestartShell()
			p.Focus()
		}})
	}
	return entries
}

// startTerminalRename opens the inline title editor on p.
func (a *App) startTerminalRename(p *terminalPane) {
	p.mu.Lock()
	p.tabMenu = false
	p.renaming = true
	p.renameInput.SetText(p.titleLocked())
	p.mu.Unlock()
	a.focusTag = &p.renameInput
	a.invalidateWindow()
}

// commitTerminalRename applies the typed title (empty restores the automatic
// one) and returns focus to the terminal.
func (a *App) commitTerminalRename(p *terminalPane) {
	p.mu.Lock()
	p.renaming = false
	p.customTitle = strings.TrimSpace(p.renameInput.Text())
	p.mu.Unlock()
	p.Focus()
	a.invalidateWindow()
}

// cancelTerminalRename abandons the edit.
func (a *App) cancelTerminalRename(p *terminalPane) {
	p.mu.Lock()
	p.renaming = false
	p.mu.Unlock()
	p.Focus()
	a.invalidateWindow()
}

// openTerminalTabMenu shows the context menu for p at the given drawer-relative
// position and makes p the active tab.
func (a *App) openTerminalTabMenu(p *terminalPane, x, y int) {
	for _, q := range a.terminals {
		q.closeTabMenu()
	}
	a.activateTerminal(p)
	p.mu.Lock()
	p.tabMenu = true
	p.tabMenuX = x
	p.tabMenuY = y
	p.tabMenuAt = time.Now()
	p.mu.Unlock()
	a.invalidateWindow()
}

// terminalTabsBar is the compact pane switcher above the terminal screen.
func (a *App) terminalTabsBar(gtx C) D {
	h := gtx.Dp(unit.Dp(termTabBarHeightDp))
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	children := make([]layout.FlexChild, 0, len(a.terminals)*2+4)
	x := 0
	for i, p := range a.terminals {
		idx := i
		p := p
		active := idx == a.terminalIdx
		children = append(children, layout.Rigid(func(gtx C) D {
			d := a.terminalTab(gtx, h, x, p, active)
			x += d.Size.X
			return d
		}))
		if len(a.terminals) > 1 {
			children = append(children, layout.Rigid(func(gtx C) D {
				d := a.terminalTabClose(gtx, h, x, p)
				x += d.Size.X
				return d
			}))
		}
	}
	children = append(children,
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(4)), 0)} }),
		layout.Rigid(func(gtx C) D {
			clk := a.overlayAction("terminal.new")
			return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
				if clickedState(clk) {
					// x is the running tab-bar cursor; the closure runs after
					// every tab before it has been laid out, so reading it here
					// anchors the popover after the last tab instead of stale 0.
					a.openTerminalShellMenu(x, h)
				}
				w := gtx.Dp(unit.Dp(26))
				gtx.Constraints = layout.Exact(image.Pt(w, h))
				if clk.Hovered() {
					fillRRect(gtx, image.Rect(1, 2, w-1, h-2), a.ui.Surface2, float32(gtx.Dp(unit.Dp(8))))
				}
				col := a.ui.TextFaint
				if clk.Hovered() {
					col = a.ui.Text
				}
				d := gtx.Dp(unit.Dp(13))
				off := op.Offset(image.Pt((w-d)/2, (h-d)/2)).Push(gtx.Ops)
				a.drawIcon(gtx, icoPlus, image.Pt(d, d), col)
				off.Pop()
				return D{Size: image.Pt(w, h)}
			})
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, h)} }),
		layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(6)), 0)} }),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

// terminalTab draws one tab: adaptive width, ellipsis and an inline rename
// editor. startX is the tab's offset inside the tab strip, used to anchor the
// context menu in the drawer's coordinate space.
func (a *App) terminalTab(gtx C, h, startX int, p *terminalPane, active bool) D {
	label := p.displayTitle()
	col := a.ui.TextDim
	weight := font.Weight(500)
	if active {
		col = a.ui.Text
		weight = 600
	}
	style := a.txt(label, unit.Sp(11.5), col, weight)
	gtxLabel := gtx
	gtxLabel.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(unit.Dp(termTabMaxDp-termTabPadDp)), 1<<20)}
	macro := op.Record(gtx.Ops)
	labelDims := style.Layout(gtxLabel)
	labelCall := macro.Stop()
	w := labelDims.Size.X + gtx.Dp(unit.Dp(termTabPadDp))
	w = max(gtx.Dp(unit.Dp(termTabMinDp)), min(gtx.Dp(unit.Dp(termTabMaxDp)), w))
	gtx.Constraints = layout.Exact(image.Pt(w, h))

	// Right-click opens the per-tab menu. The clip gives the raw pointer target
	// the same hit area as the tab itself.
	func() {
		defer clip.Rect(image.Rect(0, 0, w, h)).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &p.tabTag)
		pointer.CursorPointer.Add(gtx.Ops)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &p.tabTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok || !pe.Buttons.Contain(pointer.ButtonSecondary) {
			continue
		}
		menuX := gtx.Dp(unit.Dp(termTabBarInsetDp)) + startX + int(pe.Position.X)
		menuY := h + 2
		a.openTerminalTabMenu(p, menuX, menuY)
		return D{Size: image.Pt(w, h)}
	}

	if p.renaming {
		return a.terminalRenameField(gtx, p, w, h)
	}

	clk := a.overlayAction("terminal.tab." + itoa64(p.uid))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.selectTerminal(a.terminalIndex(p))
		}
		bg := color.NRGBA{}
		if clk.Hovered() && !active {
			col = a.ui.Text
			bg = a.ui.Surface2
		}
		if active {
			bg = a.ui.Surface2
			fillRRect(gtx, image.Rect(1, 2, w-1, h-1), bg, float32(gtx.Dp(unit.Dp(8))))
			strokeRRect(gtx, image.Rect(1, 2, w-1, h-1), a.ui.LineSoft, float32(gtx.Dp(unit.Dp(8))))
		} else if bg.A > 0 {
			fillRRect(gtx, image.Rect(1, 2, w-1, h-1), bg, float32(gtx.Dp(unit.Dp(8))))
		}
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		off := op.Offset(image.Pt(gtx.Dp(unit.Dp(termTabPadDp))/2, max(0, (h-labelDims.Size.Y)/2))).Push(gtx.Ops)
		labelCall.Add(gtx.Ops)
		off.Pop()
		return D{Size: image.Pt(w, h)}
	})
}

// terminalRenameField draws p's inline title editor and commits/cancels on
// Enter/Escape.
func (a *App) terminalRenameField(gtx C, p *terminalPane, w, h int) D {
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &p.renameInput, Name: key.NameEnter},
			key.Filter{Focus: &p.renameInput, Name: key.NameReturn},
			key.Filter{Focus: &p.renameInput, Name: key.NameEscape},
			key.FocusFilter{Target: &p.renameInput},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if ke.Name == key.NameEscape {
			a.cancelTerminalRename(p)
			return D{Size: image.Pt(w, h)}
		}
		a.commitTerminalRename(p)
		return D{Size: image.Pt(w, h)}
	}
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillRRect(gtx, image.Rect(1, 2, w-1, h-1), a.ui.Surface2, float32(gtx.Dp(unit.Dp(8))))
	return layout.Inset{Left: unit.Dp(termTabPadDp / 2), Right: unit.Dp(termTabPadDp / 2)}.Layout(gtx,
		func(gtx C) D {
			style := material.Editor(a.th, &p.renameInput, "")
			style.TextSize = 10
			style.Color = a.ui.Text
			style.SelectionColor = a.ui.SelectionBg
			style.LineHeight = unit.Sp(14)
			return style.Layout(gtx)
		})
}

// terminalTabClose draws the small × that closes p.
func (a *App) terminalTabClose(gtx C, h, startX int, p *terminalPane) D {
	w := gtx.Dp(unit.Dp(termTabCloseDp))
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	clk := a.overlayAction("terminal.close." + itoa64(p.uid))
	return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
		if clickedState(clk) {
			a.closeTerminal(a.terminalIndex(p))
		}
		if clk.Hovered() {
			fillRRect(gtx, image.Rect(2, 3, w-2, h-3), a.ui.Surface2, float32(gtx.Dp(unit.Dp(6))))
		}
		col := a.ui.TextFaint
		if clk.Hovered() {
			col = a.ui.Text
		}
		d := gtx.Dp(unit.Dp(10))
		off := op.Offset(image.Pt((w-d)/2, (h-d)/2)).Push(gtx.Ops)
		a.drawIcon(gtx, icoX, image.Pt(d, d), col)
		off.Pop()
		return D{Size: image.Pt(w, h)}
	})
}

// terminalIndex returns the current index of p, or -1.
func (a *App) terminalIndex(p *terminalPane) int {
	for i, q := range a.terminals {
		if q == p {
			return i
		}
	}
	return -1
}

// terminalTabMenuLayer paints the open per-tab context menu (if any) as a
// layer above the terminal, and dismisses it on an outside click.
func (a *App) terminalTabMenuLayer(gtx C) D {
	if !a.showDrawer || a.drawerTab != 2 {
		return D{}
	}
	var owner *terminalPane
	for _, p := range a.terminals {
		if p.contextMenuOpen() {
			owner = p
			break
		}
	}
	if owner == nil {
		return D{}
	}
	owner.mu.Lock()
	menuX, menuY, opened := owner.tabMenuX, owner.tabMenuY, owner.tabMenuAt
	owner.mu.Unlock()
	entries := owner.tabMenuEntries(a)
	if len(entries) == 0 {
		owner.closeTabMenu()
		return D{}
	}

	// Dismiss on any press outside the menu. The menu itself is painted below,
	// and its entries process their own clicks in the same frame; a press on an
	// entry closes the menu after that entry has already run. Skip the press
	// that opened the menu so a right-click does not immediately dismiss it.
	func() {
		defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &owner.tabTag)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &owner.tabTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); !ok {
			continue
		}
		if gtx.Now.Sub(opened) < 150*time.Millisecond {
			continue
		}
		owner.closeTabMenu()
		return D{}
	}
	return a.contextMenuView(gtx, entries, menuX, menuY)
}

// itoa64 formats an overlay id component.
func itoa64(v int64) string { return fmt.Sprintf("%d", v) }
