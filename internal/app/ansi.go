package app

import (
	"image/color"
	"strings"
	"unicode"
)

// Xterm's standard 16 colours, used for SGR 30-37 (normal) and 90-97 (bright).
// Cells with a zero colour.NRGBA use the UI's default foreground/background.
var (
	ansiColors = [8]color.NRGBA{
		{R: 0x1e, G: 0x1e, B: 0x1e, A: 0xff}, // black
		{R: 0xcd, G: 0x31, B: 0x31, A: 0xff}, // red
		{R: 0x0d, G: 0xbc, B: 0x79, A: 0xff}, // green
		{R: 0xe5, G: 0xe5, B: 0x10, A: 0xff}, // yellow
		{R: 0x24, G: 0x72, B: 0xc8, A: 0xff}, // blue
		{R: 0xbc, G: 0x3f, B: 0xbc, A: 0xff}, // magenta
		{R: 0x11, G: 0xa8, B: 0xcd, A: 0xff}, // cyan
		{R: 0xe5, G: 0xe5, B: 0xe5, A: 0xff}, // white
	}
	ansiBrightColors = [8]color.NRGBA{
		{R: 0x66, G: 0x66, B: 0x66, A: 0xff}, // bright black
		{R: 0xf1, G: 0x4c, B: 0x4c, A: 0xff}, // bright red
		{R: 0x23, G: 0xd1, B: 0x8b, A: 0xff}, // bright green
		{R: 0xf5, G: 0xf5, B: 0x43, A: 0xff}, // bright yellow
		{R: 0x3b, G: 0x8e, B: 0xea, A: 0xff}, // bright blue
		{R: 0xd6, G: 0x70, B: 0xd6, A: 0xff}, // bright magenta
		{R: 0x29, G: 0xb8, B: 0xdb, A: 0xff}, // bright cyan
		{R: 0xe5, G: 0xe5, B: 0xe5, A: 0xff}, // bright white
	}
)

// termCell is one character position of terminal output. A zero ch is treated
// as a space, and a zero fg/bg means "use the theme default".
//
// A double-width character (CJK, fullwidth form, emoji) occupies two cells: the
// lead cell holds the rune and the following cell is marked cont. cont cells
// keep the column arithmetic honest, are skipped when the line is turned back
// into text, and are never drawn as a blank of their own.
type termCell struct {
	ch     rune
	comb   string // combining marks that belong to ch (width-0 runes)
	fg     color.NRGBA
	bg     color.NRGBA
	bold   bool
	under  bool
	italic bool
	cont   bool // continuation cell of a double-width character
}

// termLine is one row of styled output: one visual row of the VT cell grid.
type termLine []termCell

// termRun is a maximal run of cells sharing one style. Rendering draws one
// label per run so SGR colours and attributes survive in the UI. startCol and
// cols record the run's extent in cell columns so it can be painted at a fixed
// offset even when the text inside uses a CJK fallback face.
type termRun struct {
	text     string
	fg       color.NRGBA
	bg       color.NRGBA
	bold     bool
	under    bool
	startCol int
	cols     int
}

// text returns the line content with trailing blanks (and untouched cells)
// trimmed. It is used for diagnostics and by the tests.
func (l termLine) text() string {
	last := len(l)
	for last > 0 && (l[last-1].ch == ' ' || l[last-1].ch == 0) {
		last--
	}
	var b strings.Builder
	b.Grow(last)
	for _, c := range l[:last] {
		if c.cont {
			// The lead cell of this double-width character already wrote the
			// rune; the continuation would add a phantom column.
			continue
		}
		if c.ch == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.ch)
		}
		b.WriteString(c.comb)
	}
	return b.String()
}

// runs groups the line into style runs, dropping the trailing blanks so blank
// lines cost nothing to draw. A cell with a non-default background is never
// trimmed: drawing a coloured block is the point of the cell. Each run records
// its starting cell column and its width in cell columns, so a caller can
// position it on the fixed cell grid regardless of the text's glyph advances.
func (l termLine) runs() []termRun {
	last := len(l)
	for last > 0 && (l[last-1].ch == ' ' || l[last-1].ch == 0) && l[last-1].bg.A == 0 {
		last--
	}
	if last == 0 {
		return nil
	}
	out := make([]termRun, 0, 4)
	var b strings.Builder
	var cur termCell
	startCol, cols := 0, 0
	flush := func() {
		if b.Len() == 0 {
			startCol += cols
			cols = 0
			return
		}
		out = append(out, termRun{
			text:     b.String(),
			fg:       cur.fg,
			bg:       cur.bg,
			bold:     cur.bold,
			under:    cur.under,
			startCol: startCol,
			cols:     cols,
		})
		startCol += cols
		cols = 0
		b.Reset()
	}
	for _, c := range l[:last] {
		cols++
		if c.cont {
			// Drawn by the double-width glyph of the lead cell, but it still
			// occupies one cell column.
			continue
		}
		ch := c.ch
		if ch == 0 {
			ch = ' '
		}
		if b.Len() == 0 {
			cur = c
		} else if c.fg != cur.fg || c.bg != cur.bg || c.bold != cur.bold || c.under != cur.under {
			flush()
			cur = c
		}
		b.WriteRune(ch)
		b.WriteString(c.comb)
	}
	flush()
	return out
}

// runeCellWidth returns how many cells r occupies: 2 for East Asian wide and
// fullwidth characters (and emoji), 0 for combining marks and invisible
// format characters, 1 otherwise. This is the wcwidth rule terminals use and
// what keeps columns of mixed ASCII/CJK output aligned.
func runeCellWidth(r rune) int {
	if r < 0x20 || r == 0x7f {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch {
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo initial consonants
		r == 0x2329 || r == 0x232a,   // angle brackets
		r >= 0x2e80 && r <= 0xa4cf,   // CJK radicals, kana, ideographs, Yi
		r >= 0xa960 && r <= 0xa97f,   // Hangul Jamo extended A
		r >= 0xac00 && r <= 0xd7a3,   // Hangul syllables
		r >= 0xf900 && r <= 0xfaff,   // CJK compatibility ideographs
		r >= 0xfe10 && r <= 0xfe19,   // vertical forms
		r >= 0xfe30 && r <= 0xfe6f,   // CJK compatibility forms
		r >= 0xff00 && r <= 0xff60,   // fullwidth forms
		r >= 0xffe0 && r <= 0xffe6,   // fullwidth signs
		r >= 0x1f300 && r <= 0x1f64f, // emoji
		r >= 0x1f680 && r <= 0x1f6ff, // transport emoji
		r >= 0x1f900 && r <= 0x1f9ff, // supplemental emoji
		r >= 0x20000 && r <= 0x3fffd: // CJK extensions B and later
		return 2
	}
	return 1
}
