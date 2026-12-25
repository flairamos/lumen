package app

import (
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
)

// panelMenuEntry is one panel context menu. The panel menus are drawn inside
// their own panel (the tree, the source-control list, the tab bar, the
// terminal), so they are not overlay entries; they are still part of the
// keyboard state, and this list is the single place that knows about them.
type panelMenuEntry struct {
	id    string
	open  func() bool
	close func()
	// anchor reports where the menu is currently anchored. The dismiss layer
	// uses it to tell "this menu has been sitting there since the last frame"
	// (an outside click should close it) from "this menu was just opened or
	// repositioned by the press being processed" (it must survive).
	anchor func() (int, int)
}

// panelMenuSnapshot is one menu's state at the start of a frame.
type panelMenuSnapshot struct {
	open bool
	x, y int
}

// panelMenuStack lists the panel context menus, topmost first.
//
// The table is built once and reused, like overlayStack: the entries only
// capture the app, and rebuilding nine closures plus their slice on every
// frame showed up as a steady allocation in the frame profile. The returned
// slice is shared — callers read it and must not modify it.
func (a *App) panelMenuStack() []panelMenuEntry {
	if a.panelMenuCache == nil {
		a.panelMenuCache = buildPanelMenuStack(a)
	}
	return a.panelMenuCache
}

func buildPanelMenuStack(a *App) []panelMenuEntry {
	return []panelMenuEntry{
		{
			id: "tree.menu", open: func() bool { return a.treeMenu }, close: func() { a.treeMenu = false },
			anchor: func() (int, int) { return a.treeMenuX, a.treeMenuY },
		},
		{
			id: "git.menu", open: func() bool { return a.gitMenu }, close: func() { a.gitMenu = false },
			anchor: func() (int, int) { return a.gitMenuX, a.gitMenuY },
		},
		{
			id: "git.branch", open: func() bool { return a.gitBranchMenu }, close: func() { a.gitBranchMenu = false },
			anchor: func() (int, int) { return a.gitBranchMenuX, a.gitBranchMenuY },
		},
		{
			id: "git.header", open: func() bool { return a.gitHeaderMenu }, close: func() { a.gitHeaderMenu = false },
			anchor: func() (int, int) { return a.gitHeaderMenuX, a.gitHeaderMenuY },
		},
		{
			id: "git.hunk", open: func() bool { return a.gitHunkMenu }, close: func() { a.gitHunkMenu = false },
			anchor: func() (int, int) { return a.gitHunkMenuX, a.gitHunkMenuY },
		},
		{
			id: "git.stash", open: func() bool { return a.gitStashMenu }, close: func() { a.gitStashMenu = false },
			anchor: func() (int, int) { return a.gitStashMenuX, a.gitStashMenuY },
		},
		{
			id: "git.history", open: func() bool { return a.gitHistoryMenu }, close: func() { a.gitHistoryMenu = false },
			anchor: func() (int, int) { return a.gitHistoryMenuX, a.gitHistoryMenuY },
		},
		{
			id: "tab.menu", open: func() bool { return a.tabMenu }, close: func() { a.tabMenu = false },
			anchor: func() (int, int) { return a.tabMenuX, a.tabMenuY },
		},
		{
			id: "term.shell", open: func() bool { return a.termShellMenu }, close: func() { a.termShellMenu = false },
			anchor: func() (int, int) { return a.termShellMenuX, a.termShellMenuY },
		},
	}
}

// snapshotPanelMenus records, before anything in the frame is laid out, which
// panel menus were already open and where they were anchored. The dismiss layer
// compares against this to tell "this menu has been sitting there" (an outside
// click must close it) from "this menu was just opened or repositioned by the
// press being processed" (it must survive).
func (a *App) snapshotPanelMenus() {
	stack := a.panelMenuStack()
	a.panelMenuSnap = a.panelMenuSnap[:0]
	for _, entry := range stack {
		var snap panelMenuSnapshot
		snap.open = entry.open()
		if entry.anchor != nil {
			snap.x, snap.y = entry.anchor()
		}
		a.panelMenuSnap = append(a.panelMenuSnap, snap)
	}
}

// dismissStalePanelMenus closes every panel menu that was already open when the
// frame started and has not been re-anchored since. A menu that opened or moved
// during this frame belongs to the press being processed, so it stays.
func (a *App) dismissStalePanelMenus() {
	for i, entry := range a.panelMenuStack() {
		if i >= len(a.panelMenuSnap) {
			break
		}
		snap := a.panelMenuSnap[i]
		if !snap.open || !entry.open() {
			continue
		}
		x, y := entry.anchor()
		if x != snap.x || y != snap.y {
			continue
		}
		entry.close()
	}
}

// panelMenuDismissLayer closes a panel context menu when the user presses
// anywhere outside its card, so a right-click menu no longer has to be
// dismissed by picking an entry or pressing Escape.
//
// The layer registers a full-window pass-through area, so the press still
// reaches whatever is underneath: clicking a file both closes the menu and
// opens the file. Presses that land on a menu card are ignored — a row needs
// press and release on the same widget, so closing on the press would swallow
// the click.
func (a *App) panelMenuDismissLayer(gtx C) D {
	if !a.panelMenuOpen() {
		return D{}
	}
	sz := gtx.Constraints.Max
	func() {
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.panelMenuDismissTag)
		pass.Pop()
	}()

	pressedOutside := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.panelMenuDismissTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			pressedOutside = true
		}
	}
	pressedOnCard := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.menuCardTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press {
			pressedOnCard = true
		}
	}
	if !pressedOutside || pressedOnCard {
		return D{}
	}
	a.dismissStalePanelMenus()
	return D{}
}

// panelMenuOpen reports whether a panel context menu is open.
func (a *App) panelMenuOpen() bool {
	for _, entry := range a.panelMenuStack() {
		if entry.open() {
			return true
		}
	}
	return false
}

// closePanelMenu closes the topmost panel context menu.
func (a *App) closePanelMenu() {
	for _, entry := range a.panelMenuStack() {
		if entry.open() {
			entry.close()
			return
		}
	}
}

// overlayEntry is one member of the single ordered overlay stack. Drawing,
// scrim/modal ownership, Esc handling and "close everything" all read this
// table, so they can no longer disagree about which card is on top.
//
// Order is top-to-bottom: the first open entry is the one drawn and the one Esc
// closes. Keep this list in sync by editing it in one place only.
type overlayEntry struct {
	id    string
	open  func() bool
	draw  func(C) D
	close func()
	modal bool
}

// overlayStack returns the ordered overlay table. The entries only capture the
// app, so the table is built once and reused: rebuilding 22 entries and their
// closures on every frame was pure overhead.
func (a *App) overlayStack() []overlayEntry {
	if a.overlayCache == nil {
		a.overlayCache = buildOverlayStack(a)
	}
	return a.overlayCache
}

func buildOverlayStack(a *App) []overlayEntry {
	return []overlayEntry{
		{
			id: "workspace.switch", modal: true,
			open:  func() bool { return a.showWorkspaceConfirm },
			draw:  a.workspaceConfirmOverlay,
			close: func() { a.showWorkspaceConfirm = false; a.pendingWorkspace = "" },
		},
		{
			id: "save.conflict", modal: true,
			open: func() bool { return a.showSaveConflict },
			draw: a.saveConflictOverlay,
			close: func() {
				a.showSaveConflict = false
				a.saveConflictTab = nil
				a.saveConflictTabs = nil
				a.saveConflictAll = false
			},
		},
		{
			id: "diff", modal: true,
			open:  func() bool { return a.showDiff },
			draw:  a.diffOverlay,
			close: func() { a.showDiff = false },
		},
		{
			// The blame card sits below the diff card in this ordered stack, so
			// clicking a blame line can open the commit diff on top and Esc
			// returns to the blame list.
			id:    "blame",
			modal: true,
			open:  func() bool { return a.showBlame },
			draw:  a.blameOverlay,
			close: a.closeGitBlame,
		},
		{
			id: "app.close", modal: true,
			open:  func() bool { return a.showAppCloseConfirm },
			draw:  a.appCloseConfirmOverlay,
			close: func() { a.showAppCloseConfirm = false },
		},
		{
			id: "tab.close", modal: true,
			open:  func() bool { return a.showCloseConfirm },
			draw:  a.closeConfirmOverlay,
			close: func() { a.showCloseConfirm = false },
		},
		{
			id: "rename", modal: true,
			open:  func() bool { return a.showRename },
			draw:  a.renameOverlay,
			close: func() { a.showRename = false },
		},
		{
			id: "tree.prompt", modal: true,
			open:  func() bool { return a.treePrompt },
			draw:  a.treePromptOverlay,
			close: func() { a.treePrompt = false; a.focusTag = nil; a.focusEditor() },
		},
		{
			id: "tree.confirm", modal: true,
			open:  func() bool { return a.treeConfirm },
			draw:  a.treeConfirmOverlay,
			close: func() { a.treeConfirm = false; a.focusEditor() },
		},
		{
			id: "picker", modal: true,
			open:  func() bool { return a.showPicker },
			draw:  a.pickerOverlay,
			close: func() { a.showPicker = false },
		},
		{
			id: "merge", modal: true,
			open:  func() bool { return a.mergeOpen },
			draw:  a.mergeEditorOverlay,
			close: func() { a.closeMergeEditor() },
		},
		{
			id: "git.confirm", modal: true,
			open:  func() bool { return a.showGitConfirm },
			draw:  a.gitConfirmOverlay,
			close: func() { a.showGitConfirm = false },
		},
		{
			id: "git.prompt", modal: true,
			open:  func() bool { return a.showGitPrompt },
			draw:  a.gitPromptOverlay,
			close: func() { a.showGitPrompt = false },
		},
		{
			id: "find", modal: false,
			open:  func() bool { return a.showFind },
			draw:  a.findOverlay,
			close: a.closeFind,
		},
		{
			id: "palette", modal: true,
			open:  func() bool { return a.showPalette },
			draw:  a.paletteOverlay,
			close: func() { a.showPalette = false },
		},
		{
			id: "settings", modal: true,
			open:  func() bool { return a.showSettings },
			draw:  a.settingsOverlay,
			close: func() { a.showSettings = false },
		},
		{
			id: "keys", modal: true,
			open: func() bool { return a.showKeys },
			draw: a.keysOverlay,
			close: func() {
				a.showKeys = false
				if a.keyCaptureID != "" {
					a.keyCaptureID = ""
					a.focusEditor()
				}
			},
		},
		{
			id: "workspace", modal: true,
			open:  func() bool { return a.showWorkspace },
			draw:  a.workspaceOverlay,
			close: func() { a.showWorkspace = false },
		},
		{
			id: "about", modal: true,
			open:  func() bool { return a.showAbout },
			draw:  a.aboutOverlay,
			close: func() { a.showAbout = false },
		},
		{
			id: "hover", modal: false,
			open:  func() bool { return a.showHover },
			draw:  a.hoverOverlayView,
			close: func() { a.showHover = false },
		},
		{
			id: "signature", modal: false,
			open:  func() bool { return a.showSignature },
			draw:  a.signatureOverlay,
			close: func() { a.showSignature = false },
		},
	}
}
