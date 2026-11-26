package lsp

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// PathToURI converts a filesystem path into a file URI.
//
// Relative paths are made absolute first. On Windows drive letters become
// file:///C:/... URIs, UNC paths become file://server/share URIs, and on other
// platforms an absolute path becomes a file:///... URI. Path segments are
// percent-encoded (spaces become %20, non-ASCII bytes are encoded as UTF-8,
// and so on) while "/", ":" and the RFC 3986 unreserved characters are kept.
//
// An empty path yields an empty string.
func PathToURI(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.ToSlash(path)

	var b strings.Builder
	if runtime.GOOS == "windows" && strings.HasPrefix(path, "//") {
		// UNC path: file://server/share/path.
		b.WriteString("file:")
	} else {
		b.WriteString("file://")
		if runtime.GOOS == "windows" && !strings.HasPrefix(path, "/") {
			b.WriteByte('/')
		}
	}
	b.WriteString(encodeURIPath(path))
	return b.String()
}

// URIToPath converts a file URI into a filesystem path.
//
// Percent-encoded bytes are decoded, so file:///C:/work%20dir/main.go becomes
// C:\work dir\main.go on Windows. On Windows the leading slash of the URI path
// is stripped before the drive letter, and file://server/share URIs become UNC
// paths. The empty string is returned for URIs that are not file URIs or that
// cannot be parsed.
func URIToPath(uri string) string {
	if uri == "" {
		return ""
	}
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return ""
	}
	path := u.Path
	if u.Opaque != "" {
		path = u.Opaque
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		path = "//" + u.Host + path
	}
	if runtime.GOOS == "windows" {
		path = stripWindowsDrivePrefix(path)
	}
	return filepath.FromSlash(path)
}

// encodeURIPath percent-encodes a slash-separated path for use in a file URI.
func encodeURIPath(path string) string {
	const upperHex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(path) + 8)
	for i := 0; i < len(path); i++ {
		c := path[i]
		if isURIUnreserved(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0f])
	}
	return b.String()
}

// isURIUnreserved reports whether c may appear literally in a file URI path.
func isURIUnreserved(c byte) bool {
	switch {
	case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9':
		return true
	}
	switch c {
	case '-', '.', '_', '~', '/', ':':
		return true
	}
	return false
}

// stripWindowsDrivePrefix removes the leading slash in front of a Windows drive
// letter and normalises the legacy "file:///C|/..." form to "C:/...".
func stripWindowsDrivePrefix(path string) string {
	if len(path) >= 3 && path[0] == '/' && isASCIILetter(path[1]) && (path[2] == ':' || path[2] == '|') {
		path = path[1:]
		if len(path) >= 2 && path[1] == '|' {
			path = path[:1] + ":" + path[2:]
		}
	}
	return path
}

func isASCIILetter(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}
