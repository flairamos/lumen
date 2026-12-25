package app

import (
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"lumen/internal/conpty"
)

// --- C4: DECCKM plus every modifier combination ---------------------------

func TestVTKeySequenceModeModifiers(t *testing.T) {
	cases := []struct {
		name      string
		ev        key.Event
		appCursor bool
		want      string
	}{
		{"plain", key.Event{Name: key.NameUpArrow}, false, "\x1b[A"},
		{"app cursor", key.Event{Name: key.NameUpArrow}, true, "\x1bOA"},
		{"shift", key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift}, false, "\x1b[1;2A"},
		{"alt", key.Event{Name: key.NameDownArrow, Modifiers: key.ModAlt}, false, "\x1b[1;3B"},
		{"shift+alt", key.Event{Name: key.NameRightArrow, Modifiers: key.ModShift | key.ModAlt}, false, "\x1b[1;4C"},
		{"ctrl", key.Event{Name: key.NameLeftArrow, Modifiers: key.ModCtrl}, false, "\x1b[1;5D"},
		{"shift+ctrl", key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift | key.ModCtrl}, false, "\x1b[1;6A"},
		{"alt+ctrl", key.Event{Name: key.NameUpArrow, Modifiers: key.ModAlt | key.ModCtrl}, false, "\x1b[1;7A"},
		{"shift+alt+ctrl", key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift | key.ModAlt | key.ModCtrl}, false, "\x1b[1;8A"},
		{"modified app cursor", key.Event{Name: key.NameUpArrow, Modifiers: key.ModCtrl}, true, "\x1b[1;5A"},
		{"home ctrl", key.Event{Name: key.NameHome, Modifiers: key.ModCtrl}, false, "\x1b[1;5H"},
		{"end shift", key.Event{Name: key.NameEnd, Modifiers: key.ModShift}, false, "\x1b[1;2F"},
		{"delete ctrl", key.Event{Name: key.NameDeleteForward, Modifiers: key.ModCtrl}, false, "\x1b[3;5~"},
		{"pageup alt", key.Event{Name: key.NamePageUp, Modifiers: key.ModAlt}, false, "\x1b[5;3~"},
		{"pagedown shift", key.Event{Name: key.NamePageDown, Modifiers: key.ModShift}, false, "\x1b[6;2~"},
		{"shift+ctrl left", key.Event{Name: key.NameLeftArrow, Modifiers: key.ModShift | key.ModCtrl}, false, "\x1b[1;6D"},
		{"shift f1", key.Event{Name: key.NameF1, Modifiers: key.ModShift}, false, "\x1b[1;2P"},
		{"ctrl f4", key.Event{Name: key.NameF4, Modifiers: key.ModCtrl}, false, "\x1b[1;5S"},
		{"alt f5", key.Event{Name: key.NameF5, Modifiers: key.ModAlt}, false, "\x1b[15;3~"},
		{"shift f12", key.Event{Name: key.NameF12, Modifiers: key.ModShift}, false, "\x1b[24;2~"},
		{"alt enter", key.Event{Name: key.NameEnter, Modifiers: key.ModAlt}, false, "\x1b\r"},
		{"alt backspace", key.Event{Name: key.NameDeleteBackward, Modifiers: key.ModAlt}, false, "\x1b\x7f"},
		{"alt escape", key.Event{Name: key.NameEscape, Modifiers: key.ModAlt}, false, "\x1b\x1b"},
		{"ctrl enter stays CR", key.Event{Name: key.NameEnter, Modifiers: key.ModCtrl}, false, "\r"},
		{"alt space is left to the system", key.Event{Name: key.NameSpace, Modifiers: key.ModAlt}, false, ""},
	}
	for _, tc := range cases {
		if got := vtKeySequenceMode(tc.ev, tc.appCursor); got != tc.want {
			t.Errorf("%s: vtKeySequenceMode = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// --- C1: italic attribute and 24-bit truecolour ----------------------------

func TestVTItalicAndTrueColor(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("\x1b[3mI\x1b[0m \x1b[38;2;255;128;0mT\x1b[0m"))
	view := activeView(p)
	view.vt.Lock()
	lines := view.linesLocked(a)
	view.vt.Unlock()
	if len(lines) == 0 || len(lines[0]) < 3 {
		t.Fatalf("lines = %d, want a populated first row", len(lines))
	}
	if !lines[0][0].italic {
		t.Fatalf("cell 0 is not italic: %+v", lines[0][0])
	}
	want := color.NRGBA{R: 255, G: 128, B: 0, A: 0xff}
	if got := lines[0][2].fg; got != want {
		t.Fatalf("cell 2 fg = %v, want %v", got, want)
	}
}

// --- C3: a hidden cursor must not keep the blink loop alive ---------------

func TestCursorShownGatesBlink(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	view := activeView(p)
	if !view.cursorShown() {
		t.Fatal("a fresh grid reports no visible cursor")
	}
	p.feedOutput([]byte("\x1b[?25l"))
	if view.cursorShown() {
		t.Fatal("DECTCEM off still reports a visible cursor")
	}
	p.setBlink(true, view.cursorShown())
	p.mu.Lock()
	blinking, stop := p.blinkOn, p.blinkStop
	p.mu.Unlock()
	if blinking || stop != nil {
		t.Fatalf("hidden cursor started the blink loop: on=%v stop=%v", blinking, stop)
	}

	p.feedOutput([]byte("\x1b[?25h"))
	if !view.cursorShown() {
		t.Fatal("DECTCEM on does not report a visible cursor")
	}
	p.setBlink(true, view.cursorShown())
	p.mu.Lock()
	blinking, stop = p.blinkOn, p.blinkStop
	p.mu.Unlock()
	if !blinking || stop == nil {
		t.Fatalf("visible cursor did not start the blink loop: on=%v stop=%v", blinking, stop)
	}
	p.setBlink(false, false)
}

// --- A1: the render path may read the version while the reader feeds -------

func TestVTVersionConcurrentFeedAndRender(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	view := activeView(p)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 300; i++ {
			p.feedOutput([]byte("abc\r\n"))
		}
	}()
	for i := 0; i < 300; i++ {
		view.vt.Lock()
		_ = view.linesLocked(a)
		view.vt.Unlock()
	}
	<-done
}

// --- A11: the selection snapshot must survive a concurrent feed ------------

func TestSelectionConcurrentWithFeed(t *testing.T) {
	p := newTestTerminalPane()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 300; i++ {
			p.feedOutput([]byte("hello world\r\n"))
		}
	}()
	for i := 0; i < 300; i++ {
		p.mu.Lock()
		p.selActive = true
		p.selAnchor = termPos{x: 0, y: 0}
		p.selCursor = termPos{x: 5, y: i % 3}
		p.mu.Unlock()
		if _, _, ok := p.selectionText(); !ok {
			t.Fatal("selectionText lost an active selection")
		}
		if _, _, ok := p.selectionRange(); !ok {
			t.Fatal("selectionRange lost an active selection")
		}
	}
	<-done
}

// --- C11: the tree menu is the shared context menu -------------------------

// TestTreeMenuUsesSharedContextMenu checks that the file/folder menu is built
// from the shared contextMenuEntry, offers the actions that fit its target,
// closes itself when an entry runs, and is drawn by the shared card so a click
// on an entry reaches it.
func TestTreeMenuUsesSharedContextMenu(t *testing.T) {
	a := newHeadlessApp()
	root := t.TempDir()
	a.root = root
	dir := filepath.Join(root, "src")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "main.go")
	if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	labels := func(path string) string {
		a.treeMenuPath = path
		var out []string
		for _, e := range a.treeMenuEntries() {
			out = append(out, e.label)
		}
		return strings.Join(out, "|")
	}
	// The workspace root can be created in and copied, never renamed or deleted.
	if got, want := labels(root), "新建文件|新建文件夹|复制路径"; got != want {
		t.Fatalf("root menu = %q, want %q", got, want)
	}
	if got, want := labels(dir), "新建文件|新建文件夹|重命名|删除文件夹|复制路径"; got != want {
		t.Fatalf("folder menu = %q, want %q", got, want)
	}
	if got, want := labels(file), "新建文件|新建文件夹|重命名|删除文件|复制路径"; got != want {
		t.Fatalf("file menu = %q, want %q", got, want)
	}
	// Every entry closes the menu before it runs; the target is the snapshot
	// taken when the menu was built.
	a.treeMenu = true
	entries := a.treeMenuEntries()
	entries[len(entries)-1].run()
	if a.treeMenu || a.clipboardText != file {
		t.Fatalf("复制路径: menu open = %v, clipboard = %q", a.treeMenu, a.clipboardText)
	}

	// The shared card draws it, and a click on an entry reaches it.
	gtx, r := routedContext(400, 600)
	draw := func() { layOutSettled(&gtx, r, a.treeMenuView) }
	a.treeMenu, a.treeMenuX, a.treeMenuY = true, 40, 300
	draw()
	clickAt(r, image.Pt(40+30, 300+gtx.Dp(unit.Dp(4+13))), 0) // "新建文件"
	draw()
	if a.treeMenu {
		t.Fatal("running an entry left the tree menu open")
	}
	if !a.treePrompt || a.treePromptKind != "file" || a.treePromptParent != dir {
		t.Fatalf("新建文件: prompt = %v kind = %q parent = %q", a.treePrompt, a.treePromptKind, a.treePromptParent)
	}
}

// --- C2/C3: cursor focus, hollow outline and hidden ------------------------

// TestCursorPaintMode covers the three caret states: the focused pane blinks a
// solid block, an unfocused pane keeps a steady hollow outline (C2), and a
// cursor the child hid is never painted whatever the focus.
func TestCursorPaintMode(t *testing.T) {
	on, off := time.Duration(0), cursorBlinkPeriod
	if got := cursorPaintMode(true, true, true, on); got != cursorBlock {
		t.Fatalf("focused, visible, on phase = %v, want a solid block", got)
	}
	if got := cursorPaintMode(true, true, true, off); got != cursorNone {
		t.Fatalf("focused, visible, off phase = %v, want nothing", got)
	}
	if got := cursorPaintMode(true, true, false, on); got != cursorNone {
		t.Fatalf("blink stopped = %v, want nothing", got)
	}
	// An unfocused pane does not blink: the outline is steady in both phases.
	for _, phase := range []time.Duration{on, off} {
		for _, blinkOn := range []bool{true, false} {
			if got := cursorPaintMode(false, true, blinkOn, phase); got != cursorOutline {
				t.Fatalf("unfocused (blink %v, phase %v) = %v, want a hollow outline", blinkOn, phase, got)
			}
		}
	}
	for _, focused := range []bool{true, false} {
		if got := cursorPaintMode(focused, false, true, on); got != cursorNone {
			t.Fatalf("hidden cursor (focused %v) = %v, want nothing", focused, got)
		}
	}
}

// TestCursorFollowsFocus lays a pane out unfocused and then focused: only the
// focused pane runs the blink loop, and a cursor the child hid stops it again.
func TestCursorFollowsFocus(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.setBlink(false, false)
	gtx, r := routedContext(400, 300)
	draw := func() { layOutSettled(&gtx, r, func(gtx C) D { return p.Layout(gtx, a) }) }
	blinking := func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.blinkOn
	}

	draw()
	if blinking() {
		t.Fatal("an unfocused pane started the blink loop")
	}
	r.Source().Execute(key.FocusCmd{Tag: &p.vtKeyTag})
	draw()
	if !blinking() {
		t.Fatal("a focused pane with a visible cursor did not start the blink loop")
	}
	p.feedOutput([]byte("\x1b[?25l"))
	draw()
	if blinking() {
		t.Fatal("a hidden cursor kept the blink loop running in a focused pane")
	}
	p.setBlink(false, false)
}

// --- C14: pointer drag selection through the real event pipeline -----------

// TestPointerDragSelection drives the terminal grid with pointer events from
// the router: a press arms a selection and focuses the pane, a drag selects
// from the anchor (a single cell included, C6), the release keeps it, and a
// pane whose tab menu is open ignores the pointer.
func TestPointerDragSelection(t *testing.T) {
	a := newHeadlessApp()
	p := newLayoutTestPane(a)
	defer p.Close()
	p.feedOutput([]byte("hello world\r\nsecond line"))
	gtx, r := routedContext(800, 500)
	draw := func() { layOutSettled(&gtx, r, func(gtx C) D { return p.Layout(gtx, a) }) }
	draw()
	// The same geometry Layout uses for the grid.
	cellW, lineH := p.cellWidth(gtx, a), p.lineHeightPx(gtx)
	pad, padT := gtx.Dp(unit.Dp(terminalPadDp)), gtx.Dp(unit.Dp(terminalPadTopDp))
	inner := image.Rect(pad, padT, 800-pad, 500)
	at := func(col, row int) f32.Point {
		return f32.Pt(float32(inner.Min.X+col*cellW+cellW/2), float32(inner.Min.Y+row*lineH+lineH/2))
	}
	// The router turns a Move while the button is held into the Drag that the
	// pane's filter asks for.
	mouse := func(kind pointer.Kind, pos f32.Point) {
		buttons := pointer.ButtonPrimary
		switch kind {
		case pointer.Drag:
			kind = pointer.Move
		case pointer.Release:
			buttons = 0
		}
		r.Queue(pointer.Event{
			Kind: kind, Source: pointer.Mouse, Buttons: buttons,
			Position: pos,
		})
		draw()
	}
	state := func() (active, dragging bool, anchor, cursor termPos) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.selActive, p.selDragging, p.selAnchor, p.selCursor
	}

	// Press on the "l" of "hello": armed, not yet a selection, pane focused.
	mouse(pointer.Press, at(2, 0))
	if active, dragging, anchor, cursor := state(); active || !dragging || cursor != (termPos{x: 2}) || anchor != cursor {
		t.Fatalf("after press: active %v dragging %v anchor %+v cursor %+v", active, dragging, anchor, cursor)
	}
	if !gtx.Focused(&p.vtKeyTag) {
		t.Fatal("a press inside the grid did not focus the terminal")
	}

	// Drag to the "o" of "world": columns 2..7 of the first row.
	mouse(pointer.Drag, at(7, 0))
	if active, dragging, _, cursor := state(); !active || !dragging || cursor != (termPos{x: 7}) {
		t.Fatalf("after drag: active %v dragging %v cursor %+v", active, dragging, cursor)
	}
	if text, _, ok := p.selectionText(); !ok || text != "llo wo" {
		t.Fatalf("drag selection = (%q, %v), want llo wo", text, ok)
	}
	mouse(pointer.Release, at(7, 0))
	if active, dragging, _, _ := state(); !active || dragging {
		t.Fatalf("after release: active %v dragging %v, want the selection kept and the drag ended", active, dragging)
	}

	// A new press re-arms from that cell; dragging within one cell still
	// selects it.
	mouse(pointer.Press, at(1, 1))
	mouse(pointer.Drag, at(1, 1))
	if active, _, _, _ := state(); !active {
		t.Fatal("a drag inside a single cell did not select it")
	}
	if text, _, _ := p.selectionText(); text != "e" {
		t.Fatalf("single-cell drag selection = %q, want e", text)
	}
	mouse(pointer.Release, at(1, 1))

	// While the tab menu is open the pointer must not touch the selection.
	p.mu.Lock()
	p.tabMenu = true
	p.mu.Unlock()
	mouse(pointer.Press, at(0, 0))
	mouse(pointer.Drag, at(6, 1))
	mouse(pointer.Release, at(6, 1))
	if active, dragging, anchor, cursor := state(); !active || dragging || anchor != (termPos{x: 1, y: 1}) || cursor != anchor {
		t.Fatalf("blocked pane changed the selection: active %v dragging %v anchor %+v cursor %+v", active, dragging, anchor, cursor)
	}
}

// --- A9/C14: a clipboard paste arrives as a transfer.DataEvent -------------

// TestDataEventPasteReachesChild walks the real paste path: Ctrl+Shift+V asks
// for the clipboard, the answer arrives as a transfer.DataEvent, is bounded by
// readPasteLimited and reaches the visible child. A payload that is oversized
// or cannot be read is dropped with a notice instead.
func TestDataEventPasteReachesChild(t *testing.T) {
	a := testApp(t)
	a.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(a)
	defer p.Close()
	gtx, r := routedContext(800, 500)
	draw := func() { layOutSettled(&gtx, r, func(gtx C) D { return p.Layout(gtx, a) }) }
	draw()
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	pty := sessions[0].pty
	p.feedOutput([]byte("\x1b[?2004h")) // bracketed paste mode on
	r.Source().Execute(key.FocusCmd{Tag: &p.vtKeyTag})
	draw()

	// The chord makes the pane a clipboard receiver.
	r.Queue(key.Event{Name: "V", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	draw()
	offer := func(open func() io.ReadCloser) {
		r.Queue(transfer.DataEvent{Type: "application/text", Open: open})
		draw()
	}
	offer(func() io.ReadCloser { return io.NopCloser(strings.NewReader("one\ntwo")) })
	want := "\x1b[200~one\ntwo\x1b[201~"
	waitUntil(t, "paste write", func() bool { return strings.Contains(pty.lastWrite(), want) })
	if got := pty.lastWrite(); got != want {
		t.Fatalf("child received %q, want only the paste", got)
	}

	notice := func() string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.notice
	}
	// Oversized: dropped, nothing written, the user is told.
	for _, tc := range []struct {
		name string
		open func() io.ReadCloser
	}{
		{"oversized", func() io.ReadCloser {
			return io.NopCloser(strings.NewReader(strings.Repeat("x", maxPasteBytes+1)))
		}},
		{"unreadable", func() io.ReadCloser { return io.NopCloser(failingReader{}) }},
	} {
		r.Source().Execute(clipboard.ReadCmd{Tag: &p.vtKeyTag})
		draw()
		offer(tc.open)
		if got := pty.lastWrite(); got != want {
			t.Fatalf("%s paste reached the child: %q", tc.name, got)
		}
		if !strings.Contains(notice(), "粘贴内容过大") {
			t.Fatalf("%s paste was dropped without a notice: %q", tc.name, notice())
		}
	}
}

// failingReader is a clipboard payload that cannot be read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// --- C4/C14: chords reach the pane through the router ----------------------

// TestTerminalChordsReachThePane sends keys through the router, as the window
// does, instead of calling the handlers directly. Gio only delivers a key
// through a filter whose modifiers match it exactly, which used to leave every
// Ctrl+Shift and Alt chord undelivered: the copy, paste and select-all chords,
// Alt+letter and the modified navigation keys never reached the pane.
func TestTerminalChordsReachThePane(t *testing.T) {
	a := testApp(t)
	a.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(a)
	defer p.Close()
	p.feedOutput([]byte("hello world"))
	gtx, r := routedContext(800, 500)
	draw := func() { layOutSettled(&gtx, r, func(gtx C) D { return p.Layout(gtx, a) }) }
	draw()
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	pty := sessions[0].pty
	r.Source().Execute(key.FocusCmd{Tag: &p.vtKeyTag})
	draw()
	press := func(name key.Name, mods key.Modifiers) {
		r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		draw()
	}

	// Unmodified and single-modifier keys were delivered before; they must
	// keep producing the same sequences.
	press(key.NameUpArrow, 0)
	press("c", key.ModCtrl)
	press(key.NameLeftArrow, key.ModShift)
	if got := pty.lastWrite(); got != "\x1b[A\x03\x1b[1;2D" {
		t.Fatalf("unmodified keys wrote %q", got)
	}

	// Ctrl+Shift+C copies the grid (everything when nothing is selected),
	// Ctrl+Shift+A selects everything, Ctrl+Shift+V asks for the clipboard.
	old := terminalClipboardWrite
	defer func() { terminalClipboardWrite = old }()
	var copied string
	terminalClipboardWrite = func(gtx C, text string) { copied = text }
	press("C", key.ModCtrl|key.ModShift)
	if copied != "hello world" {
		t.Fatalf("Ctrl+Shift+C copied %q, want the grid", copied)
	}
	press("A", key.ModCtrl|key.ModShift)
	p.mu.Lock()
	selected := p.selActive
	p.mu.Unlock()
	if !selected {
		t.Fatal("Ctrl+Shift+A did not select the grid")
	}
	copied = ""
	press("C", key.ModCtrl|key.ModShift)
	// A selected grid copies every row it spans, empty ones included.
	if trimmed := strings.TrimRight(copied, "\n"); copied == "" || trimmed != "hello world" {
		t.Fatalf("Ctrl+Shift+C copied %q with the grid selected", copied)
	}
	press("V", key.ModCtrl|key.ModShift)
	r.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser {
		return io.NopCloser(strings.NewReader("pasted"))
	}})
	draw()
	if got := pty.lastWrite(); got != "\x1b[A\x03\x1b[1;2Dpasted" {
		t.Fatalf("Ctrl+Shift+V left the child at %q", got)
	}

	// The chords vtKeySequenceMode was written for.
	press(key.NameLeftArrow, key.ModCtrl|key.ModShift)
	press(key.NameF1, key.ModShift)
	press(key.NameDeleteBackward, key.ModAlt)
	press("B", key.ModAlt)
	want := "\x1b[A\x03\x1b[1;2Dpasted\x1b[1;6D\x1b[1;2P\x1b\x7f\x1bb"
	if got := pty.lastWrite(); got != want {
		t.Fatalf("modified keys wrote %q, want %q", got, want)
	}

	// Alt+B already sent ESC+b: the text Windows synthesizes for the same
	// chord is dropped once, and only once.
	r.Queue(key.EditEvent{Text: "b"})
	draw()
	if got := pty.lastWrite(); got != want {
		t.Fatalf("the Alt+B duplicate text reached the child: %q", got)
	}
	r.Queue(key.EditEvent{Text: "b"})
	draw()
	if got := pty.lastWrite(); got != want+"b" {
		t.Fatalf("a plain b after Alt+B was lost: %q", got)
	}
}

// --- A12/C14: the debounced resize reaches the session exactly once --------

// TestResizeDebounceReachesSession drives SetSize through a burst of sizes
// while a child runs: nothing is applied synchronously, only the final size
// reaches the PTY, the grid follows it, and the pending state is cleared. An
// idle pane applies a new size immediately, without a timer.
func TestResizeDebounceReachesSession(t *testing.T) {
	a := testApp(t)
	a.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(a)
	defer p.Close()
	p.Layout(headlessContext(800, 500), a)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	pty := sessions[0].pty
	resizes := func() [][2]int {
		pty.mu.Lock()
		defer pty.mu.Unlock()
		return append([][2]int(nil), pty.resizes...)
	}
	for i := 0; i < 25; i++ {
		p.SetSize(100+i, 30+i)
	}
	if got := resizes(); len(got) != 0 {
		t.Fatalf("a resize storm reached the PTY synchronously %d times: %v", len(got), got)
	}
	waitUntil(t, "debounced resize", func() bool {
		got := resizes()
		return len(got) > 0 && got[len(got)-1] == [2]int{124, 54}
	})
	waitUntil(t, "applied size", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.cols == 124 && p.rows == 54
	})
	if got := resizes(); len(got) != 1 {
		t.Fatalf("resizes = %v, want exactly the final size", got)
	}
	p.mu.Lock()
	view, wantCols, wantRows, timer := p.shellView, p.wantCols, p.wantRows, p.resizeTimer
	p.mu.Unlock()
	view.vt.Lock()
	cols, rows := view.vt.Size()
	view.vt.Unlock()
	if cols != 124 || rows != 54 || wantCols != 0 || wantRows != 0 || timer != nil {
		t.Fatalf("after the resize: grid %dx%d, pending %dx%d, timer %v", cols, rows, wantCols, wantRows, timer != nil)
	}

	// An idle pane (no child) has nothing to debounce with.
	idle := newLayoutTestPane(a)
	defer idle.Close()
	idle.SetSize(64, 24)
	idle.mu.Lock()
	cols, rows, timer = idle.cols, idle.rows, idle.resizeTimer
	idle.mu.Unlock()
	if cols != 64 || rows != 24 || timer != nil {
		t.Fatalf("idle pane after SetSize: %dx%d, timer %v", cols, rows, timer != nil)
	}
}

// TestResizeFailureKeepsGridAndRetries checks the other half of A12: while the
// PTY refuses a resize the applied size and the grid keep their old values,
// the pending size stays and the retry timer is armed; once the PTY accepts,
// the size is committed. A session that went away (ErrClosed) is not a
// failure: the size is still committed.
func TestResizeFailureKeepsGridAndRetries(t *testing.T) {
	a := testApp(t)
	a.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(a)
	defer p.Close()
	p.Layout(headlessContext(800, 500), a)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	pty := &flakyPTY{ptySession: sessions[0].pty, err: errResizeFailed}
	p.mu.Lock()
	p.shellSession = pty
	view, oldCols, oldRows := p.shellView, p.cols, p.rows
	p.wantCols, p.wantRows = 120, 40
	p.resizeTimer = nil
	p.mu.Unlock()
	gridSize := func() (int, int) {
		view.vt.Lock()
		defer view.vt.Unlock()
		return view.vt.Size()
	}

	p.applyPendingSize()
	if cols, rows := gridSize(); cols != oldCols || rows != oldRows {
		t.Fatalf("a failed resize changed the grid to %dx%d, want %dx%d", cols, rows, oldCols, oldRows)
	}
	p.mu.Lock()
	cols, rows, wantCols, wantRows, timer := p.cols, p.rows, p.wantCols, p.wantRows, p.resizeTimer
	p.mu.Unlock()
	if cols != oldCols || rows != oldRows || wantCols != 120 || wantRows != 40 || timer == nil {
		t.Fatalf("after a failed resize: applied %dx%d (want %dx%d), pending %dx%d (want 120x40), retry timer %v",
			cols, rows, oldCols, oldRows, wantCols, wantRows, timer != nil)
	}

	pty.setErr(nil)
	p.applyPendingSize()
	if cols, rows := gridSize(); cols != 120 || rows != 40 {
		t.Fatalf("grid %dx%d after the PTY accepted, want 120x40", cols, rows)
	}
	p.mu.Lock()
	cols, rows, wantCols, wantRows, timer = p.cols, p.rows, p.wantCols, p.wantRows, p.resizeTimer
	p.mu.Unlock()
	if cols != 120 || rows != 40 || wantCols != 0 || wantRows != 0 || timer != nil {
		t.Fatalf("after the retry: applied %dx%d, pending %dx%d, timer %v", cols, rows, wantCols, wantRows, timer != nil)
	}
	if got := pty.resizeCalls(); len(got) != 2 || got[0] != [2]int{120, 40} || got[1] != [2]int{120, 40} {
		t.Fatalf("resize attempts = %v, want two at 120x40", got)
	}

	// A closed session cannot take the resize, but it is not a reason to keep
	// the grid at a stale size.
	pty.setErr(conpty.ErrClosed)
	p.mu.Lock()
	p.wantCols, p.wantRows, p.resizeTimer = 130, 50, nil
	p.mu.Unlock()
	p.applyPendingSize()
	if cols, rows := gridSize(); cols != 130 || rows != 50 {
		t.Fatalf("grid %dx%d after ErrClosed, want the new 130x50", cols, rows)
	}
}

// flakyPTY wraps a session and fails Resize with err while it is set.
type flakyPTY struct {
	ptySession
	mu    sync.Mutex
	err   error
	calls [][2]int
}

func (f *flakyPTY) setErr(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *flakyPTY) resizeCalls() [][2]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]int(nil), f.calls...)
}

func (f *flakyPTY) Resize(cols, rows int) error {
	f.mu.Lock()
	f.calls = append(f.calls, [2]int{cols, rows})
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.ptySession.Resize(cols, rows)
}

// --- C14: a tab pill is only as wide as its label --------------------------

// TestTabPillWidthFollowsLabel checks that the pill adapts to its label: a
// short name yields a narrow pill and a longer one a clearly wider pill. The
// upper bound is covered by TestTabPillCapsLongNames.
func TestTabPillWidthFollowsLabel(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 8)
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.tabs = []*Tab{
		{Path: `C:\repo\a.go`},
		{Path: `C:\repo\` + strings.Repeat("medium-name-", 3) + "x.go"},
	}
	a.active = 0
	width := func(i int) int {
		gtx := headlessContext(1200, 38)
		gtx.Constraints = layout.Constraints{Max: image.Pt(1200, 38)}
		return a.tabPill(gtx, i, a.tabs[i], i == 0).Size.X
	}
	short, longer := width(0), width(1)
	if short <= 0 {
		t.Fatalf("short tab pill width = %d", short)
	}
	// 1 px per dp in the headless metric: the 42 extra label characters must
	// show up in the pill, with a margin that no rounding can eat.
	if longer < short+120 {
		t.Fatalf("pill widths = %d and %d for labels of 4 and 46 characters: the pill does not follow its label", short, longer)
	}
}
