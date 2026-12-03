package app

import "strings"

// conflictMarkerRange is one line occupied by a merge conflict marker. The
// offsets are rune indices into the whole document, matching the editor's
// decoration API.
type conflictMarkerRange struct {
	Start int
	End   int
}

// conflictMarkerPrefixes are the Git conflict markers we highlight. "|||||||"
// comes from diff3-style merges; "=======" appears in both styles.
var conflictMarkerPrefixes = []string{"<<<<<<<", "|||||||", "=======", ">>>>>>>"}

// hasConflictMarker reports whether text contains a merge conflict boundary.
func hasConflictMarker(text string) bool {
	return len(conflictMarkerRanges(text)) > 0
}

// conflictMarkerRanges finds conflict marker lines and their rune offsets. It
// is intentionally line-based and does not try to parse the conflict body:
// highlighting the boundary lines is enough to make an unresolved merge
// obvious without changing the text or syntax pass.
func conflictMarkerRanges(text string) []conflictMarkerRange {
	if !strings.Contains(text, "<<<<<<<") && !strings.Contains(text, ">>>>>>>") {
		return nil
	}
	var out []conflictMarkerRange
	offset := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		body := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		trimmed := strings.TrimSpace(body)
		marker := false
		for _, prefix := range conflictMarkerPrefixes {
			if strings.HasPrefix(trimmed, prefix) {
				marker = true
				break
			}
		}
		length := len([]rune(body))
		if marker && length > 0 {
			out = append(out, conflictMarkerRange{Start: offset, End: offset + length})
		}
		offset += len([]rune(line))
	}
	return out
}
