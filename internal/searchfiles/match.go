package searchfiles

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// matcher finds all occurrences of the query inside a single line.
type matcher struct {
	query    string
	literal  bool
	caseFold bool // true when matching is case-insensitive
	re       *regexp.Regexp
}

func newMatcher(query string, opts Options) (*matcher, error) {
	m := &matcher{
		query:    query,
		literal:  !opts.Regex,
		caseFold: !opts.CaseSensitive,
	}
	if opts.Regex {
		pattern := query
		if !opts.CaseSensitive {
			pattern = "(?i:" + query + ")"
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("searchfiles: invalid regular expression %q: %w", query, err)
		}
		m.re = re
	}
	return m, nil
}

// matches returns the byte ranges of all matches of the query in line.
func (m *matcher) matches(line string) [][2]int {
	if m.literal {
		if m.caseFold {
			return foldMatches(line, m.query)
		}
		return literalMatches(line, m.query)
	}
	indexes := m.re.FindAllStringIndex(line, -1)
	out := make([][2]int, 0, len(indexes))
	for _, idx := range indexes {
		if idx[0] == idx[1] {
			// Zero-width matches cannot be highlighted; ignore them.
			continue
		}
		out = append(out, [2]int{idx[0], idx[1]})
	}
	return out
}

// literalMatches returns all non-overlapping occurrences of sub in s.
func literalMatches(s, sub string) [][2]int {
	if sub == "" || len(sub) > len(s) {
		return nil
	}
	var out [][2]int
	for off := 0; off <= len(s)-len(sub); {
		i := strings.Index(s[off:], sub)
		if i < 0 {
			break
		}
		start := off + i
		out = append(out, [2]int{start, start + len(sub)})
		off = start + len(sub)
	}
	return out
}

// foldMatches returns all non-overlapping case-insensitive occurrences of sub
// in s. Byte offsets always index the original s.
func foldMatches(s, sub string) [][2]int {
	if sub == "" || len(sub) > len(s) {
		return nil
	}
	if isASCII(s) && isASCII(sub) {
		// Lower-casing ASCII preserves byte offsets, so the fast path is exact.
		return literalMatches(strings.ToLower(s), strings.ToLower(sub))
	}
	qr := []rune(sub)
	first := unicode.ToLower(qr[0])
	var out [][2]int
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.ToLower(r) == first {
			end, n := i, 0
			for n < len(qr) && end < len(s) {
				_, sz := utf8.DecodeRuneInString(s[end:])
				end += sz
				n++
			}
			if n == len(qr) && strings.EqualFold(s[i:end], sub) {
				out = append(out, [2]int{i, end})
				i = end
				continue
			}
		}
		i += size
	}
	return out
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// scanFile reads absPath and records its matches. relPath is the path reported
// in each Hit. It returns errStop once a limit has been reached.
func scanFile(c *collector, m *matcher, absPath, relPath string) error {
	fi, err := os.Lstat(absPath)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	if !c.nextFile() {
		return errStop
	}
	if fi.Size() > int64(maxFileBytes) || isBinaryName(relPath) {
		return nil
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	if isBinaryData(data) {
		return nil
	}
	full := true
	forEachLine(data, func(lineNo int, text string) bool {
		for _, mr := range m.matches(text) {
			if !c.add(relPath, lineNo, text, mr[0], mr[1]) {
				full = false
				return false
			}
		}
		return true
	})
	if !full || c.truncated {
		return errStop
	}
	return nil
}

// forEachLine calls fn for every line of data, passing a 1-based line number
// and the line with its terminator removed. Lines longer than maxLineBytes are
// skipped. Iteration stops when fn returns false.
func forEachLine(data []byte, fn func(lineNo int, text string) bool) {
	lineNo := 0
	for len(data) > 0 {
		lineNo++
		var raw []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			raw = data[:i]
			data = data[i+1:]
		} else {
			raw = data
			data = nil
		}
		if len(raw) > maxLineBytes {
			continue
		}
		if !fn(lineNo, trimEOL(string(raw))) {
			return
		}
	}
}

// trimEOL removes a trailing "\n" and/or "\r" from s.
func trimEOL(s string) string {
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s
}

// runeCol converts a byte offset inside line into a 1-based rune column.
func runeCol(line string, byteOff int) int {
	if byteOff <= 0 {
		return 1
	}
	if byteOff > len(line) {
		byteOff = len(line)
	}
	return utf8.RuneCountInString(line[:byteOff]) + 1
}

// isBinaryData reports whether data looks binary, i.e. contains a NUL byte in
// its head.
func isBinaryData(data []byte) bool {
	n := len(data)
	if n > sniffBytes {
		n = sniffBytes
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

// binaryExtensions lists common binary file types that are skipped even when
// they happen to contain no NUL bytes (e.g. tiny placeholder images).
var binaryExtensions = map[string]struct{}{
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".bmp": {}, ".ico": {},
	".webp": {}, ".tif": {}, ".tiff": {}, ".psd": {}, ".avif": {},
	".exe": {}, ".dll": {}, ".so": {}, ".dylib": {}, ".a": {}, ".lib": {},
	".o": {}, ".obj": {}, ".class": {}, ".jar": {}, ".war": {}, ".pyc": {},
	".pyo": {}, ".wasm": {}, ".bin": {}, ".dat": {}, ".db": {}, ".sqlite": {},
	".sqlite3": {}, ".mdb": {},
	".zip": {}, ".gz": {}, ".tgz": {}, ".bz2": {}, ".xz": {}, ".7z": {},
	".rar": {}, ".tar": {}, ".zst": {}, ".lz4": {},
	".pdf": {}, ".doc": {}, ".docx": {}, ".xls": {}, ".xlsx": {}, ".ppt": {},
	".pptx": {}, ".odt": {}, ".ods": {}, ".odp": {},
	".woff": {}, ".woff2": {}, ".ttf": {}, ".otf": {}, ".eot": {},
	".mp3": {}, ".mp4": {}, ".wav": {}, ".ogg": {}, ".flac": {}, ".avi": {},
	".mov": {}, ".mkv": {}, ".webm": {}, ".m4a": {}, ".m4v": {},
	".iso": {}, ".img": {}, ".dmg": {}, ".icns": {},
}

// isBinaryName reports whether name has a well-known binary extension.
func isBinaryName(name string) bool {
	_, ok := binaryExtensions[strings.ToLower(filepath.Ext(name))]
	return ok
}
