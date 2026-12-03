package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sync"
)

// goParseCache keeps the last parsed Go source. A single keystroke used to call
// parser.ParseFile three times (auto-import, import badge, unused-import
// decorations) with the same text; sharing the AST makes that one parse. The
// cache holds at most one document and is discarded as soon as the next text
// arrives, so memory stays bounded by the active buffer.
var goParseCache struct {
	mu   sync.Mutex
	text string
	file *ast.File
	fset *token.FileSet
	ok   bool
}

// parseGoFileCached parses text or returns the AST cached for the same text.
// The AST and FileSet are immutable after parsing, so callers may read them
// concurrently; the cache lock only protects the slot.
func parseGoFileCached(text string) (*ast.File, *token.FileSet) {
	goParseCache.mu.Lock()
	if goParseCache.ok && goParseCache.text == text {
		file, fset := goParseCache.file, goParseCache.fset
		goParseCache.mu.Unlock()
		return file, fset
	}
	goParseCache.mu.Unlock()

	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, "lumen.go", text, parser.AllErrors|parser.ParseComments)

	goParseCache.mu.Lock()
	goParseCache.text = text
	goParseCache.file = file
	goParseCache.fset = fset
	goParseCache.ok = true
	goParseCache.mu.Unlock()
	return file, fset
}
