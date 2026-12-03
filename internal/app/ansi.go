package app

import (
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits for the terminal scrollback. A line is capped so that a runaway
// process printing a single enormous line cannot exhaust memory; the oldest
// lines are dropped once maxTermLines is reached.
const (
	maxTermLines = 1500
	maxTermCols  = 1000
	termTabWidth = 8
)

// Xterm's standard 16 colours, used for SGR 30-37 (normal) and 90-97 (bright).
// Cells with a zero colour.NRGBA use the UI's default foreground colour.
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

// termStyle is the SGR state applied to newly written cells.
type termStyle struct {
	fg   color.NRGBA
	bold bool
}

// termCell is one character position of terminal output. A zero ch is treated
// as a space, and a zero fg means "default foreground".
//
// A double-width character (CJK, fullwidth form, emoji) occupies two cells: the
// lead cell holds the rune and the following cell is marked cont. cont cells
// keep the column arithmetic honest, are skipped when the line is turned back
// into text, and are never drawn as a blank of their own.
type termCell struct {
	ch   rune
	comb string // combining marks that belong to ch (width-0 runes)
	fg   color.NRGBA
	bg   color.NRGBA
	bold bool
	cont bool // continuation cell of a double-width character
}

// termLine is one row of styled output.
type termLine []termCell

// termSpan is a styled chunk of text appended to the scrollback by the
// terminal pane (prompts, exit notices, ...).
type termSpan struct {
	text string
	fg   color.NRGBA
	bold bool
}

// termRun is a maximal run of cells sharing one style. Rendering draws one
// label per run so SGR colours survive in the UI.
type termRun struct {
	text string
	fg   color.NRGBA
	bg   color.NRGBA
	bold bool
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
// lines cost nothing to draw.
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
	flush := func() {
		if b.Len() == 0 {
			return
		}
		out = append(out, termRun{text: b.String(), fg: cur.fg, bg: cur.bg, bold: cur.bold})
		b.Reset()
	}
	for _, c := range l[:last] {
		if c.cont {
			// Drawn by the double-width glyph of the lead cell.
			continue
		}
		ch := c.ch
		if ch == 0 {
			ch = ' '
		}
		if b.Len() == 0 {
			cur = c
		} else if c.fg != cur.fg || c.bg != cur.bg || c.bold != cur.bold {
			flush()
			cur = c
		}
		b.WriteRune(ch)
		b.WriteString(c.comb)
	}
	flush()
	return out
}

// ansiState tracks what kind of escape sequence the parser is inside.
type ansiState uint8

const (
	ansiGround ansiState = iota
	ansiEscape
	ansiEscapeSkip // one byte after ESC ( / ) * + # % - . / is consumed
	ansiCSI
	ansiOSC
	ansiOSCEscape
)

// termScreen is a small ANSI/VT screen model: a scrollback buffer of styled
// cells with a single cursor column and the SGR style for new output.
//
// It is deliberately not a full VT emulator. It understands the sequences a
// Windows console (ConPTY) and common command line tools emit: SGR, CR, LF,
// TAB, BS, VT/FF, CSI K/J/C/D/G/H/f/X and OSC string skipping. Cursor
// addressing is treated as "start a fresh line" because the pane only renders
// an append-only scrollback with no cursor-addressed full screen mode.
type termScreen struct {
	// gen changes when scrollback lines are truncated or cleared, invalidating
	// wrap caches that refer to line indices.
	gen    uint64
	lines  []termLine
	cursor int
	style  termStyle
	max    int

	// cols is the width of the screen in cells. Cursor moves are clamped to it
	// so a stray "move to column 300" cannot pad a line far past the viewport.
	cols int

	// version changes whenever the scrollback changes, so a view can cache work
	// derived from it (wrapped rows) and rebuild only on real output.
	version uint64

	state    ansiState
	params   []int
	cur      int
	hasParam bool
	private  bool

	pending []byte // incomplete UTF-8 sequence carried between Feed calls
}

// newTermScreen returns a screen with one empty line. max is the scrollback
// line cap; values below 1 select maxTermLines.
func newTermScreen(max int) *termScreen {
	if max < 1 {
		max = maxTermLines
	}
	return &termScreen{lines: make([]termLine, 1), max: max, cols: termDefaultCols}
}

// SetCols records the screen width used to clamp cursor moves. Values below 1
// restore the default width.
func (s *termScreen) SetCols(cols int) {
	if cols < 1 {
		cols = termDefaultCols
	}
	s.cols = cols
}

// screenCols returns the width cursor moves are clamped to.
func (s *termScreen) screenCols() int {
	cols := s.cols
	if cols < 1 {
		cols = termDefaultCols
	}
	if cols > maxTermCols {
		cols = maxTermCols
	}
	return cols
}

// Text returns the scrollback as plain text, one line per entry, with trailing
// blanks removed.
func (s *termScreen) Text() string {
	var b strings.Builder
	for i, line := range s.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line.text())
	}
	return b.String()
}

// Len reports the number of scrollback lines.
func (s *termScreen) Len() int { return len(s.lines) }

// Clear removes all scrollback and resets the parser style.
//
// The parser state is reset too: a Clear can arrive in the middle of a chunk
// (CSI 2J), and a half-parsed CSI left behind would swallow the next line of
// output.
func (s *termScreen) Clear() {
	s.lines = s.lines[:0]
	s.lines = append(s.lines, termLine{})
	s.cursor = 0
	s.style = termStyle{}
	s.state = ansiGround
	s.params = s.params[:0]
	s.cur = 0
	s.hasParam = false
	s.private = false
	s.pending = s.pending[:0]
	s.gen++
	s.version++
}

// AddSpans appends one styled line to the scrollback. It starts a new line
// first unless the current (unterminated) line is still empty, so program
// messages never glue themselves to a prompt printed without a newline.
func (s *termScreen) AddSpans(spans ...termSpan) {
	if len(s.lines[len(s.lines)-1]) > 0 {
		s.newline()
	}
	line := make(termLine, 0, 64)
	for _, sp := range spans {
		line = appendSpan(line, sp)
		if len(line) >= maxTermCols {
			break
		}
	}
	s.lines[len(s.lines)-1] = line
	s.cursor = len(line)
	s.version++
}

// appendSpan copies sp into line, reserving the continuation cell of every
// double-width rune so later column arithmetic (and the view's line wrapping)
// stays aligned. It stops at the scrollback line cap.
func appendSpan(line termLine, sp termSpan) termLine {
	for _, r := range sp.text {
		if len(line) >= maxTermCols {
			break
		}
		line = append(line, termCell{ch: r, fg: sp.fg, bold: sp.bold})
		if runeCellWidth(r) == 2 && len(line) < maxTermCols {
			line = append(line, termCell{fg: sp.fg, bold: sp.bold, cont: true})
		}
	}
	return line
}

// AddLine appends one unstyled scrollback line.
func (s *termScreen) AddLine(text string) { s.AddSpans(termSpan{text: text}) }

// Feed parses output bytes into the screen. Partial UTF-8 sequences at the end
// of data are carried over to the next call, so callers can pass arbitrary
// chunk boundaries (PTY reads).
func (s *termScreen) Feed(data []byte) {
	if len(data) == 0 {
		return
	}
	if len(s.pending) > 0 {
		merged := make([]byte, 0, len(s.pending)+len(data))
		merged = append(merged, s.pending...)
		merged = append(merged, data...)
		s.pending = s.pending[:0]
		data = merged
	}
	s.version++
	for len(data) > 0 {
		if s.state != ansiGround {
			b := data[0]
			data = data[1:]
			s.feedEscape(b)
			continue
		}
		if data[0] < utf8.RuneSelf {
			b := data[0]
			data = data[1:]
			s.feedGround(b)
			continue
		}
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size == 1 {
			if !utf8.FullRune(data) {
				s.pending = append(s.pending[:0], data...)
				return
			}
			// Invalid encoding: consume the bad byte and show U+FFFD.
			data = data[1:]
			s.putRune(utf8.RuneError)
			continue
		}
		data = data[size:]
		s.putRune(r)
	}
}

// feedGround handles one non-escape byte.
func (s *termScreen) feedGround(b byte) {
	switch b {
	case 0x1b:
		s.beginEscape()
	case '\r':
		s.cursor = 0
	case '\n', '\v', '\f':
		// VT (^K) and FF (^L) both mean "next line" on a terminal; tools that
		// paginate output emit FF instead of CR LF pairs.
		s.newline()
	case '\t':
		s.moveCursor((s.cursor/termTabWidth + 1) * termTabWidth)
	case '\b':
		if s.cursor > 0 {
			s.cursor--
		}
	case 0x07: // BEL: no audible bell in a Gio panel
	default:
		if b >= 0x20 && b != 0x7f {
			s.putRune(rune(b))
		}
	}
}

func (s *termScreen) beginEscape() {
	s.state = ansiEscape
	s.params = s.params[:0]
	s.cur = 0
	s.hasParam = false
	s.private = false
}

// feedEscape handles one byte inside an escape/CSI/OSC sequence.
func (s *termScreen) feedEscape(b byte) {
	switch s.state {
	case ansiEscape:
		switch b {
		case '[':
			s.state = ansiCSI
		case ']', 'P', '^', '_':
			s.state = ansiOSC
		case '(', ')', '*', '+', '#', '%', '-', '.', '/':
			s.state = ansiEscapeSkip
		default:
			s.state = ansiGround
		}
	case ansiEscapeSkip:
		s.state = ansiGround
	case ansiCSI:
		switch {
		case b >= '0' && b <= '9':
			s.cur = s.cur*10 + int(b-'0')
			s.hasParam = true
		case b == ';':
			s.params = append(s.params, s.cur)
			s.cur = 0
			s.hasParam = false
		case b == '?' || b == '>' || b == '!':
			s.private = true
		case b >= 0x40 && b <= 0x7e:
			if s.hasParam {
				s.params = append(s.params, s.cur)
			}
			s.state = ansiGround
			s.handleCSI(b)
		case b >= 0x20 && b <= 0x2f:
			// Intermediate byte: ignored.
		default:
			s.state = ansiGround
		}
	case ansiOSC:
		switch b {
		case 0x07:
			s.state = ansiGround
		case 0x1b:
			s.state = ansiOSCEscape
		}
	case ansiOSCEscape:
		if b == '\\' {
			s.state = ansiGround
		} else {
			s.state = ansiOSC
		}
	}
}

// handleCSI dispatches a complete CSI sequence. Sequences that only matter
// for full-screen cursor addressing are ignored (or treated as a line break).
func (s *termScreen) handleCSI(final byte) {
	if s.private {
		return
	}
	switch final {
	case 'm':
		s.sgr(s.params)
	case 'K':
		s.eraseLine(s.param(0, 0))
	case 'J':
		s.eraseDisplay(s.param(0, 0))
	case 'C':
		s.moveCursor(s.cursor + s.param(0, 1))
	case 'D':
		s.cursor -= s.param(0, 1)
		if s.cursor < 0 {
			s.cursor = 0
		}
	case 'G':
		s.setCursorColumn(s.param(0, 1) - 1)
	case 'H', 'f':
		// Cursor addressing outside the append-only scrollback model: start a
		// fresh line (cmd.exe emits ESC[H after clearing the screen) and honour
		// the column when one is given.
		if len(s.lines[len(s.lines)-1]) > 0 {
			s.newline()
		}
		s.cursor = 0
		if len(s.params) > 1 {
			// Param 0 is the row, which the append-only model ignores; param 1
			// is the column.
			s.setCursorColumn(s.params[1] - 1)
		}
	case 'X':
		s.eraseChars(s.param(0, 1))
	}
}

// param returns parameter i, or def when it is missing or zero.
func (s *termScreen) param(i, def int) int {
	if i < len(s.params) && s.params[i] > 0 {
		return s.params[i]
	}
	return def
}

// sgr applies SGR parameters ("m").
func (s *termScreen) sgr(params []int) {
	if len(params) == 0 {
		s.style = termStyle{}
		return
	}
	for i := 0; i < len(params); i++ {
		p := params[i]
		switch {
		case p == 0:
			s.style = termStyle{}
		case p == 1:
			s.style.bold = true
		case p == 22:
			s.style.bold = false
		case p >= 30 && p <= 37:
			s.style.fg = ansiColors[p-30]
		case p == 39:
			s.style.fg = color.NRGBA{}
		case p >= 90 && p <= 97:
			s.style.fg = ansiBrightColors[p-90]
		case p >= 40 && p <= 47, p >= 100 && p <= 107:
			// Background colours are parsed but not painted: the pane has a
			// uniform terminal background.
		case p == 38 || p == 48:
			// Extended colour: skip its arguments so 38;5;n / 38;2;r;g;b do
			// not leak into the style.
			if i+1 < len(params) {
				switch params[i+1] {
				case 5:
					i += 2
				case 2:
					i += 4
				}
			}
		}
	}
}

// eraseLine implements CSI K. mode: 0 cursor to end, 1 start to cursor,
// 2 whole line.
func (s *termScreen) eraseLine(mode int) {
	idx := len(s.lines) - 1
	line := s.lines[idx]
	switch mode {
	case 0:
		if s.cursor < len(line) {
			cut := s.cursor
			// Cutting between the halves of a double-width character would leave
			// a lead cell that still paints two columns: drop it as well.
			if cut > 0 && line[cut].cont {
				cut--
			}
			s.lines[idx] = line[:cut]
		}
	case 1:
		end := s.cursor + 1
		if end < len(line) && line[end].cont {
			// Blank both halves of a double-width character rather than leaving
			// a continuation cell without its lead.
			end++
		}
		if end > len(line) {
			end = len(line)
		}
		for i := 0; i < end; i++ {
			line[i] = termCell{ch: ' '}
		}
	case 2:
		s.lines[idx] = line[:0]
	}
}

// eraseDisplay implements CSI J. Because the pane only appends lines, the
// cursor is always on the last line; mode 0 therefore erases just that line's
// tail and modes 2/3 reset the whole scrollback.
func (s *termScreen) eraseDisplay(mode int) {
	switch mode {
	case 0:
		s.eraseLine(0)
	case 1:
		for i := 0; i < len(s.lines)-1; i++ {
			s.lines[i] = s.lines[i][:0]
		}
		s.eraseLine(1)
	case 2, 3:
		s.Clear()
	}
}

// newline starts a new output line and trims the oldest scrollback entries.
func (s *termScreen) newline() {
	s.lines = append(s.lines, termLine{})
	if over := len(s.lines) - s.max; over > 0 {
		// Drop in batches so a full scrollback does not shift the whole
		// slice on every newline (amortised O(1) instead of O(n)).
		if s.max > 128 && over < 128 {
			over = 128
		}
		s.lines = append(s.lines[:0], s.lines[over:]...)
		s.gen++
	}
	s.cursor = 0
}

// padTo grows the current line with blanks up to at least n cells.
func (s *termScreen) padTo(n int) {
	idx := len(s.lines) - 1
	line := s.lines[idx]
	for len(line) < n && len(line) < maxTermCols {
		line = append(line, termCell{ch: ' '})
	}
	s.lines[idx] = line
}

// moveCursor moves the cursor to column n, padding with spaces when moving
// right past the end of the line. n is clamped to the screen width: a program
// that addresses column 300 on an 80 column console must not stretch a line
// far past the viewport. n may name the cell just past the last column (the
// resting place of a cursor after a full line).
func (s *termScreen) moveCursor(n int) {
	if n < 0 {
		n = 0
	}
	if limit := s.screenCols(); n > limit {
		n = limit
	}
	if n > s.cursor {
		s.padTo(n)
	}
	s.cursor = n
}

// setCursorColumn moves the cursor to absolute column n (zero based), clamped
// to the last cell of the screen. Absolute addressing cannot name the cell
// past the line end the way a relative move can.
func (s *termScreen) setCursorColumn(n int) {
	if limit := s.screenCols() - 1; n > limit {
		n = limit
	}
	s.moveCursor(n)
}

// putRune writes one rune at the cursor and advances it, overwriting existing
// cells like a real terminal in non-insert mode. Double-width runes advance by
// two cells and leave a continuation cell behind; width-0 runes (combining
// marks) are attached to the preceding character.
func (s *termScreen) putRune(r rune) {
	if r == '\ufeff' { // UTF-8 BOM from redirected Windows tools
		return
	}
	width := runeCellWidth(r)
	if width == 0 {
		s.attachRune(r)
		return
	}
	idx := len(s.lines) - 1
	line := s.lines[idx]
	if s.cursor > len(line) {
		s.padTo(s.cursor)
		line = s.lines[idx]
	}
	// Overwriting one half of a double-width character would leave an orphaned
	// lead cell that renders two columns wide: blank the other half first.
	breakWide(line, s.cursor)
	cell := termCell{ch: r, fg: s.style.fg, bold: s.style.bold}
	if s.cursor < len(line) {
		line[s.cursor] = cell
	} else if s.cursor < maxTermCols {
		line = append(line, cell)
	} else {
		s.lines[idx] = line
		return
	}
	if width == 2 && s.cursor+1 < maxTermCols {
		cont := termCell{fg: s.style.fg, bold: s.style.bold, cont: true}
		if s.cursor+1 < len(line) {
			line[s.cursor+1] = cont
		} else {
			line = append(line, cont)
		}
		s.lines[idx] = line
		s.cursor += 2
		if s.cursor > maxTermCols {
			s.cursor = maxTermCols
		}
		return
	}
	s.lines[idx] = line
	if s.cursor < maxTermCols {
		s.cursor++
	}
}

// attachRune appends a width-0 rune (a combining mark) to the character before
// the cursor so an accent stays over its base letter instead of taking a
// column of its own.
func (s *termScreen) attachRune(r rune) {
	line := s.lines[len(s.lines)-1]
	pos := s.cursor - 1
	if pos >= len(line) {
		pos = len(line) - 1
	}
	if pos < 0 {
		return
	}
	if line[pos].cont && pos > 0 {
		pos--
	}
	line[pos].comb += string(r)
}

// breakWide blanks the other half of a double-width character that pos is about
// to overwrite, so no row can keep a lead cell without its continuation.
func breakWide(line termLine, pos int) {
	if pos < 0 || pos >= len(line) {
		return
	}
	if line[pos].cont {
		if pos > 0 {
			line[pos-1] = termCell{ch: ' '}
		}
		return
	}
	if pos+1 < len(line) && line[pos+1].cont {
		line[pos+1] = termCell{ch: ' '}
	}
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

// eraseChars implements CSI X: overwrite n cells at the cursor with blanks.
func (s *termScreen) eraseChars(n int) {
	if n < 1 {
		n = 1
	}
	s.padTo(s.cursor + n)
	line := s.lines[len(s.lines)-1]
	for i := s.cursor; i < len(line) && i < s.cursor+n; i++ {
		line[i] = termCell{ch: ' '}
	}
}
