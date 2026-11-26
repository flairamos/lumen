package lsp

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUTF16ColumnToRune(t *testing.T) {
	tests := []struct {
		line string
		col  int
		want int
	}{
		{"", 0, 0},
		{"", 7, 0},
		{"package main", 0, 0},
		{"package main", 7, 7},
		{"package main", 12, 12},
		{"package main", 99, 12},
		{"héllo", 1, 1},
		{"héllo", 2, 2},
		{"日本語", 1, 1},
		{"日本語", 3, 3},
		{"日本語", 4, 3},
		{"a😀b", 0, 0},
		{"a😀b", 1, 1},
		{"a😀b", 2, 1}, // in the middle of the surrogate pair: round down
		{"a😀b", 3, 2},
		{"a😀b", 4, 3},
		{"a😀b", 99, 3},
	}
	for _, test := range tests {
		if got := UTF16ColumnToRune(test.line, test.col); got != test.want {
			t.Errorf("UTF16ColumnToRune(%q, %d) = %d, want %d", test.line, test.col, got, test.want)
		}
	}
}

func TestRuneToUTF16(t *testing.T) {
	tests := []struct {
		line    string
		runeCol int
		want    int
	}{
		{"", 0, 0},
		{"", 5, 0},
		{"package main", 0, 0},
		{"package main", 12, 12},
		{"package main", 99, 12},
		{"héllo", 1, 1},
		{"héllo", 2, 2},
		{"héllo", 99, 5},
		{"日本語", 2, 2},
		{"日本語", 3, 3},
		{"日本語", 9, 3},
		{"a😀b", 0, 0},
		{"a😀b", 1, 1},
		{"a😀b", 2, 3},
		{"a😀b", 3, 4},
		{"a😀b", 4, 4},
		{"a😀b", 99, 4},
	}
	for _, test := range tests {
		if got := RuneToUTF16(test.line, test.runeCol); got != test.want {
			t.Errorf("RuneToUTF16(%q, %d) = %d, want %d", test.line, test.runeCol, got, test.want)
		}
	}
}

func TestUTF16RoundTrip(t *testing.T) {
	lines := []string{"", "package main", "héllo wörld", "日本語のテキスト", "a😀b🎉c"}
	for _, line := range lines {
		runes := []rune(line)
		for runeCol := 0; runeCol <= len(runes); runeCol++ {
			utf16Col := RuneToUTF16(line, runeCol)
			if got := UTF16ColumnToRune(line, utf16Col); got != runeCol {
				t.Fatalf("round trip through UTF-16 failed for %q rune %d: got rune %d (utf16 col %d)",
					line, runeCol, got, utf16Col)
			}
		}
	}
}

func TestOffsetToPosition(t *testing.T) {
	text := "ab\ncd\n"
	tests := []struct {
		offset int
		want   Position
	}{
		{0, Position{Line: 0, Character: 0}},
		{2, Position{Line: 0, Character: 2}},
		{3, Position{Line: 1, Character: 0}},
		{5, Position{Line: 1, Character: 2}},
		{6, Position{Line: 2, Character: 0}},
		{99, Position{Line: 2, Character: 0}},
		{-5, Position{Line: 0, Character: 0}},
	}
	for _, test := range tests {
		if got := OffsetToPosition(text, test.offset); got != test.want {
			t.Errorf("OffsetToPosition(%q, %d) = %+v, want %+v", text, test.offset, got, test.want)
		}
	}

	unicodeText := "héllo 😀\n世界"
	tests = []struct {
		offset int
		want   Position
	}{
		{0, Position{Line: 0, Character: 0}},
		{1, Position{Line: 0, Character: 1}},
		{2, Position{Line: 0, Character: 1}}, // inside the é: clamp to its start
		{11, Position{Line: 0, Character: 8}},
		{12, Position{Line: 1, Character: 0}},
		{15, Position{Line: 1, Character: 1}},
		{18, Position{Line: 1, Character: 2}},
	}
	for _, test := range tests {
		if got := OffsetToPosition(unicodeText, test.offset); got != test.want {
			t.Errorf("OffsetToPosition(%q, %d) = %+v, want %+v", unicodeText, test.offset, got, test.want)
		}
	}
}

func TestPositionToOffset(t *testing.T) {
	text := "ab\ncd"
	tests := []struct {
		pos  Position
		want int
	}{
		{Position{Line: 0, Character: 0}, 0},
		{Position{Line: 0, Character: 2}, 2},
		{Position{Line: 0, Character: 99}, 2},
		{Position{Line: 1, Character: 0}, 3},
		{Position{Line: 1, Character: 2}, 5},
		{Position{Line: 1, Character: 99}, 5},
		{Position{Line: 2, Character: 0}, 5},
		{Position{Line: -1, Character: -1}, 0},
	}
	for _, test := range tests {
		if got := PositionToOffset(text, test.pos); got != test.want {
			t.Errorf("PositionToOffset(%q, %+v) = %d, want %d", text, test.pos, got, test.want)
		}
	}

	unicodeText := "héllo 😀\n世界"
	tests = []struct {
		pos  Position
		want int
	}{
		{Position{Line: 0, Character: 0}, 0},
		{Position{Line: 0, Character: 1}, 1},
		{Position{Line: 0, Character: 8}, 11},
		{Position{Line: 0, Character: 99}, 11},
		{Position{Line: 1, Character: 0}, 12},
		{Position{Line: 1, Character: 1}, 15},
		{Position{Line: 1, Character: 2}, 18},
		{Position{Line: 1, Character: 99}, 18},
	}
	for _, test := range tests {
		if got := PositionToOffset(unicodeText, test.pos); got != test.want {
			t.Errorf("PositionToOffset(%q, %+v) = %d, want %d", unicodeText, test.pos, got, test.want)
		}
	}
}

func TestOffsetPositionRoundTrip(t *testing.T) {
	text := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"héllo 😀\")\n}\n"
	for offset := 0; ; {
		position := OffsetToPosition(text, offset)
		if got := PositionToOffset(text, position); got != offset {
			t.Fatalf("round trip failed at byte offset %d: %+v maps back to %d", offset, position, got)
		}
		if offset == len(text) {
			break
		}
		_, size := utf8.DecodeRuneInString(text[offset:])
		offset += size
	}

	emojiIndex := strings.Index(text, "😀")
	if emojiIndex < 0 {
		t.Fatal("test text does not contain the expected emoji")
	}
	// An offset in the middle of a multi-byte rune clamps to the rune start.
	mid := OffsetToPosition(text, emojiIndex+1)
	if got := PositionToOffset(text, mid); got != emojiIndex {
		t.Fatalf("mid-rune offset maps to %d, want %d", got, emojiIndex)
	}
}
