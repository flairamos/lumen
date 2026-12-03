package app

import (
	"testing"
	"unicode/utf8"

	"lumen/internal/lsp"
)

func TestTextWithLineEnding(t *testing.T) {
	cases := []struct {
		text string
		crlf bool
		want string
	}{
		{"a\nb\n", true, "a\r\nb\r\n"},
		{"a\r\nb\r\n", true, "a\r\nb\r\n"},
		{"a\r\nb\n", false, "a\nb\n"},
		{"a\rb", false, "a\nb"},
	}
	for _, tc := range cases {
		if got := string(textWithLineEnding(tc.text, tc.crlf)); got != tc.want {
			t.Errorf("textWithLineEnding(%q,%v) = %q, want %q", tc.text, tc.crlf, got, tc.want)
		}
	}
}

func TestLSPLineIndex(t *testing.T) {
	idx := newLSPLineIndex("one\r\ntwo\n三\n")
	if off, text := idx.position(lsp.Position{Line: 1, Character: 0}); off != 5 || text != "two" {
		t.Fatalf("line 1 = (%d,%q), want (5,two)", off, text)
	}
	if off, text := idx.position(lsp.Position{Line: 2, Character: 0}); off != 9 || text != "三" {
		t.Fatalf("line 2 = (%d,%q), want (9,三)", off, text)
	}
	if off, _ := idx.position(lsp.Position{Line: 99, Character: 0}); off != -1 {
		t.Fatalf("out-of-range line = %d, want -1", off)
	}
}

func TestByteOffsetForRune(t *testing.T) {
	text := "中a🙂b"
	cases := map[int]int{0: 0, 1: 3, 2: 4, 3: 8, 4: 9, 99: 9}
	for runes, want := range cases {
		if got := byteOffsetForRune(text, runes); got != want {
			t.Errorf("byteOffsetForRune(%d) = %d, want %d", runes, got, want)
		}
	}
}

func TestTailUTF8(t *testing.T) {
	text := "中文🙂abc"
	if got := tailUTF8(text, 5); !utf8.ValidString(got) || got != "abc" {
		t.Fatalf("tailUTF8 = %q", got)
	}
	if got := tailUTF8(text, 99); got != text {
		t.Fatalf("short string changed: %q", got)
	}
}
