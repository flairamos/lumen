package main

import (
	"errors"
	"fmt"
	"image"
	"image/color"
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
	cwd        string
	shell      string
	cols, rows int

	// err is the last startup/IO error; exit describes the last process exit.
	err  string
	exit string

	screen *termScreen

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
	t.input.SingleLine = true
	t.input.InputHint = key.HintText
	if a != nil {
		t.shell = strings.TrimSpace(a.settings.TerminalShell)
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

// Run starts argv inside a new ConPTY session running in cwd (empty cwd keeps
// the pane's working directory). A process that is already running is left
// alone and an error is reported in the scrollback instead.
func (t *terminalPane) Run(argv []string, cwd string) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		t.appendError("terminal: 命令为空")
		return
	}
	t.mu.Lock()
	if t.closed || t.session != nil || t.starting {
		t.mu.Unlock()
		t.appendError("terminal: 已有进程在运行")
		return
	}
	if cwd == "" {
		cwd = t.cwd
	}
	cols, rows := t.cols, t.rows
	t.starting = true
	t.mu.Unlock()

	sess, err := conpty.Start(conpty.Config{Command: argv, Cwd: cwd, Cols: cols, Rows: rows})

	t.mu.Lock()
	t.starting = false
	if err != nil {
		t.err = err.Error()
		t.exit = ""
		t.screen.AddSpans(termSpan{text: trText("[终端启动失败] ") + err.Error(), fg: t.colErr})
		t.mu.Unlock()
		return
	}
	if t.closed {
		t.mu.Unlock()
		_ = sess.Close()
		return
	}
	t.session = sess
	t.running = true
	t.pid = sess.Pid()
	t.argv = append([]string(nil), argv...)
	t.cwd = cwd
	t.err = ""
	t.exit = ""
	t.mu.Unlock()
	go t.readLoop(sess)
}

// RunShell runs line with the configured shell (cmd.exe when unset): the
// command is executed as `shell /c line`.
func (t *terminalPane) RunShell(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	t.mu.Lock()
	if t.session != nil || t.starting {
		t.mu.Unlock()
		t.appendError("terminal: 已有进程在运行")
		return
	}
	shell := t.shell
	if shell == "" {
		shell = "cmd.exe"
	}
	cwd := t.cwd
	// Echo the command like a shell prompt.
	t.screen.AddSpans(
		termSpan{text: "> ", fg: t.colAccent, bold: true},
		termSpan{text: line, fg: t.colText},
	)
	t.mu.Unlock()
	t.Run([]string{shell, "/c", line}, cwd)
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
		_ = sess.Close()
	}
}

// SetSize changes the terminal size in character cells. It is applied to the
// running process immediately; the scrollback reflows on the next granted
// window size change.
func (t *terminalPane) SetSize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	t.mu.Lock()
	t.cols, t.rows = cols, rows
	sess := t.session
	t.mu.Unlock()
	if sess == nil {
		return
	}
	if err := sess.Resize(cols, rows); err != nil {
		t.appendError("terminal: " + err.Error())
	}
}

// Running reports whether a child process is currently running.
func (t *terminalPane) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.session != nil
}

// Pid returns the process id of the running child, or zero.
func (t *terminalPane) Pid() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pid
}

// readLoop drains the pseudo console output until EOF and then records the
// process exit status.
func (t *terminalPane) readLoop(sess *conpty.Session) {
	buf := make([]byte, 8192)
	for {
		n, err := sess.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.screen.Feed(buf[:n])
			t.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	waitErr := sess.Wait()

	code := 0
	var exitErr *conpty.ExitError
	failed := errors.As(waitErr, &exitErr)
	if failed {
		code = int(exitErr.Code)
	}

	t.mu.Lock()
	killed := t.killed
	t.killed = false
	if t.session == sess {
		t.session = nil
		t.pid = 0
	}
	t.running = false
	switch {
	case killed:
		t.exit = "已终止"
		t.screen.AddSpans(termSpan{text: "[终端已终止]", fg: t.colDim})
	case failed:
		t.exit = fmt.Sprintf("退出码 %d", code)
		t.screen.AddSpans(termSpan{text: fmt.Sprintf("[进程已退出，代码 %d]", code), fg: t.colErr})
	default:
		t.exit = "退出码 0"
		t.screen.AddSpans(termSpan{text: "[进程已退出]", fg: t.colDim})
	}
	t.mu.Unlock()

	_ = sess.Close()
}

// appendError records err and adds a red line to the scrollback.
func (t *terminalPane) appendError(msg string) {
	t.mu.Lock()
	t.err = msg
	t.screen.AddSpans(termSpan{text: msg, fg: t.colErr})
	t.mu.Unlock()
}

// busy reports whether a session exists or is being started.
func (t *terminalPane) busy() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running || t.starting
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
	t.mu.Unlock()
	if wantFocus {
		gtx.Execute(key.FocusCmd{Tag: &t.input})
	}

	t.handleKeys(gtx)

	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return D{Size: sz}
	}
	gtx.Constraints = layout.Exact(sz)

	// Output is read on a background goroutine; keep producing frames while a
	// child runs so new output reaches the screen without input events.
	if t.busy() {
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
func (t *terminalPane) handleKeys(gtx C) {
	filters := []event.Filter{
		key.Filter{Focus: &t.input, Name: key.NameEnter},
		key.Filter{Focus: &t.input, Name: key.NameReturn},
		key.Filter{Focus: &t.input, Name: key.NameUpArrow},
		key.Filter{Focus: &t.input, Name: key.NameDownArrow},
		key.Filter{Focus: &t.input, Name: "C", Required: key.ModShortcut},
		key.Filter{Focus: &t.input, Name: "L", Required: key.ModShortcut},
		key.Filter{Focus: &t.input, Name: key.NamePageUp},
		key.Filter{Focus: &t.input, Name: key.NamePageDown},
		key.Filter{Focus: &t.input, Name: key.NameHome, Required: key.ModShortcut},
		key.Filter{Focus: &t.input, Name: key.NameEnd, Required: key.ModShortcut},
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
			t.interrupt()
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

// submitInput handles Enter in the command line.
func (t *terminalPane) submitInput() {
	text := t.input.Text()
	t.input.SetText("")
	t.recordHistory(text)
	if t.busy() {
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
	if !t.busy() {
		t.input.SetText("")
		return
	}
	t.Send("\x03")
}

// clearScrollback implements Ctrl+L.
func (t *terminalPane) clearScrollback() {
	t.mu.Lock()
	t.screen.Clear()
	t.mu.Unlock()
	t.scrollTop = 0
	t.follow = true
}

// recordHistory appends a submitted command to the input history.
func (t *terminalPane) recordHistory(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		t.histAt = len(t.history)
		return
	}
	if n := len(t.history); n > 0 && t.history[n-1] == line {
		t.histAt = len(t.history)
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
	t.scrollTop += dy
	if dy < 0 {
		t.follow = false
	}
}

// scrollPage scrolls by roughly one viewport.
func (t *terminalPane) scrollPage(up bool) {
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
		return
	}
	t.scrollTop += step
}

// scrollToTop shows the oldest scrollback line.
func (t *terminalPane) scrollToTop() {
	t.scrollTop = 0
	t.follow = false
}

// scrollToBottom jumps back to the newest output and resumes following it.
func (t *terminalPane) scrollToBottom() {
	t.follow = true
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
	hint := "Enter 运行 · ↑↓ 历史 · Ctrl+C 中断 · PgUp/PgDn 回滚"
	if t.Running() {
		hint = "Enter 发送 · ↑↓ 历史 · Ctrl+C 中断 · PgUp/PgDn 回滚"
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
				return l.Layout(gtx)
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
	shell := t.shell
	if shell == "" {
		shell = "cmd.exe"
	}
	cwd := t.cwd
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

	// Register this viewport as a scroll/click target and drain wheel deltas and
	// clicks before the frame is laid out.
	func() {
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &t.scrollTag)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &t.scrollTag, Kinds: pointer.Scroll | pointer.Press})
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
			// Clicking the scrollback should let the user type immediately.
			gtx.Execute(key.FocusCmd{Tag: &t.input})
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	lines := t.screen.lines
	maxScroll := float32(len(lines)*lineH - inner.Dy())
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
	y := 0
	for i := first; i < len(lines); i++ {
		if y+lineH > inner.Dy() {
			break
		}
		line := lines[i]
		offset(gtx, image.Pt(inner.Min.X, inner.Min.Y+y), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(inner.Dx(), lineH))
			return t.layoutLine(gtx, a, line)
		})
		y += lineH
	}
	return D{Size: sz}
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
			return style.Layout(gtx)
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
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				l := a.mono(">", t.fontSize, promptCol)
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
