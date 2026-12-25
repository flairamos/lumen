package app

import (
	"image/color"
	"strings"
	"testing"
)

// testTermLine builds a termLine from a plain string, one cell per rune.
func testTermLine(s string) termLine {
	line := make(termLine, 0, len(s))
	for _, r := range s {
		line = append(line, termCell{ch: r})
	}
	return line
}

func TestTermLineTextTrimsTrailingBlanks(t *testing.T) {
	if got := testTermLine("hello   ").text(); got != "hello" {
		t.Fatalf("text = %q, want %q", got, "hello")
	}
	if got := testTermLine("").text(); got != "" {
		t.Fatalf("empty line text = %q", got)
	}
	line := termLine{{ch: 'a'}, {ch: '中'}, {ch: 0, cont: true}, {ch: 'b'}}
	if got := line.text(); got != "a中b" {
		t.Fatalf("wide text = %q, want %q", got, "a中b")
	}
}

func TestTermLineRunsGroupStyles(t *testing.T) {
	line := termLine{
		{ch: 'r', fg: ansiColors[1]},
		{ch: 'e', fg: ansiColors[1]},
		{ch: 'd', fg: ansiColors[1]},
		{ch: ' '},
		{ch: 'p'},
		{ch: 'l'},
		{ch: 'a'},
		{ch: 'i'},
		{ch: 'n'},
		{ch: ' '},
		{ch: 'B', fg: ansiColors[2], bold: true},
	}
	runs := line.runs()
	if len(runs) != 3 {
		t.Fatalf("runs = %d, want 3: %+v", len(runs), runs)
	}
	if runs[0].text != "red" || runs[0].fg != ansiColors[1] {
		t.Fatalf("run 0 = %+v", runs[0])
	}
	if runs[1].text != " plain " || runs[1].fg != (color.NRGBA{}) {
		t.Fatalf("run 1 = %+v", runs[1])
	}
	if runs[2].text != "B" || !runs[2].bold {
		t.Fatalf("run 2 = %+v", runs[2])
	}

	// A non-default background keeps otherwise blank trailing cells so the
	// coloured block is painted.
	bgLine := termLine{{ch: ' ', bg: ansiColors[4]}, {ch: ' ', bg: ansiColors[4]}}
	if runs := bgLine.runs(); len(runs) != 1 || runs[0].bg != ansiColors[4] {
		t.Fatalf("background run = %+v", runs)
	}

	// Underline participates in run grouping.
	under := termLine{{ch: 'a'}, {ch: 'b', under: true}}
	if runs := under.runs(); len(runs) != 2 || !runs[1].under {
		t.Fatalf("underline runs = %+v", runs)
	}
}

func TestRuneCellWidth(t *testing.T) {
	cases := []struct {
		r    rune
		want int
	}{
		{'a', 1},
		{'\t', 0},
		{'中', 2},
		{'ｗ', 2},      // fullwidth latin
		{'😀', 2},      // emoji
		{'\u0301', 0}, // combining acute
	}
	for _, tc := range cases {
		if got := runeCellWidth(tc.r); got != tc.want {
			t.Errorf("runeCellWidth(%q) = %d, want %d", tc.r, got, tc.want)
		}
	}
}

func TestTermLineRunsKeepsDone(t *testing.T) {
	// A trailing net of runs never reuses the buffer between lines.
	line := testTermLine(strings.Repeat("x", 8))
	runs := line.runs()
	if len(runs) != 1 || runs[0].text != strings.Repeat("x", 8) {
		t.Fatalf("runs = %+v", runs)
	}
}
