package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oligo/gvcode"
)

// autoImportPackages maps the package name used in `pkg.Symbol` to the standard
// library import path. Only the standard library is auto-imported: third-party
// packages and name collisions go through import_picker.go so the user can pick
// the exact module path.
var autoImportPackages = map[string]string{
	"bufio":    "bufio",
	"bytes":    "bytes",
	"context":  "context",
	"errors":   "errors",
	"exec":     "os/exec",
	"filepath": "path/filepath",
	"fmt":      "fmt",
	"http":     "net/http",
	"io":       "io",
	"json":     "encoding/json",
	"log":      "log",
	"math":     "math",
	"os":       "os",
	"rand":     "math/rand",
	"reflect":  "reflect",
	"regexp":   "regexp",
	"signal":   "os/signal",
	"slices":   "slices",
	"sort":     "sort",
	"strconv":  "strconv",
	"strings":  "strings",
	"sync":     "sync",
	"time":     "time",
	"unicode":  "unicode",
	"utf8":     "unicode/utf8",
}

// hasAutoImportCandidate is the cheap pre-check that keeps the parser off the
// per-keystroke path for files that do not mention any known package selector.
func hasAutoImportCandidate(text string) bool {
	for name := range autoImportPackages {
		if strings.Contains(text, name+".") {
			return true
		}
	}
	return false
}

// missingAutoImports finds package selectors in text whose package is not
// imported yet. It is parser-based, so selectors inside comments or strings do
// not trigger an import.
func missingAutoImports(text string) []string {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "autoimport.go", text, parser.AllErrors|parser.ParseComments)
	if file == nil {
		return nil
	}
	paths := make(map[string]bool, len(file.Imports))
	names := make(map[string]bool, len(file.Imports))
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		paths[p] = true
		if spec.Name != nil {
			names[spec.Name.Name] = true
		} else {
			names[path.Base(p)] = true
		}
	}

	used := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if _, known := autoImportPackages[id.Name]; !known {
			return true
		}
		if !names[id.Name] {
			// A top-level declaration with the same name would make the
			// automatic import a redeclaration; leave that file alone.
			if file.Scope.Lookup(id.Name) != nil {
				return true
			}
			used[id.Name] = true
		}
		return true
	})

	out := make([]string, 0, len(used))
	for name := range used {
		p := autoImportPackages[name]
		if !paths[p] {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// importInsertion builds the text that adds paths to text and returns its rune
// offset and length. It supports files without imports, with a single import,
// and with an import block.
func importInsertion(text string, paths []string) (block string, runeOff, runeLen int, ok bool) {
	specs := make([]importSpec, 0, len(paths))
	for _, p := range paths {
		specs = append(specs, importSpec{Path: p})
	}
	return importInsertionSpecs(text, specs)
}

// importSpec is one import line. Alias is optional and is used when the
// selector name differs from the package's declared name.
type importSpec struct {
	Path  string
	Alias string
}

func importInsertionSpecs(text string, specs []importSpec) (block string, runeOff, runeLen int, ok bool) {
	if len(specs) == 0 {
		return "", 0, 0, false
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Path < specs[j].Path })
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "autoimport.go", text, parser.AllErrors|parser.ParseComments)
	if file == nil {
		return "", 0, 0, false
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	byteOff := 0
	var b strings.Builder

	var blockDecl *ast.GenDecl
	var lastImport *ast.GenDecl
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT {
			continue
		}
		lastImport = gen
		if gen.Lparen.IsValid() && blockDecl == nil {
			blockDecl = gen
		}
	}

	switch {
	case blockDecl != nil:
		byteOff = fset.Position(blockDecl.Rparen).Offset
		if byteOff > 0 && text[byteOff-1] != '\n' {
			b.WriteString(nl)
		}
		writeImportSpecs(&b, specs, nl, true)
	case lastImport != nil:
		byteOff = fset.Position(lastImport.End()).Offset
		if nlIdx := strings.IndexByte(text[byteOff:], '\n'); nlIdx >= 0 {
			byteOff += nlIdx + 1
		} else {
			byteOff = len(text)
		}
		writeImportBlock(&b, specs, nl)
	default:
		byteOff = fset.Position(file.Name.End()).Offset
		if nlIdx := strings.IndexByte(text[byteOff:], '\n'); nlIdx >= 0 {
			byteOff += nlIdx + 1
		} else {
			byteOff = len(text)
		}
		b.WriteString(nl)
		writeImportBlock(&b, specs, nl)
	}

	block = b.String()
	runeOff = utf8.RuneCountInString(text[:byteOff])
	runeLen = utf8.RuneCountInString(block)
	return block, runeOff, runeLen, true
}

func writeImportBlock(b *strings.Builder, specs []importSpec, nl string) {
	if len(specs) == 1 {
		b.WriteString("import ")
		writeImportSpec(b, specs[0])
		b.WriteString(nl)
		return
	}
	b.WriteString("import (")
	b.WriteString(nl)
	writeImportSpecs(b, specs, nl, true)
	b.WriteString(")")
	b.WriteString(nl)
}

func writeImportSpecs(b *strings.Builder, specs []importSpec, nl string, indent bool) {
	for _, spec := range specs {
		if indent {
			b.WriteString("\t")
		}
		writeImportSpec(b, spec)
		b.WriteString(nl)
	}
}

func writeImportSpec(b *strings.Builder, spec importSpec) {
	if spec.Alias != "" {
		b.WriteString(spec.Alias)
		b.WriteString(" ")
	}
	b.WriteString(strconv.Quote(spec.Path))
}

// autoImportMissing inserts missing standard-library imports into the buffer,
// preserving the caret/selection and the undo group. It runs only on an editor
// change (never while opening a file), so existing source is not rewritten just
// by looking at it.
func (a *App) autoImportMissing(tab *Tab, text string) (string, bool) {
	if !hasAutoImportCandidate(text) {
		return text, false
	}
	paths := missingAutoImports(text)
	if len(paths) == 0 {
		return text, false
	}
	// A same-named third-party package makes the choice ambiguous: leave the
	// selector unresolved and let the picker present both paths.
	if a.importIndexReady {
		keep := paths[:0]
		for _, p := range paths {
			if len(a.importCandidates(path.Base(p))) > 1 {
				continue
			}
			keep = append(keep, p)
		}
		paths = keep
		if len(paths) == 0 {
			return text, false
		}
	}
	block, runeOff, runeLen, ok := importInsertion(text, paths)
	if !ok {
		return text, false
	}
	text = a.insertImportBlock(tab, block, runeOff, runeLen)
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		names = append(names, path.Base(p))
	}
	if uiLang == "en" {
		a.status = "Auto-imported " + strings.Join(names, ", ")
	} else {
		a.status = "已自动引入 " + strings.Join(names, "、")
	}
	return text, true
}

// insertImportBlock applies a prepared insertion, preserving the caret and
// selection through the offset shift.
func (a *App) insertImportBlock(tab *Tab, block string, runeOff, runeLen int) string {
	start, end := tab.Editor.Selection()
	tab.Editor.ReplaceAll([]gvcode.TextRange{{Start: runeOff, End: runeOff}}, block)
	if start >= runeOff {
		start += runeLen
	}
	if end >= runeOff {
		end += runeLen
	}
	tab.Editor.SetCaret(start, end)
	return tab.Editor.Text()
}

// importRuneRange is the source range of an import's visible name (the alias,
// or the path inside its quotes).
type importRuneRange struct {
	Start, End int
}

// unusedImportRanges returns the ranges of imports that are not referenced by
// any selector in the file. Blank/dot imports are intentionally exempt.
func unusedImportRanges(text string) []importRuneRange {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "unusedimports.go", text, parser.AllErrors|parser.ParseComments)
	if file == nil || len(file.Imports) == 0 {
		return nil
	}
	used := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			used[id.Name] = true
		}
		return true
	})

	var out []importRuneRange
	for _, spec := range file.Imports {
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		if alias == "_" || alias == "." {
			continue
		}
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil || p == "C" {
			continue
		}
		name := alias
		if name == "" {
			name = path.Base(p)
		}
		if used[name] {
			continue
		}
		startByte, endByte := 0, 0
		if alias != "" {
			startByte = fset.Position(spec.Name.Pos()).Offset
			endByte = fset.Position(spec.Name.End()).Offset
		} else {
			// Skip the surrounding quotes so the line crosses the package name,
			// not the punctuation.
			startByte = fset.Position(spec.Path.Pos()).Offset + 1
			endByte = fset.Position(spec.Path.End()).Offset - 1
		}
		if startByte < 0 || endByte <= startByte || endByte > len(text) {
			continue
		}
		out = append(out, importRuneRange{
			Start: utf8.RuneCountInString(text[:startByte]),
			End:   utf8.RuneCountInString(text[:endByte]),
		})
	}
	return out
}
