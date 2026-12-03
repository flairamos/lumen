package app

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	gvwidget "github.com/oligo/gvcode/widget"
)

func TestEditorReleaseLayoutPreservesTextAndCaret(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	tab := &Tab{Path: "x.go"}
	tab.Editor = a.newTabEditor(tab)
	text := strings.Repeat("func f() {}\n", 200)
	tab.Editor.SetText(text)
	gtx := headlessContext(900, 600)
	before := tab.Editor.Layout(gtx, appTextShaper())
	tab.Editor.SetCaret(17, 17)
	tab.Editor.ReleaseLayout()
	after := tab.Editor.Layout(gtx, appTextShaper())
	if got := tab.Editor.Text(); got != text {
		t.Fatalf("text changed after release: len=%d want %d", len(got), len(text))
	}
	if after.Size != before.Size {
		t.Fatalf("layout size changed: before=%v after=%v", before.Size, after.Size)
	}
	start, end := tab.Editor.Selection()
	if start != 17 || end != 17 {
		t.Fatalf("selection changed: %d-%d", start, end)
	}
}

func TestReleaseInactiveLayoutStates(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	for i := 0; i < 5; i++ {
		tab := &Tab{Path: "f" + string(rune('0'+i)) + ".go"}
		tab.Editor = a.newTabEditor(tab)
		tab.Editor.SetText(strings.Repeat("func f() {}\n", 50))
		a.tabs = append(a.tabs, tab)
	}
	a.active = 4
	for _, tab := range a.tabs {
		tab.inactiveSince = time.Now().Add(-2 * layoutReleaseDelay)
	}
	a.releaseInactiveLayouts()
	for i, tab := range a.tabs {
		want := i != a.active
		if tab.layoutReleased != want {
			t.Fatalf("tab %d released=%v, want %v", i, tab.layoutReleased, want)
		}
	}
	a.active = 0
	for _, tab := range a.tabs {
		tab.inactiveSince = time.Now().Add(-2 * layoutReleaseDelay)
	}
	a.releaseInactiveLayouts()
	for i, tab := range a.tabs {
		want := i != a.active
		if tab.layoutReleased != want {
			t.Fatalf("after switch tab %d released=%v, want %v", i, tab.layoutReleased, want)
		}
	}
}

// TestTabBarHandlesManyTabs pins the overflow behavior: the tab strip is a
// horizontal list, so opening more files than fit must still produce a layout
// that stays inside the window instead of pushing the window controls away.
func TestTabBarHandlesManyTabs(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	for i := 0; i < 12; i++ {
		name := "file" + itoa(i) + ".go"
		a.tabs = append(a.tabs, &Tab{Path: `C:\repo\` + name, Editor: gvwidget.NewEditor(a.th)})
	}
	a.active = 7
	const width = 1000
	gtx := headlessContext(width, 38)
	d := a.tabBar(gtx)
	if d.Size.X != width {
		t.Fatalf("tab bar width = %d, want %d", d.Size.X, width)
	}
	if d.Size.Y <= 0 {
		t.Fatalf("tab bar height = %d", d.Size.Y)
	}
}

// TestTabPillCapsLongNames checks that a very long file name cannot consume the
// whole tab strip (the label truncates and the pill stays bounded).
func TestTabPillCapsLongNames(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	tab := &Tab{Path: `C:\repo\` + strings.Repeat("very-long-name-", 12) + "x.go"}
	a.tabs = []*Tab{tab}
	a.active = 0
	gtx := headlessContext(1200, 38)
	// A horizontal list gives items a zero minimum width; Exact would force the
	// pill to the full viewport and hide the cap under test.
	gtx.Constraints = layout.Constraints{Max: image.Pt(1200, 38)}
	d := a.tabPill(gtx, 0, tab, true)
	// 180dp label cap + dirty-dot slot + close button + paddings.
	if limit := gtx.Dp(unit.Dp(180)) + gtx.Dp(unit.Dp(120)); d.Size.X > limit {
		t.Fatalf("long tab pill width = %d, want <= %d", d.Size.X, limit)
	}
	if d.Size.Y <= 0 {
		t.Fatalf("tab pill height = %d", d.Size.Y)
	}
}

// TestStatusBarTruncatesLongMessage ensures a long status message cannot push
// the cursor/LSP chips out of the band.
func TestStatusBarTruncatesLongMessage(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.status = strings.Repeat("gopls failed to start: ", 30)
	const width = 900
	gtx := headlessContext(width, 28)
	d := a.statusBar(gtx)
	if d.Size.X != width {
		t.Fatalf("status bar width = %d, want %d", d.Size.X, width)
	}
	if d.Size.Y != gtx.Dp(unit.Dp(28)) {
		t.Fatalf("status bar height = %d", d.Size.Y)
	}
}

// TestCloseTabKeepsNeighbourActive verifies the index bookkeeping: closing a
// tab before the active one must keep the same document selected, not jump to
// its neighbour or blank the editor.
func TestCloseTabKeepsNeighbourActive(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.treeClicks = map[string]*widget.Clickable{}
	a.tabClicks = map[string]*widget.Clickable{}
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		a.tabs = append(a.tabs, &Tab{Path: name})
	}
	a.active = 2 // c.go
	a.forceCloseTab(0)
	if len(a.tabs) != 2 || a.tabs[a.active].Path != "c.go" {
		t.Fatalf("after closing a.go active = %d (%v)", a.active, tabPaths(a.tabs))
	}
	a.active = 1 // c.go again
	a.forceCloseTab(1)
	if len(a.tabs) != 1 || a.tabs[a.active].Path != "b.go" {
		t.Fatalf("after closing c.go active = %d (%v)", a.active, tabPaths(a.tabs))
	}
}

func tabPaths(tabs []*Tab) []string {
	out := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, tab.Path)
	}
	return out
}

// TestTabBarCloseIsDeferred reproduces the old crash: clicking a visible close
// button mutated a.tabs from inside the virtualized tab list, so later rows
// indexed a shortened slice. The close must be queued and only run after the
// list layout completes.
func TestTabBarCloseIsDeferred(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	for i := 0; i < 3; i++ {
		a.tabs = append(a.tabs, &Tab{Path: `C:\repo\f` + itoa(i) + `.go`, Editor: gvwidget.NewEditor(a.th)})
	}
	a.active = 0
	_, closeClk := a.ensureTabMaps(a.tabs[0])
	frameClicked[closeClk] = true
	gtx := headlessContext(1000, 38)
	a.tabPill(gtx, 0, a.tabs[0], true)
	if len(a.tabs) != 3 {
		t.Fatalf("tab list mutated during layout: len=%d", len(a.tabs))
	}
	for {
		select {
		case fn := <-a.uiTasks:
			fn()
		default:
			goto drained
		}
	}
drained:
	if len(a.tabs) != 2 {
		t.Fatalf("tab was not closed after UI tasks ran: len=%d", len(a.tabs))
	}
}

func TestBreadcrumbGroupCloseIsDeferred(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.root = `C:\repo`
	tab1 := &Tab{Path: `C:\repo\a.go`, Editor: gvwidget.NewEditor(a.th)}
	tab2 := &Tab{Path: `C:\repo\b.go`, Editor: gvwidget.NewEditor(a.th)}
	a.groups = []*editorGroup{
		{tabs: []*Tab{tab1}},
		{tabs: []*Tab{tab2}},
	}
	a.activeGroup = 1
	a.renderingGroup = 1
	a.active = 0
	frameClicked[a.overlayAction("group.close.1")] = true
	gtx := headlessContext(1000, 26)
	a.breadcrumbsFor(gtx, tab2, true)
	if len(a.groups) != 2 {
		t.Fatalf("groups mutated during layout: %d", len(a.groups))
	}
	for {
		select {
		case fn := <-a.uiTasks:
			fn()
		default:
			goto drained
		}
	}
drained:
	if len(a.groups) != 1 {
		t.Fatalf("group was not closed after UI tasks: %d", len(a.groups))
	}
}
