package main

import (
	"strings"
	"testing"
)

// feedScreen returns a screen with the given chunks fed in order, mimicking
// arbitrary PTY read boundaries.
func feedScreen(chunks ...string) *termScreen {
	s := newTermScreen(maxTermLines)
	for _, c := range chunks {
		s.Feed([]byte(c))
	}
	return s
}

func wantText(t *testing.T, s *termScreen, want string) {
	t.Helper()
	if got := s.Text(); got != want {
		t.Fatalf("screen text = %q, want %q", got, want)
	}
}

func TestANSIPlainTextAndNewlines(t *testing.T) {
	s := feedScreen("hello\r\nworld")
	wantText(t, s, "hello\nworld")
	if s.Len() != 2 {
		t.Fatalf("Len = %d, want 2", s.Len())
	}
	if s.cursor != 5 {
		t.Fatalf("cursor = %d, want 5", s.cursor)
	}
	// Plain text must keep the default foreground: a zero cell colour means
	// "use the UI's text colour".
	if c := s.lines[0][0]; c.ch != 'h' || c.fg.A != 0 || c.bold {
		t.Fatalf("default cell = %+v, want 'h' with zero colour and no bold", c)
	}
}

func TestANSISGRColors(t *testing.T) {
	s := feedScreen("a\x1b[31mred\x1b[0mz")
	wantText(t, s, "aredz")
	line := s.lines[0]
	if len(line) != 5 {
		t.Fatalf("len(line) = %d, want 5", len(line))
	}
	if line[0].fg.A != 0 {
		t.Fatalf("cell 0 fg = %v, want default (zero)", line[0].fg)
	}
	for i := 1; i <= 3; i++ {
		if line[i].fg != ansiColors[1] {
			t.Fatalf("cell %d fg = %v, want ANSI red %v", i, line[i].fg, ansiColors[1])
		}
	}
	if line[4].fg.A != 0 {
		t.Fatalf("cell 4 fg = %v, want reset default", line[4].fg)
	}
}

func TestANSISGRBrightAndBold(t *testing.T) {
	s := feedScreen("\x1b[1;91mX\x1b[22;39mY")
	wantText(t, s, "XY")
	line := s.lines[0]
	if line[0].fg != ansiBrightColors[1] {
		t.Fatalf("bold bright-red fg = %v, want %v", line[0].fg, ansiBrightColors[1])
	}
	if !line[0].bold {
		t.Fatal("cell X should be bold")
	}
	if line[1].bold || line[1].fg.A != 0 {
		t.Fatalf("cell Y = %+v, want normal weight and default colour", line[1])
	}
}

func TestANSISGRStyleSpansLines(t *testing.T) {
	s := feedScreen("\x1b[32ma\nb\x1b[0mc")
	wantText(t, s, "a\nbc")
	if got := s.lines[0][0].fg; got != ansiColors[2] {
		t.Fatalf("line 0 fg = %v, want green", got)
	}
	if got := s.lines[1][0].fg; got != ansiColors[2] {
		t.Fatalf("line 1 first cell fg = %v, want style carried over to the new line", got)
	}
	if got := s.lines[1][1].fg; got.A != 0 {
		t.Fatalf("cell after reset fg = %v, want default", got)
	}
}

func TestANSIExtendedColorArgsIgnored(t *testing.T) {
	// 38;5;196 selects an xterm-256 colour; we do not paint it, but its
	// arguments must not leak into the run (e.g. as bold or a normal colour).
	s := feedScreen("\x1b[38;5;196;1mX\x1b[0mY")
	wantText(t, s, "XY")
	line := s.lines[0]
	if !line[0].bold {
		t.Fatal("explicit bold after extended colour should still apply")
	}
	if line[0].fg.A != 0 {
		t.Fatalf("extended colour fg = %v, want default", line[0].fg)
	}
}

func TestANSICarriageReturnOverwrite(t *testing.T) {
	s := feedScreen("abcdef\rXY")
	wantText(t, s, "XYcdef")
	if s.cursor != 2 {
		t.Fatalf("cursor = %d, want 2", s.cursor)
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1 (CR must not start a line)", s.Len())
	}

	// CR at the end of the line moves to the column 0 but does not erase.
	s = feedScreen("abc\r")
	wantText(t, s, "abc")
	if s.cursor != 0 {
		t.Fatalf("cursor after CR = %d, want 0", s.cursor)
	}
}

func TestANSIEraseLine(t *testing.T) {
	// CSI K with the cursor at column 0 clears the whole line.
	wantText(t, feedScreen("abcdef\r\x1b[K"), "")
	// CSI 2K clears the line regardless of the cursor.
	wantText(t, feedScreen("abcdef\x1b[2K"), "")
	// CSI K with the cursor in the middle keeps the prefix.
	wantText(t, feedScreen("abcdef\x1b[3D\x1b[K"), "abc")
	// CSI 1K clears from the start through the cursor.
	wantText(t, feedScreen("abcdef\x1b[3D\x1b[1K"), "    ef")
}

func TestANSIEraseDisplay(t *testing.T) {
	// CSI 2J resets the scrollback to a single empty line.
	s := feedScreen("one\ntwo\x1b[2J")
	wantText(t, s, "")
	if s.Len() != 1 || s.cursor != 0 {
		t.Fatalf("after 2J: Len = %d cursor = %d, want 1/0", s.Len(), s.cursor)
	}
	// CSI J with the cursor mid-line only trims the tail (the pane appends
	// lines, so there is never anything below the cursor line).
	wantText(t, feedScreen("hello\x1b[3D\x1b[J"), "he")
}

func TestANSIHorizontalCursorMoves(t *testing.T) {
	// CSI C pads with spaces when moving past the end of the line.
	wantText(t, feedScreen("ab\x1b[3Ccd"), "ab   cd")
	// CSI D moves left; later output overwrites the old cells.
	wantText(t, feedScreen("abcd\x1b[2Dxy"), "abxy")
	// CSI D clamps at column 0.
	wantText(t, feedScreen("ab\x1b[5Dz"), "zb")
	// CSI G is absolute column addressing.
	wantText(t, feedScreen("abcd\x1b[2Gx"), "axcd")
	// CSI X blanks cells without moving the cursor.
	wantText(t, feedScreen("abcdef\x1b[3D\x1b[2X"), "abc  f")
}

func TestANSITabsAndBackspace(t *testing.T) {
	wantText(t, feedScreen("a\tb"), "a       b")
	wantText(t, feedScreen("\tb"), "        b")
	wantText(t, feedScreen("abc\bX"), "abX")
	// Backspace never moves before column 0.
	wantText(t, feedScreen("a\b\b\bX"), "X")
}

func TestANSICursorAddressingStartsNewLine(t *testing.T) {
	s := feedScreen("a\x1b[2;5Hx")
	wantText(t, s, "a\n    x")
	if s.Len() != 2 {
		t.Fatalf("Len = %d, want 2", s.Len())
	}
}

func TestANSIOSCAndUnknownEscapesIgnored(t *testing.T) {
	// OSC terminated by BEL.
	wantText(t, feedScreen("a\x1b]0;window title\x07b"), "ab")
	// OSC terminated by ST (ESC \).
	wantText(t, feedScreen("a\x1b]8;;https://example.com\x1b\\b"), "ab")
	// Character set designation: ESC ( B.
	wantText(t, feedScreen("a\x1b(Bb"), "ab")
	// Private-mode sequences (cursor visibility etc.) are skipped entirely.
	wantText(t, feedScreen("a\x1b[?25hb"), "ab")
}

func TestANSIUTF8SplitAcrossFeeds(t *testing.T) {
	text := "h\xc3\xa9llo \xe4\xb8\xad\xe6\x96\x87"
	s := newTermScreen(maxTermLines)
	for i := 0; i < len(text); i++ {
		s.Feed([]byte{text[i]})
	}
	if got := s.Text(); got != "héllo 中文" {
		t.Fatalf("split UTF-8 text = %q, want %q", got, "héllo 中文")
	}
	// An incomplete trailing sequence must not be lost.
	s = newTermScreen(maxTermLines)
	s.Feed([]byte("a\xe4"))
	s.Feed([]byte("\xb8\xad"))
	if got := s.Text(); got != "a中" {
		t.Fatalf("incomplete UTF-8 = %q, want %q", got, "a中")
	}
}

func TestANSIScrollbackCap(t *testing.T) {
	s := newTermScreen(4)
	s.Feed([]byte("1\n2\n3\n4\n5\n"))
	wantText(t, s, "3\n4\n5\n")
	if s.Len() != 4 {
		t.Fatalf("Len = %d, want the scrollback cap 4", s.Len())
	}
}

func TestANSILongLineCap(t *testing.T) {
	s := newTermScreen(maxTermLines)
	s.Feed([]byte(strings.Repeat("x", maxTermCols+50)))
	if got := len(s.lines[0]); got != maxTermCols {
		t.Fatalf("line length = %d, want cap %d", got, maxTermCols)
	}
	if s.cursor != maxTermCols {
		t.Fatalf("cursor = %d, want cap %d", s.cursor, maxTermCols)
	}
	if got := len(s.Text()); got != maxTermCols {
		t.Fatalf("text length = %d, want %d", got, maxTermCols)
	}
}

func TestTermScreenAddSpans(t *testing.T) {
	s := newTermScreen(maxTermLines)
	s.Feed([]byte("prompt>"))
	s.AddSpans(termSpan{text: "exit 0", fg: ansiColors[1], bold: true})
	wantText(t, s, "prompt>\nexit 0")
	line := s.lines[1]
	if len(line) != 6 {
		t.Fatalf("appended line length = %d, want 6", len(line))
	}
	if line[0].fg != ansiColors[1] || !line[0].bold {
		t.Fatalf("appended cell = %+v, want red bold", line[0])
	}

	// AddSpans reuses an empty current line instead of leaving a blank above.
	s = newTermScreen(maxTermLines)
	s.Feed([]byte("a\n"))
	s.AddLine("b")
	wantText(t, s, "a\nb")

	// Clear resets the scrollback.
	s.Clear()
	wantText(t, s, "")
	if s.Len() != 1 {
		t.Fatalf("Len after Clear = %d, want 1", s.Len())
	}
}

func TestTermLineRuns(t *testing.T) {
	s := feedScreen("\x1b[31mred\x1b[0m plain \x1b[1;32mbold\x1b[0m")
	line := s.lines[0]
	runs := line.runs()
	if len(runs) != 3 {
		t.Fatalf("runs = %d (%v), want 3", len(runs), runs)
	}
	if runs[0].text != "red" || runs[0].fg != ansiColors[1] || runs[0].bold {
		t.Fatalf("run 0 = %+v", runs[0])
	}
	if runs[1].text != " plain " || runs[1].fg.A != 0 {
		t.Fatalf("run 1 = %+v", runs[1])
	}
	if runs[2].text != "bold" || runs[2].fg != ansiColors[2] || !runs[2].bold {
		t.Fatalf("run 2 = %+v", runs[2])
	}
}
