//go:build windows

// debug_service.go wires the internal/dap client to a graphical debugger for
// the lumen editor. It owns the `dlv dap` subprocess, drives the DAP handshake
// for a debug session and maintains a lock-protected snapshot of the session
// that the UI may read on every frame.
//
// The controller never draws anything. Typical UI usage:
//
//	dbg := newDebugController()
//	dbg.SetOnEvent(func(ev string) { win.Invalidate() }) // must be cheap
//	go func() { _ = dbg.Start(programDir, settings.DlvPath) }()
//	// per frame:
//	snap := dbg.Snapshot()
//	// when a stop event arrives, refresh the stack from a goroutine:
//	go func() { _ = dbg.Refresh(context.Background(), snap.ThreadID) }()
//
// All methods that talk to the adapter are synchronous and must therefore be
// called from a goroutine rather than directly from a Gio frame. Snapshot,
// Running, Started, Status and Breakpoints only take a mutex and are safe to
// call on the frame goroutine.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"lumen/internal/dap"
)

const (
	// debugDialWait is how long Start waits for `dlv dap` to accept TCP
	// connections before giving up.
	debugDialWait = 10 * time.Second
	// debugDialRetry is the pause between connection attempts.
	debugDialRetry = 100 * time.Millisecond
	// debugInitTimeout bounds the DAP initialize request.
	debugInitTimeout = 15 * time.Second
	// debugLaunchWait bounds the launch request. Delve compiles the debuggee
	// inside the launch handler, so this must tolerate a cold `go build`.
	debugLaunchWait = 2 * time.Minute
	// debugRequestTimeout bounds ordinary inspection/stepping requests.
	debugRequestTimeout = 15 * time.Second
	// debugDisconnectTimeout bounds the best-effort disconnect in Stop.
	debugDisconnectTimeout = 5 * time.Second
	// debugProcWait is how long Stop waits for the adapter process to exit on
	// its own after a disconnect before it kills it.
	debugProcWait = 5 * time.Second
	// debugKillWait is how long Stop waits for the adapter to die after a kill.
	debugKillWait = 3 * time.Second
	// debugAbortWait bounds teardown of a partially started session.
	debugAbortWait = 2 * time.Second
	// debugLogCap is how much adapter stdout/stderr is retained for error
	// reporting; it keeps a misbehaving adapter from growing memory.
	debugLogCap = 8 << 10
	// debugEventCap bounds the LastEvent string kept in the snapshot.
	debugEventCap = 240
)

// ErrDebugNotStarted is returned by session operations that need a live DAP
// connection while none is established.
var ErrDebugNotStarted = errors.New("debug: 调试会话未启动")

// Status strings exposed through Status() and the snapshot.
const (
	debugStatusIdle         = "未启动"
	debugStatusStarting     = "启动中"
	debugStatusRunning      = "运行中"
	debugStatusStopping     = "停止中"
	debugStatusStartFailed  = "启动失败"
	debugStatusDisconnected = "调试器已断开"
	debugStatusTerminated   = "调试会话已结束"
)

// debugSnapshot is a point-in-time copy of the debugger state, safe to keep
// after the UI frame that produced it. Slices and maps are deep copies; the
// UI may freely mutate them.
type debugSnapshot struct {
	// Running reports whether the debuggee is executing (not stopped).
	Running bool
	// Stopped reports whether the debuggee is paused at a stop event.
	Stopped bool
	// Reason is the DAP stop reason of the last stop ("breakpoint", "step",
	// "entry", "pause", "exception", ...). Empty while running.
	Reason string
	// ThreadID is the thread selected by the last stop event (0 if unknown).
	ThreadID int
	// Frames is the last call stack fetched for ThreadID (innermost first).
	Frames []dap.StackFrame
	// Scopes is the last scope list fetched for Frames[0].
	Scopes []dap.Scope
	// Variables maps a scope/variable reference to the last values fetched
	// for it. It is nil when nothing has been fetched yet.
	Variables map[int][]dap.Variable
	// Status is a short human-readable status line for the status bar.
	Status string
	// LastEvent is a short description of the most recent debug event.
	LastEvent string
	// Exited reports whether the debuggee exited.
	Exited bool
	// ExitCode is the debuggee exit code once Exited is true.
	ExitCode int
}

// debugController starts and drives a `dlv dap` session for the editor.
//
// One controller handles one session at a time: call Start, use the stepping
// and inspection methods, then Stop (and only then Start again). It is safe
// for concurrent use; every exported method serializes its state through mu
// and network calls are made without holding the lock.
type debugController struct {
	mu sync.Mutex

	cli  *dap.Client   // live DAP connection, nil when not connected
	cmd  *exec.Cmd     // adapter process, nil once it has been reaped
	done chan struct{} // closed when the adapter process exits

	// session increments whenever a session starts or stops. Goroutines spawned
	// for an older session compare it before touching state, so late events from
	// a dying session cannot corrupt a fresh one.
	session uint64
	// closing is true while Stop or a failed Start tears the session down.
	closing bool

	started  bool // a session exists (from Start begin until Stop completes)
	running  bool // the debuggee is executing
	stopped  bool // the debuggee is halted at a stop event
	exited   bool // the debuggee process has exited
	exitCode int
	reason   string
	threadID int
	status   string
	lastEvt  string

	frames    []dap.StackFrame
	scopes    []dap.Scope
	variables map[int][]dap.Variable

	// breakpoints is the UI's breakpoint set, keyed by cleaned source path.
	// It survives sessions; Start reapplies it to the adapter.
	breakpoints map[string]map[int]bool

	onEvent func(string)
}

// newDebugController returns an idle controller with no adapter process.
func newDebugController() *debugController {
	return &debugController{
		status:      debugStatusIdle,
		variables:   make(map[int][]dap.Variable),
		breakpoints: make(map[string]map[int]bool),
	}
}

// SetOnEvent registers the callback invoked for notable debug events. The
// callback runs on the controller's event goroutine, outside any lock, and
// must be lightweight (typically just a window invalidation): it must not
// block and must not call synchronous controller methods, because those wait
// for adapter responses that the same goroutine's event loop must dispatch.
//
// Callback strings are one of:
//
//	"initialized"
//	"stopped:<reason>"
//	"continued"
//	"exited:<code>"
//	"terminated"
//	"output:<debuggee output>"  (the payload may span multiple lines)
//	"breakpoint"
//	"disconnected"
func (c *debugController) SetOnEvent(fn func(string)) {
	c.mu.Lock()
	c.onEvent = fn
	c.mu.Unlock()
}

// Start launches `dlv dap --listen=127.0.0.1:<free port>` for programDir and
// performs the DAP handshake: initialize, launch, setExceptionBreakpoints and
// configurationDone. programDir is the Go package directory to debug (or a
// pre-built executable, which is launched in "exec" mode); dlvPath is the
// Delve binary, resolved from PATH when empty.
//
// Start blocks for as long as the adapter needs to compile and spawn the
// debuggee (a cold `go build` can take a while), so it must be called from a
// goroutine. On success the debuggee is running unless it already hit a
// breakpoint; the returned error describes any handshake failure and the
// session is fully torn down in that case.
func (c *debugController) Start(programDir, dlvPath string) error {
	programDir = strings.TrimSpace(programDir)
	if programDir == "" {
		return errors.New("debug: 未指定调试目标")
	}
	absProgram, err := filepath.Abs(programDir)
	if err == nil {
		programDir = absProgram
	}
	program, workDir, mode, err := debugResolveLaunchTarget(programDir)
	if err != nil {
		return err
	}
	dlv, err := debugResolveDlvBinary(dlvPath)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.started || c.cli != nil || c.cmd != nil {
		c.mu.Unlock()
		return errors.New("debug: 调试会话已启动，请先停止")
	}
	session := c.session + 1
	c.session = session
	c.started = true
	c.closing = false
	c.running = false
	c.stopped = false
	c.exited = false
	c.exitCode = 0
	c.reason = ""
	c.threadID = 0
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	c.status = debugStatusStarting
	c.lastEvt = ""
	c.mu.Unlock()

	port, err := debugPickFreePort()
	if err != nil {
		return c.failStart(session, fmt.Errorf("debug: 无法分配本地调试端口: %w", err))
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	cmd := exec.Command(dlv, "dap", "--listen="+addr)
	// Delve compiles the debuggee with its own working directory as the build
	// directory, so run the adapter from inside the package directory.
	cmd.Dir = workDir
	// The adapter is a console program; hide its window so it does not flash
	// into view when the GUI editor launches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	logs := &debugLogBuffer{max: debugLogCap}
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		return c.failStart(session, fmt.Errorf("debug: 启动 dlv 失败（%s）: %w", dlv, err))
	}
	procDone := make(chan struct{})
	c.mu.Lock()
	c.cmd = cmd
	c.done = procDone
	c.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		close(procDone)
		c.mu.Lock()
		if c.cmd == cmd {
			c.cmd = nil
			c.done = nil
		}
		c.mu.Unlock()
	}()

	cli, err := debugDialAdapter(addr, procDone, debugDialWait, logs.String)
	if err != nil {
		return c.failStart(session, err)
	}
	c.mu.Lock()
	if c.session != session || c.closing {
		c.mu.Unlock()
		_ = cli.Close()
		return c.failStart(session, errors.New("debug: 启动被取消"))
	}
	c.cli = cli
	c.mu.Unlock()
	// Drain events before sending the first request: Delve emits the
	// "initialized" event while handling launch.
	go c.consumeEvents(session, cli)

	initCtx, cancelInit := context.WithTimeout(context.Background(), debugInitTimeout)
	caps, err := cli.Initialize(initCtx)
	cancelInit()
	if err != nil {
		return c.failStart(session, fmt.Errorf("debug: DAP 初始化失败: %w", err))
	}

	// Delve's DAP server does not accept the VS Code Go extension's "auto"
	// launch mode; debugResolveLaunchTarget already mapped the target onto the
	// equivalent "debug" or "exec" mode it does understand.
	launchArgs := map[string]any{
		"mode":        mode,
		"program":     program,
		"cwd":         workDir,
		"outputMode":  "remote",
		"stopOnEntry": false,
	}
	launchCtx, cancelLaunch := context.WithTimeout(context.Background(), debugLaunchWait)
	_, err = cli.Launch(launchCtx, launchArgs)
	cancelLaunch()
	if err != nil {
		return c.failStart(session, fmt.Errorf("debug: 启动调试目标失败（%s）: %w", program, err))
	}

	// Breakpoints the user set before starting are applied before
	// configurationDone, which is what Delve expects during configuration.
	c.applyStoredBreakpoints(session, cli)

	excCtx, cancelExc := context.WithTimeout(context.Background(), debugRequestTimeout)
	_ = cli.SetExceptionBreakpoints(excCtx, []string{})
	cancelExc()

	if caps == nil || caps.SupportsConfigurationDoneRequest {
		cfgCtx, cancelCfg := context.WithTimeout(context.Background(), debugRequestTimeout)
		err = cli.ConfigurationDone(cfgCtx)
		cancelCfg()
		if err != nil {
			return c.failStart(session, fmt.Errorf("debug: 结束调试配置失败: %w", err))
		}
	}

	c.mu.Lock()
	// A stop event may already have arrived while configurationDone was in
	// flight; do not overwrite a halted state with "running".
	if c.session == session && !c.stopped && !c.exited && c.status == debugStatusStarting {
		c.running = true
		c.status = debugStatusRunning
		c.lastEvt = "started"
	}
	c.mu.Unlock()
	return nil
}

// Stop terminates the debuggee (disconnect with terminateDebuggee=true),
// closes the adapter connection and reaps the adapter process, killing it if
// it does not exit promptly. It is idempotent; stopping an idle controller is
// not an error. Local breakpoints are kept for the next session.
func (c *debugController) Stop() error {
	c.mu.Lock()
	if !c.started && c.cli == nil && c.cmd == nil {
		c.status = debugStatusIdle
		c.mu.Unlock()
		return nil
	}
	cli := c.cli
	cmd := c.cmd
	done := c.done
	c.closing = true
	c.status = debugStatusStopping
	c.mu.Unlock()

	var firstErr error
	if cli != nil {
		ctx, cancel := context.WithTimeout(context.Background(), debugDisconnectTimeout)
		err := cli.Disconnect(ctx, true)
		cancel()
		if err != nil && !errors.Is(err, dap.ErrClosed) {
			firstErr = fmt.Errorf("debug: 断开调试会话失败: %w", err)
		}
		// Close is idempotent and guarantees the event goroutine stops.
		_ = cli.Close()
	}
	if cmd != nil {
		if !debugWaitProc(done, debugProcWait) && cmd.Process != nil {
			_ = cmd.Process.Kill()
			debugWaitProc(done, debugKillWait)
		}
	}

	c.mu.Lock()
	c.session++ // ignore any late event from the session that just ended
	c.cli = nil
	c.cmd = nil
	c.done = nil
	c.started = false
	c.closing = false
	c.running = false
	c.stopped = false
	c.exited = false
	c.exitCode = 0
	c.reason = ""
	c.threadID = 0
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	c.status = debugStatusIdle
	c.lastEvt = ""
	c.mu.Unlock()
	return firstErr
}

// Running reports whether the debuggee is executing.
func (c *debugController) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// Started reports whether a debug session exists. It stays true after the
// debuggee exits until Stop is called, because the adapter still owns the
// session and can report the exit code.
func (c *debugController) Started() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.started
}

// Status returns a short human-readable session status for the status bar.
func (c *debugController) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Snapshot returns a deep copy of the debug state for the UI to render. It
// only takes a mutex, so it is cheap enough to call once per frame.
func (c *debugController) Snapshot() debugSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := debugSnapshot{
		Running:   c.running,
		Stopped:   c.stopped,
		Reason:    c.reason,
		ThreadID:  c.threadID,
		Status:    c.status,
		LastEvent: c.lastEvt,
		Exited:    c.exited,
		ExitCode:  c.exitCode,
	}
	if len(c.frames) > 0 {
		snap.Frames = append([]dap.StackFrame(nil), c.frames...)
	}
	if len(c.scopes) > 0 {
		snap.Scopes = append([]dap.Scope(nil), c.scopes...)
	}
	if len(c.variables) > 0 {
		snap.Variables = make(map[int][]dap.Variable, len(c.variables))
		for ref, vars := range c.variables {
			if vars == nil {
				snap.Variables[ref] = nil
				continue
			}
			snap.Variables[ref] = append([]dap.Variable(nil), vars...)
		}
	}
	return snap
}

// --- breakpoints ----------------------------------------------------------

// ToggleBreakpoint flips the breakpoint at file:line (1-based) and syncs the
// file's breakpoint set to the adapter when a session is live. It reports the
// new local state. Syncing is a local TCP round-trip, so callers should invoke
// it from a goroutine; before Start the change is only recorded locally and is
// applied by Start.
func (c *debugController) ToggleBreakpoint(file string, line int) (bool, error) {
	file = debugNormalizeSource(file)
	if file == "" || line <= 0 {
		return false, errors.New("debug: 断点位置无效")
	}

	c.mu.Lock()
	set := c.breakpoints[file]
	if set == nil {
		set = make(map[int]bool)
		c.breakpoints[file] = set
	}
	on := !set[line]
	if on {
		set[line] = true
	} else {
		delete(set, line)
		if len(set) == 0 {
			delete(c.breakpoints, file)
		}
	}
	lines := debugSortedLines(set)
	cli := c.cli
	c.mu.Unlock()

	if cli == nil {
		return on, nil
	}
	if err := c.syncBreakpoints(cli, file, lines); err != nil {
		return on, err
	}
	return on, nil
}

// SetBreakpoints replaces the breakpoint set of file with lines (1-based,
// de-duplicated and sorted) and syncs it to the adapter when connected.
// Passing nil or an empty slice clears the file's breakpoints. Local state is
// updated even when the adapter sync fails, so the UI keeps reflecting the
// user's intent; the error is returned for reporting.
func (c *debugController) SetBreakpoints(file string, lines []int) error {
	file = debugNormalizeSource(file)
	if file == "" {
		return errors.New("debug: 未指定断点文件")
	}
	clean := debugUniqueLines(lines)

	c.mu.Lock()
	if len(clean) == 0 {
		delete(c.breakpoints, file)
	} else {
		set := make(map[int]bool, len(clean))
		for _, line := range clean {
			set[line] = true
		}
		c.breakpoints[file] = set
	}
	cli := c.cli
	c.mu.Unlock()

	if cli == nil {
		return nil
	}
	return c.syncBreakpoints(cli, file, clean)
}

// Breakpoints returns the sorted line numbers with breakpoints in file. The
// returned slice is a copy.
func (c *debugController) Breakpoints(file string) []int {
	file = debugNormalizeSource(file)
	c.mu.Lock()
	defer c.mu.Unlock()
	return debugSortedLines(c.breakpoints[file])
}

// AllBreakpoints returns a copy of the whole breakpoint map, keyed by source
// path, with sorted line numbers. Empty files are omitted.
func (c *debugController) AllBreakpoints() map[string][]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string][]int, len(c.breakpoints))
	for file, set := range c.breakpoints {
		if lines := debugSortedLines(set); len(lines) > 0 {
			out[file] = lines
		}
	}
	return out
}

// applyStoredBreakpoints pushes the breakpoints collected before Start to a
// freshly configured adapter. Failures are non-fatal: the session is still
// usable and the user may re-toggle.
func (c *debugController) applyStoredBreakpoints(session uint64, cli *dap.Client) {
	c.mu.Lock()
	sets := make(map[string][]int, len(c.breakpoints))
	for file, set := range c.breakpoints {
		lines := debugSortedLines(set)
		if len(lines) > 0 {
			sets[file] = lines
		}
	}
	c.mu.Unlock()

	files := make([]string, 0, len(sets))
	for file := range sets {
		files = append(files, file)
	}
	sort.Strings(files)
	for _, file := range files {
		c.mu.Lock()
		stale := c.session != session || c.cli != cli
		c.mu.Unlock()
		if stale {
			return
		}
		_ = c.syncBreakpoints(cli, file, sets[file])
	}
}

// syncBreakpoints sends one setBreakpoints request. The client serializes
// writes, so calls for different files are safe to issue concurrently.
func (c *debugController) syncBreakpoints(cli *dap.Client, file string, lines []int) error {
	if cli == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), debugRequestTimeout)
	defer cancel()
	if _, err := cli.SetBreakpoints(ctx, file, lines); err != nil {
		return fmt.Errorf("debug: 同步断点失败: %w", err)
	}
	return nil
}

// --- execution control ----------------------------------------------------

// Continue resumes the debuggee. threadID may be 0 to use the thread of the
// last stop. Callers should run it on a goroutine (it waits for the adapter's
// response, not for the next stop).
func (c *debugController) Continue(threadID int) error {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.ContinueContext(ctx, threadID)
}

// ContinueContext is Continue with a caller-supplied context.
func (c *debugController) ContinueContext(ctx context.Context, threadID int) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	return cli.Continue(ctx, c.resolveThread(threadID))
}

// Next steps over one line.
func (c *debugController) Next(threadID int) error {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.NextContext(ctx, threadID)
}

// NextContext is Next with a caller-supplied context.
func (c *debugController) NextContext(ctx context.Context, threadID int) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	return cli.Next(ctx, c.resolveThread(threadID))
}

// StepIn steps into the next call.
func (c *debugController) StepIn(threadID int) error {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.StepInContext(ctx, threadID)
}

// StepInContext is StepIn with a caller-supplied context.
func (c *debugController) StepInContext(ctx context.Context, threadID int) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	return cli.StepIn(ctx, c.resolveThread(threadID))
}

// StepOut steps out of the current function.
func (c *debugController) StepOut(threadID int) error {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.StepOutContext(ctx, threadID)
}

// StepOutContext is StepOut with a caller-supplied context.
func (c *debugController) StepOutContext(ctx context.Context, threadID int) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	return cli.StepOut(ctx, c.resolveThread(threadID))
}

// Pause halts a running debuggee.
func (c *debugController) Pause(threadID int) error {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.PauseContext(ctx, threadID)
}

// PauseContext is Pause with a caller-supplied context.
func (c *debugController) PauseContext(ctx context.Context, threadID int) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	return cli.Pause(ctx, c.resolveThread(threadID))
}

// --- inspection wrappers --------------------------------------------------

// Threads returns the debuggee threads.
func (c *debugController) Threads() ([]dap.Thread, error) {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.ThreadsContext(ctx)
}

// ThreadsContext is Threads with a caller-supplied context.
func (c *debugController) ThreadsContext(ctx context.Context) ([]dap.Thread, error) {
	cli := c.activeClient()
	if cli == nil {
		return nil, ErrDebugNotStarted
	}
	return cli.Threads(ctx)
}

// StackTrace returns the call stack of threadID, innermost frame first, and
// stores it for Snapshot. threadID may be 0 to use the last stopped thread.
func (c *debugController) StackTrace(threadID int) ([]dap.StackFrame, error) {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.StackTraceContext(ctx, threadID)
}

// StackTraceContext is StackTrace with a caller-supplied context.
func (c *debugController) StackTraceContext(ctx context.Context, threadID int) ([]dap.StackFrame, error) {
	cli := c.activeClient()
	if cli == nil {
		return nil, ErrDebugNotStarted
	}
	frames, err := cli.StackTrace(ctx, c.resolveThread(threadID))
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.cli == cli {
		c.frames = frames
	}
	c.mu.Unlock()
	return frames, nil
}

// Scopes returns the variable scopes of frameID and stores them for Snapshot.
func (c *debugController) Scopes(frameID int) ([]dap.Scope, error) {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.ScopesContext(ctx, frameID)
}

// ScopesContext is Scopes with a caller-supplied context.
func (c *debugController) ScopesContext(ctx context.Context, frameID int) ([]dap.Scope, error) {
	cli := c.activeClient()
	if cli == nil {
		return nil, ErrDebugNotStarted
	}
	scopes, err := cli.Scopes(ctx, frameID)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.cli == cli {
		c.scopes = scopes
	}
	c.mu.Unlock()
	return scopes, nil
}

// Variables returns the children of a scope/variable reference and stores them
// for Snapshot under that reference.
func (c *debugController) Variables(ref int) ([]dap.Variable, error) {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.VariablesContext(ctx, ref)
}

// VariablesContext is Variables with a caller-supplied context.
func (c *debugController) VariablesContext(ctx context.Context, ref int) ([]dap.Variable, error) {
	cli := c.activeClient()
	if cli == nil {
		return nil, ErrDebugNotStarted
	}
	vars, err := cli.Variables(ctx, ref)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.cli == cli {
		c.variables[ref] = vars
	}
	c.mu.Unlock()
	return vars, nil
}

// Evaluate evaluates expr in the context of frameID (0 means no frame). The
// result can be expanded with Variables.
func (c *debugController) Evaluate(expr string, frameID int) (*dap.Variable, error) {
	ctx, cancel := debugRequestContext()
	defer cancel()
	return c.EvaluateContext(ctx, expr, frameID)
}

// EvaluateContext is Evaluate with a caller-supplied context.
func (c *debugController) EvaluateContext(ctx context.Context, expr string, frameID int) (*dap.Variable, error) {
	cli := c.activeClient()
	if cli == nil {
		return nil, ErrDebugNotStarted
	}
	return cli.Evaluate(ctx, expr, frameID)
}

// Refresh fetches the call stack of threadID (0 = last stopped thread), the
// scopes of its top frame and the variables of every scope, then stores them
// for Snapshot. The UI calls this from a goroutine when it observes a stop
// event; Refresh does not wait for events itself.
func (c *debugController) Refresh(ctx context.Context, threadID int) error {
	frames, err := c.StackTraceContext(ctx, threadID)
	if err != nil {
		return err
	}
	if len(frames) == 0 {
		return nil
	}
	scopes, err := c.ScopesContext(ctx, frames[0].ID)
	if err != nil {
		return err
	}
	for _, scope := range scopes {
		if scope.VariablesReference <= 0 {
			continue
		}
		if _, err := c.VariablesContext(ctx, scope.VariablesReference); err != nil {
			return err
		}
	}
	return nil
}

// --- event pump -----------------------------------------------------------

// consumeEvents runs on its own goroutine and is the only writer of the
// event-driven state.
func (c *debugController) consumeEvents(session uint64, cli *dap.Client) {
	for ev := range cli.Events() {
		c.handleEvent(session, ev)
	}
	c.onEventStreamClosed(session)
}

// handleEvent applies one adapter event to the controller state and forwards a
// short description to the OnEvent callback outside the lock.
func (c *debugController) handleEvent(session uint64, ev dap.Event) {
	c.mu.Lock()
	if c.session != session {
		c.mu.Unlock()
		return
	}
	var notify bool
	var message string
	switch ev.Event {
	case dap.EventStopped:
		stopped, err := ev.Stopped()
		if err != nil {
			stopped = dap.StoppedEvent{}
		}
		c.running = false
		c.stopped = true
		c.exited = false
		c.reason = stopped.Reason
		if stopped.ThreadID > 0 {
			c.threadID = stopped.ThreadID
		}
		// Frame and variable references from a previous stop are invalid.
		c.frames = nil
		c.scopes = nil
		c.variables = make(map[int][]dap.Variable)
		c.status = debugStoppedStatus(stopped.Reason)
		message = "stopped:" + stopped.Reason
		notify = true
	case dap.EventContinued:
		c.running = true
		c.stopped = false
		c.exited = false
		c.reason = ""
		c.frames = nil
		c.scopes = nil
		c.variables = make(map[int][]dap.Variable)
		c.status = debugStatusRunning
		message = "continued"
		notify = true
	case dap.EventExited:
		exited, err := ev.Exited()
		if err != nil {
			exited = dap.ExitedEvent{}
		}
		c.exited = true
		c.exitCode = exited.ExitCode
		c.running = false
		c.stopped = false
		c.reason = ""
		c.frames = nil
		c.scopes = nil
		c.variables = make(map[int][]dap.Variable)
		c.status = fmt.Sprintf("已退出（code %d）", exited.ExitCode)
		message = fmt.Sprintf("exited:%d", exited.ExitCode)
		notify = true
	case dap.EventTerminated:
		c.running = false
		c.stopped = false
		c.reason = ""
		if !c.exited {
			c.status = debugStatusTerminated
		}
		message = "terminated"
		notify = true
	case dap.EventInitialized:
		message = "initialized"
		notify = true
	case dap.EventOutput:
		output := ""
		if out, err := ev.Output(); err == nil {
			output = strings.TrimRight(out.Output, "\r\n")
		}
		c.lastEvt = debugTruncateEvent("output:" + output)
		callback := c.onEvent
		c.mu.Unlock()
		if callback != nil {
			callback("output:" + output)
		}
		return
	case dap.EventBreakpoint:
		message = "breakpoint"
		notify = true
	default:
		// process/thread/module/loadedSource events are not interesting for
		// the debugger panel; record the latest one casually.
		c.lastEvt = debugTruncateEvent(ev.Event)
		c.mu.Unlock()
		return
	}
	c.lastEvt = debugTruncateEvent(message)
	callback := c.onEvent
	c.mu.Unlock()
	if notify && callback != nil {
		callback(message)
	}
}

// onEventStreamClosed runs when the DAP connection is gone. It only marks the
// session detached if nobody is tearing it down deliberately.
func (c *debugController) onEventStreamClosed(session uint64) {
	c.mu.Lock()
	if c.session != session || c.closing {
		c.mu.Unlock()
		return
	}
	c.cli = nil
	c.started = false
	c.running = false
	c.stopped = false
	if !c.exited && c.status != debugStatusTerminated {
		c.status = debugStatusDisconnected
	}
	c.lastEvt = "disconnected"
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	callback := c.onEvent
	c.mu.Unlock()
	if callback != nil {
		callback("disconnected")
	}
}

// --- start/stop helpers ---------------------------------------------------

// failStart tears down a partially started session and returns cause.
func (c *debugController) failStart(session uint64, cause error) error {
	c.abortStart(session, cause)
	return cause
}

// abortStart cleans up a session that failed during Start. It is safe to race
// with Stop: whoever observes the session first clears it, and the bumped
// session id keeps the event goroutine from touching the final state.
func (c *debugController) abortStart(session uint64, cause error) {
	c.mu.Lock()
	if c.session != session {
		c.mu.Unlock()
		return
	}
	cli := c.cli
	cmd := c.cmd
	done := c.done
	c.closing = true
	c.status = debugStatusStartFailed
	c.lastEvt = debugTruncateEvent("error:" + cause.Error())
	c.mu.Unlock()

	if cli != nil {
		ctx, cancel := context.WithTimeout(context.Background(), debugAbortWait)
		_ = cli.Disconnect(ctx, true)
		cancel()
		_ = cli.Close()
	}
	if cmd != nil {
		if !debugWaitProc(done, debugAbortWait) && cmd.Process != nil {
			_ = cmd.Process.Kill()
			debugWaitProc(done, debugKillWait)
		}
	}

	c.mu.Lock()
	c.session++
	c.cli = nil
	c.cmd = nil
	c.done = nil
	c.started = false
	c.closing = false
	c.running = false
	c.stopped = false
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	c.mu.Unlock()
}

// debugResolveDlvBinary resolves the Delve executable. An explicit dlvPath
// wins; otherwise "dlv" is looked up in PATH and finally in the usual Go
// install locations (GOPATH/bin, %USERPROFILE%/go/bin), because a Go
// toolchain installed with `go install` is often not on a GUI app's PATH.
func debugResolveDlvBinary(dlvPath string) (string, error) {
	configured := strings.TrimSpace(dlvPath)
	if configured != "" {
		resolved, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("debug: dlvPath %q 不可用: %w", configured, err)
		}
		return resolved, nil
	}
	if resolved, err := exec.LookPath("dlv"); err == nil {
		return resolved, nil
	}
	for _, candidate := range debugDlvFallbackPaths() {
		if resolved, err := exec.LookPath(candidate); err == nil {
			return resolved, nil
		}
	}
	return "", errors.New(
		"debug: 找不到 Delve 可执行文件 dlv（可在 settings.json 的 dlvPath 中指定绝对路径，或安装：go install github.com/go-delve/delve/cmd/dlv@latest）")
}

// debugDlvFallbackPaths lists the conventional `go install` output locations.
func debugDlvFallbackPaths() []string {
	var dirs []string
	if gopath := strings.TrimSpace(os.Getenv("GOPATH")); gopath != "" {
		for _, dir := range filepath.SplitList(gopath) {
			if dir != "" {
				dirs = append(dirs, filepath.Join(dir, "bin"))
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "go", "bin"))
	}
	names := []string{"dlv.exe", "dlv"}
	paths := make([]string, 0, len(dirs)*len(names))
	for _, dir := range dirs {
		for _, name := range names {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths
}

// debugResolveLaunchTarget maps a UI debug target onto the launch arguments
// Delve accepts. Delve's own DAP server has no "auto" mode, so the decision is
// made here: a package directory or a .go file is debugged in "debug" mode, a
// pre-built binary is launched in "exec" mode. It returns the program argument
// for launch, the working directory for both the adapter and the debuggee, and
// the launch mode.
func debugResolveLaunchTarget(target string) (program, workDir, mode string, err error) {
	info, statErr := os.Stat(target)
	if statErr != nil {
		return "", "", "", fmt.Errorf("debug: 调试目标不存在: %w", statErr)
	}
	if info.IsDir() {
		return target, target, "debug", nil
	}
	dir := filepath.Dir(target)
	if strings.EqualFold(filepath.Ext(target), ".go") {
		// Debug the whole package so sibling files of a multi-file main
		// package are available to the compiler.
		return dir, dir, "debug", nil
	}
	return target, dir, "exec", nil
}

// debugPickFreePort asks the OS for an unused TCP port on the loopback
// interface. There is an unavoidable race between closing the listener and
// Delve binding the port, so Start also waits for the adapter to listen.
func debugPickFreePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return addr.Port, nil
}

// debugDialAdapter retries the DAP dial until the adapter accepts the
// connection or timeout elapses. The successful dial is kept: `dlv dap`
// serves exactly one client, so probing the port with a connection that is
// then closed would shut the adapter down before the real client connects.
// Delve starts listening before accepting, so a failed dial simply means the
// listener is not up yet.
func debugDialAdapter(addr string, procDone <-chan struct{}, timeout time.Duration, logTail func() string) (*dap.Client, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		select {
		case <-procDone:
			if tail := strings.TrimSpace(logTail()); tail != "" {
				return nil, fmt.Errorf("debug: dlv 进程已退出: %s", tail)
			}
			return nil, errors.New("debug: dlv 进程已退出")
		default:
		}
		client, err := dap.Dial(addr)
		if err == nil {
			return client, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			if tail := strings.TrimSpace(logTail()); tail != "" {
				return nil, fmt.Errorf("debug: 连接 dlv dap（%s）超时（dlv 输出: %s）: %w", addr, tail, lastErr)
			}
			return nil, fmt.Errorf("debug: 连接 dlv dap（%s）超时: %w", addr, lastErr)
		}
		time.Sleep(debugDialRetry)
	}
}

// debugWaitProc reports whether done was closed before timeout. A nil channel
// reports true, meaning there is no process to wait for.
func debugWaitProc(done <-chan struct{}, timeout time.Duration) bool {
	if done == nil {
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// debugLogBuffer is a small concurrency-safe io.Writer that keeps only the
// last max bytes written to it. It is used to capture adapter diagnostics
// without allowing unbounded memory growth.
type debugLogBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

// Write implements io.Writer, retaining only the tail of the stream.
func (b *debugLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.max
	if limit <= 0 {
		limit = debugLogCap
	}
	b.data = append(b.data, p...)
	if len(b.data) > limit {
		tail := make([]byte, limit)
		copy(tail, b.data[len(b.data)-limit:])
		b.data = tail
	}
	return len(p), nil
}

// String returns the retained tail of the stream.
func (b *debugLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

// --- small state helpers --------------------------------------------------

// debugRequestContext returns a context for a default-timeout request.
func debugRequestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), debugRequestTimeout)
}

// activeClient returns the live DAP client, if any, without holding the lock
// while the request is made.
func (c *debugController) activeClient() *dap.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cli
}

// resolveThread turns a zero thread id into the last stopped thread (or 1, the
// thread Delve always has) so callers can step without tracking ids.
func (c *debugController) resolveThread(threadID int) int {
	if threadID > 0 {
		return threadID
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.threadID > 0 {
		return c.threadID
	}
	return 1
}

// debugStoppedStatus renders the DAP stop reason for the status bar.
func debugStoppedStatus(reason string) string {
	switch reason {
	case "breakpoint":
		return "已暂停（断点）"
	case "entry":
		return "已暂停（入口）"
	case "step":
		return "已暂停（单步）"
	case "pause":
		return "已暂停（暂停）"
	case "exception":
		return "已暂停（异常）"
	case "":
		return "已暂停"
	default:
		return "已暂停（" + reason + "）"
	}
}

// debugTruncateEvent bounds a LastEvent string so the snapshot stays cheap to
// copy; UTF-8 runes are never split.
func debugTruncateEvent(s string) string {
	s = strings.TrimRight(s, "\r\n")
	runes := []rune(s)
	if len(runes) <= debugEventCap {
		return s
	}
	return string(runes[:debugEventCap]) + "…"
}

// debugNormalizeSource cleans a source path for use as a breakpoint map key.
func debugNormalizeSource(file string) string {
	file = strings.TrimSpace(file)
	if file == "" {
		return ""
	}
	return filepath.Clean(file)
}

// debugSortedLines returns the sorted line numbers of set as a copy.
func debugSortedLines(set map[int]bool) []int {
	if len(set) == 0 {
		return nil
	}
	lines := make([]int, 0, len(set))
	for line, on := range set {
		if on && line > 0 {
			lines = append(lines, line)
		}
	}
	sort.Ints(lines)
	if len(lines) == 0 {
		return nil
	}
	return lines
}

// debugUniqueLines returns the sorted, de-duplicated positive line numbers.
func debugUniqueLines(lines []int) []int {
	if len(lines) == 0 {
		return nil
	}
	set := make(map[int]bool, len(lines))
	for _, line := range lines {
		if line > 0 {
			set[line] = true
		}
	}
	return debugSortedLines(set)
}
