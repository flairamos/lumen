package app

import "unicode/utf8"

// sourceLineOf maps a 0-based display row of a (possibly folded) editor buffer
// to the 0-based source line exposed by LSP/Delve. All user-visible line
// numbers and all source-coordinate operations must go through this helper so
// folded documents cannot disagree between the gutter, status bar,
// diagnostics and debugger.
func sourceLineOf(tab *Tab, displayLine int) int {
	if tab == nil {
		return displayLine
	}
	return tab.displayOrigin(displayLine)
}

// displayLineOf is the inverse mapping: a 0-based source line becomes the
// visible display row where the gutter/caret should be placed.
func displayLineOf(tab *Tab, sourceLine int) int {
	if tab == nil {
		return sourceLine
	}
	return tab.debugDisplayLine(sourceLine)
}

// cursorSourcePos returns the caret in source coordinates. LSP/Delve/Git all
// speak source lines, while gvcode exposes display rows when a fold is active.
func cursorSourcePos(tab *Tab) (line, col int) {
	if tab == nil || tab.Editor == nil {
		return 0, 0
	}
	line, col = tab.Editor.CaretPos()
	return sourceLineOf(tab, line), col
}

// byteOffsetForRune converts a rune offset (the coordinate returned by gvcode)
// into a byte offset for string slicing. Slicing a UTF-8 string with a rune
// offset silently splits multibyte characters.
func byteOffsetForRune(text string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	off := 0
	for i := 0; i < runeOff && off < len(text); i++ {
		_, size := utf8.DecodeRuneInString(text[off:])
		if size <= 0 {
			break
		}
		off += size
	}
	return off
}
