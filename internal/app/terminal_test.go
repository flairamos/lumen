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
	p := &terminalPane{
		cols: termDefaultCols,
		rows: termDefaultRows,
	}
	p.shellView = newVTView(p.cols, p.rows)
	p.view = p.shellView
	p.renameInput = newTerminalRenameEditor()
	return p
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

// newLayoutTestPane builds a pane that Layout may exercise without launching a
// real shell: taskOnly panes never auto-start one.
func newLayoutTestPane(a *App) *terminalPane {
	p := newTerminalPane(a)
	p.mu.Lock()
	p.taskOnly = true
	p.mu.Unlock()
	return p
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

func TestTerminalPaneCwdAndState(t *testing.T) {
	p := newTestTerminalPane()
	if p.Busy() || p.Running() {
		t.Fatal("a fresh pane must not be busy")
	}
	// An empty command is rejected without starting anything.
	p.notify = nil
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

	// The one-shot directory is independent of a running shell and can be
	// changed at any time (the workspace open/close hook does that).
	p.SetCwd(`C:\projects\lumen`)
	if got := p.Cwd(); got != `C:\projects\lumen` {
		t.Fatalf("Cwd = %q, want the value set by SetCwd", got)
	}

	// Reload picks up a settings change for the next shell. An empty value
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

func TestTerminalLayoutSmoke(t *testing.T) {
	fixture := testApp(t)
	p := newLayoutTestPane(fixture)
	defer p.Close()
	p.SetCwd(`C:\projects\lumen`)

	// Coloured output, a CJK line and a wide line exercise the run splitting,
	// the theme colour mapping and the cell width measurement.
	p.feedOutput([]byte("\x1b[31mred\x1b[0m plain \x1b[1;32mbold\x1b[0m \x1b[4munder\x1b[0m \x1b[41;37mblock\x1b[0m\r\n"))
	p.feedOutput([]byte("中文输出中文输出中文输出\r\n"))
	p.feedOutput([]byte(strings.Repeat("x", 400) + "\r\n"))
	p.feedOutput([]byte("tail"))

	layoutOnce := func(w, h int) int {
		t.Helper()
		done := make(chan int, 1)
		go func() {
			ops := new(op.Ops)
			gtx := layout.Context{
				Ops:         ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(w, h)),
			}
			done <- p.Layout(gtx, fixture).Size.X
		}()
		select {
		case got := <-done:
			return got
		case <-time.After(10 * time.Second):
			t.Fatal("Layout did not return: the pane most likely deadlocked on its mutex")
			return 0
		}
	}

	if w := layoutOnce(320, 240); w != 320 {
		t.Fatalf("Layout width = %d, want 320", w)
	}
	if p.cellW < 1 {
		t.Fatalf("cellW = %d, want the measured monospace advance", p.cellW)
	}
	if p.cols < 2 || p.rows < 2 {
		t.Fatalf("grid = %dx%d, want a real cell grid", p.cols, p.rows)
	}
	// The VT grid and the pane must agree on the size the PTY is using.
	p.mu.Lock()
	view := p.view
	p.mu.Unlock()
	view.vt.Lock()
	cols, rows := view.vt.Size()
	view.vt.Unlock()
	if cols != p.cols || rows != p.rows {
		t.Fatalf("vt size = %dx%d, pane size = %dx%d", cols, rows, p.cols, p.rows)
	}
	if !strings.Contains(p.gridText(), "red plain bold under block") {
		t.Fatalf("grid text lost output: %q", p.gridText())
	}

	// A resize is applied without a child session immediately.
	layoutOnce(640, 480)
	if p.cols <= cols {
		t.Fatalf("cols after widening = %d, want more than %d", p.cols, cols)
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

// waitPaneIdle waits until the one-shot command has exited.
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

// waitScreenText waits until the visible grid contains want (case
// insensitively, because Windows echoes paths with the casing it resolved).
func waitScreenText(t *testing.T, p *terminalPane, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		text := p.gridText()
		if strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("grid does not contain %q within %s; text: %q", want, timeout, text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLiveTerminalTypedCommandQuoting is the end-to-end regression test for the
// one-shot path: quotes the user types must reach cmd.exe unchanged, and the
// pane must run the command in the directory SetCwd selected.
func TestLiveTerminalTypedCommandQuoting(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	p.Reload("cmd.exe")
	defer p.Close()

	dir := t.TempDir()
	p.SetCwd(dir)
	runLiveShell(t, p, "echo %CD%")
	waitScreenText(t, p, dir, 30*time.Second)
	waitPaneIdle(t, p, 30*time.Second)

	runLiveShell(t, p, `echo "hi there"`)
	waitScreenText(t, p, `"hi there"`, 30*time.Second)
	waitPaneIdle(t, p, 30*time.Second)
	text := p.gridText()
	if strings.Contains(text, `\"hi there\"`) {
		t.Fatalf("grid %q contains C runtime escaped quotes: the raw command line regressed", text)
	}
}

// TestLiveTerminalExitStatus covers the wait handler: a real exit code is shown,
// and a negative code is not reported as success.
func TestLiveTerminalExitStatus(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	p.Reload("cmd.exe")
	defer p.Close()

	runLiveShell(t, p, "exit -1")
	waitPaneIdle(t, p, 30*time.Second)
	p.mu.Lock()
	exit := p.oneShotExit
	p.mu.Unlock()
	text := p.gridText()
	if !strings.Contains(exit, "-1") {
		t.Fatalf("exit status = %q, want the negative exit code", exit)
	}
	if strings.Contains(exit, "代码 0") {
		t.Fatalf("exit status = %q, want it not to claim success", exit)
	}
	_ = text
}

// TestLiveTerminalRejectsSecondCommand checks that Run reports rejection while a
// one-shot is active, so callers can skip announcing a run that never happened.
func TestLiveTerminalRejectsSecondCommand(t *testing.T) {
	requireLiveTerminal(t)
	p := newTerminalPane(nil)
	p.Reload("cmd.exe")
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
		t.Fatal("Busy() = false while a one-shot runs")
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
