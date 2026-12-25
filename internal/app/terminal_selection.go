package app

import (
	"fmt"
	"io"
	"strings"

	"gioui.org/io/clipboard"
)

// termPos is a caret position in the VT cell grid: a column and a row. It is
// the only coordinate space the terminal selection uses; the grid is the whole
// visible screen (there is no scrollback buffer).
type termPos struct {
	x int
	y int
}

// selectionRange returns the normalized selection as an inclusive start and
// inclusive end. ok is false when no selection is active or it is empty.
// The snapshot is taken under the pane mutex so a concurrent feedOutput
// (which may swap t.view) can never interleave with a half-updated selection.
func (t *terminalPane) selectionRange() (termPos, termPos, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.selActive {
		return termPos{}, termPos{}, false
	}
	s, e := t.selAnchor, t.selCursor
	if s.y > e.y || (s.y == e.y && s.x > e.x) {
		s, e = e, s
	}
	// A single cell is a valid selection (the user clicked one cell); only an
	// inactive selection is empty.
	return s, e, true
}

// hasSelection reports whether a non-empty selection exists.
func (t *terminalPane) hasSelection() bool {
	_, _, ok := t.selectionRange()
	return ok
}

// selectionText extracts the selected cells as text. It returns the text,
// its line count and whether there was a non-empty selection.
//
// The text comes from the render model, not from the raw emulator grid: the
// render model is what the user sees, and the two differ as soon as a
// double-width character shifts the columns. Copying from the grid produced a
// clipboard that did not match the screen.
func (t *terminalPane) selectionText() (string, int, bool) {
	// Snapshot the selection AND the view under one pane-mutex hold, so the
	// view cannot be swapped by feedOutput between reading the selection and
	// reading the grid.
	t.mu.Lock()
	s, e, ok := t.selAnchor, t.selCursor, t.selActive
	view := t.view
	t.mu.Unlock()
	if !ok {
		return "", 0, false
	}
	if view == nil {
		return "", 0, false
	}
	if s.y > e.y || (s.y == e.y && s.x > e.x) {
		s, e = e, s
	}

	view.vt.Lock()
	cols, rows := view.vt.Size()
	if cols < 1 || rows < 1 {
		view.vt.Unlock()
		return "", 0, false
	}
	rowsText := view.linesLocked(t.app)
	view.vt.Unlock()
	s.x = max(0, min(s.x, cols-1))
	e.x = max(0, min(e.x, cols-1))
	s.y = max(0, min(s.y, rows-1))
	e.y = max(0, min(e.y, rows-1))
	if e.y < s.y || (e.y == s.y && e.x < s.x) {
		return "", 0, false
	}
	lines := make([]string, 0, e.y-s.y+1)
	for y := s.y; y <= e.y; y++ {
		from, to := 0, cols-1
		if y == s.y {
			from = s.x
		}
		if y == e.y {
			to = e.x
		}
		var b strings.Builder
		if y < len(rowsText) {
			row := rowsText[y]
			for x := from; x <= to && x < len(row); x++ {
				c := row[x]
				if c.cont {
					// The continuation half of a wide rune carries no
					// character of its own.
					continue
				}
				ch := c.ch
				if ch == 0 || ch == '\r' || ch == '\n' {
					ch = ' '
				}
				b.WriteRune(ch)
				b.WriteString(c.comb)
			}
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	return strings.Join(lines, "\n"), len(lines), true
}

// allOutputText returns the whole visible grid as text, with trailing blank
// lines and trailing blanks removed. It backs "copy all" when nothing is
// selected.
//
// Like selectionText it reads the render model, so the copied output is
// exactly what the screen shows.
func (t *terminalPane) allOutputText() (string, int) {
	t.mu.Lock()
	view := t.view
	t.mu.Unlock()
	if view == nil {
		return "", 0
	}
	view.vt.Lock()
	_, rows := view.vt.Size()
	rowsText := view.linesLocked(t.app)
	view.vt.Unlock()
	lines := make([]string, 0, rows)
	for y := 0; y < rows; y++ {
		var b strings.Builder
		if y < len(rowsText) {
			for _, c := range rowsText[y] {
				if c.cont {
					continue
				}
				ch := c.ch
				if ch == 0 || ch == '\r' || ch == '\n' {
					ch = ' '
				}
				b.WriteRune(ch)
				b.WriteString(c.comb)
			}
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n"), len(lines)
}

// gridText returns the visible grid as plain text. It is used by tests and
// diagnostics.
func (t *terminalPane) gridText() string {
	text, _ := t.allOutputText()
	return text
}

// terminalClipboardWrite is the clipboard sink used by copyTerminalText. It is
// a variable so tests can capture the text without a window/OS clipboard.
var terminalClipboardWrite = func(gtx C, text string) {
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text",
		Data: io.NopCloser(strings.NewReader(text)),
	})
}

// copyTerminalText copies the selection (or the whole visible grid when
// allowAll is set) to the system clipboard. a may be nil in unit tests and
// chord handling; the status message is then skipped.
func (t *terminalPane) copyTerminalText(gtx C, a *App, allowAll bool) {
	text, lines, ok := t.selectionText()
	kind, kindEN := "选中内容", "selection"
	if !ok || strings.TrimSpace(text) == "" {
		if !allowAll {
			if a != nil {
				if uiLang == "en" {
					a.status = "No terminal text selected"
				} else {
					a.status = "没有选中的终端文本"
				}
			}
			return
		}
		text, lines = t.allOutputText()
		kind, kindEN = "终端输出", "terminal output"
	}
	if strings.TrimSpace(text) == "" || lines == 0 {
		if a != nil {
			if uiLang == "en" {
				a.status = "Nothing to copy from the terminal"
			} else {
				a.status = "终端没有可复制的内容"
			}
		}
		return
	}
	terminalClipboardWrite(gtx, text)
	if a != nil {
		if uiLang == "en" {
			a.status = fmt.Sprintf("Copied %s (%d lines)", kindEN, lines)
		} else {
			a.status = fmt.Sprintf("已复制%s（%d 行）", kind, lines)
		}
	}
}
