package lsp

import (
	"strings"
	"unicode/utf8"
)

// UTF16ColumnToRune converts a zero-based column measured in UTF-16 code units
// into a zero-based rune (code point) index within line.
//
// Columns past the end of line are clamped to the number of runes in line. A
// column that falls between the two code units of a surrogate pair is rounded
// down to the rune that contains it, so the result always addresses a rune
// boundary.
func UTF16ColumnToRune(line string, utf16Col int) int {
	if utf16Col <= 0 {
		return 0
	}
	units, runeIdx := 0, 0
	for _, r := range line {
		width := 1
		if r > 0xFFFF {
			width = 2
		}
		if units+width > utf16Col {
			return runeIdx
		}
		units += width
		runeIdx++
	}
	return runeIdx
}

// RuneToUTF16 converts a zero-based rune (code point) index within line into a
// zero-based column measured in UTF-16 code units.
//
// Rune indexes past the end of line are clamped to the number of code units in
// line.
func RuneToUTF16(line string, runeCol int) int {
	if runeCol <= 0 {
		return 0
	}
	units, runeIdx := 0, 0
	for _, r := range line {
		if runeIdx >= runeCol {
			return units
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		runeIdx++
	}
	return units
}

// utf16Len returns the number of UTF-16 code units in s.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// OffsetToPosition converts a byte offset in text into an LSP Position.
//
// Offsets are clamped to [0, len(text)]. If offset falls inside a multi-byte
// UTF-8 sequence it is moved back to the start of that rune, so the resulting
// Character always addresses a valid position. Character is the number of
// UTF-16 code units from the beginning of the line, as required by LSP.
func OffsetToPosition(text string, offset int) Position {
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}
	for offset > 0 && offset < len(text) && !utf8.RuneStart(text[offset]) {
		offset--
	}
	line := strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	return Position{Line: line, Character: utf16Len(text[lineStart:offset])}
}

// PositionToOffset converts an LSP Position into a byte offset in text.
//
// Lines past the end of text map to len(text) and columns past the end of their
// line map to the start of the following line (or len(text) for the last one).
// The result is always a valid UTF-8 boundary.
func PositionToOffset(text string, pos Position) int {
	line := pos.Line
	if line < 0 {
		line = 0
	}
	character := pos.Character
	if character < 0 {
		character = 0
	}

	lineStart := 0
	for i := 0; i < line; i++ {
		idx := strings.IndexByte(text[lineStart:], '\n')
		if idx < 0 {
			return len(text)
		}
		lineStart += idx + 1
	}

	lineText := text[lineStart:]
	if idx := strings.IndexByte(lineText, '\n'); idx >= 0 {
		lineText = lineText[:idx]
	}

	runeCol := UTF16ColumnToRune(lineText, character)
	offset := 0
	for advanced := 0; advanced < runeCol; advanced++ {
		_, size := utf8.DecodeRuneInString(lineText[offset:])
		offset += size
	}
	return lineStart + offset
}
