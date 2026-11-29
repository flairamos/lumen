package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingSelectorNamesSkipsLocalsAndImports(t *testing.T) {
	src := `package main

import "strings"

func f() error { return nil }

func main() {
	err := f()
	if err != nil {
		_ = err.Error()
	}
	fmt := 1
	_ = fmt
	_ = strings.ToUpper("x")
	uuid.New()
}
`
	names := missingSelectorNames(src)
	if len(names) != 1 || names[0] != "uuid" {
		t.Fatalf("missing selectors = %v, want [uuid]", names)
	}
	ranges := missingSelectors(src)
	if len(ranges) != 1 || ranges[0].Name != "uuid" {
		t.Fatalf("missing ranges = %+v", ranges)
	}
	runes := []rune(src)
	if got := string(runes[ranges[0].Start:ranges[0].End]); got != "uuid" {
		t.Fatalf("range = %q, want uuid", got)
	}
}

func TestImportCandidatesPrefersStdAndListsCollision(t *testing.T) {
	a := newHeadlessApp()
	a.importIndex = map[string][]importCandidate{
		"json": {{Path: "github.com/acme/json", Name: "json"}},
	}
	cands := a.importCandidates("json")
	if len(cands) != 2 {
		t.Fatalf("candidates = %+v, want std + third-party", cands)
	}
	if !cands[0].Std || cands[0].Path != "encoding/json" {
		t.Fatalf("first candidate = %+v, want encoding/json", cands[0])
	}
	if cands[1].Path != "github.com/acme/json" {
		t.Fatalf("second candidate = %+v", cands[1])
	}
	if !a.importBadgeVisible("json") {
		t.Fatal("ambiguous json should show the inline badge")
	}
	if a.importBadgeVisible("fmt") {
		t.Fatal("unambiguous stdlib fmt must stay on the silent path")
	}
}

func TestAutoImportSkipsAmbiguousStdName(t *testing.T) {
	src := "package main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	a.importIndexReady = true
	a.importIndex = map[string][]importCandidate{
		"fmt": {{Path: "example.com/fmt", Name: "fmt"}},
	}
	tab := &Tab{Path: "main.go"}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText(src)
	tab.Editor.Layout(headlessContext(1000, 800), a.th.Shaper)
	a.tabs = []*Tab{tab}
	a.active = 0

	a.onEditorChange(tab)
	if strings.Contains(tab.Editor.Text(), "\"fmt\"") {
		t.Fatalf("ambiguous fmt was auto-imported:\n%s", tab.Editor.Text())
	}
}

func TestApplyChosenImport(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	tab := &Tab{Path: "main.go"}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText("package main\n\nfunc main() {}\n")
	tab.Editor.Layout(headlessContext(1000, 800), a.th.Shaper)
	a.tabs = []*Tab{tab}
	a.active = 0

	a.applyChosenImport(tab.Path, "github.com/google/uuid", "")
	text := tab.Editor.Text()
	if !hasImportedPath(text, "github.com/google/uuid") {
		t.Fatalf("chosen import missing:\n%s", text)
	}
	if !strings.Contains(text, "package main") || !strings.Contains(text, "func main") {
		t.Fatalf("chosen import damaged the file:\n%s", text)
	}
}

func TestImportTargetsRefreshWhenImportRemoved(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	tab := &Tab{Path: "main.go"}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText("package main\n\nfunc main() { lib.Hello() }\n")
	tab.Editor.Layout(headlessContext(1000, 800), a.th.Shaper)
	a.tabs = []*Tab{tab}
	a.active = 0

	a.updateTabSyntaxText(tab, tab.Editor.Text())
	if len(tab.importTargets) != 1 || tab.importTargets[0].Name != "lib" {
		t.Fatalf("targets before import = %+v", tab.importTargets)
	}
	withImport := "package main\n\nimport \"example.com/lib\"\n\nfunc main() { lib.Hello() }\n"
	a.updateTabSyntaxText(tab, withImport)
	if len(tab.importTargets) != 0 {
		t.Fatalf("targets with import = %+v", tab.importTargets)
	}
	a.updateTabSyntaxText(tab, tab.Editor.Text())
	if len(tab.importTargets) != 1 {
		t.Fatalf("targets did not return after removing import: %+v", tab.importTargets)
	}
}

func TestGoModRequires(t *testing.T) {
	dir := t.TempDir()
	mod := `module example.com/app

go 1.21

require (
	github.com/google/uuid v1.6.0 // indirect
	example.com/lib v0.0.0
)

require golang.org/x/text v0.3.0
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	got := goModRequires(dir)
	want := []string{"example.com/lib", "github.com/google/uuid", "golang.org/x/text"}
	if len(got) != len(want) {
		t.Fatalf("requires = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("requires = %v, want %v", got, want)
		}
	}
	if got := moduleBaseName("github.com/foo/bar/v2"); got != "bar" {
		t.Fatalf("moduleBaseName(v2) = %q, want bar", got)
	}
	if got := moduleBaseName("gopkg.in/yaml.v3"); got != "yaml" {
		t.Fatalf("moduleBaseName(yaml.v3) = %q, want yaml", got)
	}
}
