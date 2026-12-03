package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/hinshun/vt10x"

	"lumen/internal/conpty"
)

// Terminal pane metrics, in dp. The status strip and the input line have fixed
// heights; the scrollback takes whatever the parent leaves over.
const (
	termStatusHeightDp = 22
	termInputHeightDp  = 30
	termHistoryMax     = 200
	termDefaultCols    = 100
	termDefaultRows    = 30
)

// terminalFace extends the project's monospace stack with CJK families. The
// plain mono stack resolves Han text to a Traditional-Chinese system face that
// lacks simplified-only glyphs (进, 码, 输, 车, ...), which left blank holes in
// cmd.exe messages and in the Chinese hint of the command input.
var terminalFace = font.Typeface(string(monoFace) + ", Microsoft YaHei UI, Microsoft YaHei, SimSun, Noto Sans CJK SC, monospace")

// terminalMonoFont is the monospace font used for terminal output and input.
func terminalMonoFont() font.Font { return font.Font{Typeface: terminalFace} }

// terminalPane is the built-in terminal panel: a ConPTY session, an ANSI
// scrollback buffer and a single-line command input with history.
//
// A pane is owned by the UI goroutine: Run/RunShell/Send/SetSize may be called
// from it, while the output read loop only guards the shared session and
// scrollback state with mu. Layout must be called from the UI goroutine.
type terminalPane struct {
	mu sync.Mutex

	input      widget.Editor
	scrollTag  struct{}
	wantFocus  bool
	closed     bool
	starting   bool
	running    bool
	killed     bool
	session    *conpty.Session
	pid        int
	argv       []string
	cwd        string // directory typed commands run in
	runCwd     string // directory of the command started by Run, when different
	prevCwd    string
	shell      string
	shellLabel string
	cols, rows int

	// err is the last startup/IO error; exit describes the last process exit.
	err  string
	exit string

	screen *termScreen

	// vt is the full-screen emulator. It handles alternate-screen programs
	// (vim, less, htop, ...) with real cursor addressing, scroll regions and
	// SGR; the scrollback screen above remains the fast path for line output.
	vt               vt10x.Terminal
	vtAlt            bool
	vtResponses      []byte
	vtKeyTag         struct{}
	vtWantFocus      bool
	altPendingClear  bool
	vtVersion        uint64
	vtLinesCache     []termLine
	vtCacheVersion   uint64
	vtCacheCols      int
	vtCacheRows      int
	vtUTF8Pending    []byte
	vtAltExitPending bool
	vtAltTail        []byte

	history   []string
	histAt    int
	histDraft string

	fontSize unit.Sp

	// scrollTop is the pixel offset of the viewport from the top of the
	// scrollback; follow pins the viewport to the newest output.
	scrollTop float32
	follow    bool
	outHeight int
	lineHPx   int

	// followOutput keeps a running command's output in view (it is cleared as
	// soon as the user scrolls up, so reading older output is never fought).
	followOutput bool

	// Selection over the rendered scrollback. It lives on the UI goroutine and
	// is expressed in wrap-row / cell coordinates so it follows scrolling.
	selAnchor, selCursor termPos
	selActive            bool
	selDragging          bool
	selRowBase           int
	copyClk              widget.Clickable

	// wrapRows caches the scrollback split into rendered rows; wrapVersion and
	// wrapCols record what the cache was built from.
	wrapRows        []termRow
	wrapVersion     uint64
	wrapGen         uint64
	wrapCols        int
	wrapLineOffsets []int
	wrapScreenLen   int

	// cellW is the measured advance of one monospace cell and cellMetric the
	// layout metric it was measured with.
	cellW      int
	cellMetric unit.Metric

	colText, colDim, colErr, colOk, colAccent color.NRGBA
}

// newTerminalPane builds an idle terminal pane for a. It reads the configured
// shell, working directory and font size from the App but keeps all mutable
// state on the pane itself.
func newTerminalPane(a *App) *terminalPane {
	t := &terminalPane{
		screen:   newTermScreen(maxTermLines),
		cols:     termDefaultCols,
		rows:     termDefaultRows,
		follow:   true,
		fontSize: unit.Sp(12.5),
		colText:  color.NRGBA{R: 0xe2, G: 0xe6, B: 0xee, A: 0xff},
		colDim:   color.NRGBA{R: 0x99, G: 0xa2, B: 0xb4, A: 0xff},
		colErr:   color.NRGBA{R: 0xef, G: 0x6b, B: 0x73, A: 0xff},
		colOk:    color.NRGBA{R: 0x6e, G: 0xcb, B: 0x8e, A: 0xff},
		colAccent: color.NRGBA{
			R: 0xf0, G: 0xb0, B: 0x3c, A: 0xff,
		},
	}
	t.vt = vt10x.New(vt10x.WithSize(t.cols, t.rows), vt10x.WithWriter(vtResponseWriter{pane: t}))
	t.input.SingleLine = true
	t.input.InputHint = key.HintText
	if a != nil {
		shell := strings.TrimSpace(a.settings.TerminalShell)
		label := ""
		if shell == "" {
			shell, label = detectDefaultShell()
		} else {
			label = shellDisplayName(shell)
		}
		t.shell = shell
		t.shellLabel = label
		if a.root != "" {
			t.cwd = a.root
		}
		if a.settings.FontSize > 0 {
			// Terminal text is a touch smaller than the editor text, matching
			// the 12.5px of the design prototype for a 13px editor.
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
	t.followOutput = true
	t.screen.AddSpans(termSpan{text: trText("lumen terminal · 输入命令后回车运行"), fg: t.colDim})
	return t
}

// Focus asks the pane to give keyboard focus to the command input on the next
// frame. Parent panels call this when the terminal tab is opened.
func (t *terminalPane) Focus() {
	t.mu.Lock()
	t.wantFocus = true
	t.mu.Unlock()
}

// SetCwd changes the directory typed commands run in. It is independent of the
// directory a Run started (run markers run in the package of the marker), and
// it only affects commands started after the call. The parent calls this when
// the workspace is opened or closed; an empty dir falls back to the process
// working directory.
func (t *terminalPane) SetCwd(dir string) {
	t.mu.Lock()
	t.cwd = strings.TrimSpace(dir)
	t.mu.Unlock()
}

// Cwd returns the directory typed commands run in.
func (t *terminalPane) Cwd() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cwd
}

// Reload re-reads the configured shell so a settings change is picked up by the
// next command instead of requiring a restart. An empty shell keeps the current
// one, which matters when the setting is cleared while a session is open.
func (t *terminalPane) Reload(shell string) {
	shell = strings.TrimSpace(shell)
	if shell == "" {
		// Empty means automatic detection, not "keep the old shell": this is
		// how the settings row returns from an explicit Git Bash/PowerShell
		// choice to the default.
		shell, _ = detectDefaultShell()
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

// Shell returns the shell typed commands are run with.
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

// Run starts argv inside a new ConPTY session running in cwd (empty cwd keeps
// the pane's working directory). It reports whether the process was started; a
// process that is already running is left alone and an error is reported in the
// scrollback instead, so callers can avoid announcing a run that never happened.
func (t *terminalPane) Run(argv []string, cwd string) bool {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		t.appendError("terminal: 命令为空")
		return false
	}
	return t.start(argv, cwd, "")
}

// RunShell runs line with the configured shell (cmd.exe when unset): the
// command is executed as `shell /c line`. It reports whether the process was
// started.
//
// The line is passed to the shell as a raw command line (conpty.Config's
// CommandLine) because shells do not parse the Microsoft C runtime argument
// rules: quoting it with them would turn `echo "hi there"` into
// `echo \"hi there\"` inside cmd.exe.
func (t *terminalPane) RunShell(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	if target, ok := parseShellCD(line, t.Cwd()); ok {
		// A line-oriented terminal starts a fresh process per command; intercept
		// `cd` so the next command runs in the directory the user chose instead
		// of silently resetting to the workspace root.
		t.mu.Lock()
		t.prevCwd = t.cwd
		t.cwd = target
		t.mu.Unlock()
		t.mu.Lock()
		t.screen.AddSpans(
			termSpan{text: "$ ", fg: t.colAccent, bold: true},
			termSpan{text: line, fg: t.colText},
			termSpan{text: "  " + target, fg: t.colDim},
		)
		t.mu.Unlock()
		return true
	}
	t.mu.Lock()
	if t.closed || t.session != nil || t.starting {
		t.mu.Unlock()
		t.appendError("terminal: 已有进程在运行")
		return false
	}
	shell := t.effectiveShellLocked()
	cwd := t.cwd
	prompt := "> "
	if strings.Contains(strings.ToLower(shell), "bash") {
		prompt = "$ "
	}
	// Echo the command like a shell prompt.
	t.screen.AddSpans(
		termSpan{text: prompt, fg: t.colAccent, bold: true},
		termSpan{text: line, fg: t.colText},
	)
	t.mu.Unlock()
	return t.start([]string{shell}, cwd, conpty.ShellCommandLine(shell, line))
}

// start launches a session. rawLine, when not empty, is the shell's command
// line and is handed to the process verbatim; otherwise the argv is quoted for
// the C runtime. It reports whether the process was started.
func (t *terminalPane) start(argv []string, cwd, rawLine string) bool {
	t.mu.Lock()
	if t.closed || t.session != nil || t.starting {
		t.mu.Unlock()
		t.appendError("terminal: 已有进程在运行")
		return false
	}
	if cwd == "" {
		cwd = t.cwd
	}
	// Start at the size the pane is currently laid out at, not at the 100x30
	// default: the first frames may arrive before SetSize, but every later
	// command must use the real viewport size.
	cols, rows := t.cols, t.rows
	t.starting = true
	t.mu.Unlock()

	sess, err := conpty.Start(conpty.Config{
		Command:     argv,
		CommandLine: rawLine,
		Cwd:         cwd,
		Cols:        cols,
		Rows:        rows,
	})

	t.mu.Lock()
	t.starting = false
	if err != nil {
		t.err = err.Error()
		t.exit = ""
		t.screen.AddSpans(termSpan{text: trText("[终端启动失败] ") + err.Error(), fg: t.colErr})
		t.mu.Unlock()
		return false
	}
	if t.closed {
		t.mu.Unlock()
		go func() { _ = sess.Close() }()
		return false
	}
	t.session = sess
	t.running = true
	t.pid = sess.Pid()
	t.argv = append([]string(nil), argv...)
	t.runCwd = cwd
	// A new command owns the viewport again: show its output even if the user
	// had scrolled up to read older lines.
	t.follow = true
	t.followOutput = true
	t.err = ""
	t.exit = ""
	t.mu.Unlock()
	go t.readLoop(sess)
	return true
}

// Send writes text to the running process, exactly as if it had been typed.
// A trailing "\r" is not added; callers that need a complete line should send
// it themselves.
func (t *terminalPane) Send(text string) {
	if text == "" {
		return
	}
	t.mu.Lock()
	sess := t.session
	t.mu.Unlock()
	if sess == nil {
		t.appendError("terminal: 没有正在运行的进程")
		return
	}
	if _, err := sess.Write([]byte(text)); err != nil {
		t.appendError("terminal: " + err.Error())
	}
}

// Close terminates the running process and releases the pseudo console.
// Further Run/RunShell calls are rejected.
func (t *terminalPane) Close() {
	t.mu.Lock()
	sess := t.session
	t.closed = true
	if sess != nil {
		t.killed = true
	}
	t.mu.Unlock()
	if sess != nil {
		// Close may wait up to the ConPTY grace period for a wedged child.
		// Run it in the background so closing a tab never freezes the frame.
		go func() { _ = sess.Close() }()
	}
}

// SetSize changes the terminal size in character cells. It is applied to the
// running process immediately; the scrollback reflows on the next granted
// window size change.
//
// The parent calls it every frame, so an unchanged size is ignored and a resize
// that fails because the session is going away is not reported: appending
// "session is closed" to the scrollback during the exit window would bury the
// child's last output.
func (t *terminalPane) SetSize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	t.mu.Lock()
	if cols == t.cols && rows == t.rows {
		t.mu.Unlock()
		return
	}
	t.cols, t.rows = cols, rows
	t.screen.SetCols(cols)
	t.vt.Resize(cols, rows)
	sess := t.session
	t.mu.Unlock()
	if sess == nil {
		return
	}
	if err := sess.Resize(cols, rows); err != nil {
		if errors.Is(err, conpty.ErrClosed) || errors.Is(err, conpty.ErrUnsupported) {
			return
		}
		t.noteError("terminal: " + err.Error())
	}
}

// Running reports whether a child process is currently running.
func (t *terminalPane) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.session != nil
}

// Busy reports whether a child process is running or is being started. Callers
// that announce a run use this to skip the announcement when the pane would
// reject the command instead.
func (t *terminalPane) Busy() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running || t.starting || t.session != nil
}

// Pid returns the process id of the running child, or zero.
func (t *terminalPane) Pid() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pid
}

// vtResponseWriter collects cursor-position/device-attribute replies from the
// VT parser. The read loop writes them back to the child after releasing the
// pane mutex, so a synchronous parser callback cannot deadlock.
type vtResponseWriter struct{ pane *terminalPane }

func (w vtResponseWriter) Write(p []byte) (int, error) {
	w.pane.vtResponses = append(w.pane.vtResponses, p...)
	return len(p), nil
}

// lastVTAltExit returns the byte offset just past the last alternate-screen
// exit sequence in data, or -1. It lets the read loop feed post-fullscreen
// output (the shell prompt printed after vim exits) back into the scrollback.
func lastVTAltExit(data []byte) int {
	best := -1
	for _, seq := range [][]byte{
		[]byte("\x1b[?1049l"), []byte("\x1b[?1047l"), []byte("\x1b[?47l"),
	} {
		if i := bytes.LastIndex(data, seq); i >= 0 && i+len(seq) > best {
			best = i + len(seq)
		}
	}
	return best
}

// feedOutput parses one PTY chunk. The full-screen emulator always sees the
// bytes; the line-oriented scrollback only sees normal-screen data so an
// alternate-screen app cannot pollute the shell history.
func (t *terminalPane) feedOutput(data []byte) {
	if len(t.vtUTF8Pending) > 0 {
		data = append(append([]byte(nil), t.vtUTF8Pending...), data...)
		t.vtUTF8Pending = nil
	}
	complete, incomplete := splitIncompleteUTF8(data)
	if len(incomplete) > 0 {
		t.vtUTF8Pending = append(t.vtUTF8Pending[:0], incomplete...)
	}
	if len(complete) == 0 {
		return
	}
	data = complete
	t.vtVersion++
	wasAlt := t.vtAlt
	_, _ = t.vt.Write(data)
	alt := t.vt.Mode()&vt10x.ModeAltScreen != 0
	if alt != t.vtAlt {
		t.vtAlt = alt
		if alt {
			t.vtWantFocus = true
			t.vtAltExitPending = false
			// Never touch the Gio editor from readLoop: only the UI frame may
			// mutate widget state. The flag is consumed in Layout below.
			t.altPendingClear = true
		} else {
			t.wantFocus = true
			combined := append(append([]byte(nil), t.vtAltTail...), data...)
			if end := lastVTAltExit(combined); end >= 0 && end < len(combined) {
				t.screen.Feed(combined[end:])
				t.vtAltExitPending = false
			} else {
				// The exit sequence was split across reads. The next normal
				// chunk starts with the shell prompt, which must not be lost.
				t.vtAltExitPending = true
			}
			t.vtAltTail = nil
			// Keep the scrollback from showing the full-screen app's last
			// prompt twice; only the post-exit suffix above is appended.
		}
	}
	if !wasAlt && !alt {
		if t.vtAltExitPending {
			t.screen.Feed(data)
			t.vtAltExitPending = false
			return
		}
		t.screen.Feed(data)
	}
	if alt {
		// Keep a short tail so an exit sequence split exactly at the read
		// boundary can still be located and its post-exit prompt recovered.
		const tailMax = 16
		if len(data) > tailMax {
			t.vtAltTail = append(t.vtAltTail[:0], data[len(data)-tailMax:]...)
		} else {
			t.vtAltTail = append(t.vtAltTail[:0], data...)
		}
	}
}

// splitIncompleteUTF8 holds back a trailing, unfinished UTF-8 sequence so
// vt10x does not decode each 8 KB PTY read independently. Without this, a CJK
// or emoji character split across reads turns into U+FFFD on consecutive
// frames in the alternate-screen path.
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

// readLoop drains the pseudo console output until EOF and then records the
// process exit status.
func (t *terminalPane) readLoop(sess *conpty.Session) {
	buf := make([]byte, 8192)
	for {
		n, err := sess.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.feedOutput(buf[:n])
			responses := append([]byte(nil), t.vtResponses...)
			t.vtResponses = t.vtResponses[:0]
			if t.followOutput {
				// Keep the newest output visible while the command the user
				// started is talking; scrollBy clears followOutput as soon as
				// the user scrolls up, so this never fights a reader.
				t.follow = true
			}
			t.mu.Unlock()
			if len(responses) > 0 {
				if _, err := sess.Write(responses); err != nil {
					t.noteError("terminal: " + err.Error())
				}
			}
		}
		if err != nil {
			break
		}
	}
	waitErr := sess.Wait()

	t.mu.Lock()
	killed := t.killed
	t.killed = false
	if t.session == sess {
		t.session = nil
		t.pid = 0
	}
	t.running = false
	t.followOutput = false
	var exitErr *conpty.ExitError
	isExit := errors.As(waitErr, &exitErr)
	switch {
	case killed:
		t.exit = "已终止"
		t.screen.AddSpans(termSpan{text: "[终端已终止]", fg: t.colDim})
	case isExit:
		// Only an *ExitError carries a status; anything else that failed says
		// nothing about how the child exited and must not be shown as code 0.
		code := termExitCodeText(exitErr.Code)
		t.exit = "退出码 " + code
		t.screen.AddSpans(termSpan{text: "[进程已退出，代码 " + code + "]", fg: t.colErr})
	case waitErr != nil:
		t.exit = "退出状态未知: " + waitErr.Error()
		t.screen.AddSpans(termSpan{text: "[进程已退出，状态未知] " + waitErr.Error(), fg: t.colErr})
	default:
		t.exit = "退出码 0"
		t.screen.AddSpans(termSpan{text: "[进程已退出]", fg: t.colDim})
	}
	t.mu.Unlock()

	_ = sess.Close()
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

// appendError records err and adds a red line to the scrollback.
func (t *terminalPane) appendError(msg string) {
	t.mu.Lock()
	t.err = msg
	t.screen.AddSpans(termSpan{text: msg, fg: t.colErr})
	t.mu.Unlock()
}

// noteError records msg for the status strip and adds it to the scrollback only
// when it differs from the previous error, so a failure that repeats on every
// frame cannot flood the scrollback.
func (t *terminalPane) noteError(msg string) {
	t.mu.Lock()
	if t.err == msg {
		t.mu.Unlock()
		return
	}
	t.err = msg
	t.screen.AddSpans(termSpan{text: msg, fg: t.colErr})
	t.mu.Unlock()
}

// applyThemeLocked copies the current UI colours; mu must be held (or the pane
// must not be shared yet).
func (t *terminalPane) applyThemeLocked(a *App) {
	if a == nil {
		return
	}
	t.colText = a.ui.Text
	t.colDim = a.ui.TextFaint
	t.colErr = a.ui.Err
	t.colOk = a.ui.Ok
	t.colAccent = a.ui.Accent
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

// Layout draws the pane: a 22dp status strip, the scrollback viewport and the
// fixed 30dp input line. The height comes from gtx.Constraints; the width is
// filled.
func (t *terminalPane) Layout(gtx C, a *App) D {
	if a == nil || a.th == nil {
		return D{Size: gtx.Constraints.Max}
	}
	t.mu.Lock()
	t.applyThemeLocked(a)
	wantFocus := t.wantFocus
	t.wantFocus = false
	altActive := t.vtAlt
	vtFocus := t.vtWantFocus
	t.vtWantFocus = false
	clearInput := t.altPendingClear
	t.altPendingClear = false
	vtVersion := t.vtVersion
	t.mu.Unlock()
	if clearInput {
		// A full-screen program is taking over; clear the line editor here on
		// the UI goroutine where all widget mutation belongs.
		t.input.SetText("")
	}
	if altActive {
		return t.layoutVT(gtx, a, vtFocus, vtVersion)
	}
	if wantFocus {
		gtx.Execute(key.FocusCmd{Tag: &t.input})
	}

	t.handleKeys(gtx, a)

	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	gtx.Constraints = layout.Exact(sz)

	// Output is read on a background goroutine; keep producing frames while a
	// child runs so new output reaches the screen without input events.
	if t.Busy() {
		gtx.Execute(op.InvalidateCmd{})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return t.layoutStatus(gtx, a) }),
		layout.Flexed(1, func(gtx C) D { return t.layoutOutput(gtx, a) }),
		layout.Rigid(func(gtx C) D { return t.layoutInput(gtx, a) }),
	)
}

// handleKeys consumes the keys the pane owns before the input editor sees
// them: Enter submits, Up/Down walk the history, Ctrl+C interrupts, Ctrl+L
// clears the scrollback and PageUp/PageDown/Ctrl+Home/Ctrl+End scroll it.
//
// Gio removes an event from the queue as soon as it matches a filter, so the
// Ctrl+C filter is only installed when the pane really wants the keystroke;
// otherwise the editor's own filter still sees it and copies the selection.
func (t *terminalPane) handleKeys(gtx C, a *App) {
	filters := []event.Filter{
		key.Filter{Focus: &t.input, Name: key.NameEnter},
		key.Filter{Focus: &t.input, Name: key.NameReturn},
		key.Filter{Focus: &t.input, Name: key.NameUpArrow},
		key.Filter{Focus: &t.input, Name: key.NameDownArrow},
		key.Filter{Focus: &t.input, Name: "L", Required: key.ModShortcut},
		key.Filter{Focus: &t.input, Name: key.NamePageUp},
		key.Filter{Focus: &t.input, Name: key.NamePageDown},
		key.Filter{Focus: &t.input, Name: key.NameHome, Required: key.ModShortcut},
		key.Filter{Focus: &t.input, Name: key.NameEnd, Required: key.ModShortcut},
		// Ctrl+Shift+C always copies (selection if present, otherwise all output).
		key.Filter{Focus: &t.input, Name: "C", Required: key.ModShortcut | key.ModShift},
	}
	if t.interceptsCtrlC() {
		filters = append(filters, key.Filter{Focus: &t.input, Name: "C", Required: key.ModShortcut})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEnter, key.NameReturn:
			t.submitInput()
		case key.NameUpArrow:
			t.historyPrev()
		case key.NameDownArrow:
			t.historyNext()
		case "C":
			if ke.Modifiers.Contain(key.ModShift) || t.hasSelection() {
				t.copyTerminalText(gtx, a, true)
			} else {
				t.interrupt()
			}
		case "L":
			t.clearScrollback()
		case key.NamePageUp:
			t.scrollPage(true)
		case key.NamePageDown:
			t.scrollPage(false)
		case key.NameHome:
			t.scrollToTop()
		case key.NameEnd:
			t.scrollToBottom()
		}
	}
}

// interceptsCtrlC reports whether the pane should consume Ctrl+C: while a child
// runs it means "interrupt", and with nothing selected there is nothing to copy,
// so clearing the pending line is the most useful action. A selection in an idle
// pane belongs to the editor's copy command.
func (t *terminalPane) interceptsCtrlC() bool {
	if t.hasSelection() {
		return true
	}
	if t.Busy() {
		return true
	}
	return t.input.SelectionLen() == 0
}

// submitInput handles Enter in the command line.
func (t *terminalPane) submitInput() {
	text := t.input.Text()
	t.input.SetText("")
	t.recordHistory(text)
	if t.Busy() {
		// Interactive session: send the whole line (including the empty one,
		// which just presses Enter in the child).
		t.Send(text + "\r")
		return
	}
	line := strings.TrimSpace(text)
	if line == "" {
		return
	}
	t.RunShell(line)
}

// interrupt sends Ctrl+C to the child, or clears the pending command line when
// no process is running.
func (t *terminalPane) interrupt() {
	if !t.Busy() {
		t.input.SetText("")
		return
	}
	t.Send("\x03")
}

// clearScrollback implements Ctrl+L.
func (t *terminalPane) clearScrollback() {
	t.mu.Lock()
	t.screen.Clear()
	t.scrollTop = 0
	t.follow = true
	t.followOutput = true
	t.mu.Unlock()
}

// recordHistory appends a submitted command to the input history.
func (t *terminalPane) recordHistory(line string) {
	line = strings.TrimSpace(line)
	// Both early returns must reset the draft index: a stale histAt would make
	// the next Down arrow restore a draft from a previous walk.
	if line == "" {
		t.histAt = len(t.history)
		t.histDraft = ""
		return
	}
	if n := len(t.history); n > 0 && t.history[n-1] == line {
		t.histAt = len(t.history)
		t.histDraft = ""
		return
	}
	t.history = append(t.history, line)
	if len(t.history) > termHistoryMax {
		t.history = append(t.history[:0], t.history[len(t.history)-termHistoryMax:]...)
	}
	t.histAt = len(t.history)
	t.histDraft = ""
}

// historyPrev recalls the previous command (Up arrow).
func (t *terminalPane) historyPrev() {
	if len(t.history) == 0 {
		return
	}
	switch {
	case t.histAt >= len(t.history):
		t.histDraft = t.input.Text()
		t.histAt = len(t.history) - 1
	case t.histAt > 0:
		t.histAt--
	default:
		return
	}
	t.input.SetText(t.history[t.histAt])
}

// historyNext recalls the next command, restoring the draft at the end (Down
// arrow).
func (t *terminalPane) historyNext() {
	if len(t.history) == 0 || t.histAt >= len(t.history) {
		return
	}
	t.histAt++
	if t.histAt >= len(t.history) {
		t.histAt = len(t.history)
		t.input.SetText(t.histDraft)
		t.histDraft = ""
		return
	}
	t.input.SetText(t.history[t.histAt])
}

// scrollBy applies one wheel scroll: negative values move towards older output
// (and stop following), positive values move towards the prompt.
func (t *terminalPane) scrollBy(dy float32) {
	if dy == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scrollTop += dy
	if dy < 0 {
		t.follow = false
		// The user wants to read older output: do not yank the viewport back
		// when the running command prints again.
		t.followOutput = false
	}
}

// scrollPage scrolls by roughly one viewport.
func (t *terminalPane) scrollPage(up bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	step := float32(t.outHeight)
	lh := t.lineHPx
	if step <= 0 {
		step = 200
	}
	if lh < 1 {
		lh = 1
	}
	step -= float32(lh)
	if step < float32(lh) {
		step = float32(lh)
	}
	if up {
		t.scrollTop -= step
		if t.scrollTop < 0 {
			t.scrollTop = 0
		}
		t.follow = false
		t.followOutput = false
		return
	}
	t.scrollTop += step
}

// scrollToTop shows the oldest scrollback line.
func (t *terminalPane) scrollToTop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scrollTop = 0
	t.follow = false
	t.followOutput = false
}

// scrollToBottom jumps back to the newest output and resumes following it.
func (t *terminalPane) scrollToBottom() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.follow = true
	t.followOutput = true
}

// layoutStatus draws the fixed status strip: shell, working directory and the
// session state.
func (t *terminalPane) layoutStatus(gtx C, a *App) D {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(termStatusHeightDp))
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillMax(gtx, a.ui.Surface)
	if h > 0 {
		paint.FillShape(gtx.Ops, a.ui.LineSoft,
			clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
	}

	label, col, dotCol := t.statusInfo()
	hint := "Enter 运行 · ↑↓ 历史 · Ctrl+C 复制/中断 · PgUp/PgDn 回滚"
	if t.Busy() {
		hint = "Enter 发送 · ↑↓ 历史 · Ctrl+C 复制/中断 · PgUp/PgDn 回滚"
	}
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = h
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return terminalStatusDot(gtx, dotCol) }),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(6)), 0)} }),
			layout.Flexed(1, func(gtx C) D {
				l := a.txt(label, 10.5, col, 400)
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				l := a.txt(hint, 10, a.ui.TextFaint, 400)
				l.MaxLines = 1
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, w*44/100)
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(10)), 0)} }),
			layout.Rigid(func(gtx C) D {
				clk := &t.copyClk
				return clickable(gtx, clk, pointer.CursorPointer, func(gtx C) D {
					if clickedState(clk) {
						t.copyTerminalText(gtx, a, true)
					}
					copyLabel := "复制输出"
					if t.hasSelection() {
						copyLabel = "复制选中"
					}
					col := a.ui.TextFaint
					if clk.Hovered() {
						col = a.ui.Accent
					}
					if clk.Pressed() {
						col = a.ui.Accent2
					}
					return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx,
						a.txt(copyLabel, 10, col, 500).Layout)
				})
			}),
		)
	})
	return D{Size: image.Pt(w, h)}
}

// statusInfo returns the status line text, its colour and the state dot
// colour. The caller must not hold mu.
func (t *terminalPane) statusInfo() (string, color.NRGBA, color.NRGBA) {
	t.mu.Lock()
	defer t.mu.Unlock()
	shell := t.effectiveShellLocked()
	if t.shellLabel != "" {
		shell = t.shellLabel
	}
	// While a command started by Run runs in another directory (a run marker in
	// a package), show that directory: it is where the output comes from.
	cwd := t.cwd
	if t.running && t.runCwd != "" && t.runCwd != t.cwd {
		cwd = t.runCwd
	}
	scrollNote := ""
	if !t.follow {
		scrollNote = " · 回滚中 (Ctrl+End 到底)"
	}
	switch {
	case t.running:
		return fmt.Sprintf("%s · %s · %s %d%s", shell, cwd, trText("运行中"), t.pid, scrollNote),
			t.colOk, t.colOk
	case t.err != "":
		return fmt.Sprintf("%s · %s · %s%s", shell, cwd, t.err, scrollNote),
			t.colErr, t.colErr
	case t.exit != "":
		return fmt.Sprintf("%s · %s · %s%s", shell, cwd, t.exit, scrollNote),
			t.colDim, t.colDim
	default:
		return fmt.Sprintf("%s · %s · %s%s", shell, cwd, trText("就绪"), scrollNote),
			t.colDim, t.colText
	}
}

// terminalStatusDot paints the little state dot of the status strip.
func terminalStatusDot(gtx C, col color.NRGBA) D {
	d := gtx.Dp(unit.Dp(6))
	gtx.Constraints = layout.Exact(image.Pt(d, d))
	paint.FillShape(gtx.Ops, col, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
	return D{Size: image.Pt(d, d)}
}

// layoutOutput draws the scrollback viewport and handles wheel scrolling.
func (t *terminalPane) layoutOutput(gtx C, a *App) D {
	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	gtx.Constraints = layout.Exact(sz)
	fillMax(gtx, a.ui.Surface2)

	lineH := t.lineHeightPx(gtx)
	t.lineHPx = lineH

	// The scrollback text is inset a little from the drawer edges; the scroll
	// target still covers the whole viewport so the wheel works at the edges.
	padL := gtx.Dp(unit.Dp(10))
	padR := gtx.Dp(unit.Dp(10))
	padT := gtx.Dp(unit.Dp(3))
	inner := image.Rect(padL, padT, sz.X-padR, sz.Y)
	if inner.Dx() <= 0 || inner.Dy() <= 0 {
		return D{Size: sz}
	}
	t.outHeight = inner.Dy()

	// Register this viewport as a scroll/selection target and drain wheel
	// deltas, presses and drags before the frame is laid out.
	func() {
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &t.scrollTag)
		pointer.CursorText.Add(gtx.Ops)
	}()
	cellW := t.cellWidth(gtx, a)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &t.scrollTag, Kinds: pointer.Scroll | pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Scroll:
			t.scrollBy(pe.Scroll.Y)
		case pointer.Press:
			// Clicking the scrollback should let the user type immediately;
			// a press also starts a new text selection.
			gtx.Execute(key.FocusCmd{Tag: &t.input})
			if pos, ok := t.termPosAt(pe.Position.X, pe.Position.Y, inner, t.lineHPx, cellW); ok {
				t.selAnchor, t.selCursor = pos, pos
				t.selActive = false
				t.selDragging = true
			}
		case pointer.Drag:
			if !t.selDragging {
				continue
			}
			if pos, ok := t.termPosAt(pe.Position.X, pe.Position.Y, inner, t.lineHPx, cellW); ok {
				t.selCursor = pos
				if pos != t.selAnchor {
					t.selActive = true
				}
			}
		case pointer.Release:
			t.selDragging = false
		}
	}

	// Wrap the scrollback into rendered rows: a line longer than the viewport is
	// continued on the following rows instead of being silently chopped at the
	// right edge. The row list is rebuilt only when the output or the wrapping
	// width changed, so a static pane costs nothing per frame.
	cols := t.wrapColumns(inner.Dx(), cellW)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.updateWrapLocked(cols)
	rows := t.wrapRows
	maxScroll := float32(len(rows)*lineH - inner.Dy())
	if maxScroll < 0 {
		maxScroll = 0
	}
	if t.follow || t.scrollTop > maxScroll {
		t.scrollTop = maxScroll
	}
	if t.scrollTop < 0 {
		t.scrollTop = 0
	}
	if t.scrollTop >= maxScroll {
		t.scrollTop = maxScroll
		t.follow = true
	}

	clipStack := clip.Rect(inner).Push(gtx.Ops)
	defer clipStack.Pop()

	// Terminals scroll by whole lines: round the viewport origin up to the next
	// row boundary so a half-clipped glyph never appears at the top edge. The
	// bottom of the content may be left with up to one row of blank space.
	first := (int(t.scrollTop) + lineH - 1) / lineH
	t.selRowBase = first
	selStart, selEnd, hasSel := t.selectionRange()
	y := 0
	for i := first; i < len(rows); i++ {
		if y+lineH > inner.Dy() {
			break
		}
		row := rows[i]
		if hasSel && i >= selStart.row && i <= selEnd.row {
			from, to := row.from, row.to
			if i == selStart.row {
				from = max(from, selStart.cell)
			}
			if i == selEnd.row {
				to = min(to, selEnd.cell)
			}
			if to > from {
				x0 := inner.Min.X + (from-row.from)*cellW
				x1 := inner.Min.X + (to-row.from)*cellW
				fillRectPx(gtx, image.Rect(x0, inner.Min.Y+y, x1, inner.Min.Y+y+lineH), withAlpha(a.ui.Accent, 60))
			}
		}
		offset(gtx, image.Pt(inner.Min.X, inner.Min.Y+y), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(inner.Dx(), lineH))
			return t.layoutLine(gtx, a, row.line[row.from:row.to])
		})
		y += lineH
	}
	return D{Size: sz}
}

// termRow is one rendered row: the [from, to) cell range of one scrollback
// line. A line that fits the viewport produces a single row; a longer one is
// split into as many rows as it needs.
type termRow struct {
	line termLine
	from int
	to   int
}

// wrapTermLine appends the rows of line to dst. Each row holds at most cols
// cells and never splits a double-width character between two rows, so the
// continuation cell of a wide glyph always stays with its lead.
func wrapTermLine(dst []termRow, line termLine, cols int) []termRow {
	if cols < 1 {
		cols = 1
	}
	if len(line) == 0 {
		return append(dst, termRow{line: line})
	}
	for from := 0; from < len(line); {
		// Rows never start on the continuation cell of a wide character.
		for from < len(line) && line[from].cont {
			from++
		}
		if from >= len(line) {
			break
		}
		to := from + cols
		if to >= len(line) {
			to = len(line)
		} else if line[to].cont {
			// The cut would fall between the halves of a wide glyph: keep it
			// whole on this row unless that would leave the row empty.
			if to-1 > from {
				to--
			} else {
				to++
			}
		}
		dst = append(dst, termRow{line: line, from: from, to: to})
		from = to
	}
	return dst
}

// wrapColumns returns the number of cells per rendered row: the PTY width,
// reduced to what the viewport can actually show when the monospace advance is
// wider than the estimate the size was derived from. Wrapping at the cell count
// the pane can render means a row is never truncated with an ellipsis in the
// middle of the output.
func (t *terminalPane) wrapColumns(widthPx, cellW int) int {
	cols := t.cols
	if cols < 1 {
		cols = termDefaultCols
	}
	if cellW < 1 {
		cellW = 1
	}
	if fit := widthPx / cellW; fit > 0 && fit < cols {
		cols = fit
	}
	if cols < 1 {
		cols = 1
	}
	return cols
}

// cellWidth measures the advance of one monospace cell for the terminal font.
// The measurement is cached per layout metric; a frame that does not change the
// DPI or the font size reuses it.
func (t *terminalPane) cellWidth(gtx C, a *App) int {
	if t.cellW > 0 && t.cellMetric == gtx.Metric {
		return t.cellW
	}
	// Measure a short run rather than a single glyph: the advance is integral in
	// a monospace face, so the extra characters keep the rounding error small.
	const sample = 32
	style := a.mono(strings.Repeat("M", sample), t.fontSize, a.ui.Text)
	style.Font = terminalMonoFont()
	style.MaxLines = 1
	style.Truncator = ""
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	macro := op.Record(gtx.Ops)
	dims := style.Layout(gtx2)
	macro.Stop() // the sample is measured, never painted
	w := dims.Size.X / sample
	if w < 1 {
		w = 1
	}
	t.cellW = w
	t.cellMetric = gtx.Metric
	return w
}

// CellCols returns how many character cells fit in widthPx at the current font
// size. The parent can size the pane with it instead of a fixed dp estimate,
// which keeps the PTY width and the rendered cell width in sync (the pane wraps
// at whichever is narrower, but a PTY sized to the real width avoids reflowing
// output twice).
func (t *terminalPane) CellCols(gtx C, a *App, widthPx int) int {
	if a == nil || a.th == nil || widthPx <= 0 {
		return termDefaultCols
	}
	cols := widthPx / t.cellWidth(gtx, a)
	if cols < 1 {
		cols = 1
	}
	return cols
}

// CellRows returns how many text rows fit in heightPx.
func (t *terminalPane) CellRows(gtx C, heightPx int) int {
	rows := heightPx / t.lineHeightPx(gtx)
	if rows < 1 {
		rows = 1
	}
	return rows
}

// terminalRunColor maps an SGR foreground colour onto the current theme. A
// zero colour means the theme's normal text; near-black (30) on a dark theme
// and near-white (37, 97) on a light theme are nudged towards a visible tone.
func terminalRunColor(a *App, fg color.NRGBA) color.NRGBA {
	if fg.A == 0 {
		return a.ui.Text
	}
	lum := (299*int(fg.R) + 587*int(fg.G) + 114*int(fg.B)) / 1000
	if a.dark {
		if lum < 40 {
			return a.ui.TextDim
		}
		return fg
	}
	if lum > 200 {
		return a.ui.TextDim
	}
	return fg
}

// layoutLine draws one scrollback line as a row of styled runs.
func (t *terminalPane) layoutLine(gtx C, a *App, line termLine) D {
	lineH := gtx.Constraints.Max.Y
	w := gtx.Constraints.Max.X
	runs := line.runs()
	if len(runs) == 0 {
		return D{Size: image.Pt(w, lineH)}
	}
	children := make([]layout.FlexChild, 0, len(runs))
	for _, run := range runs {
		run := run
		children = append(children, layout.Rigid(func(gtx C) D {
			style := a.mono(run.text, t.fontSize, terminalRunColor(a, run.fg))
			style.Font = terminalMonoFont()
			style.MaxLines = 1
			style.LineHeight = t.lineHeightSp()
			if run.bold {
				style.Font.Weight = font.Bold
			}
			macro := op.Record(gtx.Ops)
			dims := style.Layout(gtx)
			call := macro.Stop()
			gtx.Constraints = layout.Exact(dims.Size)
			if run.bg.A > 0 {
				fillMax(gtx, run.bg)
			}
			call.Add(gtx.Ops)
			return dims
		}))
	}
	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(w, lineH)}
}

// layoutInput draws the fixed command line with its prompt.
func (t *terminalPane) layoutInput(gtx C, a *App) D {
	w := gtx.Constraints.Max.X
	h := gtx.Dp(unit.Dp(termInputHeightDp))
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	fillMax(gtx, a.ui.Surface)
	if h > 0 {
		paint.FillShape(gtx.Ops, a.ui.LineSoft, clip.Rect{Max: image.Pt(w, 1)}.Op())
	}
	promptCol := a.ui.TextFaint
	if gtx.Focused(&t.input) {
		promptCol = a.ui.Accent
	}
	running := t.Running()
	inputPrompt := ">"
	if strings.Contains(strings.ToLower(t.Shell()), "bash") {
		inputPrompt = "$"
	}
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				l := a.mono(inputPrompt, t.fontSize, promptCol)
				l.Font = terminalMonoFont()
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return D{Size: image.Pt(gtx.Dp(unit.Dp(8)), 0)} }),
			layout.Flexed(1, func(gtx C) D {
				style := material.Editor(a.th, &t.input, trText("输入命令后回车运行…"))
				style.Font = terminalMonoFont()
				style.TextSize = t.fontSize
				style.LineHeight = unit.Sp(float32(t.fontSize) * 1.3)
				style.Color = a.ui.Text
				style.HintColor = a.ui.TextFaint
				style.SelectionColor = a.ui.SelectionBg
				return style.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if !running {
					return D{}
				}
				return a.txt("Enter 发送", 10, a.ui.TextFaint, 400).Layout(gtx)
			}),
		)
	})
	return D{Size: image.Pt(w, h)}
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

// rebuildWrapLocked rebuilds every rendered wrap row. It is only used when the
// pane width changes or the scrollback dropped/cleared lines; ordinary output
// reuses all but the last (still mutable) line.
func (t *terminalPane) rebuildWrapLocked(cols int) {
	t.wrapRows = t.wrapRows[:0]
	t.wrapLineOffsets = t.wrapLineOffsets[:0]
	for _, line := range t.screen.lines {
		t.wrapLineOffsets = append(t.wrapLineOffsets, len(t.wrapRows))
		t.wrapRows = wrapTermLine(t.wrapRows, line, cols)
	}
	t.wrapVersion = t.screen.version
	t.wrapGen = t.screen.gen
	t.wrapCols = cols
	t.wrapScreenLen = len(t.screen.lines)
}

// updateWrapLocked incrementally refreshes the wrap cache. The scrollback is
// append-only except for the final in-progress line, so only that line and any
// newly appended lines need re-wrapping; this turns repeated 8KB output chunks
// from a full scrollback rebuild into near-constant work.
func (t *terminalPane) updateWrapLocked(cols int) {
	if t.wrapCols != cols || t.wrapGen != t.screen.gen || len(t.screen.lines) < t.wrapScreenLen || len(t.wrapLineOffsets) == 0 {
		t.rebuildWrapLocked(cols)
		return
	}
	if t.wrapVersion == t.screen.version {
		return
	}
	lines := t.screen.lines
	stable := max(0, len(lines)-1)
	if stable > len(t.wrapLineOffsets) {
		stable = len(t.wrapLineOffsets)
	}
	start := 0
	if stable < len(t.wrapLineOffsets) {
		start = t.wrapLineOffsets[stable]
	}
	if start > len(t.wrapRows) {
		start = len(t.wrapRows)
	}
	t.wrapRows = t.wrapRows[:start]
	t.wrapLineOffsets = t.wrapLineOffsets[:stable]
	for i := stable; i < len(lines); i++ {
		t.wrapLineOffsets = append(t.wrapLineOffsets, len(t.wrapRows))
		t.wrapRows = wrapTermLine(t.wrapRows, lines[i], cols)
	}
	t.wrapVersion = t.screen.version
	t.wrapScreenLen = len(lines)
}
