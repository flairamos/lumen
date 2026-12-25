package app

import "testing"

// TestPanelMenuDismissClosesStaleMenu pins the outside-click contract: a menu
// that was already open when the frame started is dismissed, while a menu that
// this frame's own press opened or repositioned survives.
func TestPanelMenuDismissClosesStaleMenu(t *testing.T) {
	a := newHeadlessApp()
	a.treeMenu = true
	a.treeMenuX, a.treeMenuY = 120, 240

	a.snapshotPanelMenus()
	a.dismissStalePanelMenus()
	if a.treeMenu {
		t.Fatal("a menu open since the previous frame survived an outside press")
	}
}

func TestPanelMenuDismissKeepsFreshlyOpenedMenu(t *testing.T) {
	a := newHeadlessApp()
	// The menu was closed when the frame started; the press being processed
	// opened it, so the dismiss layer must leave it alone.
	a.snapshotPanelMenus()
	a.treeMenu = true
	a.treeMenuX, a.treeMenuY = 120, 240
	a.dismissStalePanelMenus()
	if !a.treeMenu {
		t.Fatal("a menu opened by this frame's press was closed by the same press")
	}
}

func TestPanelMenuDismissKeepsRepositionedMenu(t *testing.T) {
	a := newHeadlessApp()
	a.treeMenu = true
	a.treeMenuX, a.treeMenuY = 120, 240
	a.snapshotPanelMenus()

	// A second right-click moved the card: it is a fresh menu, not a stale one.
	a.treeMenuX, a.treeMenuY = 300, 400
	a.dismissStalePanelMenus()
	if !a.treeMenu {
		t.Fatal("a menu re-anchored by this frame's press was closed")
	}
}

func TestPanelMenuDismissClosesEveryStaleMenu(t *testing.T) {
	a := newHeadlessApp()
	a.treeMenu = true
	a.gitMenu = true
	a.gitHunkMenu = true
	a.snapshotPanelMenus()
	a.dismissStalePanelMenus()
	if a.treeMenu || a.gitMenu || a.gitHunkMenu {
		t.Fatalf("stale menus survived: tree=%v git=%v hunk=%v",
			a.treeMenu, a.gitMenu, a.gitHunkMenu)
	}
}

func TestPanelMenuDismissLeavesClosedMenuAlone(t *testing.T) {
	a := newHeadlessApp()
	a.treeMenu = true
	a.snapshotPanelMenus()
	// The press landed on a menu row, which already closed the menu itself.
	a.treeMenu = false
	a.dismissStalePanelMenus()
	if a.treeMenu {
		t.Fatal("dismiss reopened a menu a row had closed")
	}
}

// TestPanelMenuStackAnchorsMatchState guards the dismiss layer's premise: every
// entry must report the coordinates it is actually drawn at, otherwise a
// repositioned menu would look stale and be closed by its own press.
func TestPanelMenuStackAnchorsMatchState(t *testing.T) {
	a := newHeadlessApp()
	a.treeMenu, a.treeMenuX, a.treeMenuY = true, 11, 22
	a.gitMenu, a.gitMenuX, a.gitMenuY = true, 33, 44
	a.gitBranchMenu, a.gitBranchMenuX, a.gitBranchMenuY = true, 55, 66
	a.gitHeaderMenu, a.gitHeaderMenuX, a.gitHeaderMenuY = true, 77, 88
	a.gitHunkMenu, a.gitHunkMenuX, a.gitHunkMenuY = true, 99, 111
	a.gitStashMenu, a.gitStashMenuX, a.gitStashMenuY = true, 122, 133
	a.gitHistoryMenu, a.gitHistoryMenuX, a.gitHistoryMenuY = true, 144, 155
	a.tabMenu, a.tabMenuX, a.tabMenuY = true, 166, 177
	a.termShellMenu, a.termShellMenuX, a.termShellMenuY = true, 188, 199

	want := map[string][2]int{
		"tree.menu":   {11, 22},
		"git.menu":    {33, 44},
		"git.branch":  {55, 66},
		"git.header":  {77, 88},
		"git.hunk":    {99, 111},
		"git.stash":   {122, 133},
		"git.history": {144, 155},
		"tab.menu":    {166, 177},
		"term.shell":  {188, 199},
	}
	for _, entry := range a.panelMenuStack() {
		if !entry.open() {
			t.Errorf("%s reports closed after being opened", entry.id)
			continue
		}
		if entry.anchor == nil {
			t.Errorf("%s has no anchor", entry.id)
			continue
		}
		x, y := entry.anchor()
		if got := [2]int{x, y}; got != want[entry.id] {
			t.Errorf("%s anchor = %v, want %v", entry.id, got, want[entry.id])
		}
	}
}
