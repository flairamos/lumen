package app

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"github.com/hinshun/vt10x"
)

// vtCellMode bits mirrored from vt10x's internal Glyph.Mode. vt10x does not
// export the attribute constants, but these bit positions are part of its
// serialized state and stable across the vendored revision. Reverse video is
// applied by vt10x itself when it stores the cell, so it needs no bit here.
const (
	vtAttrUnderline = 1 << 1
	vtAttrBold      = 1 << 2
	vtAttrItalic    = 1 << 4
)

// vtView is one independent VT emulator plus the caches derived from it. A
// pane keeps one for its resident shell and one per one-shot run, so a task can
// own the visible grid without disturbing the interactive shell's screen.
//
// version and the fields above the layout caches are mutated with the owning
// terminalPane's mutex held; vt itself has its own lock and is only touched
// through the Terminal interface. version is atomic because feed (read loop)
// bumps it while linesLocked (render path) reads it, and both can run on
// different goroutines even though the rest of the view state is guarded by
// the pane mutex.
type vtView struct {
	vt      vt10x.Terminal
	version atomic.Uint64

	alt         bool
	responses   []byte // written only by feed while it holds the pane mutex AND the VT lock
	utf8Pending []byte
	pasteMode   bool   // DECSET 2004 bracketed paste seen
	pasteTail   []byte // tail carried between reads to spot split sequences
	title       string

	linesCache   []termLine
	colMap       [][]int // per row: VT grid column -> screen column of the render model
	cacheVersion uint64
	cacheCols    int
	cacheRows    int
}

// newVTView creates a grid of the given size.
func newVTView(cols, rows int) *vtView {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	v := &vtView{}
	v.vt = vt10x.New(vt10x.WithSize(cols, rows), vt10x.WithWriter(vtResponseWriter{view: v}))
	return v
}

// resize changes the grid size and invalidates the derived line cache.
func (v *vtView) resize(cols, rows int) {
	if cols < 1 || rows < 1 {
		return
	}
	v.vt.Resize(cols, rows)
	v.version.Add(1)
}

// vtAlt reports whether a full-screen alternate-screen application is active.
func (v *vtView) vtAlt() bool { return v.alt }

// feed parses one PTY chunk. Partial UTF-8 sequences at the end of data are
// carried over to the next call, so arbitrary read boundaries are safe.
func (v *vtView) feed(data []byte) {
	if len(v.utf8Pending) > 0 {
		data = append(append([]byte(nil), v.utf8Pending...), data...)
		v.utf8Pending = nil
	}
	complete, incomplete := splitIncompleteUTF8(data)
	if len(incomplete) > 0 {
		v.utf8Pending = append(v.utf8Pending[:0], incomplete...)
	}
	if len(complete) == 0 {
		return
	}
	v.scanPasteMode(complete)
	_, _ = v.vt.Write(complete)
	// The version is bumped after the write: a renderer that grabs the VT
	// lock between the write and the bump must not rebuild the cache from the
	// old grid and stamp it with the new version, which would freeze the
	// terminal on a stale screen until the next chunk arrives.
	v.version.Add(1)
	v.alt = v.vt.Mode()&vt10x.ModeAltScreen != 0
	v.title = v.vt.Title()
}

// scanPasteMode tracks DECSET/DECRST 2004 (bracketed paste) by scanning the raw
// byte stream: vt10x ignores that private mode, but the shell wants pasted text
// wrapped in the bracketed-paste delimiters when it asks for them.
func (v *vtView) scanPasteMode(data []byte) {
	const tailMax = 16
	buf := data
	if len(v.pasteTail) > 0 {
		buf = append(append([]byte(nil), v.pasteTail...), data...)
	}
	on := bytes.LastIndex(buf, []byte("\x1b[?2004h"))
	off := bytes.LastIndex(buf, []byte("\x1b[?2004l"))
	switch {
	case on >= 0 && on > off:
		v.pasteMode = true
	case off >= 0 && off > on:
		v.pasteMode = false
	}
	if len(buf) > tailMax {
		v.pasteTail = append(v.pasteTail[:0], buf[len(buf)-tailMax:]...)
	} else {
		v.pasteTail = append(v.pasteTail[:0], buf...)
	}
}

// invalidateTheme drops the cached render lines after a palette change.
func (v *vtView) invalidateTheme() {
	if v != nil {
		v.version.Add(1)
	}
}

// cursorShown reports whether the child currently wants a visible cursor. The
// caller must not hold the vt lock.
func (v *vtView) cursorShown() bool {
	if v == nil {
		return false
	}
	v.vt.Lock()
	defer v.vt.Unlock()
	return v.vt.CursorVisible() && v.vt.Mode()&vt10x.ModeHide == 0
}

// linesLocked converts the emulator grid into the render model. The caller must
// hold the vt lock (v.vt.Lock); a's theme supplies the default colours.
//
// vt10x advances one column per rune, so a double-width character (CJK,
// fullwidth form, emoji) makes the screen columns drift from the grid columns.
// The render model gives every wide rune two screen cells and colMap records
// where each grid column ended up. Cursor, selection and copied text all use
// the render model's columns, so the screen and the clipboard always agree.
//
// The next grid cell after a wide rune is still visited: skipping it dropped
// the character that followed the wide one ("a中b" rendered as "a中").
func (v *vtView) linesLocked(a *App) []termLine {
	cols, rows := v.vt.Size()
	if len(v.linesCache) == rows && v.cacheVersion == v.version.Load() &&
		v.cacheCols == cols && v.cacheRows == rows {
		return v.linesCache
	}
	lines := make([]termLine, 0, rows)
	maps := make([][]int, 0, rows)
	for y := 0; y < rows; y++ {
		line := make(termLine, 0, cols)
		rowMap := make([]int, 0, cols)
		for x := 0; x < cols; x++ {
			g := v.vt.Cell(x, y)
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			// vt10x's setChar already applies reverse video by swapping the
			// stored FG/BG, so the cell colours are used as returned.
			fg := vtColor(g.FG, true, a)
			bg := vtColor(g.BG, false, a)
			cell := termCell{
				ch:     ch,
				fg:     fg,
				bg:     bg,
				bold:   g.Mode&vtAttrBold != 0,
				under:  g.Mode&vtAttrUnderline != 0,
				italic: g.Mode&vtAttrItalic != 0,
			}
			if len(line) >= cols {
				// The screen row is full: the remaining grid cells have no
				// room left on it.
				rowMap = append(rowMap, cols-1)
				continue
			}
			rowMap = append(rowMap, len(line))
			line = append(line, cell)
			// A double-width rune occupies two screen columns. The next grid
			// cell is still visited, so the character behind the wide one is
			// kept and the columns stay aligned.
			if runeCellWidth(ch) == 2 && len(line) < cols {
				line = append(line, termCell{fg: fg, bg: bg, bold: cell.bold, under: cell.under, italic: cell.italic, cont: true})
			}
		}
		lines = append(lines, line)
		maps = append(maps, rowMap)
	}
	v.linesCache = lines
	v.colMap = maps
	v.cacheVersion = v.version.Load()
	v.cacheCols = cols
	v.cacheRows = rows
	return lines
}

// screenColumn maps a VT grid column to the screen column of the render
// model. It is the inverse of the drift the wide characters introduce.
func (v *vtView) screenColumn(row, gridCol int) int {
	if gridCol < 0 {
		return 0
	}
	if row < 0 || row >= len(v.colMap) {
		return gridCol
	}
	m := v.colMap[row]
	if len(m) == 0 {
		return gridCol
	}
	if gridCol >= len(m) {
		return m[len(m)-1]
	}
	return m[gridCol]
}

// vtColor maps vt10x's palette onto the application's theme. A zero colour
// means "default background"; the default foreground maps to the theme text.
//
// The foreground/background slot matters: vt10x swaps the stored colours for
// reverse video, so DefaultFG in the background slot is the block colour of a
// reversed default cell and DefaultBG in the foreground slot is the terminal
// background showing through.
func vtColor(c vt10x.Color, foreground bool, a *App) color.NRGBA {
	if a == nil {
		// The render model is also used to extract text, which needs the
		// characters but not the colours.
		return color.NRGBA{}
	}
	switch c {
	case vt10x.DefaultFG:
		return a.ui.Text
	case vt10x.DefaultBG:
		if foreground {
			return a.ui.Surface2
		}
		return color.NRGBA{}
	case vt10x.DefaultCursor:
		return a.ui.Text
	}
	if c < 16 {
		if c < 8 {
			return ansiColors[c]
		}
		return ansiBrightColors[c-8]
	}
	if c < 256 {
		return xterm256Color(uint32(c))
	}
	// Truecolor (24-bit) values arrive as 0xRRGGBB, which is below the
	// DefaultFG sentinel (1<<24). Palette indices are capped at 256, so anything
	// above that and below the sentinel is a direct RGB colour.
	if c < 1<<24 {
		return color.NRGBA{
			R: uint8(c >> 16),
			G: uint8(c >> 8),
			B: uint8(c),
			A: 0xff,
		}
	}
	return color.NRGBA{}
}

// xterm256Color implements the standard 6x6x6 cube plus grayscale ramp.
func xterm256Color(n uint32) color.NRGBA {
	if n >= 232 {
		v := uint8(8 + (n-232)*10)
		return color.NRGBA{R: v, G: v, B: v, A: 0xff}
	}
	n -= 16
	levels := [6]uint8{0, 95, 135, 175, 215, 255}
	return color.NRGBA{
		R: levels[(n/36)%6],
		G: levels[(n/6)%6],
		B: levels[n%6],
		A: 0xff,
	}
}

// layoutVT paints the cell grid. It is the only render path for a terminal
// pane, for both the normal and the alternate screen.
func (t *terminalPane) layoutVT(gtx C, a *App, inner image.Rectangle, cellW, lineH int) {
	sz := gtx.Constraints.Max
	gtx.Constraints = layout.Exact(sz)
	fillMax(gtx, a.ui.Surface2)

	// Register both the keyboard target and the pointer target before doing
	// anything else; event.Op has to run before the events are queried.
	func() {
		defer clip.Rect(inner).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &t.vtKeyTag)
		pointer.CursorText.Add(gtx.Ops)
	}()

	t.mu.Lock()
	wantFocus := t.vtWantFocus
	t.vtWantFocus = false
	view := t.view
	if view == nil {
		view = t.shellView
	}
	menuOpen := t.tabMenu || t.renaming
	notice, noticeErr := t.notice, t.noticeErr
	t.mu.Unlock()
	if wantFocus {
		gtx.Execute(key.FocusCmd{Tag: &t.vtKeyTag})
	}

	t.handleVTInput(gtx, a)
	t.handleVTPointer(gtx, inner, cellW, lineH, menuOpen)

	focused := gtx.Focused(&t.vtKeyTag)
	// A cursor the child hid must not keep the blink loop ticking.
	t.setBlink(focused && !menuOpen, view.cursorShown())
	// Snapshot the blink phase AFTER setBlink: setBlink may reset blinkStart on
	// a focus change, and reading it before would paint the stale phase.
	t.mu.Lock()
	blinkStart := t.blinkStart
	blinkOn := t.blinkOn
	t.mu.Unlock()

	if view == nil {
		return
	}

	// Grid snapshot. The VT lock is taken without the pane mutex: the read loop
	// holds the pane mutex while feeding the VT, so the order pane-mutex then
	// VT-lock must be preserved everywhere.
	var (
		cols, rows    int
		cursor        vt10x.Cursor
		cursorVisible bool
		cursorGlyph   vt10x.Glyph
		lines         []termLine
	)
	view.vt.Lock()
	cols, rows = view.vt.Size()
	cursor = view.vt.Cursor()
	cursorVisible = view.vt.CursorVisible() && view.vt.Mode()&vt10x.ModeHide == 0
	lines = view.linesLocked(a)
	if cursor.Y >= 0 && cursor.Y < rows && cursor.X >= 0 && cursor.X < cols {
		cursorGlyph = view.vt.Cell(cursor.X, cursor.Y)
		// The render model gives every wide rune two columns, so the cursor
		// has to move with them or it would sit on top of the text.
		cursor.X = view.screenColumn(cursor.Y, cursor.X)
	}
	view.vt.Unlock()

	clipStack := clip.Rect(inner).Push(gtx.Ops)
	defer clipStack.Pop()

	y := 0
	for _, line := range lines {
		if y+lineH > inner.Dy() {
			break
		}
		rowY := inner.Min.Y + y
		offset(gtx, image.Pt(inner.Min.X, rowY), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(inner.Dx(), lineH))
			return t.layoutVTRow(gtx, a, line, lineH, cellW)
		})
		y += lineH
	}

	// Selection highlight over the cells, before the cursor block so the
	// caret is never painted under a selection.
	if s, e, ok := t.selectionRange(); ok {
		for row := max(0, s.y); row <= min(e.y, len(lines)-1); row++ {
			x0, x1 := 0, cols
			if row == s.y {
				x0 = s.x
			}
			if row == e.y {
				x1 = e.x + 1
			}
			x0 = max(0, min(x0, cols))
			x1 = max(x0, min(x1, cols))
			if x1 <= x0 {
				continue
			}
			ry := inner.Min.Y + row*lineH
			r := image.Rect(inner.Min.X+x0*cellW, ry, inner.Min.X+x1*cellW, ry+lineH)
			fillRectPx(gtx, r, withAlpha(a.ui.Accent, 70))
		}
	}

	// Solid block cursor: the cell foreground becomes the block and the glyph
	// is redrawn in the cell background so it stays readable inside it. Only
	// the focused pane blinks; losing focus or a hidden-cursor program hides it.
	switch cursorPaintMode(focused, cursorVisible, blinkOn, gtx.Now.Sub(blinkStart)) {
	case cursorBlock:
		cx := inner.Min.X + cursor.X*cellW
		cy := inner.Min.Y + cursor.Y*lineH
		w := cellW
		if runeCellWidth(cursorGlyph.Char) == 2 {
			w = cellW * 2
		}
		if cx+w <= inner.Max.X && cy+lineH <= inner.Max.Y {
			blockColor := vtColor(cursorGlyph.FG, true, a)
			if blockColor.A == 0 {
				blockColor = a.ui.Text
			}
			textColor := vtColor(cursorGlyph.BG, false, a)
			if textColor.A == 0 {
				textColor = a.ui.Surface2
			}
			fillRectPx(gtx, image.Rect(cx, cy, cx+w, cy+lineH), blockColor)
			if ch := cursorGlyph.Char; ch != 0 && ch != ' ' {
				offset(gtx, image.Pt(cx, cy), func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(w, lineH))
					return t.layoutVTCursorGlyph(gtx, a, ch, textColor)
				})
			}
		}
	case cursorOutline:
		// Unfocused pane: a hollow outline marks where the caret is without
		// painting a solid block over the text.
		cx := inner.Min.X + cursor.X*cellW
		cy := inner.Min.Y + cursor.Y*lineH
		w := cellW
		if runeCellWidth(cursorGlyph.Char) == 2 {
			w = cellW * 2
		}
		if cx+w <= inner.Max.X && cy+lineH <= inner.Max.Y {
			paintCursorOutline(gtx, image.Rect(cx, cy, cx+w, cy+lineH), a.ui.Accent)
		}
	}

	if notice != "" {
		t.layoutVTNotice(gtx, a, inner, notice, noticeErr)
	}
}

// layoutVTRow draws one grid row cell-by-cell at fixed cell offsets, so the
// text and the block cursor share a single coordinate system. Drawing each
// glyph at x*cellW means a monospace face with CJK fallback, bold width
// changes or fractional rounding can never drift the prompt away from the
// cursor column the shell reports.
func (t *terminalPane) layoutVTRow(gtx C, a *App, line termLine, lineH, cellW int) D {
	w := gtx.Constraints.Max.X
	// Paint the background first, grouped into style runs so a coloured block
	// is one fill and not a per-cell quad. Underline/foreground text is then
	// drawn per cell on top.
	for _, run := range line.runs() {
		if run.bg.A == 0 {
			continue
		}
		x := run.startCol * cellW
		runW := run.cols * cellW
		if x+runW > w {
			runW = w - x
		}
		if runW <= 0 {
			break
		}
		offset(gtx, image.Pt(x, 0), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(runW, lineH))
			fillMax(gtx, run.bg)
			return D{Size: image.Pt(runW, lineH)}
		})
	}
	for i, c := range line {
		if c.cont {
			continue
		}
		ch := c.ch
		if ch == 0 || ch == ' ' {
			continue
		}
		// A double-width rune (CJK, fullwidth, emoji) spans two cell columns;
		// drawing it in a single cellW box would slice the glyph in half.
		glyphW := cellW
		if runeCellWidth(ch) == 2 {
			glyphW = cellW * 2
		}
		x := i * cellW
		// A wide glyph in the last column is half-clipped instead of dropped,
		// so a CJK character at the screen edge stays (partly) visible.
		if x >= w {
			break
		}
		fg := terminalRunColor(a, c.fg)
		offset(gtx, image.Pt(x, 0), func(gtx C) D {
			drawW := glyphW
			if x+drawW > w {
				drawW = w - x
			}
			style := a.mono(string(ch)+c.comb, t.fontSize, fg)
			style.Font = terminalMonoFont()
			// MaxLines must be 0: Gio's shaper substitutes its truncator ("…"
			// by default, and an empty Truncator falls back to the same) as soon
			// as MaxLines is set and a run does not fit MaxWidth. A cell box is
			// only a pixel or two wider than the glyph, so any rounding made the
			// whole row render as dots. Shaping unconstrained and clipping the
			// result keeps every glyph intact.
			style.MaxLines = 0
			style.Truncator = ""
			style.LineHeight = t.lineHeightSp()
			if c.bold {
				style.Font.Weight = font.Bold
			}
			if c.italic {
				style.Font.Style = font.Italic
			}
			gtx2 := gtx
			gtx2.Constraints = layout.Constraints{Max: image.Pt(1<<20, lineH)}
			macro := op.Record(gtx.Ops)
			dims := style.Layout(gtx2)
			call := macro.Stop()
			// The glyph is always clipped to its own columns, so a wide fallback
			// face (or a bold CJK run) can never bleed into the next column and
			// drag the prompt away from the cursor column the shell reports.
			clipStack := clip.Rect(image.Rect(0, 0, drawW, lineH)).Push(gtx.Ops)
			// A double-width rune from a CJK fallback face is often narrower
			// than the two columns it owns; centring it in the pair keeps the
			// ink under the column the shell believes it occupies.
			if pad := (drawW - dims.Size.X) / 2; pad > 0 {
				offset(gtx, image.Pt(pad, 0), func(gtx C) D {
					call.Add(gtx.Ops)
					return dims
				})
			} else {
				call.Add(gtx.Ops)
			}
			clipStack.Pop()
			if c.under {
				th := max(1, gtx.Dp(unit.Dp(1)))
				fillRectPx(gtx, image.Rect(0, dims.Size.Y-th, drawW, dims.Size.Y), fg)
			}
			return D{Size: image.Pt(drawW, lineH)}
		})
	}
	return D{Size: image.Pt(w, lineH)}
}

// layoutVTCursorGlyph draws the character inside the solid cursor block.
func (t *terminalPane) layoutVTCursorGlyph(gtx C, a *App, ch rune, col color.NRGBA) D {
	style := a.mono(string(ch), t.fontSize, col)
	style.Font = terminalMonoFont()
	// MaxLines 0: the block is exactly one or two cells wide, and any MaxLines
	// value would let the shaper swap the glyph for its truncator.
	style.MaxLines = 0
	style.Truncator = ""
	style.LineHeight = t.lineHeightSp()
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	return style.Layout(gtx2)
}

// layoutVTNotice paints a transient message (startup failure, exit status)
// over the top-right corner of the grid.
func (t *terminalPane) layoutVTNotice(gtx C, a *App, inner image.Rectangle, notice string, isErr bool) {
	col := a.ui.TextDim
	if isErr {
		col = a.ui.Err
	}
	label := a.txt(notice, 9.5, col, 500)
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(max(1, inner.Dx()-8), 1<<20)}
	macro := op.Record(gtx.Ops)
	dims := label.Layout(gtx2)
	call := macro.Stop()
	w := min(inner.Dx(), dims.Size.X+gtx.Dp(unit.Dp(12)))
	r := image.Rect(inner.Max.X-w, inner.Min.Y, inner.Max.X, inner.Min.Y+dims.Size.Y+gtx.Dp(unit.Dp(4)))
	fillRRect(gtx, r, withAlpha(a.ui.Surface3, 235), float32(gtx.Dp(unit.Dp(4))))
	offset(gtx, image.Pt(r.Min.X+gtx.Dp(unit.Dp(6)), r.Min.Y+gtx.Dp(unit.Dp(2))), func(gtx C) D {
		gtx.Constraints = layout.Constraints{Max: image.Pt(r.Dx()-gtx.Dp(unit.Dp(12)), 1<<20)}
		call.Add(gtx.Ops)
		return dims
	})
}

// handleVTPointer focuses the terminal on click and starts/updates the grid
// selection while dragging. Events are drained but ignored while the tab
// context menu is open, so clicking a menu entry never starts a selection.
func (t *terminalPane) handleVTPointer(gtx C, inner image.Rectangle, cellW, lineH int, blocked bool) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &t.vtKeyTag,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release,
		})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok || blocked {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &t.vtKeyTag})
			t.resetBlink()
			pos, ok := termPosAt(pe.Position, inner, cellW, lineH)
			if !ok {
				continue
			}
			t.setSelection(pos, pos, false, true)
		case pointer.Drag:
			if !t.selDraggingState() {
				continue
			}
			if pos, ok := termPosAt(pe.Position, inner, cellW, lineH); ok {
				// Any drag movement (even back to the anchor cell) is a
				// selection; a single cell is selectable (C6).
				t.setSelection(t.selAnchorState(), pos, true, true)
			}
		case pointer.Release:
			t.setSelection(t.selAnchorState(), t.selCursorState(), t.selActiveState(), false)
		}
	}
}

// setSelection updates the selection state under the pane mutex. The readers
// (selectionRange, selectionText) take the same lock, so they can never see a
// half-updated selection.
func (t *terminalPane) setSelection(anchor, cursor termPos, active, dragging bool) {
	t.mu.Lock()
	t.selAnchor, t.selCursor = anchor, cursor
	t.selActive, t.selDragging = active, dragging
	t.mu.Unlock()
}

func (t *terminalPane) selAnchorState() termPos {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.selAnchor
}

func (t *terminalPane) selCursorState() termPos {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.selCursor
}

func (t *terminalPane) selActiveState() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.selActive
}

func (t *terminalPane) selDraggingState() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.selDragging
}

// termPosAt maps a pointer position local to the pane onto a grid cell.
func termPosAt(p f32.Point, inner image.Rectangle, cellW, lineH int) (termPos, bool) {
	if cellW < 1 || lineH < 1 {
		return termPos{}, false
	}
	x, y := int(p.X), int(p.Y)
	if x < inner.Min.X || x >= inner.Max.X || y < inner.Min.Y || y >= inner.Max.Y {
		return termPos{}, false
	}
	return termPos{
		x: (x - inner.Min.X) / cellW,
		y: (y - inner.Min.Y) / lineH,
	}, true
}

// handleVTInput forwards raw keyboard input to the visible child. Printable
// text arrives as key.EditEvent (which carries IME output); named keys are
// mapped to xterm sequences. Ctrl+Shift+C/V are the Windows Terminal copy and
// paste chords and never reach the child.
func (t *terminalPane) handleVTInput(gtx C, a *App) {
	t.mu.Lock()
	appCursor := t.view != nil && t.view.vt.Mode()&vt10x.ModeAppCursor != 0
	t.mu.Unlock()
	filters := vtKeyFilters(&t.vtKeyTag)
	filters = append(filters, transfer.TargetFilter{Target: &t.vtKeyTag, Type: "application/text"})
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case key.EditEvent:
			if t.consumeAltText(e.Text) {
				continue
			}
			if t.writeInput(e.Text) {
				t.resetBlink()
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			if t.handleVTChord(gtx, a, e) {
				continue
			}
			if keyEventCarriesText(e) {
				// Printable keys are delivered as key.EditEvent with the correct
				// shift/caps/dead-key text; sending the key.Event as well would
				// type every character twice.
				continue
			}
			if seq := vtKeySequenceMode(e, appCursor); seq != "" {
				if e.Modifiers.Contain(key.ModAlt) {
					// Windows also reports WM_SYSCHAR for Alt+letter, which Gio
					// turns into a text EditEvent; remember the character so it can
					// be dropped after the ESC-prefixed sequence.
					if r := []rune(string(e.Name)); len(r) == 1 {
						t.setPendingAltText(r[0])
					}
				}
				if t.writeInput(seq) {
					t.resetBlink()
				}
			}
		case transfer.DataEvent:
			if e.Type != "application/text" {
				continue
			}
			text, ok := readPasteLimited(e.Open(), maxPasteBytes)
			if !ok {
				t.setNotice(trText("粘贴内容过大，已忽略"), true)
				continue
			}
			t.pasteText(text)
		}
	}
}

// maxPasteBytes bounds one clipboard paste. A huge clipboard entry (a VM
// image dump, a log export) must not be turned into an unbounded PTY write.
const maxPasteBytes = 4 << 20

// readPasteLimited reads at most max bytes from r. It reports false when the
// clipboard payload exceeds the bound, so the caller can drop it instead of
// feeding an unbounded blob into the child process.
func readPasteLimited(r io.Reader, max int) (string, bool) {
	data, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
	if err != nil {
		return "", false
	}
	if len(data) > max {
		return "", false
	}
	return string(data), true
}

// handleVTChord handles the terminal's own shortcuts. It reports whether the
// event was consumed.
func (t *terminalPane) handleVTChord(gtx C, a *App, e key.Event) bool {
	name := string(e.Name)
	ctrl := e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModShortcut)
	shift := e.Modifiers.Contain(key.ModShift)
	if name == string(key.NameEscape) && t.contextMenuOpen() {
		t.closeTabMenu()
		return true
	}
	if !ctrl || !shift {
		return false
	}
	switch strings.ToUpper(name) {
	case "C":
		t.copyTerminalText(gtx, a, true)
		return true
	case "V":
		gtx.Execute(clipboard.ReadCmd{Tag: &t.vtKeyTag})
		return true
	case "A":
		t.selectAll()
		return true
	}
	return false
}

// writeInput writes typed bytes to the visible child, reporting whether it went
// anywhere.
func (t *terminalPane) writeInput(text string) bool {
	if text == "" {
		return false
	}
	if err := t.writeVisible([]byte(text)); err != nil {
		if errors.Is(err, errNoSession) {
			t.setNotice(trText("terminal: 没有正在运行的进程"), true)
		}
		return false
	}
	return true
}

// pasteText pastes clipboard text into the visible child, honouring bracketed
// paste mode and normalizing newlines when the shell does not ask for it.
func (t *terminalPane) pasteText(text string) {
	if text == "" {
		return
	}
	t.mu.Lock()
	bracketed := t.view != nil && t.view.pasteMode
	t.mu.Unlock()
	t.writeInput(normalizePaste(text, bracketed))
	t.resetBlink()
}

// normalizePaste prepares clipboard text for the PTY. In bracketed paste mode
// the text is wrapped in the DECSET 2004 delimiters and kept verbatim; without
// it every line break becomes a bare CR, which is what a terminal expects when
// a user presses Enter (a raw LF would otherwise not execute the line).
func normalizePaste(text string, bracketed bool) string {
	text = strings.ReplaceAll(text, "\x00", "")
	if bracketed {
		return "\x1b[200~" + text + "\x1b[201~"
	}
	text = strings.ReplaceAll(text, "\r\n", "\r")
	text = strings.ReplaceAll(text, "\n", "\r")
	return text
}

// selectAll selects the whole visible grid.
func (t *terminalPane) selectAll() {
	t.mu.Lock()
	view := t.view
	var cols, rows int
	if view != nil {
		view.vt.Lock()
		cols, rows = view.vt.Size()
		view.vt.Unlock()
	}
	t.selAnchor = termPos{x: 0, y: 0}
	t.selCursor = termPos{x: max(0, cols-1), y: max(0, rows-1)}
	t.selActive = cols > 1 || rows > 1
	t.mu.Unlock()
	t.invalidate()
}

// contextMenuOpen reports whether the tab context menu is showing.
func (t *terminalPane) contextMenuOpen() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tabMenu
}

// closeTabMenu hides the tab context menu.
func (t *terminalPane) closeTabMenu() {
	t.mu.Lock()
	t.tabMenu = false
	t.mu.Unlock()
}

// vtKeyFilters returns the key filters the terminal needs to receive every key.
//
// Gio delivers a key to the focused handler only through a filter whose
// modifiers match it exactly, and a nameless filter takes unmodified keys
// only. So one filter is needed for the Ctrl/Shift/Alt chords as well: without
// it Ctrl+Shift+C/V, Alt+letter, Ctrl+Shift+Arrow and Shift+F1 were silently
// dropped before they could reach handleVTChord or vtKeySequenceMode. Chords
// bound in the global keymap are claimed earlier in the frame by
// handleShortcuts, so they keep working while the terminal is focused.
func vtKeyFilters(tag event.Tag) []event.Filter {
	filters := []event.Filter{
		key.Filter{Focus: tag},
		// Ctrl+letter stays a PTY control code, and every other Ctrl/Shift/Alt
		// chord (the copy/paste/select-all chords, Alt+letter, modified
		// navigation keys) reaches the pane.
		key.Filter{Focus: tag, Optional: key.ModCtrl | key.ModShift | key.ModAlt | key.ModShortcut},
		key.FocusFilter{Target: tag},
		// Tab and Shift+Tab change focus unless a filter names them.
		key.Filter{Focus: tag, Name: key.NameTab},
		key.Filter{Focus: tag, Name: key.NameTab, Required: key.ModShift},
	}
	for _, name := range []key.Name{
		key.NameEnter, key.NameReturn,
		key.NameDeleteBackward, key.NameDeleteForward,
		key.NameEscape,
		key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow,
		key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown,
		key.Name("Insert"),
		key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
		key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12,
	} {
		filters = append(filters, key.Filter{Focus: tag, Name: name})
	}
	return filters
}

// setPendingAltText remembers the character of an Alt chord so the text event
// Windows synthesizes for it can be suppressed.
func (t *terminalPane) setPendingAltText(r rune) {
	t.mu.Lock()
	t.pendingAltText = unicode.ToLower(r)
	t.pendingAltAt = time.Now()
	t.mu.Unlock()
}

// consumeAltText reports whether text is the duplicate Windows sends for an
// Alt+letter chord that vtKeySequence already forwarded as ESC+char.
func (t *terminalPane) consumeAltText(text string) bool {
	t.mu.Lock()
	pending, at := t.pendingAltText, t.pendingAltAt
	t.pendingAltText = 0
	t.mu.Unlock()
	if pending == 0 || time.Since(at) > 200*time.Millisecond {
		return false
	}
	r := []rune(text)
	return len(r) == 1 && unicode.ToLower(r[0]) == pending
}

// keyEventCarriesText reports whether a key event's payload is delivered as a
// key.EditEvent too (printable characters and the space bar). The terminal must
// forward exactly one copy to the child; the EditEvent carries the text with
// the correct shift/caps/dead-key handling.
func keyEventCarriesText(e key.Event) bool {
	ctrl := e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModShortcut)
	alt := e.Modifiers.Contain(key.ModAlt)
	name := string(e.Name)
	if ctrl && alt {
		// Ctrl+Alt is AltGr on many layouts: its result arrives as text. Named
		// keys (Enter, arrows, ...) are still mapped by vtKeySequence.
		if name == string(key.NameSpace) {
			return true
		}
		r := []rune(name)
		return len(r) == 1 && r[0] < 0x80 && unicode.IsPrint(r[0])
	}
	if ctrl || alt || e.Modifiers.Contain(key.ModSuper) {
		return false
	}
	if name == "" {
		return false
	}
	if name == string(key.NameSpace) {
		return true
	}
	r := []rune(name)
	// Only ASCII printables are duplicated by key.EditEvent; the names of named
	// keys are printable symbols too (Enter is "↵", Backspace "⌫", ...) and are
	// mapped by vtKeySequence instead.
	return len(r) == 1 && r[0] < 0x80 && unicode.IsPrint(r[0])
}

// vtKeySequence maps a Gio key event to the xterm sequence the child expects.
// Ctrl+letter follows the ASCII control mapping; Alt+key is the ESC prefix.
// Named keys the terminal does not know return "" and are ignored, so modifier
// keys ("Ctrl", "Shift", ...) can never be typed into the child as text.
func vtKeySequence(e key.Event) string {
	switch e.Name {
	case key.NameEnter, key.NameReturn:
		return "\r"
	case key.NameDeleteBackward:
		return "\x7f"
	case key.NameTab:
		if e.Modifiers.Contain(key.ModShift) {
			return "\x1b[Z"
		}
		return "\t"
	case key.NameEscape:
		return "\x1b"
	case key.NameUpArrow:
		return "\x1b[A"
	case key.NameDownArrow:
		return "\x1b[B"
	case key.NameRightArrow:
		return "\x1b[C"
	case key.NameLeftArrow:
		return "\x1b[D"
	case key.NameHome:
		return "\x1b[H"
	case key.NameEnd:
		return "\x1b[F"
	case key.NameDeleteForward:
		return "\x1b[3~"
	case key.NamePageUp:
		return "\x1b[5~"
	case key.NamePageDown:
		return "\x1b[6~"
	case key.Name("Insert"):
		return "\x1b[2~"
	case key.NameF1:
		return "\x1bOP"
	case key.NameF2:
		return "\x1bOQ"
	case key.NameF3:
		return "\x1bOR"
	case key.NameF4:
		return "\x1bOS"
	case key.NameF5:
		return "\x1b[15~"
	case key.NameF6:
		return "\x1b[17~"
	case key.NameF7:
		return "\x1b[18~"
	case key.NameF8:
		return "\x1b[19~"
	case key.NameF9:
		return "\x1b[20~"
	case key.NameF10:
		return "\x1b[21~"
	case key.NameF11:
		return "\x1b[23~"
	case key.NameF12:
		return "\x1b[24~"
	}
	name := string(e.Name)
	if name == "" {
		return ""
	}
	ctrl := e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModShortcut)
	alt := e.Modifiers.Contain(key.ModAlt)
	if name == string(key.NameSpace) {
		// Ctrl+Space is NUL in xterm.
		if ctrl {
			return "\x00"
		}
		return ""
	}
	r := []rune(name)
	if len(r) != 1 {
		// A key name the terminal does not map (a modifier, a media key, ...):
		// never send its name as text.
		return ""
	}
	if ctrl {
		c := r[0]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c >= '@' && c <= '_' {
			return string(rune(c - '@'))
		}
		return ""
	}
	if alt {
		// Gio reports letters in upper case; the child expects the character
		// the key would produce without Alt held.
		c := r[0]
		if c >= 'A' && c <= 'Z' && !e.Modifiers.Contain(key.ModShift) {
			c += 'a' - 'A'
		}
		return "\x1b" + string(c)
	}
	// Printable keys come through key.EditEvent (see keyEventCarriesText).
	return ""
}

// vtKeySequenceMode is vtKeySequence with DECCKM (app cursor) and modifier
// awareness for the arrow keys. In app-cursor mode vim/htop expect ESC O A
// instead of ESC [ A; holding Shift/Ctrl/ Alt emits the CSI modifier suffix
// (ESC [ 1;5A etc.) so modified chords reach the child.
func vtKeySequenceMode(e key.Event, appCursor bool) string {
	// xterm encodes the modifier as 1 + Shift(1) + Alt(2) + Ctrl(4), so each
	// combination has its own parameter: Shift=2, Alt=3, Shift+Alt=4, Ctrl=5,
	// Shift+Ctrl=6, Alt+Ctrl=7, Shift+Alt+Ctrl=8. Testing the bits
	// independently keeps every chord reachable.
	var bits int
	if e.Modifiers.Contain(key.ModShift) {
		bits += 1
	}
	if e.Modifiers.Contain(key.ModAlt) {
		bits += 2
	}
	if e.Modifiers.Contain(key.ModCtrl) {
		bits += 4
	}
	mod := ""
	if bits > 0 {
		mod = itoa(bits + 1)
	}
	switch e.Name {
	case key.NameUpArrow:
		return arrowSeq(appCursor, mod, "A")
	case key.NameDownArrow:
		return arrowSeq(appCursor, mod, "B")
	case key.NameRightArrow:
		return arrowSeq(appCursor, mod, "C")
	case key.NameLeftArrow:
		return arrowSeq(appCursor, mod, "D")
	case key.NameHome:
		if mod != "" {
			return "\x1b[1;" + mod + "H"
		}
		return "\x1b[H"
	case key.NameEnd:
		if mod != "" {
			return "\x1b[1;" + mod + "F"
		}
		return "\x1b[F"
	case key.NameDeleteForward:
		if mod != "" {
			return "\x1b[3;" + mod + "~"
		}
		return "\x1b[3~"
	case key.NamePageUp:
		if mod != "" {
			return "\x1b[5;" + mod + "~"
		}
		return "\x1b[5~"
	case key.NamePageDown:
		if mod != "" {
			return "\x1b[6;" + mod + "~"
		}
		return "\x1b[6~"
	case key.Name("Insert"):
		if mod != "" {
			return "\x1b[2;" + mod + "~"
		}
		return "\x1b[2~"
	}
	if ss3, tilform, ok := vtFunctionKey(e.Name); ok {
		switch {
		case tilform != 0 && mod != "":
			return "\x1b[" + itoa(tilform) + ";" + mod + "~"
		case tilform != 0:
			return "\x1b[" + itoa(tilform) + "~"
		case mod != "":
			return "\x1b[1;" + mod + string(ss3)
		}
		return "\x1bO" + string(ss3)
	}
	seq := vtKeySequence(e)
	// A named key with Alt held gets the ESC prefix (Alt+Enter, Alt+Backspace
	// as readline's backward-kill-word). Letters already carry it from
	// vtKeySequence, which also decided the named keys above without it.
	if e.Modifiers.Contain(key.ModAlt) && seq != "" && vtAltPrefixedKey(e.Name) {
		return "\x1b" + seq
	}
	return seq
}

// vtAltPrefixedKey reports whether name is a key whose Alt chord is the plain
// sequence with an ESC in front. Navigation and function keys carry their
// modifier in the sequence itself; single characters are handled by
// vtKeySequence.
func vtAltPrefixedKey(name key.Name) bool {
	switch name {
	case key.NameEnter, key.NameReturn, key.NameDeleteBackward, key.NameTab, key.NameEscape:
		return true
	}
	return false
}

// vtFunctionKey returns the xterm encoding of a function key: the SS3 final
// letter for F1-F4, or the tilform number for F5-F12.
func vtFunctionKey(name key.Name) (ss3 byte, tilform int, ok bool) {
	switch name {
	case key.NameF1:
		return 'P', 0, true
	case key.NameF2:
		return 'Q', 0, true
	case key.NameF3:
		return 'R', 0, true
	case key.NameF4:
		return 'S', 0, true
	case key.NameF5:
		return 0, 15, true
	case key.NameF6:
		return 0, 17, true
	case key.NameF7:
		return 0, 18, true
	case key.NameF8:
		return 0, 19, true
	case key.NameF9:
		return 0, 20, true
	case key.NameF10:
		return 0, 21, true
	case key.NameF11:
		return 0, 23, true
	case key.NameF12:
		return 0, 24, true
	}
	return 0, 0, false
}

func arrowSeq(appCursor bool, mod, final string) string {
	if mod == "" {
		if appCursor {
			return "\x1bO" + final
		}
		return "\x1b[" + final
	}
	return "\x1b[1;" + mod + final
}

// paintCursorOutline draws a one-pixel border around the unfocused caret so
// the user can still see where it is without a solid block over the text.
func paintCursorOutline(gtx C, r image.Rectangle, col color.NRGBA) {
	strokeRRect(gtx, r, withAlpha(col, 220), float32(gtx.Dp(unit.Dp(1))))
}

// terminalRunColor maps an SGR foreground colour onto the current theme. A
// zero colour means the theme's normal text; near-black (30) on a dark theme
// and near-white (37, 97) on a light theme are nudged towards a visible tone.
func terminalRunColor(a *App, fg color.NRGBA) color.NRGBA {
	if fg.A == 0 {
		return a.ui.Text
	}
	lum := (299*int(fg.R) + 587*int(fg.G) + 114*int(fg.B)) / 1000
	if a.dark {
		if lum < 40 {
			return a.ui.TextDim
		}
		return fg
	}
	if lum > 200 {
		return a.ui.TextDim
	}
	return fg
}
