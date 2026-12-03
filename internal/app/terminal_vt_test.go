package app

import (
	"strings"
	"testing"

	"gioui.org/io/key"
)

func TestVTTerminalAlternateScreen(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.input.SetText("half-typed")
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[5;3Habc"))
	if !p.vtAlt {
		t.Fatal("alternate screen not entered")
	}
	p.vt.Lock()
	lines := p.vtLinesLocked()
	p.vt.Unlock()
	if len(lines) < 5 {
		t.Fatalf("lines = %d", len(lines))
	}
	if got := lines[4].text(); got != "  abc" {
		t.Fatalf("row 5 = %q, want positioned text", got)
	}
	// The read-loop path must not touch the Gio editor directly; Layout owns
	// the clear on the UI goroutine.
	if p.input.Text() != "half-typed" || !p.altPendingClear {
		t.Fatalf("background feed mutated input: text=%q pending=%v", p.input.Text(), p.altPendingClear)
	}
	gtx := headlessContext(800, 500)
	if d := p.Layout(gtx, a); d.Size.X != 800 {
		t.Fatalf("layout size = %v", d.Size)
	}
	if p.input.Text() != "" || p.altPendingClear {
		t.Fatalf("Layout did not clear input: text=%q pending=%v", p.input.Text(), p.altPendingClear)
	}
	p.feedOutput([]byte("\x1b[?1049l"))
	if p.vtAlt {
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
		{key.Event{Name: "c", Modifiers: key.ModCtrl}, "\x03"},
		{key.Event{Name: "a", Modifiers: key.ModAlt}, "\x1ba"},
	}
	for _, tc := range cases {
		if got := vtKeySequence(tc.ev); got != tc.want {
			t.Errorf("vtKeySequence(%+v) = %q, want %q", tc.ev, got, tc.want)
		}
	}
	if seq := vtKeySequence(key.Event{Name: key.NameEscape}); !strings.HasPrefix(seq, "\x1b") {
		t.Fatalf("escape = %q", seq)
	}
}

func TestVTTerminalLayoutAlternateScreen(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[3;5Hstatus line\x1b[1;44m  top  "))
	if !p.vtAlt {
		t.Fatal("alternate screen not entered")
	}
	gtx := headlessContext(900, 600)
	if d := p.Layout(gtx, a); d.Size.X != 900 || d.Size.Y != 600 {
		t.Fatalf("layout size = %v", d.Size)
	}
}

func TestVTTerminalSplitUTF8(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[H"))
	p.feedOutput([]byte{0xe4, 0xb8}) // first two bytes of 中
	if len(p.vtUTF8Pending) == 0 {
		t.Fatal("incomplete UTF-8 was not held for the next chunk")
	}
	p.feedOutput([]byte{0xad})
	p.vt.Lock()
	lines := p.vtLinesLocked()
	p.vt.Unlock()
	var text strings.Builder
	for _, line := range lines {
		text.WriteString(line.text())
	}
	if !strings.Contains(text.String(), "中") {
		t.Fatalf("alternate screen lost split UTF-8: %q", text.String())
	}
}

func TestVTTerminalSplitAltExit(t *testing.T) {
	a := newHeadlessApp()
	p := newTerminalPane(a)
	p.feedOutput([]byte("\x1b[?1049h\x1b[2J\x1b[Hinside"))
	p.feedOutput([]byte("\x1b[?10"))
	p.feedOutput([]byte("49lPROMPT\n"))
	if p.vtAlt {
		t.Fatal("alternate screen did not exit")
	}
	p.mu.Lock()
	text := p.screen.Text()
	p.mu.Unlock()
	if !strings.Contains(text, "PROMPT") {
		t.Fatalf("post-exit prompt lost: %q", text)
	}
}
