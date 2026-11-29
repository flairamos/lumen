package main

import (
	"fmt"
	"image"
	"io"
	"strings"

	"gioui.org/io/clipboard"
)

// termPos is a caret position in the rendered scrollback: a row in wrapRows
// and a cell index inside that row's original termLine.
type termPos struct {
	row  int
	cell int
}

// selectionRange returns the normalized selection as inclusive start and
// exclusive end. ok is false when no selection is active.
func (t *terminalPane) selectionRange() (termPos, termPos, bool) {
	if !t.selActive {
		return termPos{}, termPos{}, false
	}
	s, e := t.selAnchor, t.selCursor
	if s.row > e.row || (s.row == e.row && s.cell > e.cell) {
		s, e = e, s
	}
	e.cell++
	return s, e, true
}

func (t *terminalPane) hasSelection() bool {
	s, e, ok := t.selectionRange()
	return ok && (s.row != e.row || s.cell != e.cell)
}

// termPosAt maps a pointer position to a scrollback cell. Coordinates are in
// the pane's local space; inner is the clipped output viewport and selRowBase
// is the first rendered row at the last layout.
func (t *terminalPane) termPosAt(x, y float32, inner image.Rectangle, lineH, cellW int) (termPos, bool) {
	rows := t.wrapRows
	if len(rows) == 0 || lineH <= 0 || cellW <= 0 {
		return termPos{}, false
	}
	row := t.selRowBase + (int(y)-inner.Min.Y)/lineH
	if row < 0 || row >= len(rows) {
		return termPos{}, false
	}
	r := rows[row]
	cell := r.from + (int(x)-inner.Min.X)/cellW
	if cell < r.from {
		cell = r.from
	}
	if cell >= r.to {
		cell = r.to - 1
	}
	if cell < 0 {
		cell = 0
	}
	return termPos{row: row, cell: cell}, true
}

// lineTextRange returns the text of cells [from,to) with continuation cells
// skipped and trailing blanks trimmed.
func lineTextRange(line termLine, from, to int) string {
	if from < 0 {
		from = 0
	}
	if to > len(line) {
		to = len(line)
	}
	var b strings.Builder
	for i := from; i < to; i++ {
		c := line[i]
		if c.cont || c.ch == 0 {
			continue
		}
		b.WriteRune(c.ch)
		if c.comb != "" {
			b.WriteString(c.comb)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// selectionText extracts the selected cells. It returns the text, the number of
// rendered lines it covers, and whether there was a non-empty selection.
func (t *terminalPane) selectionText() (string, int, bool) {
	s, e, ok := t.selectionRange()
	if !ok {
		return "", 0, false
	}
	rows := t.wrapRows
	if s.row < 0 {
		s.row = 0
	}
	if e.row >= len(rows) {
		e.row = len(rows) - 1
	}
	if e.row < s.row {
		return "", 0, false
	}
	var lines []string
	for i := s.row; i <= e.row && i < len(rows); i++ {
		row := rows[i]
		from, to := row.from, row.to
		if i == s.row {
			from = max(from, s.cell)
		}
		if i == e.row {
			to = min(to, e.cell)
		}
		if to < from {
			to = from
		}
		lines = append(lines, lineTextRange(row.line, from, to))
	}
	return strings.Join(lines, "\n"), len(lines), true
}

// allOutputText returns the whole scrollback (logical lines, trailing blank
// lines removed). It is used by the "copy output" action and Ctrl+Shift+C.
func (t *terminalPane) allOutputText() (string, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := make([]string, 0, len(t.screen.lines))
	for _, line := range t.screen.lines {
		lines = append(lines, line.text())
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n"), len(lines)
}

// terminalClipboardWrite is the clipboard sink used by copyTerminalText. It is
// a variable so tests can capture the text without a window/OS clipboard.
var terminalClipboardWrite = func(gtx C, text string) {
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text",
		Data: io.NopCloser(strings.NewReader(text)),
	})
}

// copyTerminalText copies the selection (or the whole output when allowAll is
// set) to the system clipboard and reports the result in the status bar.
func (t *terminalPane) copyTerminalText(gtx C, a *App, allowAll bool) {
	if a == nil {
		return
	}
	text, lines, ok := t.selectionText()
	kind, kindEN := "选中内容", "selection"
	if !ok || strings.TrimSpace(text) == "" {
		if !allowAll {
			if uiLang == "en" {
				a.status = "No terminal text selected"
			} else {
				a.status = "没有选中的终端文本"
			}
			return
		}
		text, lines = t.allOutputText()
		kind, kindEN = "终端输出", "terminal output"
	}
	if strings.TrimSpace(text) == "" || lines == 0 {
		if uiLang == "en" {
			a.status = "Nothing to copy from the terminal"
		} else {
			a.status = "终端没有可复制的内容"
		}
		return
	}
	terminalClipboardWrite(gtx, text)
	if uiLang == "en" {
		a.status = fmt.Sprintf("Copied %s (%d lines)", kindEN, lines)
	} else {
		a.status = fmt.Sprintf("已复制%s（%d 行）", kind, lines)
	}
}
