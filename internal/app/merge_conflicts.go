package app

import (
	"fmt"
	"strings"
)

// resolveConflictText produces a conflict-free document by choosing one side
// (or both) for every hunk. Text outside conflict markers is copied verbatim.
func resolveConflictText(text, mode string) (string, error) {
	if mode != "ours" && mode != "theirs" && mode != "both" {
		return "", fmt.Errorf("未知的冲突解决方式: %s", mode)
	}
	lines := splitLinesKeepEOL(text)
	var out strings.Builder
	var ours, base, theirs strings.Builder
	state := "normal"
	hunks := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch state {
		case "normal":
			if strings.HasPrefix(trimmed, "<<<<<<<") {
				state = "ours"
				ours.Reset()
				base.Reset()
				theirs.Reset()
				hunks++
				continue
			}
			out.WriteString(line)
		case "ours":
			switch {
			case strings.HasPrefix(trimmed, "|||||||"):
				state = "base"
			case strings.HasPrefix(trimmed, "======="):
				state = "theirs"
			case strings.HasPrefix(trimmed, ">>>>>>>"):
				return "", fmt.Errorf("冲突块缺少 =======")
			default:
				ours.WriteString(line)
			}
		case "base":
			if strings.HasPrefix(trimmed, "=======") {
				state = "theirs"
			} else {
				base.WriteString(line)
			}
		case "theirs":
			if strings.HasPrefix(trimmed, ">>>>>>>") {
				switch mode {
				case "ours":
					out.WriteString(ours.String())
				case "theirs":
					out.WriteString(theirs.String())
				case "both":
					out.WriteString(ours.String())
					out.WriteString(theirs.String())
				}
				state = "normal"
				continue
			}
			theirs.WriteString(line)
		}
	}
	if state != "normal" {
		return "", fmt.Errorf("存在未闭合的冲突块")
	}
	if hunks == 0 {
		return "", fmt.Errorf("没有找到冲突标记")
	}
	return out.String(), nil
}

// countConflictHunks returns the number of <<<<<<< markers. It is used by the
// merge editor header and by save validation.
func countConflictHunks(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "<<<<<<<") {
			n++
		}
	}
	return n
}

// splitLinesKeepEOL splits after each newline, preserving the line endings of
// CRLF files.
func splitLinesKeepEOL(text string) []string {
	if text == "" {
		return nil
	}
	var out []string
	start := 0
	for i, r := range text {
		if r == '\n' {
			out = append(out, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}
