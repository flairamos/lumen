package app

import (
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func applyInsertion(t *testing.T, text string, paths []string) string {
	t.Helper()
	block, off, n, ok := importInsertion(text, paths)
	if !ok {
		t.Fatal("importInsertion failed")
	}
	runes := []rune(text)
	if off < 0 || off > len(runes) || n != len([]rune(block)) {
		t.Fatalf("bad insertion offset=%d len=%d", off, n)
	}
	return string(runes[:off]) + block + string(runes[off:])
}

func parsedImports(t *testing.T, text string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", text, parser.AllErrors)
	if err != nil {
		t.Fatalf("result does not parse: %v\n%s", err, text)
	}
	out := make(map[string]bool)
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		out[p] = true
	}
	return out
}

func TestMissingAutoImports(t *testing.T) {
	text := "package main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	if got := missingAutoImports(text); len(got) != 1 || got[0] != "fmt" {
		t.Fatalf("missing = %v, want [fmt]", got)
	}
	withImport := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hi\") }\n"
	if got := missingAutoImports(withImport); len(got) != 0 {
		t.Fatalf("missing with import = %v", got)
	}
	// Selectors in strings/comments are not AST selectors.
	safe := "package main\n\n// fmt.Println\nvar s = \"fmt.Println\"\n"
	if got := missingAutoImports(safe); len(got) != 0 {
		t.Fatalf("string/comment produced imports: %v", got)
	}
	// Multiple standard packages are sorted by import path.
	multi := "package main\n\nfunc main() {\n\thttp.Get(\"\")\n\tfmt.Println(\"\")\n}\n"
	got := missingAutoImports(multi)
	if len(got) != 2 || got[0] != "fmt" || got[1] != "net/http" {
		t.Fatalf("multi missing = %v", got)
	}
}

func TestImportInsertionForms(t *testing.T) {
	cases := []string{
		"package main\n\nfunc main() {}\n",
		"package main\n\nimport \"os\"\n\nfunc main() {}\n",
		"package main\n\nimport (\n\t\"os\"\n)\n\nfunc main() {}\n",
	}
	for _, src := range cases {
		got := applyInsertion(t, src, []string{"fmt"})
		imports := parsedImports(t, got)
		if !imports["fmt"] || (strings.Contains(src, "\"os\"") && !imports["os"]) {
			t.Fatalf("imports after insertion = %v\n%s", imports, got)
		}
	}
	multi := applyInsertion(t, "package main\n\nfunc main() {}\n", []string{"net/http", "fmt"})
	imports := parsedImports(t, multi)
	if !imports["fmt"] || !imports["net/http"] {
		t.Fatalf("multi imports = %v\n%s", imports, multi)
	}
}

func TestUnusedImportRanges(t *testing.T) {
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"strings\"\n)\n\nfunc main() {\n\tfmt.Println(strings.ToUpper(\"x\"))\n}\n"
	ranges := unusedImportRanges(src)
	if len(ranges) != 1 {
		t.Fatalf("unused ranges = %v, want one", ranges)
	}
	runes := []rune(src)
	got := string(runes[ranges[0].Start:ranges[0].End])
	if got != "os" {
		t.Fatalf("struck range = %q, want os", got)
	}

	alias := "package main\n\nimport f \"fmt\"\n\nfunc main() {}\n"
	ranges = unusedImportRanges(alias)
	if len(ranges) != 1 {
		t.Fatalf("alias unused ranges = %v", ranges)
	}
	runes = []rune(alias)
	if got := string(runes[ranges[0].Start:ranges[0].End]); got != "f" {
		t.Fatalf("alias struck range = %q, want f", got)
	}

	used := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println() }\n"
	if ranges := unusedImportRanges(used); len(ranges) != 0 {
		t.Fatalf("used import flagged: %v", ranges)
	}
	blank := "package main\n\nimport _ \"embed\"\n"
	if ranges := unusedImportRanges(blank); len(ranges) != 0 {
		t.Fatalf("blank import flagged: %v", ranges)
	}
}

func TestOnEditorChangeAutoImportsFmt(t *testing.T) {
	src := "package main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	tab := &Tab{Path: "main.go"}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText(src)
	tab.Editor.Layout(headlessContext(1000, 800), a.th.Shaper)
	a.tabs = []*Tab{tab}
	a.active = 0
	caret := len([]rune(src))
	tab.Editor.SetCaret(caret, caret)

	a.onEditorChange(tab)
	got := tab.Editor.Text()
	if !strings.Contains(got, "\"fmt\"") {
		t.Fatalf("auto-import missing:\n%s", got)
	}
	if !strings.Contains(got, "\tfmt.Println(\"hi\")") {
		t.Fatalf("code body changed:\n%s", got)
	}
	start, end := tab.Editor.Selection()
	if start != caret+len([]rune("\nimport \"fmt\"\n")) || end != start {
		t.Fatalf("caret = %d,%d want %d", start, end, caret+len([]rune("\nimport \"fmt\"\n")))
	}
}

func TestUnusedImportDecorationsSkippedWhileFolded(t *testing.T) {
	tab := &Tab{Path: "main.go"}
	text := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hi\") }\n"
	if !canMarkUnusedImports(tab, text) {
		t.Fatal("unfolded Go source should scan unused imports")
	}
	tab.FoldFull = text
	if canMarkUnusedImports(tab, "package main\n\nimport \"fmt\"\n\nfunc main() { …\n") {
		t.Fatal("folded display text must not scan unused imports")
	}
}
