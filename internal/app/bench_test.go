package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/op"
	"gioui.org/widget"
)

// BenchmarkOnEditorChange measures the synchronous part of the keystroke path:
// one buffer snapshot, single-pass Go analysis (tokens + diagnostics from one
// scanner pass), run markers and the active tab's incremental problem refresh.
// Parser-based import decorations are deliberately debounced and are not part
// of this benchmark.
func BenchmarkOnEditorChange(b *testing.B) {
	a := newHeadlessApp()
	tab := &Tab{Path: "bench.go"}
	tab.Editor = a.newTabEditor(tab)
	var src strings.Builder
	src.WriteString("package bench\n\n")
	for i := 0; i < 1200; i++ {
		src.WriteString("// line with some text and a call fmt.Println(1)\n")
	}
	text := src.String()
	tab.Editor.SetText(text)
	tab.Editor.Layout(headlessContext(1200, 900), a.th.Shaper)
	a.tabs = []*Tab{tab}
	a.active = 0
	a.uiTasks = make(chan func(), 4096)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.updateTabSyntaxFast(tab, text)
		a.updateProblemsForText(tab, text)
	}
}

// BenchmarkGoAnalyzeSource isolates the scanner + token classifier that runs on
// every keystroke. ASCII sources skip the byte→rune index table.
func BenchmarkGoAnalyzeSource(b *testing.B) {
	var ascii strings.Builder
	ascii.WriteString("package bench\n\n")
	for i := 0; i < 1200; i++ {
		ascii.WriteString("func f(x int) int { return x + len(\"abc\") }\n")
	}
	asciiText := ascii.String()
	cjk := asciiText + "\n// 中文注释：这是用于测试非 ASCII 路径的说明文字，重复若干次以便测量。\n" + strings.Repeat("// 中文注释：测试 rune 索引表。\n", 200)
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"ASCII", asciiText},
		{"CJK", cjk},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tokens, diags := goAnalyzeSource(tc.src)
				if len(tokens) == 0 && len(diags) == 0 {
					b.Fatal("empty analysis")
				}
			}
		})
	}
}

// BenchmarkWorkbenchFrame measures one full workbench layout pass (title bar,
// activity bar, explorer, tabs, breadcrumbs, editor, status bar) for a
// realistic 1440x900 window with a Go file open.
func BenchmarkWorkbenchFrame(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "main.go")
	var src strings.Builder
	src.WriteString("package main\n\nimport \"fmt\"\n\nfunc main() {\n")
	for i := 0; i < 300; i++ {
		src.WriteString("\tfmt.Println(" + itoa(i) + ")\n")
	}
	src.WriteString("}\n")
	if err := os.WriteFile(path, []byte(src.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	a.uiTasks = make(chan func(), 256)
	a.treeClicks = map[string]*widget.Clickable{}
	a.workspaceFiles = []string{path}
	a.workspaceFileCount = 1
	a.rebuildTreeRows()
	a.showSidebar = true
	a.sidebarTab = 0
	if tab := a.openFile(path); tab == nil {
		b.Fatal("openFile failed")
	}
	// Warm glyph caches, clickables and maps before measuring.
	a.layout(headlessContext(1440, 900))
	b.ReportAllocs()
	b.ResetTimer()
	// Reuse one op.Ops across iterations: the window reuses its own, so a
	// fresh buffer per frame would charge the benchmark for growth the real
	// frame loop never pays.
	var ops op.Ops
	gtx := headlessContext(1440, 900)
	gtx.Ops = &ops
	for i := 0; i < b.N; i++ {
		ops.Reset()
		a.layout(gtx)
	}
}

// BenchmarkOpenGoFile measures opening a 1500-line Go file (read, single-pass
// token + diagnostic analysis, import decorations, editor buffer setup) and
// closing it again.
func BenchmarkOpenGoFile(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "big.go")
	var src strings.Builder
	src.WriteString("package big\n\nimport \"fmt\"\n\n")
	for i := 0; i < 750; i++ {
		src.WriteString("func f" + itoa(i) + "(x int) int { fmt.Println(x); return x + " + itoa(i) + " }\n")
	}
	if err := os.WriteFile(path, []byte(src.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	a.uiTasks = make(chan func(), 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tab := a.openFile(path)
		if tab == nil {
			b.Fatal("openFile failed")
		}
		a.forceCloseTab(len(a.tabs) - 1)
	}
}

// BenchmarkSearchResultRowsCached pins the per-frame cost of the search
// sidebar: repeated frames over the same result set should reuse the cached
// row list instead of rebuilding the group map every paint.
func BenchmarkSearchResultRowsCached(b *testing.B) {
	a := newHeadlessApp()
	for g := 0; g < 12; g++ {
		path := "internal/app/file" + itoa(g) + ".go"
		for i := 0; i < 20; i++ {
			a.searchHits = append(a.searchHits, searchHit{Path: path, Line: i + 1, Col: 2, Text: "needle here", MatchFrom: 0, MatchTo: 6})
		}
	}
	if rows := a.searchResultRows(); len(rows) != 12*21 {
		b.Fatalf("rows = %d", len(rows))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(a.searchResultRows()) == 0 {
			b.Fatal("empty rows")
		}
	}
}

func BenchmarkFindAllMatchesLiteral(b *testing.B) {
	a := newFindApp("needle", false, false, false)
	text := strings.Repeat("some line with needle in it\n", 5000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.findAllMatches(text); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFindAllMatchesRegex(b *testing.B) {
	a := newFindApp(`needle\w*`, false, false, true)
	text := strings.Repeat("some line with needle42 in it\n", 5000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.findAllMatches(text); err != nil {
			b.Fatal(err)
		}
	}
}
