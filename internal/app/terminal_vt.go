package app

import (
	"image"
	"image/color"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/hinshun/vt10x"
)

// vtCellMode bits mirrored from vt10x's internal Glyph.Mode. vt10x does not
// export the attribute constants, but these bit positions are part of its
// serialized state and stable across the vendored revision.
const (
	vtAttrReverse   = 1 << 0
	vtAttrUnderline = 1 << 1
	vtAttrBold      = 1 << 2
)

// layoutVT renders a full-screen alternate-screen application from the VT
// emulator. It owns the whole drawer: there is no local command input or
// status strip, because vim/less/htop expect every row and need raw keys.
func (t *terminalPane) layoutVT(gtx C, a *App, takeFocus bool, version uint64) D {
	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	gtx.Constraints = layout.Exact(sz)
	fillMax(gtx, a.ui.Surface2)

	// A dedicated event tag receives raw keys while the alternate screen is
	// active. It has to be registered as an event.Op before focusing it.
	event.Op(gtx.Ops, &t.vtKeyTag)
	if takeFocus {
		gtx.Execute(key.FocusCmd{Tag: &t.vtKeyTag})
	}
	t.handleVTKeys(gtx)

	padL := gtx.Dp(unit.Dp(10))
	padR := gtx.Dp(unit.Dp(10))
	padT := gtx.Dp(unit.Dp(3))
	cellW := t.cellWidth(gtx, a)
	lineH := t.lineHeightPx(gtx)
	if cellW < 1 {
		cellW = 1
	}
	inner := image.Rect(padL, padT, sz.X-padR, sz.Y)
	if inner.Dx() <= 0 || inner.Dy() <= 0 {
		return D{Size: sz}
	}

	t.vt.Lock()
	cols, rows := t.vt.Size()
	cursor := t.vt.Cursor()
	cursorVisible := t.vt.CursorVisible() && t.vt.Mode()&vt10x.ModeHide == 0
	lines := t.vtLinesCache
	if len(lines) != rows || t.vtCacheVersion != version || t.vtCacheCols != cols || t.vtCacheRows != rows {
		lines = t.vtLinesLocked()
		t.vtLinesCache = lines
		t.vtCacheVersion = version
		t.vtCacheCols = cols
		t.vtCacheRows = rows
	}
	t.vt.Unlock()

	clipStack := clip.Rect(inner).Push(gtx.Ops)
	defer clipStack.Pop()
	y := 0
	for _, line := range lines {
		if y+lineH > inner.Dy() {
			break
		}
		offset(gtx, image.Pt(inner.Min.X, inner.Min.Y+y), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(inner.Dx(), lineH))
			return t.layoutLine(gtx, a, line)
		})
		y += lineH
	}
	if cursorVisible {
		cx := inner.Min.X + cursor.X*cellW
		cy := inner.Min.Y + cursor.Y*lineH
		if cx+cellW <= inner.Max.X && cy+lineH <= inner.Max.Y {
			fillRectPx(gtx, image.Rect(cx, cy, cx+cellW, cy+lineH), withAlpha(a.ui.Accent, 76))
			paintCursorOutline(gtx, image.Rect(cx, cy, cx+cellW, cy+lineH), a.ui.Accent)
		}
	}
	return D{Size: sz}
}

// vtLinesLocked converts the emulator grid to our render model. The caller must
// hold t.vt's lock.
func (t *terminalPane) vtLinesLocked() []termLine {
	cols, rows := t.vt.Size()
	if cols < 1 || rows < 1 {
		return nil
	}
	lines := make([]termLine, 0, rows)
	defFG := color.NRGBA{}
	for y := 0; y < rows; y++ {
		line := make(termLine, 0, cols)
		for x := 0; x < cols; x++ {
			g := t.vt.Cell(x, y)
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			fg := vtColor(g.FG, true)
			bg := vtColor(g.BG, false)
			if g.Mode&vtAttrReverse != 0 {
				fg, bg = bg, fg
				if fg == (color.NRGBA{}) {
					fg = defFG
				}
			}
			var comb string
			// vt10x stores one rune per cell. Treat East-Asian wide runes as
			// width two so the following cell becomes a continuation; this
			// keeps CJK aligned in full-screen programs.
			width := runeCellWidth(ch)
			line = append(line, termCell{ch: ch, comb: comb, fg: fg, bg: bg, bold: g.Mode&vtAttrBold != 0})
			if width == 2 {
				if x+1 < cols {
					line = append(line, termCell{fg: fg, bg: bg, bold: g.Mode&vtAttrBold != 0, cont: true})
				}
				x++
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// vtColor maps vt10x's palette onto the application's ANSI palette. Default
// foreground is represented by the zero color so layoutLine uses the theme
// text color; default background is transparent.
func vtColor(c vt10x.Color, foreground bool) color.NRGBA {
	switch c {
	case vt10x.DefaultFG, vt10x.DefaultCursor:
		return color.NRGBA{}
	case vt10x.DefaultBG:
		return color.NRGBA{}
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

func paintCursorOutline(gtx C, r image.Rectangle, col color.NRGBA) {
	strokeRRect(gtx, r, withAlpha(col, 220), float32(gtx.Dp(unit.Dp(1))))
}

// handleVTKeys forwards raw keyboard input to the child process while the
// alternate screen is active. The regular single-line editor is not laid out in
// this mode, so a key filter on the dedicated tag receives the events first.
func (t *terminalPane) handleVTKeys(gtx C) {
	filters := []event.Filter{
		key.Filter{Focus: &t.vtKeyTag},
		key.Filter{Focus: &t.vtKeyTag, Required: key.ModShortcut},
		key.FocusFilter{Target: &t.vtKeyTag},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case key.EditEvent:
			t.Send(e.Text)
		case key.Event:
			if e.State != key.Press {
				continue
			}
			if seq := vtKeySequence(e); seq != "" {
				t.Send(seq)
			}
		}
	}
}

// vtKeySequence maps a Gio key event to the xterm sequence a full-screen
// program expects. Ctrl+letter follows the ASCII control mapping; Alt+key is
// the ESC prefix.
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
	if e.Modifiers.Contain(key.ModCtrl) && len(name) == 1 {
		r := name[0]
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		if r >= '@' && r <= '_' {
			return string(rune(r - '@'))
		}
	}
	if e.Modifiers.Contain(key.ModAlt) {
		return "\x1b" + name
	}
	return name
}
