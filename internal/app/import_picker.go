package app

import (
	"context"
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// importCandidate is one selectable package for an unresolved `pkg.Symbol`.
type importCandidate struct {
	Path string
	Name string
	Std  bool
}

func (a *App) startImportIndex(root string) {
	if root == "" || a.win == nil {
		return
	}
	a.importIndexSeq++
	seq := a.importIndexSeq
	a.importIndexBusy = true
	a.importIndexReady = false
	a.importIndexRoot = root
	go func() {
		items := loadImportIndex(root)
		a.post(func() {
			if seq != a.importIndexSeq || !strings.EqualFold(root, a.root) {
				return
			}
			a.importIndex = items
			a.importIndexBusy = false
			a.importIndexReady = true
			a.refreshImportPopup()
		})
	}()
}

// loadImportIndex asks the Go toolchain for all packages reachable from the
// current module. `go list all` knows both standard-library and third-party
// package names, which is exactly what the picker needs. GOPROXY=off keeps a
// missing module from turning an editor interaction into a network stall.
func loadImportIndex(root string) map[string][]importCandidate {
	items := make(map[string][]importCandidate)
	add := func(name, p string, std bool) {
		if name == "" || name == "main" || name == "_" || p == "" {
			return
		}
		for _, c := range items[name] {
			if c.Path == p {
				return
			}
		}
		items[name] = append(items[name], importCandidate{Path: p, Name: name, Std: std})
	}
	for name, p := range autoImportPackages {
		add(name, p, true)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-e", "-f", "{{.Name}}\t{{.ImportPath}}", "all")
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
		"GOPROXY=off",
	)
	hideToolWindow(cmd)
	out, err := cmd.Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			name, p, ok := strings.Cut(line, "\t")
			if !ok {
				continue
			}
			add(strings.TrimSpace(name), strings.TrimSpace(p), isStdImportPath(p))
		}
	}
	// `go list all` only contains packages imported somewhere today. A module
	// listed in go.mod but not imported yet is still a valid user choice, so
	// add its root package under the conventional base name. This is what makes
	// "uuid.New" offer github.com/google/uuid before the first import exists.
	for _, mod := range goModRequires(root) {
		add(moduleBaseName(mod), mod, false)
	}
	for name := range items {
		sort.SliceStable(items[name], func(i, j int) bool {
			if items[name][i].Std != items[name][j].Std {
				return items[name][i].Std
			}
			return items[name][i].Path < items[name][j].Path
		})
	}
	return items
}

func isStdImportPath(p string) bool {
	first := strings.SplitN(p, "/", 2)[0]
	return !strings.Contains(first, ".")
}

func moduleBaseName(mod string) string {
	parts := strings.Split(strings.TrimSpace(mod), "/")
	if len(parts) == 0 {
		return ""
	}
	base := parts[len(parts)-1]
	if len(parts) > 1 && isMajorVersion(base) {
		base = parts[len(parts)-2]
	}
	if i := strings.LastIndex(base, ".v"); i > 0 && isMajorVersion(base[i+1:]) {
		// gopkg.in/yaml.v3 is imported as the package name yaml.
		base = base[:i]
	}
	return base
}

func isMajorVersion(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, r := range s[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// goModRequires extracts module paths from require and require (...) blocks.
// It intentionally uses a small line parser: go.mod is line-oriented, and the
// editor must not shell out again just to build the picker.
func goModRequires(root string) []string {
	data, err := os.ReadFile(path.Join(root, "go.mod"))
	if err != nil {
		return nil
	}
	var out []string
	inBlock := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		switch {
		case strings.HasPrefix(line, "require ("):
			inBlock = true
			continue
		case inBlock && line == ")":
			inBlock = false
			continue
		case inBlock:
		case strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require"))
		default:
			continue
		}
		fields := strings.Fields(line)
		if len(fields) > 0 {
			out = append(out, strings.Trim(fields[0], "\""))
		}
	}
	sort.Strings(out)
	return out
}

// importCandidates returns the standard candidate (if any) plus every
// workspace/module candidate with the same package name, de-duplicated.
func (a *App) importCandidates(name string) []importCandidate {
	var out []importCandidate
	seen := make(map[string]bool)
	add := func(c importCandidate) {
		if c.Path == "" || seen[c.Path] {
			return
		}
		seen[c.Path] = true
		out = append(out, c)
	}
	if p, ok := autoImportPackages[name]; ok {
		add(importCandidate{Path: p, Name: name, Std: true})
	}
	for _, c := range a.importIndex[name] {
		add(c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Std != out[j].Std {
			return out[i].Std
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// missingSelectorNames lists `pkg.Symbol` package qualifiers that are neither
// imported nor locally declared. This deliberately ignores local variables and
// fields: `user.Name` must not open an import picker.
// missingSelector is an unresolved `pkg` qualifier with its rune range. The
// range powers the inline import badge at the end of the package name.
type missingSelector struct {
	Name       string
	Start, End int
}

func missingSelectors(text string) []missingSelector {
	file, fset := parseGoFileCached(text)
	if file == nil {
		return nil
	}
	imported := make(map[string]bool, len(file.Imports))
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if spec.Name != nil {
			imported[spec.Name.Name] = true
			continue
		}
		imported[path.Base(p)] = true
	}

	declared := make(map[string]bool)
	markField := func(f *ast.Field) {
		if f == nil {
			return
		}
		for _, n := range f.Names {
			declared[n.Name] = true
		}
	}
	markFields := func(list *ast.FieldList) {
		if list == nil {
			return
		}
		for _, f := range list.List {
			markField(f)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			for _, id := range x.Names {
				declared[id.Name] = true
			}
		case *ast.TypeSpec:
			declared[x.Name.Name] = true
		case *ast.FuncDecl:
			if x.Name != nil {
				declared[x.Name.Name] = true
			}
			markFields(x.Recv)
		case *ast.FuncType:
			// Covers function/method signatures and function literals without
			// treating struct fields as package-name declarations.
			markFields(x.Params)
			markFields(x.Results)
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, expr := range x.Lhs {
					if id, ok := expr.(*ast.Ident); ok {
						declared[id.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok {
					declared[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok {
					declared[id.Name] = true
				}
			}
		}
		return true
	})

	var out []missingSelector
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name == "" || id.Name == "_" {
			return true
		}
		if r := []rune(id.Name)[0]; r < 'a' || r > 'z' {
			return true
		}
		if imported[id.Name] || declared[id.Name] {
			return true
		}
		if file.Scope.Lookup(id.Name) != nil {
			return true
		}
		start := fset.Position(id.Pos()).Offset
		end := fset.Position(id.End()).Offset
		if start < 0 || end <= start || end > len(text) {
			return true
		}
		out = append(out, missingSelector{
			Name:  id.Name,
			Start: utf8.RuneCountInString(text[:start]),
			End:   utf8.RuneCountInString(text[:end]),
		})
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].End < out[j].End })
	return out
}

// missingSelectorNames is the de-duplicated name view used by completion and
// diagnostics helpers.
func missingSelectorNames(text string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, m := range missingSelectors(text) {
		if seen[m.Name] {
			continue
		}
		seen[m.Name] = true
		out = append(out, m.Name)
	}
	sort.Strings(out)
	return out
}

func (a *App) applyChosenImport(tabPath, importPath, alias string) {
	tab := a.tabByPath(tabPath)
	if tab == nil {
		a.status = "文件已关闭"
		return
	}
	text := tab.Editor.Text()
	if hasImportedPath(text, importPath) {
		a.status = "已导入 " + importPath
		return
	}
	block, off, n, ok := importInsertionSpecs(text, []importSpec{{Path: importPath, Alias: alias}})
	if !ok {
		a.status = "无法插入 " + importPath
		return
	}
	text = a.insertImportBlock(tab, block, off, n)
	tab.Scan = goScanDiagnostics(text)
	a.updateTabSyntaxText(tab, text)
	a.changeInLSPText(tab, text)
	a.updateProblems()
	a.status = "已引入 " + importPath
	a.focusEditor()
}

func hasImportedPath(text, importPath string) bool {
	return importedPaths(text)[importPath]
}

// importedPaths parses the import block once and returns every imported path.
// The import picker used to parse the whole file once per candidate when
// filtering already-imported packages out of the list.
func importedPaths(text string) map[string]bool {
	file, _ := parseGoFileCached(text)
	if file == nil {
		return nil
	}
	out := make(map[string]bool, len(file.Imports))
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil {
			out[p] = true
		}
	}
	return out
}
