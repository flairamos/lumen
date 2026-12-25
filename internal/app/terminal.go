package app

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"lumen/internal/conpty"
)

// Terminal pane metrics, in dp, and the timers that shape its behaviour.
const (
	// terminalPad* is the breathing room around the cell grid. The grid is
	// sized from the area that is left after the padding, so the PTY and the
	// painted cells stay in sync.
	terminalPadDp    = 10
	terminalPadTopDp = 4

	termDefaultCols = 100
	termDefaultRows = 30

	// terminalResizeDebounce coalesces the resize storms a window drag
	// produces. Resizing ConPTY reflows the child's screen, so doing it on
	// every intermediate pixel would make dragging visibly stutter.
	terminalResizeDebounce = 120 * time.Millisecond

	// cursorBlinkPeriod is the on (or off) phase of the block cursor, the same
	// cadence Windows Terminal uses.
	cursorBlinkPeriod = 530 * time.Millisecond
)

// terminalFace extends the project's monospace stack with CJK families. The
// plain mono stack resolves Han text to a Traditional-Chinese system face that
// lacks simplified-only glyphs (进, 码, 输, 车, ...).
var terminalFace = font.Typeface(string(monoFace) + ", Microsoft YaHei UI, Microsoft YaHei, SimSun, Noto Sans CJK SC, monospace")

// terminalMonoFont is the monospace font used for terminal output.
func terminalMonoFont() font.Font { return font.Font{Typeface: terminalFace} }

// ptySession is the subset of a ConPTY session the pane needs. It is an
// interface so the resident-shell and one-shot lifecycles can be tested
// without launching a real process.
type ptySession interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	Wait() error
	Close() error
	Pid() int
}

// terminalStart launches a child process. Tests replace it to exercise the
// session model without ConPTY; production code uses conpty.Start.
var terminalStart = func(cfg conpty.Config) (ptySession, error) {
	return conpty.Start(cfg)
}

// terminalUID gives every pane a stable identity for overlay clickable ids, so
// two terminal tabs never share a menu/rename editor.
var terminalUID atomic.Int64

// terminalPane is the built-in terminal: one resident interactive shell per
// tab, rendered from a VT cell grid.
//
// The pane is owned by the UI goroutine (Layout, Run, RunShell, Focus, Close),
// while the per-session output read loops guard all shared state with mu.
type terminalPane struct {
	mu sync.Mutex

	// app is the owning application. The pane needs it to rebuild the render
	// model when the text is extracted (the copied text must be exactly what
	// the screen shows). It may be nil in tests.
	app *App

	uid      int64
	notify   func() // invalidates the window; nil-safe
	closed   bool
	taskOnly bool // created for a one-shot task run: never auto-starts a shell

	shell      string // configured shell (may be empty before detection)
	shellLabel string
	cwd        string // directory one-shot runs start in; future shells use it

	// Grid size. wantCols/wantRows hold a debounced resize that has not been
	// applied to the VT/ConPTY yet.
	cols, rows  int
	wantCols    int
	wantRows    int
	resizeTimer *time.Timer

	// shellView/oneshotView are independent grids: a one-shot task must not
	// destroy the interactive shell's screen, and the shell's output keeps
	// arriving while the task owns the visible grid.
	shellView   *vtView
	oneshotView *vtView
	view        *vtView // the grid currently painted

	shellSession  ptySession
	shellStarted  bool // an auto-start was attempted; never retried silently
	shellStarting bool
	shellExited   bool

	oneshot         ptySession
	oneshotStarting bool
	oneshotRunning  bool
	oneShotExit     string

	hadSession bool // any child ever ran in this pane

	err       string
	notice    string // transient overlay message (startup failure, exit ...)
	noticeErr bool

	// Focus and cursor blinking.
	vtKeyTag    eventTag
	vtWantFocus bool
	blinkOn     bool
	blinkStop   chan struct{}
	blinkEpoch  uint64
	blinkStart  time.Time
	lastLayout  time.Time

	// pendingAltText suppresses the EditEvent Windows synthesizes for an
	// Alt+letter chord after vtKeySequence already sent the ESC-prefixed form.
	pendingAltText rune
	pendingAltAt   time.Time

	// Selection in grid coordinates (column, row).
	selAnchor, selCursor   termPos
	selActive, selDragging bool

	// Tab context menu and inline rename state. It lives on the pane so the
	// callbacks can snapshot the pane's paths and titles without touching App.
	tabTag      eventTag
	tabMenu     bool
	tabMenuX    int
	tabMenuY    int
	tabMenuAt   time.Time
	renaming    bool
	renameInput widget.Editor
	customTitle string

	fontSize     unit.Sp
	cellW        int
	cellMetric   unit.Metric
	cellFontSize unit.Sp

	colText, colDim, colErr, colOk, colAccent color.NRGBA
}

// newTerminalPane builds an idle terminal pane for a. The shell is only
// launched later, when the pane first becomes visible (see Layout/EnsureShell).
func newTerminalPane(a *App) *terminalPane {
	t := &terminalPane{
		uid:       terminalUID.Add(1),
		app:       a,
		cols:      termDefaultCols,
		rows:      termDefaultRows,
		fontSize:  unit.Sp(12.5),
		colText:   color.NRGBA{R: 0xe2, G: 0xe6, B: 0xee, A: 0xff},
		colDim:    color.NRGBA{R: 0x99, G: 0xa2, B: 0xb4, A: 0xff},
		colErr:    color.NRGBA{R: 0xef, G: 0x6b, B: 0x73, A: 0xff},
		colOk:     color.NRGBA{R: 0x6e, G: 0xcb, B: 0x8e, A: 0xff},
		colAccent: color.NRGBA{R: 0xf0, G: 0xb0, B: 0x3c, A: 0xff},
	}
	t.shellView = newVTView(t.cols, t.rows)
	t.view = t.shellView
	t.renameInput = newTerminalRenameEditor()
	if a != nil {
		t.notify = a.invalidateWindow
		shell, label := resolveTerminalShell(a.settings.TerminalShell)
		t.shell = shell
		t.shellLabel = label
		if msg := invalidShellSetting(a.settings.TerminalShell); msg != "" {
			a.status = msg
		}
		if a.root != "" {
			t.cwd = a.root
		}
		if a.settings.FontSize > 0 {
			// Terminal text is a touch smaller than the editor text.
			t.fontSize = unit.Sp(float32(a.settings.FontSize) - 0.5)
		}
		t.applyThemeLocked(a)
	}
	if t.shell == "" {
		t.shell = "cmd.exe"
	}
	if t.shellLabel == "" {
		t.shellLabel = shellDisplayName(t.shell)
	}
	return t
}

// Focus asks the pane to take keyboard focus on the next frame.
func (t *terminalPane) Focus() {
	t.mu.Lock()
	t.vtWantFocus = true
	t.mu.Unlock()
	t.invalidate()
}

// SetCwd changes the directory future one-shot runs and shells start in. A
// resident shell keeps its own current directory (the user owns it).
func (t *terminalPane) SetCwd(dir string) {
	t.mu.Lock()
	t.cwd = strings.TrimSpace(dir)
	t.mu.Unlock()
}

// Cwd returns the directory one-shot runs start in.
func (t *terminalPane) Cwd() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cwd
}

// Reload re-reads the configured shell. It only affects shells started later;
// an already running interactive shell is left alone (the user's session is
// more valuable than the setting).
func (t *terminalPane) Reload(shell string) {
	shell, label := resolveTerminalShell(shell)
	t.mu.Lock()
	t.shell = shell
	t.shellLabel = label
	t.mu.Unlock()
}

// resolveTerminalShell applies the shell priority: LUMEN_SHELL, then the user
// setting (terminalShell), then automatic detection (powershell.exe, pwsh.exe,
// Git Bash, cmd.exe). Both explicit candidates go through
// normalizeTerminalShell, and the detection behind them never reads the
// environment, so neither an environment variable nor a hand-edited settings
// file can make Lumen launch an arbitrary executable.
func resolveTerminalShell(setting string) (shell, label string) {
	if env := normalizeTerminalShell(os.Getenv("LUMEN_SHELL")); env != "" {
		return env, shellDisplayName(env)
	}
	if setting = normalizeTerminalShell(setting); setting != "" {
		return setting, shellDisplayName(setting)
	}
	return detectDefaultShell()
}

// SetShell pins this pane to an explicit shell picked for it alone. The global
// default and LUMEN_SHELL are deliberately not consulted: the choice belongs to
// this terminal, not to the workspace. It must be called before the pane starts
// its child. The value is validated like every other shell configuration, so
// this path cannot be used to skip the check; an invalid one leaves the pane on
// its current shell.
func (t *terminalPane) SetShell(shell string) {
	shell = normalizeTerminalShell(shell)
	if shell == "" {
		return
	}
	t.mu.Lock()
	t.shell = shell
	t.shellLabel = shellDisplayName(shell)
	t.mu.Unlock()
}

// ShellDisplay is the short label shown in the UI (Git Bash, PowerShell,
// cmd.exe) instead of a full installation path.
func (t *terminalPane) ShellDisplay() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shellLabel != "" {
		return t.shellLabel
	}
	return shellDisplayName(t.effectiveShellLocked())
}

// Shell returns the configured shell.
func (t *terminalPane) Shell() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.effectiveShellLocked()
}

// effectiveShellLocked returns the configured shell or its default. mu must be
// held.
func (t *terminalPane) effectiveShellLocked() string {
	if t.shell == "" {
		return "cmd.exe"
	}
	return t.shell
}

// ShellRunning reports whether the resident interactive shell is alive.
func (t *terminalPane) ShellRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shellSession != nil
}

// ShellExited reports whether the resident shell has been started at least
// once and is no longer running.
func (t *terminalPane) ShellExited() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shellExited && t.shellSession == nil && !t.shellStarting
}

// Running reports whether any child process is currently alive.
func (t *terminalPane) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shellSession != nil || t.oneshot != nil
}

// Busy reports whether a one-shot command is running or starting. The resident
// shell does not count: it is idle most of the time and must never make the
// pane look "busy" to task scheduling.
func (t *terminalPane) Busy() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.oneshotRunning || t.oneshotStarting
}

// Pid returns the process id of the visible child, or zero.
func (t *terminalPane) Pid() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.oneshot != nil {
		return t.oneshot.Pid()
	}
	if t.shellSession != nil {
		return t.shellSession.Pid()
	}
	return 0
}

// EnsureShell starts the resident interactive shell exactly once, the first
// time the pane is visible. A shell the user exited is not restarted silently:
// the tab stays with its "(已退出)" state and offers a Restart action.
func (t *terminalPane) EnsureShell() {
	t.mu.Lock()
	if t.closed || t.taskOnly || t.shellStarted || t.shellStarting || t.hadSession {
		t.mu.Unlock()
		return
	}
	t.shellStarted = true
	t.mu.Unlock()
	t.startShell(false)
}

// StartShell forces a new resident shell, replacing a running one. It is the
// explicit user action behind the tab's Restart menu entry. A running one-shot
// task owns the visible grid: restarting would hijack its output, so it is
// rejected instead (the task pane offers Restart only once the task exited).
func (t *terminalPane) StartShell() bool {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return false
	}
	if t.oneshot != nil || t.oneshotStarting {
		t.mu.Unlock()
		t.setNotice(trText("terminal: 已有进程在运行"), true)
		return false
	}
	old := t.shellSession
	t.shellSession = nil
	t.shellStarting = false
	t.shellStarted = false
	t.shellExited = false
	t.taskOnly = false
	t.mu.Unlock()
	if old != nil {
		go func() { _ = old.Close() }()
	}
	return t.startShell(true)
}

// RestartShell is StartShell under the name the tab menu uses.
func (t *terminalPane) RestartShell() bool { return t.StartShell() }

// startShell launches the resident interactive shell. reset selects a fresh
// grid (restart) instead of reusing the existing one.
func (t *terminalPane) startShell(reset bool) bool {
	t.mu.Lock()
	if t.closed || t.shellSession != nil || t.shellStarting {
		t.mu.Unlock()
		return false
	}
	t.shellStarting = true
	cols, rows := t.startSizeLocked()
	if reset || t.shellView == nil {
		t.shellView = newVTView(cols, rows)
	} else {
		t.shellView.resize(cols, rows)
	}
	view := t.shellView
	t.view = view
	t.shellExited = false
	t.notice = ""
	t.noticeErr = false
	cwd := t.cwd
	shell := t.effectiveShellLocked()
	t.mu.Unlock()

	sess, err := terminalStart(conpty.Config{
		Command: []string{shell},
		Cwd:     cwd,
		Cols:    cols,
		Rows:    rows,
		Env:     terminalEnv(),
	})

	t.mu.Lock()
	t.shellStarting = false
	if err != nil {
		t.err = err.Error()
		t.notice = trText("[终端启动失败] ") + err.Error()
		t.noticeErr = true
		t.shellExited = true
		// The pane counts as "used" even though the child never started:
		// without it the "restart" entry is missing from the context menu and
		// the pane is stuck on the failure notice for the rest of the session.
		t.hadSession = true
		t.mu.Unlock()
		t.invalidate()
		return false
	}
	if t.closed {
		t.mu.Unlock()
		go func() { _ = sess.Close() }()
		return false
	}
	t.shellSession = sess
	t.shellStarted = true
	t.hadSession = true
	t.err = ""
	t.vtWantFocus = true
	t.mu.Unlock()
	go t.readLoop(sess, view, true)
	t.invalidate()
	return true
}

// Run starts argv as a one-shot command in cwd (empty keeps the pane's working
// directory). The resident shell is not touched: the one-shot gets its own grid
// and the shell's screen is restored when it exits.
func (t *terminalPane) Run(argv []string, cwd string) bool {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		t.setNotice(trText("terminal: 命令为空"), true)
		return false
	}
	return t.startOneShot(argv, cwd, "")
}

// RunShell runs line with the configured shell as a one-shot `shell /c line`.
//
// It stays available for tasks/debug/tests and never replaces the resident
// shell. The line is passed as a raw command line (conpty.Config.CommandLine)
// because shells parse their own command line; argv quoting would corrupt
// `echo "hi there"`.
func (t *terminalPane) RunShell(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	if target, ok := parseShellCD(line, t.Cwd()); ok {
		// A line-oriented one-shot starts a fresh process per command; intercept
		// a bare `cd` so the next one-shot runs in the chosen directory instead
		// of silently resetting to the workspace root.
		t.mu.Lock()
		t.cwd = target
		t.mu.Unlock()
		return true
	}
	shell := t.Shell()
	return t.startOneShot([]string{shell}, "", conpty.ShellCommandLine(shell, line))
}

// startOneShot launches a foreground one-shot session in its own grid.
func (t *terminalPane) startOneShot(argv []string, cwd, rawLine string) bool {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.setNotice(trText("terminal: 终端已关闭"), true)
		return false
	}
	if t.oneshot != nil || t.oneshotStarting || t.shellStarting {
		t.mu.Unlock()
		t.setNotice(trText("terminal: 已有进程在运行"), true)
		return false
	}
	if cwd == "" {
		cwd = t.cwd
	}
	cols, rows := t.startSizeLocked()
	view := newVTView(cols, rows)
	t.oneshotView = view
	t.view = view
	t.oneshotStarting = true
	t.oneShotExit = ""
	t.notice = ""
	t.noticeErr = false
	t.mu.Unlock()

	sess, err := terminalStart(conpty.Config{
		Command:     argv,
		CommandLine: rawLine,
		Cwd:         cwd,
		Cols:        cols,
		Rows:        rows,
		Env:         terminalEnv(),
	})

	t.mu.Lock()
	t.oneshotStarting = false
	if err != nil {
		if t.view == view {
			t.view = t.shellView
		}
		t.oneshotView = nil
		t.err = err.Error()
		t.notice = trText("[命令启动失败] ") + err.Error()
		t.noticeErr = true
		t.mu.Unlock()
		t.invalidate()
		return false
	}
	if t.closed {
		t.mu.Unlock()
		go func() { _ = sess.Close() }()
		return false
	}
	t.oneshot = sess
	t.oneshotRunning = true
	t.hadSession = true
	t.err = ""
	t.mu.Unlock()
	go t.readLoop(sess, view, false)
	t.invalidate()
	return true
}

// Send writes text to the visible child exactly as if it had been typed.
func (t *terminalPane) Send(text string) {
	if text == "" {
		return
	}
	if err := t.writeVisible([]byte(text)); err != nil {
		t.setNotice("terminal: "+err.Error(), true)
	}
}

// writeVisible writes bytes to the session that currently owns the grid.
func (t *terminalPane) writeVisible(p []byte) error {
	t.mu.Lock()
	sess := t.visibleSessionLocked()
	t.mu.Unlock()
	if sess == nil {
		return errNoSession
	}
	_, err := sess.Write(p)
	return err
}

// visibleSessionLocked returns the session the user is interacting with: the
// one-shot while it owns the grid, otherwise the resident shell. mu must be
// held.
func (t *terminalPane) visibleSessionLocked() ptySession {
	if t.oneshot != nil {
		return t.oneshot
	}
	return t.shellSession
}

var errNoSession = errors.New("没有正在运行的进程")

// Close terminates every child process and the cursor blink timer.
func (t *terminalPane) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	shell := t.shellSession
	t.shellSession = nil
	one := t.oneshot
	t.oneshot = nil
	t.oneshotRunning = false
	if t.resizeTimer != nil {
		t.resizeTimer.Stop()
		t.resizeTimer = nil
	}
	if t.blinkStop != nil {
		close(t.blinkStop)
		t.blinkStop = nil
	}
	t.blinkOn = false
	t.mu.Unlock()
	for _, sess := range []ptySession{shell, one} {
		if sess != nil {
			// Close may wait out the ConPTY grace period for a wedged child;
			// run it in the background so closing a tab never freezes a frame.
			go func(s ptySession) { _ = s.Close() }(sess)
		}
	}
}

// SetSize applies a new cell grid size. The parent may call it every frame; a
// size the pane already has is ignored and a resize while a child runs is
// debounced (see terminalResizeDebounce).
func (t *terminalPane) SetSize(cols, rows int) {
	t.resizeGrid(cols, rows, true)
}

// resizeGrid records want and either applies it immediately (idle pane) or
// after the debounce window.
func (t *terminalPane) resizeGrid(cols, rows int, force bool) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if cols == t.cols && rows == t.rows && t.wantCols == 0 {
		t.mu.Unlock()
		return
	}
	if cols == t.wantCols && rows == t.wantRows && !force {
		t.mu.Unlock()
		return
	}
	t.wantCols, t.wantRows = cols, rows
	busy := t.shellSession != nil || t.oneshot != nil || t.shellStarting || t.oneshotStarting
	if !busy {
		t.applySizeLocked(cols, rows)
		t.mu.Unlock()
		return
	}
	if t.resizeTimer != nil {
		t.resizeTimer.Stop()
	}
	t.resizeTimer = time.AfterFunc(terminalResizeDebounce, t.applyPendingSize)
	t.mu.Unlock()
}

// applyPendingSize runs on the debounce timer. It resizes the grid first and
// the live sessions afterwards, so the emulator already parses the child's
// reflowed output at the new width. The pane mutex is held across both steps:
// the read loop needs the same mutex before it feeds, so no output can slip in
// between the two resizes. A real resize failure rolls the grid back, keeps the
// pending size and re-arms the timer to retry; ErrClosed/ErrUnsupported (a
// session that went away or a platform without resize) are not failures and
// are ignored.
func (t *terminalPane) applyPendingSize() {
	t.mu.Lock()
	cols, rows := t.wantCols, t.wantRows
	if t.closed || cols == 0 || rows == 0 {
		t.mu.Unlock()
		return
	}
	var sessions []ptySession
	if t.shellSession != nil {
		sessions = append(sessions, t.shellSession)
	}
	if t.oneshot != nil {
		sessions = append(sessions, t.oneshot)
	}
	oldCols, oldRows := t.cols, t.rows

	t.applySizeLocked(cols, rows)
	failure := ""
	var resized []ptySession
	for _, sess := range sessions {
		if err := sess.Resize(cols, rows); err != nil {
			if errors.Is(err, conpty.ErrClosed) || errors.Is(err, conpty.ErrUnsupported) {
				continue
			}
			failure = "terminal: " + err.Error()
			break
		}
		resized = append(resized, sess)
	}
	if failure != "" {
		// The PTY could not take the new size yet; roll back the grid and every
		// session already resized before the failure, keep the pending size and
		// retry after the debounce window instead of desyncing grid and child.
		for i := len(resized) - 1; i >= 0; i-- {
			_ = resized[i].Resize(oldCols, oldRows)
		}
		t.applySizeLocked(oldCols, oldRows)
		t.wantCols, t.wantRows = cols, rows
		if t.resizeTimer == nil {
			t.resizeTimer = time.AfterFunc(terminalResizeDebounce, t.applyPendingSize)
		}
		t.mu.Unlock()
		t.setNotice(failure, false)
		return
	}
	t.mu.Unlock()
	t.invalidate()
}

// applySizeLocked updates the applied size and every live grid. mu must be
// held.
func (t *terminalPane) applySizeLocked(cols, rows int) {
	t.cols, t.rows = cols, rows
	t.wantCols, t.wantRows = 0, 0
	if t.resizeTimer != nil {
		t.resizeTimer.Stop()
		t.resizeTimer = nil
	}
	if t.shellView != nil {
		t.shellView.resize(cols, rows)
	}
	if t.oneshotView != nil {
		t.oneshotView.resize(cols, rows)
	}
}

// startSizeLocked returns the size a new session should start at: a pending
// resize wins, because the PTY should start at the size the pane will paint.
func (t *terminalPane) startSizeLocked() (int, int) {
	if t.wantCols > 0 && t.wantRows > 0 {
		return t.wantCols, t.wantRows
	}
	return t.cols, t.rows
}

// readLoop drains one pseudo console until EOF and records the exit status.
func (t *terminalPane) readLoop(sess ptySession, view *vtView, resident bool) {
	buf := make([]byte, 8192)
	for {
		n, err := sess.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.feedLocked(view, buf[:n])
			responses := append([]byte(nil), view.responses...)
			view.responses = view.responses[:0]
			t.mu.Unlock()
			if len(responses) > 0 {
				_, _ = sess.Write(responses)
			}
			t.invalidate()
		}
		if err != nil {
			break
		}
	}
	waitErr := sess.Wait()
	msg, isErr := termWaitMessage(waitErr)

	t.mu.Lock()
	if resident {
		if t.shellSession == sess {
			t.shellSession = nil
			t.shellExited = true
			t.notice = msg
			t.noticeErr = isErr
			if t.view == view {
				t.view = t.shellView
			}
		}
	} else if t.oneshot == sess {
		t.oneshot = nil
		t.oneshotRunning = false
		t.oneShotExit = msg
		if t.shellSession != nil {
			// The interactive shell is still alive: hand the grid back to it.
			if t.view == view {
				t.view = t.shellView
			}
			t.notice = ""
			t.noticeErr = false
		} else {
			// A task-only pane keeps showing the task output (the user needs to
			// read test results); only an explicit Restart turns it into a shell.
			t.notice = msg
			t.noticeErr = isErr
		}
	}
	t.mu.Unlock()
	t.invalidate()
	_ = sess.Close()
}

// termWaitMessage formats a session exit for the tab/notice UI. The bool is
// true when the process failed (a non-zero code or an unknown wait error).
func termWaitMessage(waitErr error) (msg string, isErr bool) {
	var exitErr *conpty.ExitError
	switch {
	case errors.As(waitErr, &exitErr):
		code := termExitCodeText(exitErr.Code)
		if exitErr.Code == 0 {
			return trText("[进程已退出]"), false
		}
		return trText("[进程已退出，代码 ") + code + "]", true
	case waitErr != nil:
		return trText("[进程已退出，状态未知] ") + waitErr.Error(), true
	default:
		return trText("[进程已退出]"), false
	}
}

// feedOutput feeds raw PTY bytes into the visible grid. It exists for tests and
// for code paths that synthesize output; the read loops use feedLocked.
func (t *terminalPane) feedOutput(data []byte) {
	t.mu.Lock()
	view := t.view
	if view == nil {
		view = t.shellView
	}
	t.feedLocked(view, data)
	t.mu.Unlock()
	t.invalidate()
}

// feedLocked parses one PTY chunk into view. mu must be held.
func (t *terminalPane) feedLocked(view *vtView, data []byte) {
	if view == nil || len(data) == 0 {
		return
	}
	view.feed(data)
	if view.vtAlt() {
		// A full-screen program owns the keyboard: make sure it gets focus even
		// when it was started by a background command.
		t.vtWantFocus = true
	}
}

// vtResponseWriter collects cursor-position/device-attribute replies from the
// VT parser. The read loop writes them back to the child after releasing the
// pane mutex.
type vtResponseWriter struct{ view *vtView }

func (w vtResponseWriter) Write(p []byte) (int, error) {
	w.view.responses = append(w.view.responses, p...)
	return len(p), nil
}

// splitIncompleteUTF8 holds back a trailing, unfinished UTF-8 sequence so
// vt10x does not decode each 8 KB PTY read independently. Without this, a CJK
// or emoji character split across reads turns into U+FFFD.
func splitIncompleteUTF8(data []byte) (complete, incomplete []byte) {
	if len(data) == 0 {
		return data, nil
	}
	// Find the start of the trailing continuation-byte run (at most 3 bytes).
	i := len(data) - 1
	for i >= 0 && len(data)-1-i < 3 && data[i]&0xC0 == 0x80 {
		i--
	}
	if i < 0 {
		return data, nil
	}
	lead := data[i]
	var need int
	switch {
	case lead&0x80 == 0:
		need = 1
	case lead&0xE0 == 0xC0:
		need = 2
	case lead&0xF0 == 0xE0:
		need = 3
	case lead&0xF8 == 0xF0:
		need = 4
	default:
		return data, nil
	}
	if len(data)-i >= need {
		return data, nil
	}
	return data[:i], data[i:]
}

// termExitCodeText formats a Windows process exit code. ConPTY reports the raw
// DWORD, so `cmd /c exit -1` arrives as 4294967295; printing the signed value
// the script meant (plus the raw code, which is what debuggers and event
// viewers show) avoids a "0"-looking status for a failed process.
func termExitCodeText(code uint32) string {
	if code > 0x7fffffff {
		return fmt.Sprintf("%d (0x%08X)", int32(code), code)
	}
	return fmt.Sprintf("%d", code)
}

// applyThemeLocked copies the current UI colours; mu must be held (or the pane
// must not be shared yet).
func (t *terminalPane) applyThemeLocked(a *App) {
	if a == nil {
		return
	}
	changed := t.colText != a.ui.Text || t.colDim != a.ui.TextFaint ||
		t.colErr != a.ui.Err || t.colOk != a.ui.Ok || t.colAccent != a.ui.Accent
	t.colText = a.ui.Text
	t.colDim = a.ui.TextFaint
	t.colErr = a.ui.Err
	t.colOk = a.ui.Ok
	t.colAccent = a.ui.Accent
	if changed {
		// The VT line cache stores resolved theme colours; drop it when the
		// palette changes so a live theme switch repaints terminal cells too.
		if t.shellView != nil {
			t.shellView.invalidateTheme()
		}
		if t.oneshotView != nil {
			t.oneshotView.invalidateTheme()
		}
	}
}

// invalidate wakes the frame loop after background output. Safe from any
// goroutine.
//
// Output from a hidden terminal (drawer closed or another tab selected) is
// painted when the user opens it again, so the pane only asks for frames while
// it has been laid out recently. Without that check a background `go test`
// would keep repainting the whole workbench.
func (t *terminalPane) invalidate() {
	if t.notify == nil {
		return
	}
	t.mu.Lock()
	last := t.lastLayout
	t.mu.Unlock()
	if last.IsZero() || time.Since(last) > 2*time.Second {
		return
	}
	t.notify()
}

// setNotice records a transient overlay message.
func (t *terminalPane) setNotice(msg string, isErr bool) {
	t.mu.Lock()
	t.notice = msg
	t.noticeErr = isErr
	if isErr {
		t.err = msg
	}
	t.mu.Unlock()
	t.invalidate()
}

// lineHeightSp returns the spacing between terminal rows in sp.
func (t *terminalPane) lineHeightSp() unit.Sp {
	fs := float32(t.fontSize)
	if fs <= 0 {
		fs = 12.5
	}
	return unit.Sp(fs * 1.6)
}

// lineHeightPx converts the row spacing to pixels for the current metric.
func (t *terminalPane) lineHeightPx(gtx C) int {
	lh := gtx.Sp(t.lineHeightSp())
	if lh < 1 {
		lh = 1
	}
	return lh
}

// cellWidth measures the advance of one monospace cell for the terminal font.
// The measurement is cached per layout metric; a frame that does not change the
// DPI or the font size reuses it.
//
// The result is rounded UP, never down: a cell that is even one pixel narrower
// than the glyph advance makes Gio's label treat the glyph as overflowing and
// replace it with its truncator, which rendered whole rows as dots.
func (t *terminalPane) cellWidth(gtx C, a *App) int {
	if t.cellW > 0 && t.cellMetric == gtx.Metric && t.cellFontSize == t.fontSize {
		return t.cellW
	}
	// Measure a short run rather than a single glyph: the advance is integral in
	// a monospace face, so the extra characters keep the rounding error small.
	const sample = 32
	style := a.mono(strings.Repeat("M", sample), t.fontSize, a.ui.Text)
	style.Font = terminalMonoFont()
	style.MaxLines = 0 // no truncator: the sample must never be shortened
	style.Truncator = ""
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	macro := op.Record(gtx.Ops)
	dims := style.Layout(gtx2)
	macro.Stop() // the sample is measured, never painted
	w := (dims.Size.X + sample - 1) / sample
	if w < 1 {
		w = 1
	}
	t.cellW = w
	t.cellMetric = gtx.Metric
	t.cellFontSize = t.fontSize
	return w
}

// vtDimensions converts a pixel viewport into whole character cells. It is the
// single place the PTY and the grid size are derived from, so the two cannot
// drift apart.
func vtDimensions(inner image.Rectangle, cellW, lineH int) (cols, rows int) {
	if cellW < 1 {
		cellW = 1
	}
	if lineH < 1 {
		lineH = 1
	}
	cols = inner.Dx() / cellW
	rows = inner.Dy() / lineH
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return cols, rows
}

// Layout is the pane's only render path: it sizes the VT grid/PTY, starts the
// resident shell when the pane is first visible and paints the cell grid.
func (t *terminalPane) Layout(gtx C, a *App) D {
	if a == nil || a.th == nil {
		return D{Size: gtx.Constraints.Max}
	}
	t.mu.Lock()
	t.applyThemeLocked(a)
	t.lastLayout = gtx.Now
	t.mu.Unlock()

	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	gtx.Constraints = layout.Exact(sz)

	cellW := t.cellWidth(gtx, a)
	lineH := t.lineHeightPx(gtx)
	padL := gtx.Dp(unit.Dp(terminalPadDp))
	padR := gtx.Dp(unit.Dp(terminalPadDp))
	padT := gtx.Dp(unit.Dp(terminalPadTopDp))
	inner := image.Rect(padL, padT, sz.X-padR, sz.Y)
	if inner.Dx() <= 0 || inner.Dy() <= 0 {
		inner = image.Rect(0, 0, max(1, sz.X), max(1, sz.Y))
	}
	cols, rows := vtDimensions(inner, cellW, lineH)
	t.resizeGrid(cols, rows, false)

	// The shell starts after the size is applied so the child's first screen is
	// already the right shape.
	t.EnsureShell()

	t.layoutVT(gtx, a, inner, cellW, lineH)
	return D{Size: sz}
}

// cursorPaint is how layoutVT paints the caret in a frame.
type cursorPaint int

const (
	// cursorNone is a caret that is not painted: the child hid it, or the
	// focused caret is in the off phase of its blink.
	cursorNone cursorPaint = iota
	// cursorBlock is the solid block of the focused pane.
	cursorBlock
	// cursorOutline is the steady hollow outline of an unfocused pane.
	cursorOutline
)

// cursorPaintMode decides how the caret is drawn. A cursor the child hid is
// never painted. Only the focused pane blinks; an unfocused pane keeps a
// steady hollow outline so the caret stays findable without covering text.
func cursorPaintMode(focused, visible, blinkOn bool, phase time.Duration) cursorPaint {
	if !visible {
		return cursorNone
	}
	if !focused {
		return cursorOutline
	}
	if !blinkOn || !cursorBlinkVisible(phase) {
		return cursorNone
	}
	return cursorBlock
}

// cursorBlinkVisible reports whether the block cursor is in its visible phase.
// It is a pure helper so the blink cadence is unit-testable.
func cursorBlinkVisible(elapsed time.Duration) bool {
	if elapsed < 0 {
		elapsed = 0
	}
	return (elapsed/cursorBlinkPeriod)%2 == 0
}

// setBlink starts or stops the cursor blink invalidator for the pane. A cursor
// the child hid (DECTCEM off, or ModeHide) must not keep a goroutine ticking and
// invalidating the window, so cursorVisible gates the loop as well.
func (t *terminalPane) setBlink(on, cursorVisible bool) {
	want := on && cursorVisible
	t.mu.Lock()
	if t.blinkOn == want {
		t.mu.Unlock()
		return
	}
	t.blinkOn = want
	t.blinkEpoch++
	if want {
		t.blinkStart = time.Now()
		stop := make(chan struct{})
		t.blinkStop = stop
		epoch := t.blinkEpoch
		go t.blinkLoop(epoch, stop)
	} else if t.blinkStop != nil {
		close(t.blinkStop)
		t.blinkStop = nil
	}
	t.mu.Unlock()
}

// stopBlinkFromLoop turns blink off only if epoch still owns the current loop.
// A stale loop that observed a hidden pane after a newer blink was started must
// not clear the new loop's state. mu must not be held.
func (t *terminalPane) stopBlinkFromLoop(epoch uint64) {
	t.mu.Lock()
	if t.blinkEpoch == epoch && t.blinkOn {
		t.blinkOn = false
		t.blinkEpoch++
		if t.blinkStop != nil {
			close(t.blinkStop)
			t.blinkStop = nil
		}
	}
	t.mu.Unlock()
}

// resetBlink makes the cursor solid again after keyboard input, so typing never
// types "into the dark" during the off phase.
func (t *terminalPane) resetBlink() {
	t.mu.Lock()
	t.blinkStart = time.Now()
	t.mu.Unlock()
}

// blinkLoop invalidates the window at the blink cadence. It stops itself when
// the pane has not been laid out for a while (tab hidden or drawer closed), so
// a background pane can never keep the frame loop spinning.
func (t *terminalPane) blinkLoop(epoch uint64, stop chan struct{}) {
	tick := time.NewTicker(cursorBlinkPeriod / 2)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			t.mu.Lock()
			last := t.lastLayout
			closed := t.closed
			t.mu.Unlock()
			if closed || time.Since(last) > 2*time.Second {
				t.stopBlinkFromLoop(epoch)
				return
			}
			t.invalidate()
		}
	}
}

// terminalEnv is the child environment: the parent's variables plus the
// terminal identity variables programs (vim, htop, git) use to enable colour.
func terminalEnv() []string {
	env := os.Environ()
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	return env
}

// parseShellCD parses a plain `cd <dir>` line. It deliberately accepts only a
// single directory argument so compound commands and shell functions still go
// through the real shell.
func parseShellCD(line, cwd string) (string, bool) {
	rest := strings.TrimSpace(line)
	if len(rest) < 2 || !strings.EqualFold(rest[:2], "cd") {
		return "", false
	}
	rest = strings.TrimSpace(rest[2:])
	var target string
	if rest == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		return home, true
	}
	if rest[0] == '"' || rest[0] == '\'' {
		quote := rest[0]
		if len(rest) < 2 || rest[len(rest)-1] != quote {
			return "", false
		}
		target = rest[1 : len(rest)-1]
	} else {
		if strings.ContainsAny(rest, " \t") {
			return "", false
		}
		target = rest
	}
	if target == "" || target == "-" || strings.HasPrefix(target, "-") {
		return "", false
	}
	if strings.HasPrefix(target, "~/") || strings.HasPrefix(target, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		target = filepath.Join(home, target[2:])
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	target = filepath.Clean(filepath.FromSlash(target))
	if st, err := os.Stat(target); err != nil || !st.IsDir() {
		return "", false
	}
	return target, true
}
