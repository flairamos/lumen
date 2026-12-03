package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// newTestTerminalPane builds a pane without an App, enough for the state
// helpers that do not touch the theme or a real ConPTY session.
func newTestTerminalPane() *terminalPane {
	return &terminalPane{
		screen: newTermScreen(maxTermLines),
		cols:   termDefaultCols,
		rows:   termDefaultRows,
		follow: true,
	}
}

// testApp builds the smallest App a pane layout needs: a theme with the bundled
// shaper and a palette. It never talks to a window.
func testApp(t *testing.T) *App {
	t.Helper()
	ui, syn := newUI(true, "")
	a := &App{dark: true, ui: ui, syn: syn}
	a.th = newMaterialTheme(ui)
	a.settings.FontSize = 13
	return a
}

func TestWrapTermLine(t *testing.T) {
	// A line longer than the viewport is continued on the following rows.
	s := feedScreen("abcdefghij")
	rows := wrapTermLine(nil, s.lines[0], 4)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	want := []string{"abcd", "efgh", "ij"}
	for i, row := range rows {
		if got := row.line[row.from:row.to].text(); got != want[i] {
			t.Errorf("row %d = %q, want %q", i, got, want[i])
		}
	}

	// A line that fills the viewport exactly must not produce a trailing empty
	// row.
	s = feedScreen("abcdefgh")
	if rows := wrapTermLine(nil, s.lines[0], 4); len(rows) != 2 {
		t.Fatalf("rows for an exact fit = %d, want 2", len(rows))
	}

	// Short lines and empty lines each take exactly one row.
	s = feedScreen("ab")
	if rows := wrapTermLine(nil, s.lines[0], 4); len(rows) != 1 || rows[0].to != 2 {
		t.Fatalf("rows for a short line = %+v, want one row of 2 cells", rows)
	}
	s = newTermScreen(maxTermLines)
	if rows := wrapTermLine(nil, s.lines[0], 4); len(rows) != 1 {
		t.Fatalf("rows for an empty line = %d, want 1", len(rows))
	}
}

func TestWrapTermLineKeepsWideCharactersWhole(t *testing.T) {
	// Four ideographs are eight cells; at four cells per row that is exactly two
	// rows of two characters each.
	s := feedScreen("中文中文")
	rows := wrapTermLine(nil, s.lines[0], 4)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	for i, row := range rows {
		if row.to-row.from != 4 {
			t.Errorf("row %d covers %d cells, want 4", i, row.to-row.from)
		}
		if row.line[row.from].cont {
			t.Errorf("row %d starts on a continuation cell", i)
		}
		if row.line[row.to-1].ch == 0 && !row.line[row.to-1].cont {
			t.Errorf("row %d ends on an empty cell", i)
		}
	}

	// An odd cell count must not cut a wide character in half: the boundary is
	// pulled back so each row still holds whole characters.
	rows = wrapTermLine(nil, s.lines[0], 3)
	if len(rows) != 4 {
		t.Fatalf("rows at 3 cells = %d, want 4 (two cells each)", len(rows))
	}
	var joined strings.Builder
	for _, row := range rows {
		if row.line[row.to-1].cont == false && row.line[row.to-1].ch != 0 {
			t.Fatalf("row %+v ends on a wide lead without its continuation", row)
		}
		joined.WriteString(row.line[row.from:row.to].text())
	}
	if got := joined.String(); got != "中文中文" {
		t.Fatalf("wrapped rows join to %q, want %q", got, "中文中文")
	}
}

func TestTermExitCodeText(t *testing.T) {
	tests := []struct {
		code uint32
		want string
	}{
		{0, "0"},
		{1, "1"},
		{42, "42"},
		// `cmd /c exit -1` reaches us as the raw DWORD; showing the signed value
		// the script meant (plus the raw code) is not confusable with success.
		{0xffffffff, "-1 (0xFFFFFFFF)"},
		{0xc0000005, "-1073741819 (0xC0000005)"},
	}
	for _, tc := range tests {
		if got := termExitCodeText(tc.code); got != tc.want {
			t.Errorf("termExitCodeText(%d) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestTermHistoryDraftReset(t *testing.T) {
	p := newTestTerminalPane()
	p.recordHistory("first")
	p.recordHistory("second")
	if p.histAt != 2 || p.histDraft != "" {
		t.Fatalf("after recordHistory: histAt = %d histDraft = %q, want 2/\"\"", p.histAt, p.histDraft)
	}

	// Walk up once: the typed text becomes the draft and the newest command is
	// recalled.
	p.input.SetText("draft")
	p.historyPrev()
	if p.input.Text() != "second" || p.histDraft != "draft" {
		t.Fatalf("historyPrev: input = %q draft = %q", p.input.Text(), p.histDraft)
	}
	// Submitting the recalled command (a duplicate of the newest entry) must not
	// leave the draft behind: a later Down would restore a stale line.
	p.input.SetText("")
	p.recordHistory("second")
	if p.histAt != len(p.history) || p.histDraft != "" {
		t.Fatalf("duplicate submit: histAt = %d/%d histDraft = %q, want reset",
			p.histAt, len(p.history), p.histDraft)
	}
	// The same for an empty submit.
	p.histDraft = "stale"
	p.recordHistory("   ")
	if p.histAt != len(p.history) || p.histDraft != "" {
		t.Fatalf("empty submit: histAt = %d histDraft = %q, want reset", p.histAt, p.histDraft)
	}
}

func TestTerminalPaneCwdAndState(t *testing.T) {
	p := newTestTerminalPane()
	if p.Busy() || p.Running() {
		t.Fatal("a fresh pane must not be busy")
	}
	// An empty command is rejected without starting anything.
	if p.Run(nil, "") {
		t.Fatal("Run(nil) = true, want false")
	}
	if p.Run([]string{"  "}, "") {
		t.Fatal("Run(blank) = true, want false")
	}
	if p.RunShell("   ") {
		t.Fatal("RunShell(blank) = true, want false")
	}
	if p.Busy() {
		t.Fatal("a rejected command must not mark the pane busy")
	}
	// With nothing selected and no process there is nothing to copy, so Ctrl+C
	// may clear the pending line.
	if !p.interceptsCtrlC() {
		t.Fatal("idle pane with no selection must intercept Ctrl+C")
	}

	// The typed-command directory is independent of a Run directory and can be
	// changed at any time (the workspace open/close hook does that).
	p.SetCwd(`C:\projects\lumen`)
	if got := p.Cwd(); got != `C:\projects\lumen` {
		t.Fatalf("Cwd = %q, want the value set by SetCwd", got)
	}

	// Reload picks up a settings change for the next command. An empty value
	// means automatic detection (the settings row auto action), not "keep the
	// previous shell".
	p.Reload("powershell.exe")
	if got := p.Shell(); got != "powershell.exe" {
		t.Fatalf("Shell = %q, want powershell.exe", got)
	}
	p.Reload("  ")
	if got := p.Shell(); got == "" {
		t.Fatal("Shell after empty Reload is empty, want automatic detection")
	}
}

func TestTerminalFollowOutputReset(t *testing.T) {
	p := newTestTerminalPane()
	p.follow = true
	p.followOutput = true
	p.scrollBy(-10)
	if p.follow || p.followOutput {
		t.Fatal("scrolling up must stop following, including new output")
	}
	p.scrollToBottom()
	if !p.follow || !p.followOutput {
		t.Fatal("scrolling to the bottom must resume following")
	}
	p.scrollPage(true)
	if p.follow || p.followOutput {
		t.Fatal("PageUp must stop following")
	}
}

func TestTerminalLayoutSmoke(t *testing.T) {
	fixture := testApp(t)
	p := newTerminalPane(fixture)
	p.SetCwd(`C:\projects\lumen`)

	// A long line, a CJK line and an ANSI-coloured line exercise the wrapping
	// and run-splitting paths of the view.
	p.screen.Feed([]byte(strings.Repeat("x", 400) + "\r\n"))
	p.screen.Feed([]byte("中文输出中文输出中文输出\r\n"))
	p.screen.Feed([]byte("\x1b[31mred\x1b[0m plain \x1b[1;32mbold\x1b[0m\r\n"))
	p.screen.Feed([]byte("tail"))
	p.screen.AddSpans(termSpan{text: "exit 0", fg: ansiColors[2], bold: true})

	// Layout must complete without deadlocking on the pane mutex (a mistake that
	// state assertions cannot catch) and must split the long line into rows of
	// the PTY width.
	layoutOnce := func() int {
		t.Helper()
		done := make(chan int, 1)
		go func() {
			ops := new(op.Ops)
			gtx := layout.Context{
				Ops:         ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(320, 240)),
			}
			done <- p.Layout(gtx, fixture).Size.X
		}()
		select {
		case w := <-done:
			return w
		case <-time.After(10 * time.Second):
			t.Fatal("Layout did not return: the pane most likely deadlocked on its mutex")
			return 0
		}
	}

	if w := layoutOnce(); w != 320 {
		t.Fatalf("Layout width = %d, want 320", w)
	}
	// The viewport can hold more cells than the 40 the PTY was told about, so
	// the wrap width is the PTY width.
	p.SetSize(40, 10)
	layoutOnce()
	if p.wrapCols != 40 {
		t.Fatalf("wrapCols = %d, want the PTY width 40", p.wrapCols)
	}
	if p.cellW < 1 {
		t.Fatalf("cellW = %d, want the measured monospace advance", p.cellW)
	}
	// The 400 cell line needs ten rows of its own; the short lines and the
	// prompt/exit notices add a few more.
	if len(p.wrapRows) < 10 {
		t.Fatalf("wrapRows = %d, want the 400 cell line split into several rows", len(p.wrapRows))
	}

	// A PTY wider than the viewport is reduced to the cells the pane can render,
	// so a row is never truncated at the right edge.
	p.SetSize(100, 10)
	layoutOnce()
	if p.wrapCols >= 100 {
		t.Fatalf("wrapCols = %d, want fewer cells than the 100 cell PTY at 320px", p.wrapCols)
	}

	// A narrower PTY width re-wraps from the cache: the same output needs more
	// rows.
	before := len(p.wrapRows)
	p.SetSize(20, 10)
	layoutOnce()
	if p.wrapCols != 20 {
		t.Fatalf("wrapCols after resize = %d, want 20", p.wrapCols)
	}
	if len(p.wrapRows) <= before {
		t.Fatalf("wrapRows after resize = %d, want more than %d", len(p.wrapRows), before)
	}
}

// ---- live end-to-end tests: only run with LUMEN_LIVE=1 ----

// requireLiveTerminal skips the live pane tests unless LUMEN_LIVE is set, the
// same switch the conpty package uses.
func requireLiveTerminal(t *testing.T) {
	t.Helper()
	if os.Getenv("LUMEN_LIVE") == "" {
		t.Skip("set LUMEN_LIVE=1 to run live terminal tests")
	}
}

// runLiveShell starts line and skips the test when ConPTY is unavailable.
func runLiveShell(t *testing.T, p *terminalPane, line string) {
	t.Helper()
	if !p.RunShell(line) {
		p.mu.Lock()
		msg := p.err
		p.mu.Unlock()
		if strings.Contains(msg, "not supported") {
			t.Skipf("ConPTY unavailable: %s", msg)
		}
		t.Fatalf("RunShell(%q) did not start: %s", line, msg)
	}
}

// waitPaneIdle waits until the running command has exited.
func waitPaneIdle(t *testing.T, p *terminalPane, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for p.Busy() {
		if time.Now().After(deadline) {
			t.Fatalf("the command did not finish within %s", timeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitScreenText waits until the scrollback contains want (case insensitively,
// because Windows echoes paths with the casing it resolved).
func waitScreenText(t *testing.T, p *terminalPane, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		p.mu.Lock()
		text := p.screen.Text()
		p.mu.Unlock()
		if strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("scrollback does not contain %q within %s; text: %q", want, timeout, text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLiveTerminalTypedCommandQuoting is the end-to-end regression test for the
// typed command path: quotes the user types must reach cmd.exe unchanged, and
// the pane must run the command in the directory SetCwd selected.
func TestLiveTerminalTypedCommandQuoting(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	defer p.Close()

	dir := t.TempDir()
	p.SetCwd(dir)
	runLiveShell(t, p, "cd")
	waitScreenText(t, p, dir, 30*time.Second)
	waitPaneIdle(t, p, 30*time.Second)

	runLiveShell(t, p, `echo "hi there"`)
	waitScreenText(t, p, `"hi there"`, 30*time.Second)
	waitPaneIdle(t, p, 30*time.Second)
	p.mu.Lock()
	text := p.screen.Text()
	p.mu.Unlock()
	if strings.Contains(text, `\"hi there\"`) {
		t.Fatalf("scrollback %q contains C runtime escaped quotes: the raw command line regressed", text)
	}
}

// TestLiveTerminalExitStatus covers the wait handler: a real exit code is shown,
// and a negative code is not reported as success.
func TestLiveTerminalExitStatus(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	defer p.Close()

	runLiveShell(t, p, "exit -1")
	waitPaneIdle(t, p, 30*time.Second)
	p.mu.Lock()
	exit, text := p.exit, p.screen.Text()
	p.mu.Unlock()
	if !strings.Contains(exit, "-1") {
		t.Fatalf("exit status = %q, want the negative exit code", exit)
	}
	if strings.Contains(exit, "退出码 0") {
		t.Fatalf("exit status = %q, want it not to claim success", exit)
	}
	if !strings.Contains(text, "-1") {
		t.Fatalf("scrollback %q does not report the exit code", text)
	}
}

// TestLiveTerminalRejectsSecondCommand checks that Run reports rejection and
// Busy reports the running process, so callers can skip announcing a run.
func TestLiveTerminalRejectsSecondCommand(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	defer p.Close()

	// ping keeps the child alive while the second command is attempted.
	if !p.Run([]string{"cmd.exe", "/d", "/s", "/c", "ping", "-n", "5", "127.0.0.1"}, "") {
		p.mu.Lock()
		msg := p.err
		p.mu.Unlock()
		if strings.Contains(msg, "not supported") {
			t.Skipf("ConPTY unavailable: %s", msg)
		}
		t.Fatalf("Run(ping) did not start: %s", msg)
	}
	if !p.Busy() {
		t.Fatal("Busy() = false while a child runs")
	}
	if p.RunShell("echo second") {
		t.Fatal("RunShell while busy = true, want false")
	}
	p.Close()
	waitPaneIdle(t, p, 30*time.Second)
}

func TestNewTerminalPaneAutoDetectsShell(t *testing.T) {
	a := &App{settings: Settings{TerminalShell: "cmd.exe"}}
	p := newTerminalPane(a)
	defer p.Close()
	if got := p.Shell(); got == "" {
		t.Fatal("detected shell is empty")
	}
	if p.shellLabel == "" {
		t.Fatal("shell label is empty")
	}
}

func TestParseShellCD(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "a b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := parseShellCD(`cd "a b"`, dir); !ok || got != sub {
		t.Fatalf("quoted cd = %q, %v; want %q", got, ok, sub)
	}
	if got, ok := parseShellCD("cd ..", sub); !ok || got != dir {
		t.Fatalf("parent cd = %q, %v; want %q", got, ok, dir)
	}
	if _, ok := parseShellCD("cd missing-dir", dir); ok {
		t.Fatal("missing directory accepted")
	}
	if _, ok := parseShellCD("echo cd", dir); ok {
		t.Fatal("non-cd command accepted")
	}
}
