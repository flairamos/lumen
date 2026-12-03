package app

import (
	"strings"
	"testing"
)

// BenchmarkOnEditorChange measures the synchronous part of the keystroke path:
// one buffer snapshot, cheap syntax tokens, Go scan diagnostics and the active
// tab's incremental problem refresh. Parser-based import decorations are
// deliberately debounced and are not part of this benchmark.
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
		tab.Scan = goScanDiagnostics(text)
		a.updateProblemsFor(tab)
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
