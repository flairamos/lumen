package main

import (
	"go/scanner"
	"go/token"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/oligo/gvcode/textstyle/syntax"
)

// Predeclared functions and predeclared types are colored differently: types
// follow named types (purple), functions follow call expressions (teal).
var goBuiltinFuncs = map[string]bool{
	"append": true, "cap": true, "clear": true, "close": true, "complex": true,
	"copy": true, "delete": true, "imag": true, "len": true, "make": true,
	"max": true, "min": true, "new": true, "panic": true, "print": true,
	"println": true, "real": true, "recover": true,
}

var goBuiltinTypes = map[string]bool{
	"error": true, "any": true, "bool": true, "byte": true, "comparable": true,
	"complex64": true, "complex128": true, "float32": true, "float64": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"rune": true, "string": true, "uint": true, "uint8": true, "uint16": true,
	"uint32": true, "uint64": true, "uintptr": true,
}

var runMarkerRE = regexp.MustCompile(`(?m)^func\s+(main|(Test|Benchmark)[A-Za-z0-9_]*)\s*\(`)

type scanToken struct {
	off  int
	end  int
	kind token.Token
	lit  string
}

// goSyntaxTokens tokenizes Go source and maps it to gvcode syntax scopes.
// It uses the standard library scanner so keywords, literals and comments are
// exact; identifiers get a light contextual classification.
func goSyntaxTokens(src string) []syntax.Token {
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var s scanner.Scanner
	s.Init(file, []byte(src), func(token.Position, string) {}, scanner.ScanComments)
	var raw []scanToken
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		off := file.Offset(pos)
		end := off + len(lit)
		if lit == "" {
			// Operators and keywords have no literal text; derive its width.
			txt := tok.String()
			end = off + len(txt)
			if tok == token.SEMICOLON && end > len(src) {
				end = len(src)
			}
		}
		if end > len(src) {
			end = len(src)
		}
		raw = append(raw, scanToken{off: off, end: end, kind: tok, lit: lit})
	}
	byteToRune := runeIndexTable(src)
	runeAt := func(byteOff int) int { return byteToRune[clampInt(byteOff, 0, len(src))] }

	out := make([]syntax.Token, 0, len(raw))
	// Track import groups so the import path is highlighted as a link. A single
	// boolean was cleared by an alias identifier (import _ "embed") or by a
	// comment inside a parenthesized group, losing the link color for the rest
	// of the group.
	inImport, importDepth := false, 0
	for i, rt := range raw {
		switch {
		case rt.kind == token.IMPORT:
			inImport, importDepth = true, 0
		case inImport && rt.kind == token.LPAREN:
			importDepth++
		case inImport && rt.kind == token.RPAREN:
			if importDepth > 0 {
				importDepth--
			}
			if importDepth == 0 {
				inImport = false
			}
		case inImport && importDepth == 0 && rt.kind != token.STRING &&
			rt.kind != token.SEMICOLON && rt.kind != token.IDENT &&
			rt.kind != token.PERIOD && rt.kind != token.COMMENT:
			inImport = false
		}
		scope := ""
		switch {
		case rt.kind == token.COMMENT:
			scope = "comment"
		case rt.kind == token.STRING || rt.kind == token.CHAR:
			if inImport && rt.kind == token.STRING {
				scope = "link"
			} else {
				scope = "string"
			}
		case rt.kind == token.INT || rt.kind == token.FLOAT || rt.kind == token.IMAG:
			scope = "number"
		case rt.kind.IsKeyword():
			scope = "keyword"
		case rt.kind == token.IDENT:
			switch {
			case goBuiltinTypes[rt.lit]:
				scope = "builtinType"
			case goBuiltinFuncs[rt.lit]:
				scope = "builtin"
			case rt.lit == "true" || rt.lit == "false" || rt.lit == "nil" || rt.lit == "iota":
				scope = "constant"
			case i > 0 && raw[i-1].kind == token.FUNC:
				scope = "function"
			case i > 0 && raw[i-1].kind == token.TYPE:
				scope = "type"
			case i+1 < len(raw) && raw[i+1].kind == token.COLON:
				scope = "key"
			case i > 0 && raw[i-1].kind == token.PERIOD:
				scope = "property"
			case i > 0 && raw[i-1].kind == token.VAR:
				scope = "variable"
			case i+1 < len(raw) && raw[i+1].kind == token.DEFINE:
				scope = "variable"
			case i+1 < len(raw) && raw[i+1].kind == token.LPAREN:
				scope = "function"
			}
		case rt.kind == token.ADD || rt.kind == token.SUB || rt.kind == token.MUL ||
			rt.kind == token.QUO || rt.kind == token.REM || rt.kind == token.AND ||
			rt.kind == token.OR || rt.kind == token.XOR || rt.kind == token.SHL ||
			rt.kind == token.SHR || rt.kind == token.AND_NOT || rt.kind == token.LAND ||
			rt.kind == token.LOR || rt.kind == token.ARROW || rt.kind == token.ASSIGN ||
			rt.kind == token.DEFINE || rt.kind == token.EQL || rt.kind == token.LSS ||
			rt.kind == token.GTR || rt.kind == token.NOT || rt.kind == token.INC ||
			rt.kind == token.DEC || rt.kind == token.ADD_ASSIGN || rt.kind == token.SUB_ASSIGN:
			scope = "operator"
		case rt.kind == token.LPAREN || rt.kind == token.RPAREN || rt.kind == token.LBRACE ||
			rt.kind == token.RBRACE || rt.kind == token.LBRACK || rt.kind == token.RBRACK ||
			rt.kind == token.COMMA || rt.kind == token.PERIOD || rt.kind == token.COLON ||
			rt.kind == token.SEMICOLON:
			scope = "punctuation"
		}
		if scope == "" {
			continue
		}
		out = append(out, syntax.Token{Start: runeAt(rt.off), End: runeAt(rt.end), Scope: syntax.StyleScope(scope)})
	}
	return out
}

// runMarkers finds runnable lines: func main, TestXxx and BenchmarkXxx.
// Benchmarks are tagged separately because they need `go test -bench`, not
// `-run` (which matches no benchmark and silently passes).
func runMarkers(src string) map[int]runMarker {
	out := map[int]runMarker{}
	for _, m := range runMarkerRE.FindAllStringSubmatchIndex(src, -1) {
		line := strings.Count(src[:m[0]], "\n")
		name := src[m[2]:m[3]]
		kind := "run"
		switch {
		case strings.HasPrefix(name, "Benchmark"):
			kind = "bench"
		case name != "main":
			kind = "test"
		}
		out[line] = runMarker{Name: name, Kind: kind}
	}
	return out
}

type runMarker struct {
	Name string
	Kind string // run | test
}

// scanDiagnostics converts go/scanner errors into problems for the editor.
type scanDiagnostic struct {
	Line, Col int // 1-based
	Message   string
}

func goScanDiagnostics(src string) []scanDiagnostic {
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var out []scanDiagnostic
	var s scanner.Scanner
	s.Init(file, []byte(src), func(pos token.Position, msg string) {
		// token.Position.Column counts bytes, but every consumer of
		// scanDiagnostic (caret placement, squiggle offsets, the problems
		// drawer) works in rune columns. Convert against the reported line so
		// an error after CJK text lands on the right character.
		col := pos.Column
		if pos.Offset >= 0 && pos.Offset <= len(src) {
			lineStart := strings.LastIndexByte(src[:pos.Offset], '\n') + 1
			col = utf8.RuneCountInString(src[lineStart:pos.Offset]) + 1
		}
		out = append(out, scanDiagnostic{Line: pos.Line, Col: col, Message: msg})
	}, scanner.ScanComments)
	for {
		_, tok, _ := s.Scan()
		if tok == token.EOF {
			return out
		}
	}
}

// runeIndexTable maps every byte offset in src to the index of the rune that
// starts at or before it. Building it once avoids the O(n²) prefix conversion
// that made per-keystroke highlighting expensive on large files.
func runeIndexTable(src string) []int {
	table := make([]int, len(src)+1)
	for i := range table {
		table[i] = -1
	}
	runeIdx := 0
	for i := range src {
		table[i] = runeIdx
		runeIdx++
	}
	table[len(src)] = runeIdx
	last := 0
	for i := range table {
		if table[i] < 0 {
			table[i] = last
		} else {
			last = table[i]
		}
	}
	return table
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
