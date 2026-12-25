package app

import (
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"github.com/hinshun/vt10x"
)

// activeView returns the grid the pane is currently painting.
func activeView(p *terminalPane) *vtView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}

func viewMode(v *vtView) vt10x.ModeFlag {
	v.vt.Lock()
	defer v.vt.Unlock()
	return v.vt.Mode()
}

// viewPasteMode reads the bracketed-paste flag under the pane mutex.
func viewPasteMode(p *terminalPane) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view != nil && p.view.pasteMode
}

func TestVTTerminalAlternateScreen(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[5;3Habc"))
	if viewMode(activeView(p))&vt10x.ModeAltScreen == 0 {
		t.Fatal("alternate screen not entered")
	}
	if text := p.gridText(); !strings.Contains(text, "abc") {
		t.Fatalf("alternate screen lost text: %q", text)
	}
	gtx := headlessContext(800, 500)
	if d := p.Layout(gtx, a); d.Size.X != 800 {
		t.Fatalf("layout size = %v", d.Size)
	}
	// The same grid renders the alternate screen; there is no separate line
	// buffer. Leaving it swaps the normal screen back in.
	p.feedOutput([]byte("\x1b[?1049l"))
	if viewMode(activeView(p))&vt10x.ModeAltScreen != 0 {
		t.Fatal("alternate screen not left")
	}
}

func TestVTKeySequence(t *testing.T) {
	cases := []struct {
		ev   key.Event
		want string
	}{
		{key.Event{Name: key.NameUpArrow}, "\x1b[A"},
		{key.Event{Name: key.NameDownArrow}, "\x1b[B"},
		{key.Event{Name: key.NameLeftArrow}, "\x1b[D"},
		{key.Event{Name: key.NameRightArrow}, "\x1b[C"},
		{key.Event{Name: key.NameEnter}, "\r"},
		{key.Event{Name: key.NameDeleteBackward}, "\x7f"},
		{key.Event{Name: key.NameTab}, "\t"},
		{key.Event{Name: key.NameTab, Modifiers: key.ModShift}, "\x1b[Z"},
		// Ctrl+C is the PTY interrupt: it must reach the child as 0x03.
		{key.Event{Name: "c", Modifiers: key.ModCtrl}, "\x03"},
		{key.Event{Name: "a", Modifiers: key.ModAlt}, "\x1ba"},
	}
	for _, tc := range cases {
		if got := vtKeySequence(tc.ev); got != tc.want {
			t.Errorf("vtKeySequence(%+v) = %q, want %q", tc.ev, got, tc.want)
		}
	}
	if seq := vtKeySequence(key.Event{Name: key.NameEscape}); seq != "\x1b" {
		t.Fatalf("escape = %q", seq)
	}
	// Printable keys are EditEvents; a plain key.Event must not become text.
	if seq := vtKeySequence(key.Event{Name: "A"}); seq != "" {
		t.Fatalf("plain letter key.Event produced %q, want empty", seq)
	}
	// Modifier-only keys must never be typed into the child.
	for _, name := range []key.Name{key.NameShift, key.NameCtrl, key.NameAlt, key.NameSuper} {
		if seq := vtKeySequence(key.Event{Name: name}); seq != "" {
			t.Fatalf("modifier %q produced %q", name, seq)
		}
	}
	if !keyEventCarriesText(key.Event{Name: "A"}) || !keyEventCarriesText(key.Event{Name: key.NameSpace}) {
		t.Fatal("printable key not recognised as text")
	}
	if keyEventCarriesText(key.Event{Name: "A", Modifiers: key.ModCtrl}) {
		t.Fatal("Ctrl+A must not be treated as text")
	}
	if !keyEventCarriesText(key.Event{Name: "E", Modifiers: key.ModCtrl | key.ModAlt}) {
		t.Fatal("Ctrl+Alt (AltGr) must be treated as text")
	}
	if keyEventCarriesText(key.Event{Name: "B", Modifiers: key.ModAlt}) {
		t.Fatal("Alt+letter must be forwarded as an ESC-prefixed key sequence")
	}
	if seq := vtKeySequence(key.Event{Name: "B", Modifiers: key.ModAlt}); seq != "\x1bb" {
		t.Fatalf("Alt+B = %q, want ESC b", seq)
	}
	if keyEventCarriesText(key.Event{Name: key.NameEnter}) {
		t.Fatal("Enter must not be treated as text")
	}
}

func TestAltTextSuppression(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	// Nothing pending: text goes through.
	if p.consumeAltText("b") {
		t.Fatal("consumed text without a pending Alt chord")
	}
	// The Alt+letter chord sends ESC+b and remembers 'b'; the synthesized text
	// event for the same character is then dropped once.
	p.setPendingAltText('B')
	if !p.consumeAltText("b") {
		t.Fatal("Alt+letter duplicate text was not suppressed")
	}
	if p.consumeAltText("b") {
		t.Fatal("suppression must only apply once")
	}
	// Stale pending state must not eat later typing.
	p.setPendingAltText('b')
	p.mu.Lock()
	p.pendingAltAt = time.Now().Add(-time.Second)
	p.mu.Unlock()
	if p.consumeAltText("b") {
		t.Fatal("stale Alt suppression dropped normal text")
	}
}

func TestVTTerminalLayoutAlternateScreen(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[3;5Hstatus line\x1b[1;44m  top  "))
	gtx := headlessContext(900, 600)
	if d := p.Layout(gtx, a); d.Size.X != 900 || d.Size.Y != 600 {
		t.Fatalf("layout size = %v", d.Size)
	}
}

func TestVTTerminalSplitUTF8(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[H"))
	p.feedOutput([]byte{0xe4, 0xb8}) // first two bytes of 中
	view := activeView(p)
	p.mu.Lock()
	pending := len(view.utf8Pending)
	p.mu.Unlock()
	if pending == 0 {
		t.Fatal("incomplete UTF-8 was not held for the next chunk")
	}
	p.feedOutput([]byte{0xad})
	if !strings.Contains(p.gridText(), "中") {
		t.Fatalf("grid lost split UTF-8: %q", p.gridText())
	}
}

func TestVTBackgroundAndAttributes(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	// Red background, underline and reverse video all land in the cell model.
	p.feedOutput([]byte("\x1b[41mX\x1b[0m \x1b[4mU\x1b[0m \x1b[7mR\x1b[0m"))
	view := activeView(p)
	view.vt.Lock()
	lines := view.linesLocked(a)
	view.vt.Unlock()
	if len(lines) == 0 || len(lines[0]) < 5 {
		t.Fatalf("lines = %d, want a populated first row", len(lines))
	}
	if lines[0][0].bg != ansiColors[1] {
		t.Fatalf("cell 0 bg = %v, want ANSI red", lines[0][0].bg)
	}
	if !lines[0][2].under {
		t.Fatalf("cell 2 is not underlined: %+v", lines[0][2])
	}
	// Reverse video: vt10x swaps the cell colours, so the reversed default cell
	// must still get a visible background.
	rev := lines[0][4]
	if rev.bg.A == 0 {
		t.Fatalf("reversed cell has no background: %+v", rev)
	}
}

func TestVTBracketedPasteMode(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("\x1b[?2004h"))
	if !viewPasteMode(p) {
		t.Fatal("bracketed paste mode not detected")
	}
	p.feedOutput([]byte("\x1b[?2004l"))
	if viewPasteMode(p) {
		t.Fatal("bracketed paste mode not cleared")
	}
	// A sequence split across two reads must still be detected.
	p.feedOutput([]byte("\x1b[?20"))
	p.feedOutput([]byte("04h"))
	if !viewPasteMode(p) {
		t.Fatal("split bracketed paste enable not detected")
	}
}

func TestVTChordInterceptsCopyPasteOnly(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	gtx := headlessContext(320, 200)

	// Ctrl+C belongs to the child: it is the PTY interrupt.
	if p.handleVTChord(gtx, a, key.Event{Name: "c", Modifiers: key.ModCtrl}) {
		t.Fatal("Ctrl+C was consumed instead of reaching the PTY")
	}
	if p.handleVTChord(gtx, a, key.Event{Name: "c", Modifiers: key.ModCtrl | key.ModShift}) != true {
		t.Fatal("Ctrl+Shift+C was not handled as copy")
	}
	if p.handleVTChord(gtx, a, key.Event{Name: "v", Modifiers: key.ModCtrl | key.ModShift}) != true {
		t.Fatal("Ctrl+Shift+V was not handled as paste")
	}
	// Escape closes the tab context menu first.
	p.mu.Lock()
	p.tabMenu = true
	p.mu.Unlock()
	if !p.handleVTChord(gtx, a, key.Event{Name: key.NameEscape}) {
		t.Fatal("Escape did not close the tab context menu")
	}
	if p.contextMenuOpen() {
		t.Fatal("tab menu still open after Escape")
	}
}

func TestVTCursorBlinkPhase(t *testing.T) {
	if !cursorBlinkVisible(0) {
		t.Fatal("cursor must be visible at blink start")
	}
	if !cursorBlinkVisible(cursorBlinkPeriod - 1) {
		t.Fatal("cursor must stay visible for the whole on phase")
	}
	if cursorBlinkVisible(cursorBlinkPeriod) {
		t.Fatal("cursor must be hidden after one period")
	}
	if cursorBlinkVisible(cursorBlinkPeriod + cursorBlinkPeriod/2) {
		t.Fatal("cursor must stay hidden for the whole off phase")
	}
	if !cursorBlinkVisible(2 * cursorBlinkPeriod) {
		t.Fatal("cursor must be visible again after two periods")
	}
}
