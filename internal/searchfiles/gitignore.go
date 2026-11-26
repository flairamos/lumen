package searchfiles

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// ignoreRule is one compiled line from a .gitignore file.
type ignoreRule struct {
	re       *regexp.Regexp
	base     string // directory containing the .gitignore, slash-separated, "" for root
	negate   bool   // pattern started with '!'
	dirOnly  bool   // pattern ended with '/'
	anchored bool   // pattern is relative to base instead of matching basenames
}

// parseIgnoreRule parses one line of a .gitignore file located in base.
// It follows git's rules closely enough for editor search: comments, blank
// lines, negation, trailing-space trimming, escaped metacharacters, the '/'
// anchor and the dir-only suffix.
func parseIgnoreRule(line, base string) (ignoreRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	line = trimTrailingSpaces(line)
	if line == "" || line[0] == '#' {
		return ignoreRule{}, false
	}
	rule := ignoreRule{base: base}
	if line[0] == '!' {
		rule.negate = true
		line = line[1:]
	}
	if line == "" {
		return ignoreRule{}, false
	}
	if strings.HasSuffix(line, "/") && !escapedAt(line, len(line)-1) {
		rule.dirOnly = true
		line = line[:len(line)-1]
	}
	if line == "" {
		return ignoreRule{}, false
	}
	if line[0] == '/' && !escapedAt(line, 0) {
		rule.anchored = true
		line = line[1:]
	} else if containsUnescapedSlash(line) {
		// A slash anywhere but the end anchors the pattern to base.
		rule.anchored = true
	}
	if line == "" {
		return ignoreRule{}, false
	}
	expr := "^" + globToRegexp(line) + "$"
	if caseInsensitiveFS {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return ignoreRule{}, false
	}
	rule.re = re
	return rule, true
}

// isIgnored reports whether relPath (slash-separated, relative to the walk
// root) is ignored according to rules. Later rules override earlier ones, and
// rules from deeper .gitignore files are appended after shallower ones.
func isIgnored(rules []ignoreRule, relPath, name string, isDir bool) bool {
	ignored := false
	for _, rule := range rules {
		if rule.dirOnly && !isDir {
			continue
		}
		target := name
		if rule.anchored {
			rel, ok := relativeUnderBase(relPath, rule.base)
			if !ok {
				continue
			}
			target = rel
		}
		if rule.re.MatchString(target) {
			ignored = !rule.negate
		}
	}
	return ignored
}

// relativeUnderBase returns path relative to base (both slash-separated).
func relativeUnderBase(path, base string) (string, bool) {
	if base == "" {
		return path, true
	}
	prefix := base + "/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	return path[len(prefix):], true
}

// trimTrailingSpaces removes trailing spaces that are not escaped with a
// backslash, mirroring git's .gitignore parsing.
func trimTrailingSpaces(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		backslashes := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// escapedAt reports whether the byte at index i is escaped by a backslash.
func escapedAt(s string, i int) bool {
	backslashes := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		backslashes++
	}
	return backslashes%2 == 1
}

// containsUnescapedSlash reports whether s contains a slash that is not
// escaped with a backslash.
func containsUnescapedSlash(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '/' {
			return true
		}
	}
	return false
}

// globToRegexp translates a gitignore glob pattern into a Go regular
// expression fragment (no anchors). `*` and `?` never cross '/', `**` is
// handled in its leading, trailing and inner positions, and character classes
// are supported.
func globToRegexp(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern) + 8)
	for i := 0; i < len(pattern); {
		switch c := pattern[i]; c {
		case '\\':
			if i+1 < len(pattern) {
				r, size := utf8.DecodeRuneInString(pattern[i+1:])
				b.WriteString(regexp.QuoteMeta(string(r)))
				i += 1 + size
			} else {
				b.WriteString(`\\`)
				i++
			}
		case '*':
			j := i
			for j < len(pattern) && pattern[j] == '*' {
				j++
			}
			if j-i < 2 {
				b.WriteString(`[^/]*`)
				i = j
				continue
			}
			atStart := i == 0
			afterSlash := i > 0 && pattern[i-1] == '/'
			nextSlash := j < len(pattern) && pattern[j] == '/'
			atEnd := j == len(pattern)
			switch {
			case atStart && atEnd:
				b.WriteString(`.*`)
			case atStart && nextSlash:
				b.WriteString(`(?:.*/)?`)
				j++ // the slash after "**/" is part of the wildcard
			case afterSlash && atEnd:
				b.WriteString(`.*`)
			case afterSlash && nextSlash:
				b.WriteString(`(?:.*/)?`)
				j++
			default:
				// Consecutive asterisks elsewhere behave like a single '*'.
				b.WriteString(`[^/]*`)
			}
			i = j
		case '?':
			b.WriteString(`[^/]`)
			i++
		case '[':
			next, ok := translateClass(pattern, i, &b)
			if !ok {
				b.WriteString(`\[`)
				i++
				continue
			}
			i = next
		default:
			r, size := utf8.DecodeRuneInString(pattern[i:])
			b.WriteString(regexp.QuoteMeta(string(r)))
			i += size
		}
	}
	return b.String()
}

// translateClass translates the bracket expression starting at start into a
// regular expression character class written to b and returns the index just
// past the closing bracket. ok is false when the bracket has no closing ']';
// the caller then treats '[' literally.
func translateClass(pattern string, start int, b *strings.Builder) (next int, ok bool) {
	j := start + 1
	if j < len(pattern) && (pattern[j] == '!' || pattern[j] == '^') {
		j++
	}
	if j < len(pattern) && pattern[j] == ']' {
		// A ']' immediately after '[' (or after the negation marker) is literal.
		j++
	}
	for j < len(pattern) && pattern[j] != ']' {
		if pattern[j] == '\\' && j+1 < len(pattern) {
			j++
		}
		j++
	}
	if j >= len(pattern) {
		return 0, false
	}
	content := pattern[start+1 : j]
	b.WriteByte('[')
	k := 0
	if content != "" {
		switch content[0] {
		case '!':
			b.WriteByte('^')
			k = 1
		case '^':
			b.WriteString(`\^`)
			k = 1
		}
	}
	for k < len(content) {
		if content[k] == '\\' && k+1 < len(content) {
			r, size := utf8.DecodeRuneInString(content[k+1:])
			b.WriteString(regexp.QuoteMeta(string(r)))
			k += 1 + size
			continue
		}
		r, size := utf8.DecodeRuneInString(content[k:])
		b.WriteString(regexp.QuoteMeta(string(r)))
		k += size
	}
	b.WriteByte(']')
	return j + 1, true
}
