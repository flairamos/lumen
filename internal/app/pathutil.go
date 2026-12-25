package app

import "strings"

// pathBase returns the final element of p, accepting both Windows and Unix
// separators. UI labels keep the short file/directory name even when a Windows
// path is rendered by the portable core on another platform.
func pathBase(p string) string {
	trimmed := strings.TrimRight(p, `/\`)
	if trimmed == "" {
		return p
	}
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		return trimmed[i+1:]
	}
	return trimmed
}
