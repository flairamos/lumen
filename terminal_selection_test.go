package main

import (
	"image"
	"testing"
)

func testTermLine(s string) termLine {
	line := make(termLine, 0, len(s))
	for _, r := range s {
		line = append(line, termCell{ch: r})
	}
	return line
}

func TestTerminalSelectionText(t *testing.T) {
	pane := newTerminalPane(nil)
	pane.wrapRows = []termRow{
		{line: testTermLine("hello"), from: 0, to: 5},
		{line: testTermLine("world"), from: 0, to: 5},
	}
	pane.selActive = true
	pane.selAnchor = termPos{row: 0, cell: 1}
	pane.selCursor = termPos{row: 1, cell: 3}
	text, lines, ok := pane.selectionText()
	if !ok {
		t.Fatal("selectionText reported no selection")
	}
	if text != "ello\nworl" {
		t.Fatalf("selection text = %q, want %q", text, "ello\nworl")
	}
	if lines != 2 {
		t.Fatalf("selection lines = %d, want 2", lines)
	}
	if !pane.hasSelection() {
		t.Fatal("hasSelection = false for an active selection")
	}

	// Reversed drag must normalize to the same range.
	pane.selAnchor, pane.selCursor = pane.selCursor, pane.selAnchor
	if text, _, _ := pane.selectionText(); text != "ello\nworl" {
		t.Fatalf("reversed selection text = %q", text)
	}
}

func TestTerminalSelectionSkipsWideContinuation(t *testing.T) {
	line := termLine{
		{ch: 'a'}, {ch: '中'}, {ch: 0, cont: true}, {ch: 'b'},
	}
	pane := newTerminalPane(nil)
	pane.wrapRows = []termRow{{line: line, from: 0, to: len(line)}}
	pane.selActive = true
	pane.selAnchor = termPos{row: 0, cell: 0}
	pane.selCursor = termPos{row: 0, cell: len(line) - 1}
	if text, _, _ := pane.selectionText(); text != "a中b" {
		t.Fatalf("wide selection text = %q, want %q", text, "a中b")
	}
}

func TestTerminalAllOutputText(t *testing.T) {
	pane := newTerminalPane(nil)
	pane.screen.Clear()
	pane.screen.AddLine("first")
	pane.screen.AddLine("second")
	pane.screen.AddLine("third")
	text, lines := pane.allOutputText()
	if text != "first\nsecond\nthird" {
		t.Fatalf("all output = %q", text)
	}
	if lines != 3 {
		t.Fatalf("all output lines = %d, want 3", lines)
	}
}

func TestTerminalPosAt(t *testing.T) {
	pane := newTerminalPane(nil)
	pane.wrapRows = []termRow{
		{line: testTermLine("hello"), from: 0, to: 5},
		{line: testTermLine("world"), from: 0, to: 5},
	}
	pane.selRowBase = 0
	inner := image.Rect(10, 5, 300, 100)
	pos, ok := pane.termPosAt(10+2*8+3, 5+10+2, inner, 10, 8)
	if !ok {
		t.Fatal("termPosAt failed")
	}
	if pos != (termPos{row: 1, cell: 2}) {
		t.Fatalf("pos = %+v, want row 1 cell 2", pos)
	}
	// Clamp past the end of a short line.
	pos, ok = pane.termPosAt(10+200, 5+2, inner, 10, 8)
	if !ok || pos != (termPos{row: 0, cell: 4}) {
		t.Fatalf("clamped pos = %+v ok=%v, want row 0 cell 4", pos, ok)
	}
}

func TestTerminalCtrlCPrefersSelection(t *testing.T) {
	pane := newTerminalPane(nil)
	pane.wrapRows = []termRow{{line: testTermLine("abc"), from: 0, to: 3}}
	pane.selActive = true
	pane.selAnchor = termPos{row: 0, cell: 0}
	pane.selCursor = termPos{row: 0, cell: 2}
	if !pane.interceptsCtrlC() {
		t.Fatal("Ctrl+C should be intercepted so the selection can be copied")
	}
}

func TestCopyTerminalSelection(t *testing.T) {
	old := terminalClipboardWrite
	defer func() { terminalClipboardWrite = old }()
	var got string
	terminalClipboardWrite = func(gtx C, text string) { got = text }

	pane := newTerminalPane(nil)
	pane.wrapRows = []termRow{
		{line: testTermLine("hello"), from: 0, to: 5},
		{line: testTermLine("world"), from: 0, to: 5},
	}
	pane.selActive = true
	pane.selAnchor = termPos{row: 0, cell: 1}
	pane.selCursor = termPos{row: 1, cell: 3}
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

	pane := newTerminalPane(nil)
	pane.screen.Clear()
	pane.screen.AddLine("first")
	pane.screen.AddLine("second")
	a := newHeadlessApp()
	a.settings = defaultSettings()
	pane.copyTerminalText(headlessContext(400, 200), a, true)
	if got != "first\nsecond" {
		t.Fatalf("clipboard text = %q, want all output", got)
	}
}
