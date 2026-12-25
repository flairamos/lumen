package app

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

// --- responsive layout -----------------------------------------------------

func TestLayoutModeBreakpoints(t *testing.T) {
	cases := []struct {
		w, h    int
		compact bool
		wide    bool
		short   bool
	}{
		{1440, 900, false, true, false},
		{breakpointWideDp, 800, false, true, false},
		{breakpointWideDp - 1, 800, false, false, false},
		{breakpointCompactDp, 800, false, false, false},
		{breakpointCompactDp - 1, 800, true, false, false},
		{760, 640, true, false, false},
		{1440, breakpointShortDp - 1, false, true, true},
		{1440, breakpointShortDp, false, true, false},
		{0, 0, true, false, false},
	}
	for _, c := range cases {
		got := layoutModeFor(c.w, c.h)
		if got.Compact != c.compact || got.Wide != c.wide || got.Short != c.short {
			t.Errorf("layoutModeFor(%d,%d) = %+v, want compact=%v wide=%v short=%v",
				c.w, c.h, got, c.compact, c.wide, c.short)
		}
	}
}

func TestCompactSidebarWidthClamps(t *testing.T) {
	cases := []struct {
		preferred, window, want int
	}{
		{260, 760, 260},
		{480, 760, 360}, // capped at 360dp
		{480, 300, 258}, // 86% of an ultra-narrow window
		{120, 760, 240}, // minimum usable width
		{480, 200, 200}, // ultra-narrow window: the drawer takes the full width
	}
	for _, c := range cases {
		if got := compactSidebarWidth(c.preferred, c.window); got != c.want {
			t.Errorf("compactSidebarWidth(%d,%d) = %d, want %d", c.preferred, c.window, got, c.want)
		}
	}
}

func TestSidebarOverlayRect(t *testing.T) {
	body := image.Rect(0, 0, 700, 600)
	drawer, scrim := sidebarOverlayRect(body, 48, 260)
	if drawer != image.Rect(48, 0, 308, 600) {
		t.Fatalf("drawer = %v", drawer)
	}
	if scrim != image.Rect(308, 0, 700, 600) {
		t.Fatalf("scrim = %v", scrim)
	}
	// A drawer wider than the remaining space is clamped to the body edge and
	// leaves no negative-width scrim.
	drawer, scrim = sidebarOverlayRect(body, 48, 2000)
	if drawer.Max.X != 700 || scrim.Dx() != 0 {
		t.Fatalf("clamped drawer=%v scrim=%v", drawer, scrim)
	}
}

func TestMaxPanelHeightAdaptsToShortWindows(t *testing.T) {
	// 900px tall window at 1px/dp: editor keeps at least 160dp.
	if got := maxPanelHeight(700, 140, 1); got != 540 {
		t.Fatalf("maxPanelHeight(700) = %d, want 540", got)
	}
	// 500dp is below breakpointShortDp: the drawer may use at most 58% of the
	// column, leaving 42% to the editor.
	if got := maxPanelHeight(500, 104, 1); got != 290 {
		t.Fatalf("maxPanelHeight(500 short) = %d, want 290", got)
	}
	// Never below the minimum.
	if got := maxPanelHeight(120, 104, 1); got != 104 {
		t.Fatalf("maxPanelHeight(min clamp) = %d, want 104", got)
	}
}

func TestSplitAxisStacksOnCompactWindows(t *testing.T) {
	if splitAxisFor(false, 1440) {
		t.Fatal("wide horizontal split should stay horizontal")
	}
	if !splitAxisFor(true, 1440) {
		t.Fatal("vertical split should stay vertical")
	}
	if !splitAxisFor(false, 760) {
		t.Fatal("horizontal split should stack vertically on compact windows")
	}
}

// --- shell / responsive smoke tests ---------------------------------------

func TestHeaderAdaptsToWidth(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = `C:\work\demo`
	for _, w := range []int{360, 700, 760, 900, 1280, 1440} {
		gtx := headlessContext(w, 48)
		d := a.header(gtx)
		if d.Size != image.Pt(w, gtx.Dp(headerHeight)) {
			t.Fatalf("header width %d: size = %v", w, d.Size)
		}
		if (w < breakpointCompactDp) != (a.mode(gtx).Compact) {
			t.Fatalf("width %d compact classification mismatch", w)
		}
	}
}

func TestStatusBarResponsiveSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.status = strings.Repeat("gopls failed to start: ", 10)
	for _, w := range []int{320, 480, 760, 1000, 1440} {
		gtx := headlessContext(w, 28)
		d := a.statusBar(gtx)
		if d.Size != image.Pt(w, 28) {
			t.Fatalf("status bar width %d: size = %v", w, d.Size)
		}
	}
}

func TestTabPillCompactCap(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.layoutCompact = true
	tab := &Tab{Path: `C:\repo\` + strings.Repeat("very-long-name-", 10) + "x.go"}
	a.tabs = []*Tab{tab}
	a.active = 0
	gtx := headlessContext(700, 38)
	gtx.Constraints = layout.Constraints{Max: image.Pt(700, 38)}
	d := a.tabPill(gtx, 0, tab, true)
	// 104dp label cap + icon + close + paddings.
	if limit := gtx.Dp(unit.Dp(104)) + gtx.Dp(unit.Dp(110)); d.Size.X > limit {
		t.Fatalf("compact tab pill width = %d, want <= %d", d.Size.X, limit)
	}
}

func TestCompactSidebarDismissesOnFileOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	a.workspaceFiles = []string{path}
	a.rebuildTreeRows()
	a.showSidebar = true
	a.layoutCompact = true
	if tab := a.openFile(path); tab == nil {
		t.Fatal("openFile failed")
	}
	if a.showSidebar {
		t.Fatal("opening a file in compact layout should dismiss the overlay sidebar")
	}
	// On wide layouts the docked sidebar stays open.
	a.layoutCompact = false
	a.showSidebar = true
	if tab := a.openFile(path); tab == nil {
		t.Fatal("re-open failed")
	}
	if !a.showSidebar {
		t.Fatal("docked sidebar should stay open on wide layouts")
	}
}

func TestCompactSidebarDrawerAndScrim(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	a.uiTasks = make(chan func(), 16)
	a.showSidebar = true
	a.sidebarTab = 0
	a.workspaceFiles = nil
	a.rebuildTreeRows()

	gtx, r := routedContext(700, 600)
	draw := func(gtx C) D { return a.layout(gtx) }
	layOutSettled(&gtx, r, draw)
	if !a.layoutCompact {
		t.Fatal("700dp window should use compact layout")
	}
	if !a.showSidebar {
		t.Fatal("sidebar should be open before clicking the scrim")
	}
	// Drawer spans x=48..308; click the scrim to its right.
	clickAt(r, image.Pt(520, 300), 0)
	layOutSettled(&gtx, r, draw)
	if a.showSidebar {
		t.Fatal("clicking the scrim should dismiss the overlay sidebar")
	}
	// Reopen via state and click inside the drawer: it must stay open.
	a.showSidebar = true
	layOutSettled(&gtx, r, draw)
	clickAt(r, image.Pt(120, 300), 0)
	layOutSettled(&gtx, r, draw)
	if !a.showSidebar {
		t.Fatal("clicking inside the drawer must not dismiss it")
	}
}

func TestWideLayoutKeepsSidebarDocked(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	a.uiTasks = make(chan func(), 16)
	a.showSidebar = true
	a.sidebarTab = 0
	a.rebuildTreeRows()
	gtx, r := routedContext(1280, 800)
	layOutSettled(&gtx, r, func(gtx C) D { return a.layout(gtx) })
	if a.layoutCompact {
		t.Fatal("1280dp window must not be compact")
	}
	// The docked sidebar's position is unaffected by the compact drawer rules.
	if !a.showSidebar {
		t.Fatal("sidebar closed unexpectedly")
	}
}

func TestEditorGoActionsOnlyForGoSources(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	goTab := &Tab{Path: `C:\repo\main.go`}
	goTab.Editor = a.newTabEditor(goTab)
	if a.editorGoActions(headlessContext(900, 28), goTab) == nil {
		t.Fatal("Go file should expose run/test actions")
	}
	mdTab := &Tab{Path: `C:\repo\README.md`}
	mdTab.Editor = a.newTabEditor(mdTab)
	if a.editorGoActions(headlessContext(900, 28), mdTab) != nil {
		t.Fatal("Markdown file must not expose Go run/test actions")
	}
	preview := &Tab{Path: `C:\repo\big.go`, Preview: true, Editor: goTab.Editor}
	if a.editorGoActions(headlessContext(900, 28), preview) != nil {
		t.Fatal("preview tab must not expose run/test actions")
	}
	if d := a.breadcrumbsFor(headlessContext(900, 30), goTab, false); d.Size != image.Pt(900, 30) {
		t.Fatalf("breadcrumb row size = %v", d.Size)
	}
}

func TestWelcomeResponsiveSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.uiTasks = make(chan func(), 16)
	a.overlayActs = map[string]*widget.Clickable{}
	for _, sz := range []image.Point{{1440, 900}, {1200, 800}, {900, 620}, {760, 640}, {480, 640}, {360, 640}, {1200, 500}} {
		gtx := headlessContext(sz.X, sz.Y)
		d := a.welcome(gtx)
		if d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("welcome at %v returned %v", sz, d.Size)
		}
	}
}

// --- performance-oriented behaviour ---------------------------------------

func TestSearchResultRowsCacheInvalidation(t *testing.T) {
	a := newHeadlessApp()
	a.searchHits = []searchHit{
		{Path: "a.go", Line: 1, Text: "foo"},
		{Path: "a.go", Line: 3, Text: "foo"},
		{Path: "b.go", Line: 2, Text: "foo"},
	}
	rows1 := a.searchResultRows()
	if len(rows1) != 5 {
		t.Fatalf("rows = %d, want 5", len(rows1))
	}
	rows2 := a.searchResultRows()
	if &rows1[0] != &rows2[0] {
		t.Fatal("unchanged search state should reuse the cached row slice")
	}
	a.toggleSearchGroup("a.go")
	rows3 := a.searchResultRows()
	if &rows1[0] == &rows3[0] {
		t.Fatal("collapsing a group must invalidate the cached rows")
	}
	if len(rows3) != 3 {
		t.Fatalf("collapsed rows = %d, want 3", len(rows3))
	}
	a.toggleSearchGroup("a.go")
	if rows := a.searchResultRows(); len(rows) != 5 {
		t.Fatalf("re-expanded rows = %d, want 5", len(rows))
	}
	a.handleSearchResult(searchResult{seq: a.searchSeq, hits: []searchHit{{Path: "c.go", Line: 1, Text: "foo"}}})
	if rows := a.searchResultRows(); len(rows) != 2 || rows[1].Hit.Path != "c.go" {
		t.Fatalf("new result set rows = %+v", rows)
	}
	a.searchHits = nil
	if rows := a.searchResultRows(); rows != nil {
		t.Fatalf("cleared hits should return nil, got %v", rows)
	}
}

func TestGoAnalyzeSourceParity(t *testing.T) {
	sources := []string{
		"package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"你好\", 42)\n}\n",
		"package p\n\nfunc broken( {\n",
		"// only a comment\n",
		"",
		"package p\nconst 常量 = 1\nvar 变量 = 常量 + \n",
	}
	for i, src := range sources {
		tokens, diags := goAnalyzeSource(src)
		if want := goSyntaxTokens(src); !reflect.DeepEqual(tokens, want) {
			t.Errorf("source %d: tokens differ from goSyntaxTokens", i)
		}
		if want := goScanDiagnostics(src); !reflect.DeepEqual(diags, want) {
			t.Errorf("source %d: diags differ from goScanDiagnostics: %v vs %v", i, diags, want)
		}
	}
	// A scanner error after CJK text must report the rune column, not bytes.
	// (go/scanner only flags lexical errors; "func (" is a parser error.)
	_, diags := goAnalyzeSource("package p\n// 中文中文\nvar s = \"未闭合\n")
	if len(diags) == 0 {
		t.Fatal("expected scanner diagnostics")
	}
	if diags[0].Line != 3 || diags[0].Col != 9 {
		t.Fatalf("first diagnostic = %+v, want line 3 col 9", diags[0])
	}
}

func TestGoAnalyzeSourceCJKTokenOffsets(t *testing.T) {
	// Byte offsets and rune offsets diverge after CJK text; the fast ASCII path
	// must not be used for this source.
	src := "package p\n// 中文注释\nfunc 函数() {}\n"
	tokens := goSyntaxTokens(src)
	runes := []rune(src)
	found := false
	for _, tk := range tokens {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start >= tk.End {
			t.Fatalf("token out of range: %+v (runes=%d)", tk, len(runes))
		}
		if string(tk.Scope) == "keyword" && string(runes[tk.Start:tk.End]) == "func" {
			found = true
		}
	}
	if !found {
		t.Fatalf("func keyword token missing; tokens = %+v", tokens)
	}
}

func TestRunMarkersFastParser(t *testing.T) {
	src := strings.Join([]string{
		"package x",
		"func main() {}",
		"func TestA(t *testing.T) {}",
		"func\tBenchmarkB(b *testing.B) {}",
		"func (r *T) TestMethod() {}",
		"func helper() {}",
		"func mainX() {}",
		"func Test (t *testing.T) {}",
		"func Benchmark() {}",
		"func init() {}",
	}, "\r\n")
	markers := runMarkers(src)
	if len(markers) != 5 {
		t.Fatalf("markers = %+v, want 5 entries", markers)
	}
	if m := markers[1]; m.Kind != "run" || m.Name != "main" {
		t.Errorf("line 2 = %+v", m)
	}
	if m := markers[2]; m.Kind != "test" || m.Name != "TestA" {
		t.Errorf("line 3 = %+v", m)
	}
	if m := markers[3]; m.Kind != "bench" || m.Name != "BenchmarkB" {
		t.Errorf("line 4 = %+v", m)
	}
	if m, ok := markers[7]; !ok || m.Kind != "test" || m.Name != "Test" {
		t.Errorf("line 8 = %+v (ok=%v)", m, ok)
	}
	if m, ok := markers[8]; !ok || m.Kind != "bench" || m.Name != "Benchmark" {
		t.Errorf("line 9 = %+v (ok=%v)", m, ok)
	}
	for _, line := range []int{4, 5, 6, 9} {
		if _, ok := markers[line]; ok {
			t.Errorf("line %d should not be a run marker", line+1)
		}
	}
	if ms := runMarkers("package x\n// no functions here\n"); ms != nil {
		t.Fatalf("no markers expected, got %v", ms)
	}
}

func TestGoActionButtonPostsOnClick(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 4)
	ran := false
	clk := a.overlayAction("test.run.btn@g" + itoa(a.renderingGroup))
	frameClicked[clk] = true
	d := a.goActionButton(headlessContext(120, 28), "test.run.btn", "运行", true, false, func() { ran = true })
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("button size = %v", d.Size)
	}
	select {
	case fn := <-a.uiTasks:
		fn()
	default:
		t.Fatal("clicking the Go action button did not queue a UI task")
	}
	if !ran {
		t.Fatal("queued task did not invoke the action")
	}
	// Icon-only mode still renders a square tappable target.
	clk2 := a.overlayAction("test.run.icon")
	d2 := a.goActionButton(headlessContext(120, 28), "test.run.icon", "运行", true, true, func() {})
	if d2.Size.X <= 0 || d2.Size.X > d.Size.X {
		t.Fatalf("icon-only button width = %d, labelled = %d", d2.Size.X, d.Size.X)
	}
	_ = clk2
}

func TestStatusToneClassification(t *testing.T) {
	cases := []struct {
		msg  string
		want statusTone
	}{
		{"已保存 main.go", toneOk},
		{"打开失败: permission denied", toneErr},
		{"gopls 未安装", toneWarn},
		{"已打开 main.go", toneOk},
		{"正在搜索…", toneInfo},
	}
	for _, c := range cases {
		if got := statusToneOf(c.msg); got != c.want {
			t.Errorf("statusToneOf(%q) = %d, want %d", c.msg, got, c.want)
		}
	}
}

func TestFileIconTintDiffersByThemeAndKind(t *testing.T) {
	dark, _ := newUI(true, "#f0b03c")
	light, _ := newUI(false, "#f0b03c")
	goDark := fileIconTint(dark, "main.go", true)
	goLight := fileIconTint(light, "main.go", true)
	if goDark == goLight {
		t.Fatal("Go icon tint should adapt between dark and light themes")
	}
	if goDark == fileIconTint(dark, "README.md", true) {
		t.Fatal("different file kinds should have distinct tints")
	}
	if fileIconTint(dark, "main.go", true) == fileIconTint(dark, "main.go", false) {
		t.Fatal("inactive tabs should use a dimmer tint than active ones")
	}
}
