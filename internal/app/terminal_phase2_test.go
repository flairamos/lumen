package app

import (
	"image"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"lumen/internal/conpty"
)

// ---- fake PTY -------------------------------------------------------------

// fakePTY is a deterministic ptySession for the resident-shell/one-shot model
// tests. Output is pushed into it and the exit is simulated by finish.
type fakePTY struct {
	pid  int
	mu   sync.Mutex
	out  chan []byte
	done chan struct{}
	once sync.Once

	writes  []string
	resizes [][2]int
}

func newFakePTY(pid int) *fakePTY {
	return &fakePTY{
		pid:  pid,
		out:  make(chan []byte, 64),
		done: make(chan struct{}),
	}
}

func (f *fakePTY) Read(p []byte) (int, error) {
	select {
	case <-f.done:
		return 0, io.EOF
	case data := <-f.out:
		return copy(p, data), nil
	}
}

func (f *fakePTY) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.writes = append(f.writes, string(p))
	f.mu.Unlock()
	return len(p), nil
}

func (f *fakePTY) Resize(cols, rows int) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, [2]int{cols, rows})
	f.mu.Unlock()
	return nil
}

func (f *fakePTY) Wait() error {
	<-f.done
	return nil
}

func (f *fakePTY) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}

func (f *fakePTY) Pid() int { return f.pid }

// emit pushes output bytes as if the child had written them.
func (f *fakePTY) emit(s string) { f.out <- []byte(s) }

// finish simulates a clean process exit.
func (f *fakePTY) finish() { f.once.Do(func() { close(f.done) }) }

// lastWrite returns the bytes written to the child so far.
func (f *fakePTY) lastWrite() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.writes, "")
}

// startRecord is one terminalStart invocation.
type startRecord struct {
	cfg conpty.Config
	pty *fakePTY
}

// recorder stubs terminalStart for the duration of a test.
type recorder struct {
	mu     sync.Mutex
	starts []startRecord
}

func stubTerminalStart(t *testing.T) *recorder {
	t.Helper()
	old := terminalStart
	r := &recorder{}
	terminalStart = func(cfg conpty.Config) (ptySession, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		pty := newFakePTY(len(r.starts) + 1)
		r.starts = append(r.starts, startRecord{cfg: cfg, pty: pty})
		return pty, nil
	}
	t.Cleanup(func() { terminalStart = old })
	return r
}

func (r *recorder) sessions() []startRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]startRecord(nil), r.starts...)
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func envHas(env []string, want string) bool {
	for _, kv := range env {
		if kv == want {
			return true
		}
	}
	return false
}

// ---- T1: resident shell lifecycle ----------------------------------------

func TestResidentShellStartsOnce(t *testing.T) {
	fixture := testApp(t)
	fixture.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)

	p := newTerminalPane(fixture)
	defer p.Close()
	p.SetCwd(`C:\projects\lumen`)

	p.Layout(headlessContext(800, 500), fixture)
	p.Layout(headlessContext(800, 500), fixture)
	p.EnsureShell()

	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d, want exactly 1", len(sessions))
	}
	cfg := sessions[0].cfg
	if len(cfg.Command) != 1 || cfg.Command[0] != "cmd.exe" {
		t.Fatalf("shell command = %v, want [cmd.exe]", cfg.Command)
	}
	if cfg.CommandLine != "" {
		t.Fatalf("resident shell used a one-shot command line %q", cfg.CommandLine)
	}
	if cfg.Cwd != `C:\projects\lumen` {
		t.Fatalf("shell cwd = %q", cfg.Cwd)
	}
	if cfg.Cols < 2 || cfg.Rows < 2 {
		t.Fatalf("shell size = %dx%d, want the laid-out grid size", cfg.Cols, cfg.Rows)
	}
	if !envHas(cfg.Env, "TERM=xterm-256color") || !envHas(cfg.Env, "COLORTERM=truecolor") {
		t.Fatalf("shell env is missing TERM/COLORTERM: %v", cfg.Env)
	}
	if len(cfg.Env) < 2 {
		t.Fatalf("shell env was not merged with the parent environment: %v", cfg.Env)
	}
	if !p.ShellRunning() {
		t.Fatal("pane does not report the resident shell as running")
	}

	// Output from the resident shell reaches the cell grid.
	sessions[0].pty.emit("PS C:\\projects\\lumen> ")
	waitUntil(t, "shell prompt on the grid", func() bool {
		return strings.Contains(p.gridText(), "PS C:")
	})
	if got := p.Title(); got != "lumen — cmd.exe" {
		t.Fatalf("title = %q, want the directory/shell fallback", got)
	}
}

func TestResidentShellEnvMergesParent(t *testing.T) {
	fixture := testApp(t)
	fixture.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(fixture)
	defer p.Close()
	p.Layout(headlessContext(640, 400), fixture)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	// The parent's PATH has to survive: programs spawned by the shell need it.
	foundPath := false
	for _, kv := range sessions[0].cfg.Env {
		if strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
			foundPath = true
			break
		}
	}
	if !foundPath {
		t.Fatal("PATH missing from the shell environment")
	}
	if !envHas(sessions[0].cfg.Env, "TERM=xterm-256color") {
		t.Fatal("TERM missing from the shell environment")
	}
}

// ---- T1: one-shot runs serialize with the resident shell -----------------

func TestOneShotDoesNotKillResidentShell(t *testing.T) {
	fixture := testApp(t)
	fixture.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)

	p := newTerminalPane(fixture)
	defer p.Close()
	p.SetCwd(`C:\repo`)
	p.Layout(headlessContext(800, 500), fixture)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d, want 1", len(sessions))
	}
	shell := sessions[0].pty
	shellView := activeView(p)

	if !p.Run([]string{"cmd.exe", "/c", "echo hi"}, "") {
		p.mu.Lock()
		msg := p.err
		p.mu.Unlock()
		t.Fatalf("one-shot did not start: %s", msg)
	}
	sessions = rec.sessions()
	if len(sessions) != 2 {
		t.Fatalf("starts after one-shot = %d, want 2", len(sessions))
	}
	if got := activeView(p); got == shellView {
		t.Fatal("the one-shot did not get its own grid")
	}
	one := sessions[1].pty
	one.emit("hi\r\n")
	waitUntil(t, "one-shot output", func() bool {
		return strings.Contains(p.gridText(), "hi")
	})
	if !p.ShellRunning() {
		t.Fatal("the resident shell was killed by the one-shot run")
	}
	if !p.Busy() {
		t.Fatal("Busy = false while the one-shot runs")
	}
	// A second one-shot is rejected, not silently queued over the first.
	if p.Run([]string{"cmd.exe", "/c", "echo second"}, "") {
		t.Fatal("second one-shot accepted while one is running")
	}

	// The one-shot exits; the shell grid comes back and keeps receiving output.
	one.finish()
	waitUntil(t, "one-shot exit", func() bool { return !p.Busy() })
	waitUntil(t, "shell grid restored", func() bool { return activeView(p) == shellView })
	if !p.ShellRunning() {
		t.Fatal("the resident shell was killed when the one-shot exited")
	}
	shell.emit("PS C:\\repo> ")
	waitUntil(t, "shell output after the one-shot", func() bool {
		return strings.Contains(p.gridText(), "PS C:")
	})
	if p.Pid() == 0 {
		t.Fatal("Pid = 0 while the resident shell runs")
	}
}

func TestResidentShellExitKeepsPane(t *testing.T) {
	fixture := testApp(t)
	fixture.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)

	p := newTerminalPane(fixture)
	defer p.Close()
	p.Layout(headlessContext(800, 500), fixture)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	sessions[0].pty.finish()
	waitUntil(t, "shell exit", func() bool { return p.ShellExited() })
	if got := p.Title(); !strings.Contains(got, "已退出") {
		t.Fatalf("title after shell exit = %q, want the exited suffix", got)
	}
	// Layout must not silently restart an exited shell.
	p.Layout(headlessContext(800, 500), fixture)
	if got := len(rec.sessions()); got != 1 {
		t.Fatalf("shell restarted automatically after exit (starts=%d)", got)
	}
	// The explicit Restart action starts a fresh shell.
	if !p.RestartShell() {
		t.Fatal("RestartShell failed")
	}
	if got := len(rec.sessions()); got != 2 {
		t.Fatalf("starts after restart = %d, want 2", got)
	}
	if !p.ShellRunning() {
		t.Fatal("restarted shell is not running")
	}
}

// ---- live resident-shell test (requires ConPTY) --------------------------

func TestLiveResidentShell(t *testing.T) {
	requireLiveTerminal(t)
	a := testApp(t)
	// Use the real ConPTY here: this exercises the resident-shell path end to
	// end (start, render banner/prompt, type a command, keep the session).
	old := terminalStart
	terminalStart = func(cfg conpty.Config) (ptySession, error) { return conpty.Start(cfg) }
	t.Cleanup(func() { terminalStart = old })

	p := newTerminalPane(a)
	defer p.Close()
	dir := t.TempDir()
	p.SetCwd(dir)
	p.Layout(headlessContext(900, 620), a)
	if !p.ShellRunning() {
		p.mu.Lock()
		msg := p.err
		p.mu.Unlock()
		t.Skipf("ConPTY unavailable: %s", msg)
	}
	waitUntil(t, "shell banner or prompt", func() bool {
		return strings.TrimSpace(p.gridText()) != ""
	})
	// Ctrl-free typing path: Send writes to the visible session like keystrokes.
	p.Send("echo lumen-live-marker\r")
	waitUntil(t, "typed command output", func() bool {
		return strings.Contains(p.gridText(), "lumen-live-marker")
	})
	if got := p.Title(); !strings.Contains(got, "cmd.exe") && !strings.Contains(got, "PowerShell") {
		t.Fatalf("title = %q, want a shell label fallback", got)
	}
}

// ---- T2/T6: sizing and paste helpers ------------------------------------

func TestVTDimensionSync(t *testing.T) {
	inner := image.Rect(10, 4, 810, 484)
	cols, rows := vtDimensions(inner, 8, 16)
	if cols != 100 || rows != 30 {
		t.Fatalf("vtDimensions = %dx%d, want 100x30", cols, rows)
	}
	// Degenerate viewports still produce a legal 1x1 grid.
	if cols, rows := vtDimensions(image.Rect(0, 0, 1, 1), 8, 16); cols != 1 || rows != 1 {
		t.Fatalf("tiny vtDimensions = %dx%d, want 1x1", cols, rows)
	}
	if cols, rows := vtDimensions(image.Rect(0, 0, 64, 64), 0, 0); cols != 64 || rows != 64 {
		t.Fatalf("zero-metric vtDimensions = %dx%d, want 64x64", cols, rows)
	}
}

func TestNormalizePaste(t *testing.T) {
	if got := normalizePaste("a\r\nb\nc", false); got != "a\rb\rc" {
		t.Fatalf("normalized paste = %q, want CR line endings", got)
	}
	if got := normalizePaste("a\n", true); got != "\x1b[200~a\n\x1b[201~" {
		t.Fatalf("bracketed paste = %q", got)
	}
	if got := normalizePaste("a\x00b", false); got != "ab" {
		t.Fatalf("NUL not stripped: %q", got)
	}
	if got := normalizePaste("", false); got != "" {
		t.Fatalf("empty paste = %q", got)
	}
}

func TestPasteGoesToVisibleSession(t *testing.T) {
	fixture := testApp(t)
	fixture.settings.TerminalShell = "cmd.exe"
	rec := stubTerminalStart(t)
	p := newTerminalPane(fixture)
	defer p.Close()
	p.Layout(headlessContext(800, 500), fixture)
	sessions := rec.sessions()
	if len(sessions) != 1 {
		t.Fatalf("shell starts = %d", len(sessions))
	}
	p.feedOutput([]byte("\x1b[?2004h")) // bracketed paste mode on
	p.pasteText("one\ntwo")
	waitUntil(t, "paste write", func() bool {
		return strings.Contains(sessions[0].pty.lastWrite(), "\x1b[200~one\ntwo\x1b[201~")
	})
}
