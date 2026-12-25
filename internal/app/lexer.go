package app

import (
	"go/scanner"
	"go/token"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/oligo/gvcode/textstyle/syntax"
)

// Predeclared functions and predeclared types are colored differently so the
// editor can follow GoLand, which paints builtins (int, len, nil) in the
// keyword colour instead of the colour used for user symbols.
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

type scanToken struct {
	off  int
	end  int
	kind token.Token
	lit  string
}

// isASCII reports whether s contains only single-byte runes. The lexer uses
// it to skip the byte-to-rune index table (8 bytes per source byte) for the
// common case of ASCII Go files, where byte offsets and rune offsets are equal.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// goScanScratch holds the two large temporary buffers of one scanner pass: the
// byte copy handed to go/scanner and the raw token slice. Growing the raw slice
// from nil on every keystroke churned several megabytes for a 1200-line file
// (capacity roughly doubles per growth step); reusing one scratch buffer keeps
// the steady-state allocation to the returned token slice only. A sync.Pool
// was tried first, but the garbage collector drops pooled buffers regularly,
// bringing the multi-megabyte growth back on every GC cycle.
type goScanScratch struct {
	src []byte
	raw []scanToken
}

var (
	goScanMu  sync.Mutex
	goScanBuf goScanScratch
)

// analyzeGoSource scans src once. When wantTokens is true it also classifies
// the tokens for syntax highlighting. A keystroke needs both the tokens and
// the scanner diagnostics, so sharing one pass halves the scan work over the
// whole buffer compared with calling goSyntaxTokens and goScanDiagnostics
// separately.
func analyzeGoSource(src string, wantTokens bool) ([]syntax.Token, []scanDiagnostic) {
	goScanMu.Lock()
	defer goScanMu.Unlock()
	sc := &goScanBuf
	if cap(sc.src) < len(src) {
		sc.src = make([]byte, len(src))
	} else {
		sc.src = sc.src[:len(src)]
	}
	copy(sc.src, src)
	raw := sc.raw[:0]
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var diags []scanDiagnostic
	var s scanner.Scanner
	s.Init(file, sc.src, func(pos token.Position, msg string) {
		// token.Position.Column counts bytes, but every consumer of
		// scanDiagnostic (caret placement, squiggle offsets, the problems
		// drawer) works in rune columns. Convert against the reported line so
		// an error after CJK text lands on the right character.
		col := pos.Column
		if pos.Offset >= 0 && pos.Offset <= len(src) {
			lineStart := strings.LastIndexByte(src[:pos.Offset], '\n') + 1
			col = utf8.RuneCountInString(src[lineStart:pos.Offset]) + 1
		}
		diags = append(diags, scanDiagnostic{Line: pos.Line, Col: col, Message: msg})
	}, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if !wantTokens {
			continue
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
	var tokens []syntax.Token
	if wantTokens {
		tokens = buildGoSyntaxTokens(src, raw)
	}
	// The scanner literals are copied strings and buildGoSyntaxTokens does not
	// retain the raw slice, so both buffers can be reused once the call ends.
	// Oversized buffers (very large files) are dropped rather than pinned.
	if cap(sc.src) > 4<<20 || cap(raw) > 1<<20 {
		sc.src, sc.raw = nil, nil
	} else {
		sc.raw = raw[:0]
	}
	return tokens, diags
}

// goAnalyzeSource returns both syntax tokens and scanner diagnostics from a
// single pass over src.
func goAnalyzeSource(src string) ([]syntax.Token, []scanDiagnostic) {
	return analyzeGoSource(src, true)
}

// goSyntaxTokens tokenizes Go source and maps it to gvcode syntax scopes.
// It uses the standard library scanner so keywords, literals and comments are
// exact; identifiers get a light contextual classification.
func goSyntaxTokens(src string) []syntax.Token {
	tokens, _ := goAnalyzeSource(src)
	return tokens
}

// buildGoSyntaxTokens classifies already-scanned tokens into style scopes.
func buildGoSyntaxTokens(src string, raw []scanToken) []syntax.Token {
	var table []int
	if !isASCII(src) {
		table = runeIndexTable(src)
	}
	runeAt := func(byteOff int) int {
		byteOff = clampInt(byteOff, 0, len(src))
		if table == nil {
			return byteOff
		}
		return table[byteOff]
	}

	out := make([]syntax.Token, 0, len(raw))
	fields := goStructFieldTokens(raw)
	constNames := goConstNameTokens(raw)
	packages := goImportedPackages(raw)
	types := goDeclaredTypes(raw)
	// Track import groups so the import path is highlighted as a string. A
	// single boolean was cleared by an alias identifier (import _ "embed") or
	// by a comment inside a parenthesized group, losing the color for the rest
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
				scope = "importPath"
			} else {
				scope = "string"
			}
		case rt.kind == token.INT || rt.kind == token.FLOAT || rt.kind == token.IMAG:
			scope = "number"
		case rt.kind.IsKeyword():
			scope = "keyword"
		case rt.kind == token.IDENT:
			prev, next := token.ILLEGAL, token.ILLEGAL
			if j := prevSignificant(raw, i); j >= 0 {
				prev = raw[j].kind
			}
			if j := nextSignificant(raw, i); j < len(raw) {
				next = raw[j].kind
			}
			switch {
			case goBuiltinTypes[rt.lit]:
				scope = "builtinType"
			case goBuiltinFuncs[rt.lit]:
				scope = "builtin"
			case rt.lit == "true" || rt.lit == "false" || rt.lit == "nil" || rt.lit == "iota":
				scope = "constant"
			case next == token.COLON:
				scope = "key"
			case prev == token.FUNC:
				scope = "function"
			case prev == token.TYPE:
				scope = "type"
			case fields[i]:
				scope = "property"
			case constNames[i]:
				scope = "constantName"
			case prev == token.PERIOD && next == token.LPAREN:
				// A selector call (fmt.Println) is a function, not a field.
				scope = "function"
			case prev == token.PERIOD:
				scope = "property"
			case prev == token.VAR:
				scope = "variable"
			case next == token.DEFINE:
				scope = "variable"
			case types[rt.lit]:
				scope = "type"
			case next == token.LPAREN:
				scope = "function"
			case next == token.PERIOD && packages[rt.lit]:
				scope = "package"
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

// prevSignificant/nextSignificant return the neighbouring token index while
// skipping comments, so `func /* doc */ main` and `Name /* type */ string`
// still classify correctly.
func prevSignificant(raw []scanToken, i int) int {
	for j := i - 1; j >= 0; j-- {
		if raw[j].kind != token.COMMENT {
			return j
		}
	}
	return -1
}

func nextSignificant(raw []scanToken, i int) int {
	for j := i + 1; j < len(raw); j++ {
		if raw[j].kind != token.COMMENT {
			return j
		}
	}
	return len(raw)
}

// goStructFieldTokens marks identifiers that declare struct fields. GoLand
// paints fields purple; without this, `Name string` inside a struct body would
// be the same colour as ordinary text.
func goStructFieldTokens(raw []scanToken) map[int]bool {
	fields := map[int]bool{}
	var structDepths []int
	depth := 0
	pendingStruct := false
	for i, rt := range raw {
		switch rt.kind {
		case token.STRUCT:
			pendingStruct = true
		case token.LBRACE:
			depth++
			if pendingStruct {
				structDepths = append(structDepths, depth)
				pendingStruct = false
			}
		case token.RBRACE:
			if n := len(structDepths); n > 0 && structDepths[n-1] == depth {
				structDepths = structDepths[:n-1]
			}
			depth--
		}
		if rt.kind != token.IDENT || len(structDepths) == 0 || structDepths[len(structDepths)-1] != depth {
			continue
		}
		prev := prevSignificant(raw, i)
		next := nextSignificant(raw, i)
		if prev < 0 {
			continue
		}
		prevKind := raw[prev].kind
		nextKind := token.ILLEGAL
		if next < len(raw) {
			nextKind = raw[next].kind
		}
		// A field name starts a spec after `{`, `;` or `,` and is followed by
		// a type. Embedded fields end the spec immediately, so leave those to
		// the normal rules (they are type references, not field names).
		if (prevKind == token.LBRACE || prevKind == token.SEMICOLON || prevKind == token.COMMA) &&
			nextKind != token.PERIOD && nextKind != token.SEMICOLON && nextKind != token.RBRACE {
			fields[i] = true
		}
	}
	return fields
}

// goConstNameTokens marks the names declared by const declarations. GoLand
// gives constants the same purple as fields, unlike keywords or literals.
func goConstNameTokens(raw []scanToken) map[int]bool {
	names := map[int]bool{}
	inConst, pendingGroup := false, false
	depth := 0
	for i, rt := range raw {
		switch rt.kind {
		case token.CONST:
			inConst = true
			depth = 0
			if j := nextSignificant(raw, i); j < len(raw) {
				pendingGroup = raw[j].kind == token.LPAREN
			} else {
				pendingGroup = false
			}
		case token.LPAREN:
			switch {
			case pendingGroup:
				depth, pendingGroup = 1, false
			case inConst && depth > 0:
				depth++
			}
		case token.RPAREN:
			if inConst && depth > 0 {
				depth--
				if depth == 0 {
					inConst = false
				}
			}
		case token.SEMICOLON:
			if inConst && depth == 0 {
				inConst = false
			}
		}
		if !inConst || rt.kind != token.IDENT {
			continue
		}
		prev := prevSignificant(raw, i)
		if prev < 0 {
			continue
		}
		switch raw[prev].kind {
		case token.CONST, token.LPAREN, token.SEMICOLON, token.COMMA:
			names[i] = true
		}
	}
	return names
}

// goDeclaredTypes collects type names declared in the file so references such
// as `*User` and `User{}` get the type color, not just the declaration.
func goDeclaredTypes(raw []scanToken) map[string]bool {
	types := map[string]bool{}
	inGroup := false
	depth := 0
	for i, rt := range raw {
		switch rt.kind {
		case token.TYPE:
			j := nextSignificant(raw, i)
			switch {
			case j < len(raw) && raw[j].kind == token.LPAREN:
				inGroup, depth = true, 0
			case j < len(raw) && raw[j].kind == token.IDENT:
				inGroup = false
				types[raw[j].lit] = true
			default:
				inGroup = false
			}
		case token.LPAREN:
			if inGroup {
				if depth == 0 {
					depth = 1
				} else {
					depth++
				}
			}
		case token.RPAREN:
			if inGroup && depth > 0 {
				depth--
				if depth == 0 {
					inGroup = false
				}
			}
		}
		if !inGroup || depth != 1 || rt.kind != token.IDENT {
			continue
		}
		prev := prevSignificant(raw, i)
		if prev >= 0 && (raw[prev].kind == token.LPAREN || raw[prev].kind == token.SEMICOLON) {
			types[rt.lit] = true
		}
	}
	return types
}

// goImportedPackages collects the package identifiers an import brings into
// scope, including explicit aliases. Package qualifiers are painted olive in
// GoLand, while variables and fields keep the text colour.
func goImportedPackages(raw []scanToken) map[string]bool {
	packages := map[string]bool{}
	add := func(alias, path string) {
		if alias == "_" || alias == "." {
			return
		}
		name := alias
		if name == "" {
			name = importPackageName(path)
		}
		if name != "" {
			packages[name] = true
		}
	}
	for i := 0; i < len(raw); i++ {
		if raw[i].kind != token.IMPORT {
			continue
		}
		i++
		if i < len(raw) && raw[i].kind == token.LPAREN {
			for i++; i < len(raw) && raw[i].kind != token.RPAREN; i++ {
				if raw[i].kind == token.COMMENT || raw[i].kind == token.SEMICOLON {
					continue
				}
				alias := ""
				if raw[i].kind == token.IDENT {
					alias = raw[i].lit
					i++
				}
				if i < len(raw) && raw[i].kind == token.STRING {
					add(alias, raw[i].lit)
				}
				for i < len(raw) && raw[i].kind != token.SEMICOLON && raw[i].kind != token.RPAREN {
					i++
				}
			}
			continue
		}
		alias := ""
		if i < len(raw) && raw[i].kind == token.IDENT {
			alias = raw[i].lit
			i++
		}
		if i < len(raw) && raw[i].kind == token.STRING {
			add(alias, raw[i].lit)
		}
	}
	return packages
}

func importPackageName(lit string) string {
	return moduleBaseName(strings.Trim(lit, "`\""))
}

// runMarkers finds runnable lines: func main, TestXxx and BenchmarkXxx.
// Benchmarks are tagged separately because they need `go test -bench`, not
// `-run` (which matches no benchmark and silently passes).
//
// It walks line starts by hand instead of running a multiline regexp over the
// whole buffer: the regexp engine used to be the single hottest cost of the
// keystroke path on large files.
func runMarkers(src string) map[int]runMarker {
	if !strings.Contains(src, "func") {
		return nil
	}
	var out map[int]runMarker
	line := 0
	for start := 0; start <= len(src); {
		rest := src[start:]
		text := rest
		next := len(src) + 1
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			text = rest[:nl]
			next = start + nl + 1
		}
		if name, ok := runnableFuncDecl(text); ok {
			kind := "run"
			switch {
			case strings.HasPrefix(name, "Benchmark"):
				kind = "bench"
			case name != "main":
				kind = "test"
			}
			if out == nil {
				out = make(map[int]runMarker, 4)
			}
			out[line] = runMarker{Name: name, Kind: kind}
		}
		line++
		if next > len(src) {
			break
		}
		start = next
	}
	return out
}

// runnableFuncDecl reports the function name when line starts a matching
// declaration: `func main(`, `func TestXxx(` or `func BenchmarkXxx(`.
func runnableFuncDecl(line string) (string, bool) {
	line = strings.TrimSuffix(line, "\r")
	if len(line) < 6 || !strings.HasPrefix(line, "func") {
		return "", false
	}
	i := 4
	if line[i] != ' ' && line[i] != '\t' {
		return "", false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	start := i
	for i < len(line) && isIdentByte(line[i]) {
		i++
	}
	if i == start {
		return "", false
	}
	name := line[start:i]
	if name != "main" && !strings.HasPrefix(name, "Test") && !strings.HasPrefix(name, "Benchmark") {
		return "", false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || line[i] != '(' {
		return "", false
	}
	return name, true
}

func isIdentByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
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

// goScanDiagnostics converts go/scanner errors into problems for the editor.
// Callers that also need syntax tokens should use goAnalyzeSource instead so
// the buffer is scanned once.
func goScanDiagnostics(src string) []scanDiagnostic {
	_, diags := analyzeGoSource(src, false)
	return diags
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
