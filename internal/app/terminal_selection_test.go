package app

import (
	"image"
	"testing"

	"gioui.org/f32"
)

// newSelectionPane builds an idle pane with a known grid, without an App.
func newSelectionPane() *terminalPane {
	p := newTestTerminalPane()
	p.feedOutput([]byte("hello\r\nworld"))
	return p
}

func TestTerminalSelectionText(t *testing.T) {
	pane := newSelectionPane()
	pane.selActive = true
	pane.selAnchor = termPos{x: 0, y: 0}
	pane.selCursor = termPos{x: 4, y: 1}
	text, lines, ok := pane.selectionText()
	if !ok {
		t.Fatal("selectionText reported no selection")
	}
	if text != "hello\nworld" {
		t.Fatalf("selection text = %q, want %q", text, "hello\nworld")
	}
	if lines != 2 {
		t.Fatalf("selection lines = %d, want 2", lines)
	}
	if !pane.hasSelection() {
		t.Fatal("hasSelection = false for an active selection")
	}

	// Reversed drag must normalize to the same range.
	pane.selAnchor, pane.selCursor = pane.selCursor, pane.selAnchor
	if text, _, _ := pane.selectionText(); text != "hello\nworld" {
		t.Fatalf("reversed selection text = %q", text)
	}

	// A single cell is a selection too (C6): anchor equal to cursor selects
	// that one cell.
	pane.selAnchor = termPos{x: 1, y: 0}
	pane.selCursor = termPos{x: 1, y: 0}
	if text, _, ok := pane.selectionText(); !ok || text != "e" {
		t.Fatalf("single-cell selection = (%q,%v), want e and ok", text, ok)
	}
	if !pane.hasSelection() {
		t.Fatal("hasSelection = false for a single-cell selection")
	}
}

// TestTerminalSelectionWideCharacters pins the wide-character contract: the
// render model is the single source of truth, so the character behind a
// double-width rune must survive and the copied text must match the screen.
//
// vt10x advances one column per rune, so the grid holds "a中b" in three cells
// while the screen needs four (the wide rune takes two). The old code skipped
// the grid cell behind the wide rune and dropped the "b".
func TestTerminalSelectionWideCharacters(t *testing.T) {
	pane := newTestTerminalPane()
	pane.feedOutput([]byte("a中b"))

	// The render model: the wide rune takes two of the screen cells and the
	// character behind it survives.
	pane.view.vt.Lock()
	rows := pane.view.linesLocked(nil)
	pane.view.vt.Unlock()
	if len(rows) == 0 || len(rows[0]) < 4 {
		t.Fatalf("render row has %d cells, want at least 4", len(rows[0]))
	}
	if rows[0][0].ch != 'a' {
		t.Fatalf("cell 0 = %q, want 'a'", rows[0][0].ch)
	}
	if rows[0][1].ch != '中' {
		t.Fatalf("cell 1 = %q, want '中'", rows[0][1].ch)
	}
	if !rows[0][2].cont {
		t.Fatal("cell 2 is not the continuation of the wide rune")
	}
	if rows[0][3].ch != 'b' {
		t.Fatalf("cell 3 = %q, want 'b' (the character behind the wide rune was dropped)", rows[0][3].ch)
	}

	// Selecting the whole row copies exactly what the screen shows.
	pane.selActive = true
	pane.selAnchor = termPos{x: 0, y: 0}
	pane.selCursor = termPos{x: 3, y: 0}
	if text, _, _ := pane.selectionText(); text != "a中b" {
		t.Fatalf("wide selection text = %q, want %q", text, "a中b")
	}
	// A selection that stops before the continuation cell only covers "a中".
	pane.selCursor = termPos{x: 1, y: 0}
	if text, _, _ := pane.selectionText(); text != "a中" {
		t.Fatalf("partial wide selection text = %q, want %q", text, "a中")
	}
}

func TestTerminalAllOutputText(t *testing.T) {
	pane := newTestTerminalPane()
	pane.feedOutput([]byte("first\r\nsecond\r\nthird"))
	text, lines := pane.allOutputText()
	if text != "first\nsecond\nthird" {
		t.Fatalf("all output = %q", text)
	}
	if lines != 3 {
		t.Fatalf("all output lines = %d, want 3", lines)
	}
}

func TestTermPosAt(t *testing.T) {
	inner := image.Rect(10, 5, 300, 100)
	pos, ok := termPosAt(f32.Pt(10+2*8+3, 5+10+2), inner, 8, 10)
	if !ok {
		t.Fatal("termPosAt failed")
	}
	if pos != (termPos{x: 2, y: 1}) {
		t.Fatalf("pos = %+v, want x=2 y=1", pos)
	}
	if _, ok := termPosAt(f32.Pt(2, 2), inner, 8, 10); ok {
		t.Fatal("termPosAt accepted a position outside the viewport")
	}
}

func TestCopyTerminalSelection(t *testing.T) {
	old := terminalClipboardWrite
	defer func() { terminalClipboardWrite = old }()
	var got string
	terminalClipboardWrite = func(gtx C, text string) { got = text }

	pane := newSelectionPane()
	pane.selActive = true
	pane.selAnchor = termPos{x: 1, y: 0}
	pane.selCursor = termPos{x: 3, y: 1}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	pane.copyTerminalText(headlessContext(400, 200), a, true)
	if got != "ello\nworl" {
		t.Fatalf("clipboard text = %q, want selection", got)
	}
	if a.status == "" {
		t.Fatal("copy did not report a status message")
	}
}

func TestCopyTerminalOutputWithoutSelection(t *testing.T) {
	old := terminalClipboardWrite
	defer func() { terminalClipboardWrite = old }()
	var got string
	terminalClipboardWrite = func(gtx C, text string) { got = text }

	pane := newTestTerminalPane()
	pane.feedOutput([]byte("first\r\nsecond"))
	a := newHeadlessApp()
	a.settings = defaultSettings()
	pane.copyTerminalText(headlessContext(400, 200), a, true)
	if got != "first\nsecond" {
		t.Fatalf("clipboard text = %q, want all output", got)
	}
}
