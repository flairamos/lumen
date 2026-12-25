package app

import (
	"path/filepath"
	"strings"

	"github.com/oligo/gvcode/textstyle/syntax"
)

// syntaxTokensFor dispatches by file extension. Go keeps the precise
// go/scanner lexer; the other formats use small line-oriented tokenizers so
// the status bar's language label matches what the editor actually highlights.
func syntaxTokensFor(path, src string) []syntax.Token {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return goSyntaxTokens(src)
	case ".json", ".jsonc":
		return jsonSyntaxTokens(src)
	case ".yaml", ".yml":
		return yamlSyntaxTokens(src)
	case ".toml":
		return tomlSyntaxTokens(src)
	case ".md", ".markdown":
		return markdownSyntaxTokens(src)
	}
	return nil
}

type tokenSpan struct {
	start, end int // byte offsets
	scope      string
}

func spansToTokens(src string, spans []tokenSpan) []syntax.Token {
	if len(spans) == 0 {
		return nil
	}
	out := make([]syntax.Token, 0, len(spans))
	if isASCII(src) {
		// Byte offsets equal rune offsets: skip the byte→rune index table.
		for _, s := range spans {
			if s.start < 0 || s.end > len(src) || s.start >= s.end {
				continue
			}
			out = append(out, syntax.Token{
				Start: s.start, End: s.end, Scope: syntax.StyleScope(s.scope),
			})
		}
		return out
	}
	table := runeIndexTable(src)
	for _, s := range spans {
		if s.start < 0 || s.end > len(src) || s.start >= s.end {
			continue
		}
		out = append(out, syntax.Token{
			Start: table[s.start], End: table[s.end], Scope: syntax.StyleScope(s.scope),
		})
	}
	return out
}

func isDigitByte(b byte) bool { return b >= '0' && b <= '9' }
func isWordByte(b byte) bool {
	return b == '_' || b == '-' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || isDigitByte(b)
}

// scanQuoted returns the byte offset just past a quoted string starting at i.
func scanQuoted(src string, i int) int {
	quote := src[i]
	i++
	for i < len(src) {
		if src[i] == '\\' && quote == '"' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

func jsonSyntaxTokens(src string) []syntax.Token {
	var spans []tokenSpan
	for i := 0; i < len(src); {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src)
			} else {
				end += i
			}
			spans = append(spans, tokenSpan{i, end, "comment"})
			i = end
		case strings.HasPrefix(src[i:], "/*"):
			end := len(src)
			if idx := strings.Index(src[i+2:], "*/"); idx >= 0 {
				end = i + 2 + idx + 2
			}
			spans = append(spans, tokenSpan{i, end, "comment"})
			i = end
		case src[i] == '"':
			end := scanQuoted(src, i)
			scope := "string"
			j := end
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
				j++
			}
			if j < len(src) && src[j] == ':' {
				scope = "key"
			}
			spans = append(spans, tokenSpan{i, end, scope})
			i = end
		case isDigitByte(src[i]) || src[i] == '-':
			end := i + 1
			for end < len(src) && (isDigitByte(src[end]) || strings.ContainsRune(".eE+-", rune(src[end]))) {
				end++
			}
			spans = append(spans, tokenSpan{i, end, "number"})
			i = end
		case isWordByte(src[i]):
			end := i + 1
			for end < len(src) && isWordByte(src[end]) {
				end++
			}
			word := src[i:end]
			scope := ""
			switch word {
			case "true", "false", "null":
				scope = "constant"
			}
			if scope != "" {
				spans = append(spans, tokenSpan{i, end, scope})
			}
			i = end
		default:
			if strings.ContainsRune("{}[]:,", rune(src[i])) {
				spans = append(spans, tokenSpan{i, i + 1, "punctuation"})
			}
			i++
		}
	}
	return spansToTokens(src, spans)
}

func yamlSyntaxTokens(src string) []syntax.Token {
	var spans []tokenSpan
	offset := 0
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		// A key is only a key at the start of the mapping entry: after the
		// indent and an optional "- " sequence marker. The old check coloured
		// any word followed by ':' as a key, so `url: http://example.com`
		// painted "http" as a key.
		keyPos := 0
		for keyPos < len(line) && (line[keyPos] == ' ' || line[keyPos] == '\t') {
			keyPos++
		}
		if keyPos < len(line) && line[keyPos] == '-' &&
			(keyPos+1 == len(line) || line[keyPos+1] == ' ' || line[keyPos+1] == '\t') {
			keyPos++
			for keyPos < len(line) && (line[keyPos] == ' ' || line[keyPos] == '\t') {
				keyPos++
			}
		}
		for i := 0; i < len(line); {
			c := line[i]
			if c == ' ' || c == '\t' {
				i++
				continue
			}
			start := offset + i
			rest := line[i:]
			switch {
			case c == '#':
				spans = append(spans, tokenSpan{start, offset + len(line), "comment"})
				i = len(line)
			case strings.HasPrefix(rest, "---") || strings.HasPrefix(rest, "..."):
				end := min(3, len(rest))
				spans = append(spans, tokenSpan{start, start + end, "keyword"})
				i += end
			case c == '-' || c == '?' || c == ':':
				spans = append(spans, tokenSpan{start, start + 1, "punctuation"})
				i++
			case c == '~':
				spans = append(spans, tokenSpan{start, start + 1, "constant"})
				i++
			case c == '"' || c == '\'':
				end := scanQuoted(line, i)
				scope := "string"
				j := end
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if i == keyPos && j < len(line) && line[j] == ':' {
					scope = "key"
				}
				spans = append(spans, tokenSpan{start, offset + end, scope})
				i = end
			case isWordByte(c) || c == '.' || c == '/':
				end := i + 1
				for end < len(line) && (isWordByte(line[end]) || strings.ContainsRune("./", rune(line[end]))) {
					end++
				}
				j := end
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				word := line[i:end]
				scope := ""
				switch {
				case i == keyPos && j < len(line) && line[j] == ':':
					scope = "key"
				case word == "true" || word == "false" || word == "null":
					scope = "constant"
				case isDigitByte(c):
					scope = "number"
				}
				if scope != "" {
					spans = append(spans, tokenSpan{start, offset + end, scope})
				}
				i = end
			default:
				i++
			}
		}
		offset += len(raw) + 1
	}
	return spansToTokens(src, spans)
}

func tomlSyntaxTokens(src string) []syntax.Token {
	var spans []tokenSpan
	offset := 0
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		// keyPos is the first real token: only there is a bare word a key and
		// only there does '[' open a table header (array values also use '[').
		keyPos := 0
		for keyPos < len(line) && (line[keyPos] == ' ' || line[keyPos] == '\t') {
			keyPos++
		}
		for i := 0; i < len(line); {
			c := line[i]
			if c == ' ' || c == '\t' {
				i++
				continue
			}
			start := offset + i
			switch {
			case c == '#':
				spans = append(spans, tokenSpan{start, offset + len(line), "comment"})
				i = len(line)
			case c == '[' && i == keyPos:
				end := strings.IndexByte(line[i:], ']')
				if end < 0 {
					spans = append(spans, tokenSpan{start, offset + len(line), "keyword"})
					i = len(line)
					continue
				}
				spans = append(spans, tokenSpan{start, offset + i + end + 1, "keyword"})
				i += end + 1
			case c == '"' || c == '\'':
				end := scanQuoted(line, i)
				spans = append(spans, tokenSpan{start, offset + end, "string"})
				i = end
			case c == '=':
				spans = append(spans, tokenSpan{start, start + 1, "operator"})
				i++
			case strings.ContainsRune("[]{},", rune(c)):
				spans = append(spans, tokenSpan{start, start + 1, "punctuation"})
				i++
			case isWordByte(c) || c == '.' || c == ':' || c == '+' || c == '-':
				end := i + 1
				for end < len(line) && isTomlValueByte(line[end]) {
					end++
				}
				word := line[i:end]
				j := end
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				scope := ""
				switch {
				case i == keyPos && j < len(line) && line[j] == '=':
					scope = "key"
				case word == "true" || word == "false":
					scope = "constant"
				case tomlNumberLike(word):
					scope = "number"
				}
				if scope != "" {
					spans = append(spans, tokenSpan{start, offset + end, scope})
				}
				i = end
			default:
				i++
			}
		}
		offset += len(raw) + 1
	}
	return spansToTokens(src, spans)
}

// isTomlValueByte covers bare TOML scalars (numbers, dates, times, inf/nan).
func isTomlValueByte(b byte) bool {
	return isWordByte(b) || b == '.' || b == ':' || b == '+' || b == '-'
}

// tomlNumberLike reports whether a bare scalar looks numeric (123, 1_000, 1.5,
// 2024-01-02, 12:30:00, 0xFF). Pure words such as `v2` are not numbers.
func tomlNumberLike(word string) bool {
	w := strings.ReplaceAll(word, "_", "")
	if w == "" {
		return false
	}
	if w[0] == '+' || w[0] == '-' {
		w = w[1:]
	}
	if w == "" {
		return false
	}
	if isDigitByte(w[0]) {
		return true
	}
	return w == "inf" || w == "nan"
}

func markdownSyntaxTokens(src string) []syntax.Token {
	var spans []tokenSpan
	offset := 0
	inFence := false
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			spans = append(spans, tokenSpan{offset, offset + len(line), "string"})
			inFence = !inFence
			offset += len(raw) + 1
			continue
		}
		if inFence {
			offset += len(raw) + 1
			continue
		}
		for i := 0; i < len(line); {
			start := offset + i
			switch {
			case line[i] == '#' && (i == 0 || line[i-1] == ' '):
				end := i + 1
				for end < len(line) && line[end] == '#' {
					end++
				}
				spans = append(spans, tokenSpan{start, offset + end, "keyword"})
				if end < len(line) && line[end] == ' ' {
					spans = append(spans, tokenSpan{offset + end + 1, offset + len(line), "key"})
				}
				i = len(line)
			case line[i] == '`':
				end := scanQuoted(line, i)
				spans = append(spans, tokenSpan{start, offset + end, "string"})
				i = end
			case line[i] == '[':
				end := strings.IndexByte(line[i:], ']')
				if end < 0 {
					i++
					continue
				}
				end += i + 1
				spans = append(spans, tokenSpan{start, offset + end, "link"})
				if end < len(line) && line[end] == '(' {
					close := strings.IndexByte(line[end:], ')')
					if close >= 0 {
						spans = append(spans, tokenSpan{offset + end, offset + end + close + 1, "link"})
						i = end + close + 1
						continue
					}
				}
				i = end
			case line[i] == '*' || line[i] == '_':
				end := i + 1
				for end < len(line) && line[end] == line[i] {
					end++
				}
				spans = append(spans, tokenSpan{start, offset + end, "property"})
				i = end
			default:
				i++
			}
		}
		offset += len(raw) + 1
	}
	return spansToTokens(src, spans)
}
