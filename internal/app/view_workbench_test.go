package app

import (
	"path/filepath"
	"testing"

	"lumen/internal/lsp"
)

func TestBreadcrumbParts(t *testing.T) {
	root := filepath.Join("C:", "work", "lumen")
	path := filepath.Join(root, "internal", "app", "main.go")
	parts := breadcrumbParts(root, path)
	want := []string{"lumen", "internal", "app", "main.go"}
	if len(parts) != len(want) {
		t.Fatalf("parts = %v, want %v", parts, want)
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Fatalf("parts = %v, want %v", parts, want)
		}
	}
	if got := breadcrumbParts("", path); len(got) == 0 {
		t.Fatalf("absolute fallback = %v", got)
	}
}

func TestSymbolChainAt(t *testing.T) {
	symbols := []lsp.DocumentSymbol{{
		Name:  "main.go",
		Range: lsp.Range{Start: lsp.Position{Line: 0}, End: lsp.Position{Line: 40}},
		Children: []lsp.DocumentSymbol{{
			Name:  "run",
			Range: lsp.Range{Start: lsp.Position{Line: 10}, End: lsp.Position{Line: 25}},
			Children: []lsp.DocumentSymbol{{
				Name:  "inner",
				Range: lsp.Range{Start: lsp.Position{Line: 14}, End: lsp.Position{Line: 18}},
			}},
		}},
	}}
	chain := symbolChainAt(symbols, 15)
	want := []string{"main.go", "run", "inner"}
	if len(chain) != len(want) {
		t.Fatalf("chain = %v, want %v", chain, want)
	}
	for i := range want {
		if chain[i] != want[i] {
			t.Fatalf("chain = %v, want %v", chain, want)
		}
	}
	if got := symbolChainAt(symbols, 30); len(got) != 1 || got[0] != "main.go" {
		t.Fatalf("parent-only chain = %v", got)
	}
	if got := symbolChainAt(symbols, 99); len(got) != 0 {
		t.Fatalf("outside chain = %v", got)
	}
}

func TestSplitEditorCreatesIndependentGroup(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.tabs = []*Tab{{Path: "a.go"}, {Path: "b.go"}}
	a.active = 1
	a.splitEditor(false)
	if len(a.groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(a.groups))
	}
	if len(a.groups[0].tabs) != 1 || a.groups[0].tabs[0].Path != "a.go" {
		t.Fatalf("left group = %v", tabPaths(a.groups[0].tabs))
	}
	if len(a.groups[1].tabs) != 1 || a.groups[1].tabs[0].Path != "b.go" {
		t.Fatalf("right group = %v", tabPaths(a.groups[1].tabs))
	}
	a.closeGroup(1)
	if len(a.groups) != 1 || len(a.tabs) != 1 || a.tabs[0].Path != "a.go" {
		t.Fatalf("after close group: groups=%d tabs=%v", len(a.groups), tabPaths(a.tabs))
	}
}

func TestMoveActiveTab(t *testing.T) {
	a := &App{tabs: []*Tab{{Path: "a"}, {Path: "b"}, {Path: "c"}}, active: 0}
	a.moveActiveTab(1)
	if a.active != 1 || a.tabs[0].Path != "b" || a.tabs[1].Path != "a" {
		t.Fatalf("after move: active=%d paths=%v", a.active, tabPaths(a.tabs))
	}
	a.moveActiveTab(-1)
	if a.active != 0 || a.tabs[0].Path != "a" {
		t.Fatalf("after move back: active=%d paths=%v", a.active, tabPaths(a.tabs))
	}
	a.moveActiveTab(-1) // clamp at the edge
	if a.active != 0 {
		t.Fatalf("edge move changed active to %d", a.active)
	}
}

func TestWorkbenchColumnLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.showSidebar = true
	a.sidebarTab = 0
	a.root = t.TempDir()
	d := a.workbenchColumn(headlessContext(1280, 800))
	if d.Size.X != 1280 || d.Size.Y != 800 {
		t.Fatalf("workbench size = %v, want 1280x800", d.Size)
	}
}

func TestBottomPanelUsesPanelHeight(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.panelHeightDp = 300
	a.showDrawer = true
	d := a.vscodePanel(headlessContext(1000, 700))
	if d.Size.Y != 300 {
		t.Fatalf("panel height = %d, want 300", d.Size.Y)
	}
	a.panelHeightDp = 10
	d = a.vscodePanel(headlessContext(1000, 700))
	if d.Size.Y < 140 {
		t.Fatalf("clamped panel height = %d, want >= 140", d.Size.Y)
	}
}

func TestBottomPanelIsNotAnOverlay(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.showDrawer = true
	if a.anyOverlay() {
		t.Fatal("bottom panel must not be treated as a floating overlay")
	}
}

func TestGroupLayersIgnoreStaleIndex(t *testing.T) {
	a := newHeadlessApp()
	gtx := headlessContext(800, 600)
	// A closeGroup that ran in the same layout used to leave groupView and
	// groupFocusLayer indexing a group that no longer exists.
	a.groupFocusLayer(gtx, 1)
	gtx = headlessContext(800, 600)
	a.groupView(gtx, 2)
}

func TestActivityTipLayer(t *testing.T) {
	a := newHeadlessApp()
	a.tipText = "资源管理器"
	a.tipTab = 0
	gtx := headlessContext(1280, 800)
	if d := a.activityTipLayer(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("tip layer size = %v", d.Size)
	}
	a.tipText = ""
	gtx = headlessContext(1280, 800)
	if d := a.activityTipLayer(gtx); d.Size.X != 0 || d.Size.Y != 0 {
		t.Fatalf("hidden tip layer size = %v", d.Size)
	}
}
