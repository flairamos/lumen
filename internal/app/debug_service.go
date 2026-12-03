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
//	// per frame (also while the debug panel is closed):
//	snap := dbg.Snapshot()
//	dbg.RequestRefresh() // schedules at most one background refresh + backoff
//
// All methods that talk to the adapter are synchronous and must therefore be
// called from a goroutine rather than directly from a Gio frame. Snapshot,
// Running, Started, Status, RequestRefresh and the Breakpoint* queries only
// take a mutex and are safe to call on the frame goroutine. ToggleBreakpoint
// updates local state immediately and syncs the adapter from its own
// goroutine.
package app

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
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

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
	// debugRefreshTimeout bounds one asynchronous stop refresh. Keeping it
	// short prevents a wedged adapter from pinning the refresh goroutine; the
	// scheduler retries the same generation with exponential backoff.
	debugRefreshTimeout = 5 * time.Second
	// debugRefreshBackoffBase and debugRefreshBackoffCap grow the retry delay
	// after a failed refresh so a stop with a broken adapter does not reissue
	// the stack/scopes/variables requests at frame rate.
	debugRefreshBackoffBase = 500 * time.Millisecond
	debugRefreshBackoffCap  = 8 * time.Second
	// debugBreakpointIssuesCap bounds the breakpoint warning list copied into
	// each snapshot.
	debugBreakpointIssuesCap = 8
)

// ErrDebugNotStarted is returned by session operations that need a live DAP
// connection while none is established.
var ErrDebugNotStarted = errors.New("debug: 调试会话未启动")

// errDebugRefreshSuperseded marks a refresh that was overtaken by a new stop or
// a new frame selection while its requests were in flight. It is internal: the
// scheduler silently retries it for the newer generation instead of showing it
// as a failure.
var errDebugRefreshSuperseded = errors.New("debug: refresh superseded")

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
	// Started reports whether a session exists (from Start until Stop);
	// it stays true after the debuggee exits.
	Started bool
	// Running reports whether the debuggee is executing (not stopped).
	Running bool
	// Stopped reports whether the debuggee is paused at a stop event.
	Stopped bool
	// Reason is the DAP stop reason of the last stop ("breakpoint", "step",
	// "entry", "pause", "exception", ...). Empty while running.
	Reason string
	// ThreadID is the thread selected by the last stop event (0 if unknown).
	ThreadID int
	// SelectedFrame is the index into Frames whose scopes are shown. A new
	// stop resets it to 0 (the innermost frame).
	SelectedFrame int
	// Frames is the last call stack fetched for ThreadID (innermost first).
	Frames []dap.StackFrame
	// Scopes is the last scope list fetched for the selected frame.
	Scopes []dap.Scope
	// Variables maps a scope/variable reference to the last values fetched
	// for it. It is nil when nothing has been fetched yet.
	Variables map[int][]dap.Variable
	// RefreshError is the last stop-refresh failure that has not been
	// resolved yet (empty once a refresh for the current stop succeeds). The
	// UI shows it in the variables pane and keeps retrying with backoff.
	RefreshError string
	// RefreshDone reports that the current stop's stack, scopes and variables
	// have been fetched successfully, so the panes can distinguish "still
	// loading" from "nothing to show".
	RefreshDone bool
	// BreakpointIssues lists breakpoints the adapter rejected or could not
	// verify, so the debug panel can surface the adapter's messages.
	BreakpointIssues []debugBreakpointIssue
	// Status is a short human-readable status line for the status bar.
	Status string
	// LastEvent is a short description of the most recent debug event.
	LastEvent string
	// Exited reports whether the debuggee exited.
	Exited bool
	// ExitCode is the debuggee exit code once Exited is true.
	ExitCode int
}

// debugGeneration identifies one stopped state of one session. Fetched debug
// data is valid only while both ids are unchanged; the stop epoch is bumped by
// every event that invalidates frames/scopes/variables (stop, continue, exit,
// terminate, disconnect), so an in-flight refresh from an older stop can never
// overwrite the newer stop's data.
type debugGeneration struct {
	session uint64
	stop    uint64
}

// debugBreakpoint is the local bookkeeping for one breakpoint: the user's
// intent (the map key line) plus what the adapter reported for it.
type debugBreakpoint struct {
	// ID is the adapter's breakpoint id (0 until the adapter reports one).
	ID int
	// Verified is true once the adapter confirmed the breakpoint.
	Verified bool
	// Line is the source line the adapter resolved the breakpoint to
	// (0 when it has not answered yet). It can differ from the requested
	// line, e.g. when code starts on the next line.
	Line int
	// Message is the adapter's warning/error text for an unverified
	// breakpoint, or the local sync error when the request itself failed.
	Message string
	// Synced reports that the adapter answered for this breakpoint. A
	// breakpoint that was never sent, or whose sync is still in flight, is
	// "pending" and rendered like a normal breakpoint.
	Synced bool
	// Condition is the expression Delve evaluates before stopping. Empty means
	// an unconditional breakpoint.
	Condition string
}

// debugBreakpointIssue is one breakpoint warning surfaced by Snapshot.
type debugBreakpointIssue struct {
	Path    string
	Line    int
	Message string
}

// debugRefreshState schedules the asynchronous refresh of the current stop.
// It remembers the generation and thread that were requested so the frame
// loop cannot spawn a second refresh for the same stop, and applies
// exponential backoff to failures instead of retrying at frame rate.
type debugRefreshState struct {
	// inFlight counts running refresh goroutines per generation. Old
	// generations are kept until their goroutine observes the cancellation:
	// they must not clear the new generation's in-flight marker.
	inFlight map[debugGeneration]int
	// attempts is the number of consecutive failed refreshes for the current
	// generation, used to compute nextTry.
	attempts int
	// nextTry is the earliest time a retry may start (zero means now).
	nextTry time.Time
	// ok is true once the current generation's frames, scopes and variables
	// were fetched successfully; no further automatic refresh is needed.
	ok bool
	// err is the last refresh failure, kept for the variables pane.
	err string
}

// debugController starts and drives a `dlv dap` session for the editor.
//
// One controller handles one session at a time: call Start, use the stepping
// and inspection methods, then Stop (and only then Start again). It is safe
// for concurrent use; every exported method serializes its state through mu
// and network calls are made without holding the lock.
type debugController struct {
	mu sync.Mutex

	cli  *dap.Client    // live DAP connection, nil when not connected
	cmd  *exec.Cmd      // adapter process, nil once it has been reaped
	done chan struct{}  // closed when the adapter process exits
	job  windows.Handle // kill-on-close job holding the adapter process tree

	// session increments whenever a session starts or stops. Goroutines spawned
	// for an older session compare it before touching state, so late events from
	// a dying session cannot corrupt a fresh one.
	session uint64
	// stopEpoch increments on every event that invalidates fetched frames,
	// scopes and variables. Together with session it forms the generation that
	// refresh goroutines capture before their requests and compare before
	// storing the results.
	stopEpoch uint64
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
	// outputTail keeps the adapter's build-error output long enough to append
	// it to a failed launch message; otherwise users only see "Failed to
	// launch" and have to retry from a terminal to find the compiler error.
	outputTail string

	frames    []dap.StackFrame
	scopes    []dap.Scope
	variables map[int][]dap.Variable
	// selected is the index into frames whose scopes are shown.
	selected int
	// scopesFrame is the frame id the current scopes/variables belong to
	// (0 when no scopes have been stored); it keeps a late scopes response
	// for a previously selected frame from overwriting the new one.
	scopesFrame int

	// refresh schedules and backs off the asynchronous stop refresh.
	refresh debugRefreshState

	// breakpoints is the UI's breakpoint set, keyed by cleaned source path, with
	// the adapter verification state for each requested line. It survives
	// sessions; Start reapplies it to the adapter.
	breakpoints map[string]map[int]debugBreakpoint
	// bpSync increments on every local breakpoint mutation of a file. Async
	// sync responses compare it so a slow request cannot overwrite a newer
	// local edit's verification state.
	bpSync map[string]uint64
	// bpErr is the last breakpoint sync transport error, emptied by the next
	// successful sync.
	bpErr string

	// launchArgs/launchEnv are passed to the next Start's launch request; they
	// are empty by default so the debuggee inherits the adapter's environment
	// and gets no program arguments.
	launchArgs []string
	launchEnv  map[string]string

	onEvent func(string)
}

// newDebugController returns an idle controller with no adapter process.
func newDebugController() *debugController {
	return &debugController{
		status:      debugStatusIdle,
		variables:   make(map[int][]dap.Variable),
		breakpoints: make(map[string]map[int]debugBreakpoint),
		bpSync:      make(map[string]uint64),
		refresh: debugRefreshState{
			inFlight: make(map[debugGeneration]int),
		},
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
//	"refreshed"  (an asynchronous stop refresh finished; redraw)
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
// Start launches a debug session for a Go file, package directory or executable.
func (c *debugController) Start(programDir, dlvPath string) error {
	programDir = strings.TrimSpace(programDir)
	if programDir == "" {
		return errors.New("debug: 未指定调试目标")
	}
	if abs, err := filepath.Abs(programDir); err == nil {
		programDir = abs
	}
	program, workDir, mode, err := debugResolveLaunchTarget(programDir)
	if err != nil {
		return err
	}
	return c.startResolved(program, workDir, mode, dlvPath)
}

// StartTest launches Delve in test mode for the package that owns the active
// test file. It reuses the same DAP session machinery as ordinary debugging.
func (c *debugController) StartTest(programDir, dlvPath string) error {
	programDir = strings.TrimSpace(programDir)
	if programDir == "" {
		return errors.New("debug: 未指定测试包")
	}
	if abs, err := filepath.Abs(programDir); err == nil {
		programDir = abs
	}
	program, workDir := debugTestTarget(programDir)
	if program == "" {
		return errors.New("debug: 测试包路径无效")
	}
	return c.startResolved(program, workDir, "test", dlvPath)
}

// startResolved starts the adapter once the launch target has been resolved by
// Start or StartTest.
func (c *debugController) startResolved(program, workDir, mode, dlvPath string) error {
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
	c.selected = 0
	c.scopesFrame = 0
	c.invalidateStopsLocked()
	c.resetBreakpointVerificationLocked()
	c.status = debugStatusStarting
	c.lastEvt = ""
	c.outputTail = ""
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
	// Reap the adapter from the moment it exists: if the session is torn down
	// while the handshake is still running, nobody else owns a cmd reference
	// yet and Stop cannot wait for it.
	procDone := make(chan struct{})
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

	// Put dlv and every process it spawns (the compiled __debug_bin*.exe
	// debuggee) into a kill-on-close job, so a failed disconnect cannot leave
	// the debuggee running after we kill the adapter.
	job := debugNewKillJob(cmd)

	c.mu.Lock()
	// Stop may have run while the adapter was starting (started was already
	// true). Register the process only when the session still wants it;
	// otherwise the killer below is the only owner and Stop does not have to
	// know about it.
	stale := c.session != session || c.closing
	if !stale {
		c.cmd = cmd
		c.done = procDone
		c.job = job
	}
	c.mu.Unlock()
	if stale {
		debugTerminateProcessTree(cmd, job)
		debugWaitProc(procDone, debugKillWait)
		return c.failStart(session, errors.New("debug: 启动被取消"))
	}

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
	launchArgs := c.launchArguments(program, workDir, mode)
	launchCtx, cancelLaunch := context.WithTimeout(context.Background(), debugLaunchWait)
	_, err = cli.Launch(launchCtx, launchArgs)
	cancelLaunch()
	if err != nil {
		c.mu.Lock()
		detail := strings.TrimSpace(c.outputTail)
		c.mu.Unlock()
		if detail != "" {
			err = fmt.Errorf("%w\n%s", err, detail)
		}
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
		// A job may survive a crashed adapter whose cmd has already been
		// reaped; close it so a stray debuggee does not outlive the session.
		job := c.detachJobLocked()
		c.resetSessionStateLocked()
		c.resetBreakpointVerificationLocked()
		c.status = debugStatusIdle
		c.mu.Unlock()
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return nil
	}
	session := c.session
	cli := c.cli
	cmd := c.cmd
	done := c.done
	job := c.detachJobLocked()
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
		if !debugWaitProc(done, debugProcWait) {
			// The adapter ignored or never received the disconnect. Kill the
			// whole tree: closing the job object also terminates the compiled
			// debuggee, which a plain cmd.Process.Kill would leave running.
			debugTerminateProcessTree(cmd, job)
			job = 0 // consumed by debugTerminateProcessTree
			debugWaitProc(done, debugKillWait)
		}
	}
	if job != 0 {
		// Disconnect succeeded but the adapter may have left the debuggee
		// behind; the job is the last ownership anchor for the tree.
		_ = windows.CloseHandle(job)
	}

	c.mu.Lock()
	if c.session == session {
		c.session++ // ignore any late event from the session that just ended
	}
	c.cli = nil
	c.cmd = nil
	c.done = nil
	c.job = 0
	c.started = false
	c.closing = false
	c.resetSessionStateLocked()
	c.resetBreakpointVerificationLocked()
	c.status = debugStatusIdle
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
	selected := c.selected
	if selected < 0 || selected >= len(c.frames) {
		selected = 0
	}
	snap := debugSnapshot{
		Started:       c.started,
		Running:       c.running,
		Stopped:       c.stopped,
		Reason:        c.reason,
		ThreadID:      c.threadID,
		SelectedFrame: selected,
		Status:        c.status,
		LastEvent:     c.lastEvt,
		Exited:        c.exited,
		ExitCode:      c.exitCode,
		RefreshError:  c.refresh.err,
		RefreshDone:   c.refresh.ok,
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
	snap.BreakpointIssues = c.breakpointIssuesLocked()
	return snap
}

// StoppedLineFor is a cheap gutter query: unlike Snapshot it copies no frames
// or variables, so rendering one row per visible line does not deep-copy the
// entire debugger state every frame. The returned line is 0-based and belongs
// to the currently selected frame; editors with folds must map it back to
// display coordinates with Tab.debugDisplayLine.
func (c *debugController) StoppedLineFor(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.stopped || len(c.frames) == 0 {
		return -1
	}
	fr, ok := c.selectedFrameLocked()
	if !ok || fr.Line <= 0 || !samePath(fr.Source.Path, path) {
		return -1
	}
	return fr.Line - 1
}

// HasBreakpointAt is the allocation-free counterpart to Breakpoints(). line is
// 0-based, like the editor gutter rows.
func (c *debugController) HasBreakpointAt(path string, line int) bool {
	file := debugNormalizeSource(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.breakpoints[file][line+1]
	return ok
}

// BreakpointVerifiedAt reports whether the adapter verified the breakpoint at
// the 0-based line. It is false for pending breakpoints and for local-only
// breakpoints that have no session yet.
func (c *debugController) BreakpointVerifiedAt(path string, line int) bool {
	b, ok := c.breakpointAt(path, line)
	return ok && b.Synced && b.Verified
}

// BreakpointUnverifiedAt reports whether the adapter explicitly rejected the
// breakpoint at the 0-based line (typically "no code at line N"). The gutter
// can draw a hollow dot or warning marker for these.
func (c *debugController) BreakpointUnverifiedAt(path string, line int) bool {
	b, ok := c.breakpointAt(path, line)
	return ok && b.Synced && !b.Verified
}

// BreakpointResolvedLineAt returns the 0-based source line the adapter resolved
// the breakpoint to, falling back to the requested line. Editors use it to draw
// the marker where the code actually starts when Delve moved it.
func (c *debugController) BreakpointResolvedLineAt(path string, line int) int {
	b, ok := c.breakpointAt(path, line)
	if !ok || b.Line <= 0 {
		return line
	}
	return b.Line - 1
}

// BreakpointMessageAt returns the adapter warning/error text for the 0-based
// line, if there is one.
func (c *debugController) BreakpointMessageAt(path string, line int) (string, bool) {
	b, ok := c.breakpointAt(path, line)
	if !ok || b.Message == "" {
		return "", false
	}
	return b.Message, true
}

// LastBreakpointError returns the last transport failure of a breakpoint sync,
// or "" when the last sync succeeded. It lets the UI warn without blocking on
// the adapter.
func (c *debugController) LastBreakpointError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bpErr
}

// breakpointAt is the shared lookup for the query helpers above.
func (c *debugController) breakpointAt(path string, line int) (debugBreakpoint, bool) {
	file := debugNormalizeSource(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.breakpoints[file][line+1]
	return b, ok
}

// --- breakpoints ----------------------------------------------------------

// ToggleBreakpoint flips the breakpoint at file:line (1-based) and reports the
// new local state. The local edit is applied immediately and is authoritative
// for the UI; when a session is live the adapter is synced on a background
// goroutine, so this never blocks. F9 and the gutter are handled on the Gio
// frame goroutine, and a synchronous round trip there freezes the editor while
// Delve halts the debuggee to apply breakpoints.
//
// Before Start the change is only recorded locally and is applied by Start.
func (c *debugController) ToggleBreakpoint(file string, line int) (bool, error) {
	file = debugNormalizeSource(file)
	if file == "" || line <= 0 {
		return false, errors.New("debug: 断点位置无效")
	}

	c.mu.Lock()
	set := c.breakpoints[file]
	if set == nil {
		set = make(map[int]debugBreakpoint)
		c.breakpoints[file] = set
	}
	_, exists := set[line]
	on := !exists
	if on {
		set[line] = debugBreakpoint{}
	} else {
		delete(set, line)
		if len(set) == 0 {
			delete(c.breakpoints, file)
		}
	}
	specs := debugBreakpointSpecs(set)
	gen := c.bumpBreakpointSyncLocked(file)
	cli := c.cli
	c.mu.Unlock()

	if cli == nil {
		return on, nil
	}
	go func() {
		res, err := c.requestBreakpoints(cli, file, specs)
		c.applyBreakpointSync(file, gen, debugSpecLines(specs), res, err)
		c.notifyEvent("breakpoint")
	}()
	return on, nil
}

// SetBreakpointCondition applies or clears an expression condition on one
// breakpoint. It creates the breakpoint when it does not exist yet, so the user
// can set a condition and then run without an extra F9. Local state is updated
// immediately; adapter synchronization happens in the background.
func (c *debugController) SetBreakpointCondition(file string, line int, condition string) (bool, error) {
	file = debugNormalizeSource(file)
	if file == "" || line <= 0 {
		return false, errors.New("debug: 断点位置无效")
	}
	condition = strings.TrimSpace(condition)
	c.mu.Lock()
	set := c.breakpoints[file]
	if set == nil {
		set = make(map[int]debugBreakpoint)
		c.breakpoints[file] = set
	}
	b := set[line]
	b.Condition = condition
	b.Verified = false
	b.Synced = false
	b.Message = ""
	set[line] = b
	specs := debugBreakpointSpecs(set)
	gen := c.bumpBreakpointSyncLocked(file)
	cli := c.cli
	c.mu.Unlock()
	if cli == nil {
		return true, nil
	}
	go func() {
		res, err := c.requestBreakpoints(cli, file, specs)
		c.applyBreakpointSync(file, gen, debugSpecLines(specs), res, err)
		c.notifyEvent("breakpoint")
	}()
	return true, nil
}

// BreakpointCondition returns the condition stored for a line, empty for an
// unconditional or missing breakpoint.
func (c *debugController) BreakpointCondition(file string, line int) string {
	file = debugNormalizeSource(file)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.breakpoints[file][line].Condition
}

// SetBreakpoints replaces the breakpoint set of file with lines (1-based,
// de-duplicated and sorted) and syncs it to the adapter when connected.
// Passing nil or an empty slice clears the file's breakpoints. Local state is
// updated even when the adapter sync fails, so the UI keeps reflecting the
// user's intent; the error is returned for reporting.
//
// Unlike ToggleBreakpoint this waits for the adapter response; it is intended
// for callers that are not on the UI goroutine (bulk edits, tests).
func (c *debugController) SetBreakpoints(file string, lines []int) error {
	file = debugNormalizeSource(file)
	if file == "" {
		return errors.New("debug: 未指定断点文件")
	}
	clean := debugUniqueLines(lines)

	c.mu.Lock()
	old := c.breakpoints[file]
	if len(clean) == 0 {
		delete(c.breakpoints, file)
	} else {
		set := make(map[int]debugBreakpoint, len(clean))
		for _, line := range clean {
			// Keep the verification of lines that stay; reset it only for
			// lines added by this call.
			set[line] = old[line]
		}
		c.breakpoints[file] = set
	}
	specs := debugBreakpointSpecs(c.breakpoints[file])
	gen := c.bumpBreakpointSyncLocked(file)
	cli := c.cli
	c.mu.Unlock()

	if cli == nil {
		return nil
	}
	return c.syncBreakpoints(cli, file, specs, gen)
}

// Breakpoints returns the sorted line numbers with breakpoints in file. The
// returned slice is a copy.
func (c *debugController) Breakpoints(file string) []int {
	file = debugNormalizeSource(file)
	c.mu.Lock()
	defer c.mu.Unlock()
	return debugSortedBreakpointLines(c.breakpoints[file])
}

// AllBreakpoints returns a copy of the whole breakpoint map, keyed by source
// path, with sorted line numbers. Empty files are omitted.
func (c *debugController) AllBreakpoints() map[string][]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string][]int, len(c.breakpoints))
	for file, set := range c.breakpoints {
		if lines := debugSortedBreakpointLines(set); len(lines) > 0 {
			out[file] = lines
		}
	}
	return out
}

// breakpointIssuesLocked collects the breakpoints that need a warning in the
// debug panel. It is called with c.mu held.
func (c *debugController) breakpointIssuesLocked() []debugBreakpointIssue {
	if len(c.breakpoints) == 0 && c.bpErr == "" {
		return nil
	}
	files := make([]string, 0, len(c.breakpoints))
	for file := range c.breakpoints {
		files = append(files, file)
	}
	sort.Strings(files)
	var out []debugBreakpointIssue
	for _, file := range files {
		set := c.breakpoints[file]
		for _, line := range debugSortedBreakpointLines(set) {
			b := set[line]
			if b.Message == "" && (!b.Synced || b.Verified) {
				continue
			}
			msg := b.Message
			if msg == "" {
				msg = "断点未验证"
			}
			out = append(out, debugBreakpointIssue{Path: file, Line: line, Message: msg})
			if len(out) >= debugBreakpointIssuesCap {
				return out
			}
		}
	}
	if c.bpErr != "" && len(out) < debugBreakpointIssuesCap {
		out = append(out, debugBreakpointIssue{Message: c.bpErr})
	}
	return out
}

// bumpBreakpointSyncLocked invalidates in-flight sync responses for file and
// returns the new generation. It is called with c.mu held.
func (c *debugController) bumpBreakpointSyncLocked(file string) uint64 {
	if c.bpSync == nil {
		c.bpSync = make(map[string]uint64)
	}
	c.bpSync[file]++
	return c.bpSync[file]
}

// resetBreakpointVerificationLocked forgets adapter verification after a
// session ended: the ids and "verified" flags belong to the dead adapter.
func (c *debugController) resetBreakpointVerificationLocked() {
	for file, set := range c.breakpoints {
		for line, b := range set {
			b.ID = 0
			b.Verified = false
			b.Line = 0
			b.Message = ""
			b.Synced = false
			set[line] = b
		}
		c.bumpBreakpointSyncLocked(file)
	}
	c.bpErr = ""
}

// applyStoredBreakpoints pushes the breakpoints collected before Start to a
// freshly configured adapter. Failures are non-fatal: the session is still
// usable and the user may re-toggle.
func (c *debugController) applyStoredBreakpoints(session uint64, cli *dap.Client) {
	type syncRequest struct {
		file  string
		specs []dap.BreakpointSpec
		gen   uint64
	}
	c.mu.Lock()
	requests := make([]syncRequest, 0, len(c.breakpoints))
	for file, set := range c.breakpoints {
		if specs := debugBreakpointSpecs(set); len(specs) > 0 {
			requests = append(requests, syncRequest{file: file, specs: specs, gen: c.bpSync[file]})
		}
	}
	c.mu.Unlock()

	sort.Slice(requests, func(i, j int) bool { return requests[i].file < requests[j].file })
	for _, req := range requests {
		c.mu.Lock()
		stale := c.session != session || c.cli != cli
		c.mu.Unlock()
		if stale {
			return
		}
		_ = c.syncBreakpoints(cli, req.file, req.specs, req.gen)
	}
}

// requestBreakpoints performs one setBreakpoints round trip. The client
// serializes writes, so calls for different files are safe to issue
// concurrently.
func (c *debugController) requestBreakpoints(cli *dap.Client, file string, specs []dap.BreakpointSpec) (*dap.SetBreakpointsResponse, error) {
	if cli == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), debugRequestTimeout)
	defer cancel()
	res, err := cli.SetBreakpointsWithConditions(ctx, file, specs)
	if err != nil {
		return nil, fmt.Errorf("debug: 同步断点失败: %w", err)
	}
	return res, nil
}

// syncBreakpoints sends one setBreakpoints request and stores the adapter's
// verification. It blocks and is therefore only called from worker goroutines.
func (c *debugController) syncBreakpoints(cli *dap.Client, file string, specs []dap.BreakpointSpec, gen uint64) error {
	if cli == nil {
		return nil
	}
	res, err := c.requestBreakpoints(cli, file, specs)
	lines := make([]int, len(specs))
	for i, spec := range specs {
		lines[i] = spec.Line
	}
	c.applyBreakpointSync(file, gen, lines, res, err)
	return err
}

// applyBreakpointSync stores the adapter verdict for the breakpoints requested
// by one sync. A response is ignored when a newer local edit happened while the
// request was in flight, so an old "verified" cannot resurrect a removed
// breakpoint's state.
func (c *debugController) applyBreakpointSync(file string, gen uint64, sent []int, res *dap.SetBreakpointsResponse, reqErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bpSync[file] != gen {
		return
	}
	set := c.breakpoints[file]
	if reqErr != nil {
		c.bpErr = debugTruncateEvent(reqErr.Error())
		for _, line := range sent {
			if b, ok := set[line]; ok {
				b.Verified = false
				b.Synced = false
				b.Message = reqErr.Error()
				set[line] = b
			}
		}
		return
	}
	c.bpErr = ""
	if res == nil {
		return
	}
	for i, line := range sent {
		if i >= len(res.Breakpoints) {
			break
		}
		b, ok := set[line]
		if !ok {
			continue
		}
		rb := res.Breakpoints[i]
		b.Synced = true
		b.Verified = rb.Verified
		b.ID = rb.ID
		b.Message = strings.TrimSpace(rb.Message)
		if rb.Line > 0 {
			b.Line = rb.Line
		}
		set[line] = b
	}
}

// applyBreakpointEventLocked applies a DAP "breakpoint" event to the local
// breakpoint bookkeeping. Breakpoints can change outside our own
// setBreakpoints calls (the adapter reports bind/unbind changes), and those
// events are the only place the adapter's verdict is available then.
func (c *debugController) applyBreakpointEventLocked(evt dap.BreakpointEvent) {
	bp := evt.Breakpoint
	file := debugNormalizeSource(bp.Source.Path)
	if file == "" || bp.Line <= 0 {
		return
	}
	set := c.breakpoints[file]
	switch evt.Reason {
	case "removed":
		if bp.ID > 0 {
			for line, b := range set {
				if b.ID == bp.ID {
					delete(set, line)
				}
			}
		} else {
			delete(set, bp.Line)
		}
		if len(set) == 0 {
			delete(c.breakpoints, file)
		}
		return
	case "new", "changed", "":
	default:
		// Unknown reasons (e.g. "old") still carry a breakpoint snapshot;
		// treating them like "changed" is the safe superset.
	}
	if set == nil {
		set = make(map[int]debugBreakpoint)
		c.breakpoints[file] = set
	}
	// Prefer the id: Delve may move a breakpoint to the next executable line,
	// so matching by line alone could miss it.
	matched := -1
	if bp.ID > 0 {
		for line, b := range set {
			if b.ID == bp.ID {
				matched = line
				break
			}
		}
	}
	if matched < 0 {
		if _, ok := set[bp.Line]; ok {
			matched = bp.Line
		}
	}
	if matched < 0 {
		// The adapter knows a breakpoint we did not track; adopt it so the
		// gutter and the warning list agree with the session state.
		set[bp.Line] = debugBreakpoint{}
		matched = bp.Line
	}
	b := set[matched]
	b.Synced = true
	b.Verified = bp.Verified
	b.ID = bp.ID
	b.Message = strings.TrimSpace(bp.Message)
	if bp.Line > 0 {
		b.Line = bp.Line
	}
	set[matched] = b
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
	// Capture the generation before the request: if a stop/continue lands
	// while the response is in flight, the result belongs to a dead stop and
	// must not be stored.
	gen := c.currentGeneration()
	frames, err := cli.StackTrace(ctx, c.resolveThread(threadID))
	if err != nil {
		return nil, err
	}
	c.storeFrames(gen, cli, frames)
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
	gen := c.currentGeneration()
	scopes, err := cli.Scopes(ctx, frameID)
	if err != nil {
		return nil, err
	}
	c.storeScopes(gen, cli, frameID, scopes)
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
	gen := c.currentGeneration()
	vars, err := cli.Variables(ctx, ref)
	if err != nil {
		return nil, err
	}
	c.storeVariables(gen, cli, 0, ref, vars)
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
// scopes of the selected frame and the variables of every scope, then stores
// them for Snapshot. It captures the stop generation before its first request
// and discards every result that arrives after a newer stop, so a slow refresh
// cannot overwrite the current location.
//
// A failure in one scope's variables does not abort the remaining scopes; the
// error is returned (and remembered for Snapshot.RefreshError) so the caller
// can retry. The UI uses RequestRefresh, which also applies retry backoff.
func (c *debugController) Refresh(ctx context.Context, threadID int) error {
	gen := c.currentGeneration()
	err := c.refreshStop(ctx, threadID, gen)
	c.recordRefreshResult(gen, err)
	if errors.Is(err, errDebugRefreshSuperseded) {
		// A newer stop or frame selection owns the panes now; the caller has
		// nothing to retry and no error to show.
		return nil
	}
	return err
}

// refresh is Refresh with an explicit generation, used by the UI scheduler so
// the generation belongs to the stop the refresh was requested for even if the
// goroutine starts slightly later.
func (c *debugController) refreshStop(ctx context.Context, threadID int, gen debugGeneration) error {
	cli := c.activeClient()
	if cli == nil {
		return ErrDebugNotStarted
	}
	frames, err := cli.StackTrace(ctx, c.resolveThread(threadID))
	if err != nil {
		return fmt.Errorf("debug: 获取调用栈失败: %w", err)
	}
	if !c.storeFrames(gen, cli, frames) {
		// Superseded by a newer stop: there is nothing to show for this one.
		return errDebugRefreshSuperseded
	}
	if len(frames) == 0 {
		return nil
	}

	c.mu.Lock()
	// Re-check under the lock: a stop event may have cleared the frames
	// between storeFrames and this read (the refresh would index a nil
	// slice otherwise).
	if !c.generationCurrentLocked(gen) || len(c.frames) == 0 {
		c.mu.Unlock()
		return errDebugRefreshSuperseded
	}
	selected := c.selected
	if selected < 0 || selected >= len(c.frames) {
		selected = 0
	}
	frameID := c.frames[selected].ID
	c.mu.Unlock()
	if frameID <= 0 {
		return nil
	}

	scopes, err := cli.Scopes(ctx, frameID)
	if err != nil {
		return fmt.Errorf("debug: 获取变量作用域失败: %w", err)
	}
	if !c.storeScopes(gen, cli, frameID, scopes) {
		// The user selected another frame while the request was in flight;
		// the scheduler must fetch scopes for the new selection.
		return errDebugRefreshSuperseded
	}

	// Fetch every scope even when one fails: a single unavailable scope must
	// not leave the whole variables pane empty.
	var firstErr error
	for _, scope := range scopes {
		if scope.VariablesReference <= 0 {
			continue
		}
		vars, err := cli.Variables(ctx, scope.VariablesReference)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("debug: 获取变量失败: %w", err)
			}
			continue
		}
		c.storeVariables(gen, cli, frameID, scope.VariablesReference, vars)
	}
	return firstErr
}

// RequestRefresh is called once per UI frame. It starts at most one background
// refresh for the current stop generation, remembers the requested generation
// and thread, and applies exponential backoff after failures instead of
// launching a new three-request refresh every frame. It never blocks on the
// adapter.
func (c *debugController) RequestRefresh() {
	c.mu.Lock()
	if !c.refreshDueLocked() {
		c.mu.Unlock()
		return
	}
	gen := c.generationLocked()
	thread := c.threadID
	if c.refresh.inFlight == nil {
		c.refresh.inFlight = make(map[debugGeneration]int)
	}
	c.refresh.inFlight[gen]++
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), debugRefreshTimeout)
		defer cancel()
		err := c.refreshStop(ctx, thread, gen)
		c.finishRefresh(gen, err)
		c.notifyEvent("refreshed")
	}()
}

// refreshDueLocked decides whether the frame loop should start a refresh.
func (c *debugController) refreshDueLocked() bool {
	if !c.stopped || c.cli == nil || c.refresh.ok {
		return false
	}
	gen := c.generationLocked()
	if c.refresh.inFlight[gen] > 0 {
		return false
	}
	if !c.refresh.nextTry.IsZero() && time.Now().Before(c.refresh.nextTry) {
		return false
	}
	return true
}

// finishRefresh updates the scheduling state after a scheduled refresh. Results
// from an older generation are ignored: they were superseded by a new stop,
// whose own refresh is tracked separately.
func (c *debugController) finishRefresh(gen debugGeneration, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.refresh.inFlight[gen]; n <= 1 {
		delete(c.refresh.inFlight, gen)
	} else {
		c.refresh.inFlight[gen] = n - 1
	}
	if gen != c.generationLocked() {
		return
	}
	if errors.Is(err, errDebugRefreshSuperseded) {
		// Keep ok=false so the next frame starts the refresh for the new
		// generation, but do not count it as a failure or back off.
		c.refresh.ok = false
		c.refresh.err = ""
		c.refresh.attempts = 0
		c.refresh.nextTry = time.Time{}
		return
	}
	if err == nil {
		c.refresh.ok = true
		c.refresh.err = ""
		c.refresh.attempts = 0
		c.refresh.nextTry = time.Time{}
		return
	}
	c.refresh.ok = false
	c.refresh.err = debugTruncateEvent(err.Error())
	c.refresh.attempts++
	c.refresh.nextTry = time.Now().Add(debugRefreshBackoff(c.refresh.attempts))
}

// recordRefreshResult records a caller-driven Refresh (the live test, or a
// future UI path) without touching the in-flight counter it did not use.
func (c *debugController) recordRefreshResult(gen debugGeneration, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.generationLocked() {
		return
	}
	if errors.Is(err, errDebugRefreshSuperseded) {
		// The data belongs to an old selection; leave ok=false so the next
		// frame retries for the current one.
		c.refresh.ok = false
		c.refresh.err = ""
		return
	}
	if err == nil {
		c.refresh.ok = true
		c.refresh.err = ""
		c.refresh.attempts = 0
		c.refresh.nextTry = time.Time{}
		return
	}
	c.refresh.ok = false
	c.refresh.err = debugTruncateEvent(err.Error())
}

// debugRefreshBackoff returns the retry delay after n consecutive failures.
func debugRefreshBackoff(n int) time.Duration {
	if n < 1 {
		return 0
	}
	delay := debugRefreshBackoffBase
	for i := 1; i < n && delay < debugRefreshBackoffCap; i++ {
		delay *= 2
	}
	if delay > debugRefreshBackoffCap {
		delay = debugRefreshBackoffCap
	}
	return delay
}

// --- generation helpers ---------------------------------------------------

// currentGeneration returns the generation of the state currently displayed.
func (c *debugController) currentGeneration() debugGeneration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generationLocked()
}

// generationLocked returns the current generation; c.mu must be held.
func (c *debugController) generationLocked() debugGeneration {
	return debugGeneration{session: c.session, stop: c.stopEpoch}
}

// generationCurrentLocked reports whether gen still describes the live stop.
// c.mu must be held.
func (c *debugController) generationCurrentLocked(gen debugGeneration) bool {
	return c.session == gen.session && c.stopEpoch == gen.stop
}

// storeFrames stores a stack trace only if it belongs to the live generation
// and connection.
func (c *debugController) storeFrames(gen debugGeneration, cli *dap.Client, frames []dap.StackFrame) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.generationCurrentLocked(gen) || c.cli != cli {
		return false
	}
	c.frames = frames
	if c.selected >= len(frames) {
		c.selected = 0
	}
	return true
}

// storeScopes stores scopes only when they match the live generation, the live
// connection and the currently selected frame.
func (c *debugController) storeScopes(gen debugGeneration, cli *dap.Client, frameID int, scopes []dap.Scope) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.generationCurrentLocked(gen) || c.cli != cli {
		return false
	}
	if id, ok := c.selectedFrameIDLocked(); !ok || id != frameID {
		return false
	}
	c.scopes = scopes
	c.scopesFrame = frameID
	c.variables = make(map[int][]dap.Variable)
	return true
}

// storeVariables stores one scope's variables only for the live generation.
// When frameID is non-zero it must still be the frame whose scopes are shown,
// so a late response for a previous frame selection is dropped.
func (c *debugController) storeVariables(gen debugGeneration, cli *dap.Client, frameID, ref int, vars []dap.Variable) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.generationCurrentLocked(gen) || c.cli != cli {
		return false
	}
	if frameID != 0 && c.scopesFrame != frameID {
		return false
	}
	if c.variables == nil {
		c.variables = make(map[int][]dap.Variable)
	}
	c.variables[ref] = vars
	return true
}

// invalidateStopsLocked starts a new stop generation: every in-flight refresh
// becomes stale and the scheduler forgets the previous stop's backoff.
// c.mu must be held.
func (c *debugController) invalidateStopsLocked() {
	c.stopEpoch++
	c.refresh.attempts = 0
	c.refresh.nextTry = time.Time{}
	c.refresh.ok = false
	c.refresh.err = ""
	c.selected = 0
	c.scopesFrame = 0
}

// selectedFrameLocked returns the stack frame whose scopes are shown.
func (c *debugController) selectedFrameLocked() (dap.StackFrame, bool) {
	if len(c.frames) == 0 {
		return dap.StackFrame{}, false
	}
	idx := c.selected
	if idx < 0 || idx >= len(c.frames) {
		idx = 0
	}
	return c.frames[idx], true
}

// selectedFrameIDLocked returns the id of the selected stack frame (0 when
// there is none).
func (c *debugController) selectedFrameIDLocked() (int, bool) {
	fr, ok := c.selectedFrameLocked()
	if !ok || fr.ID <= 0 {
		return 0, false
	}
	return fr.ID, true
}

// SelectFrame selects the stack frame whose variables are shown. It clears the
// old scopes immediately and fetches the new frame's scopes on a goroutine, so
// clicking a frame never blocks the UI and never shows the previous frame's
// variables.
func (c *debugController) SelectFrame(idx int) bool {
	c.mu.Lock()
	if len(c.frames) == 0 {
		c.mu.Unlock()
		return false
	}
	if idx < 0 {
		idx = 0
	} else if idx >= len(c.frames) {
		idx = len(c.frames) - 1
	}
	if idx == c.selected {
		c.mu.Unlock()
		// Re-clicking the selected frame is also a manual retry, useful when
		// the scopes request failed and the next backoff has not elapsed yet.
		c.RequestRefresh()
		return true
	}
	c.selected = idx
	c.scopes = nil
	c.scopesFrame = 0
	c.variables = make(map[int][]dap.Variable)
	// The stop's data is only partially loaded for the new selection, so the
	// scheduler may start (or retry) a refresh for it.
	c.refresh.ok = false
	c.refresh.err = ""
	c.refresh.attempts = 0
	c.refresh.nextTry = time.Time{}
	c.mu.Unlock()
	c.RequestRefresh()
	return true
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
		// A new stop invalidates every frame/scope/variable reference and
		// every in-flight refresh from the previous stop.
		c.invalidateStopsLocked()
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
		c.invalidateStopsLocked()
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
		c.invalidateStopsLocked()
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
		c.invalidateStopsLocked()
		c.running = false
		c.stopped = false
		c.reason = ""
		c.frames = nil
		c.scopes = nil
		c.variables = make(map[int][]dap.Variable)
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
			if out.Category == "stderr" && strings.Contains(out.Output, "Build Error") {
				c.outputTail = debugTruncate(out.Output, 2000)
			}
		}
		c.lastEvt = debugTruncateEvent("output:" + output)
		callback := c.onEvent
		c.mu.Unlock()
		if callback != nil {
			callback("output:" + output)
		}
		return
	case dap.EventBreakpoint:
		// Verify/reject bookkeeping comes from the event body, not just from
		// the setBreakpoints response: Delve also reports breakpoints bound
		// or rejected after configuration.
		if evt, err := ev.Breakpoint(); err == nil {
			c.applyBreakpointEventLocked(evt)
		}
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
	c.invalidateStopsLocked()
	if !c.exited && c.status != debugStatusTerminated {
		c.status = debugStatusDisconnected
	}
	c.lastEvt = "disconnected"
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	// The connection is gone, so nothing can observe the adapter or the
	// debuggee any more. Reap the whole tree instead of leaving a stray
	// __debug_bin*.exe behind when the adapter exited without a disconnect.
	cmd := c.cmd
	job := c.detachJobLocked()
	c.resetBreakpointVerificationLocked()
	callback := c.onEvent
	c.mu.Unlock()
	debugTerminateProcessTree(cmd, job)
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
// session id keeps the event goroutine from touching the final state. A live
// adapter process is always killed as a tree, even when the session already
// changed, so a failed start cannot leak the debuggee.
func (c *debugController) abortStart(session uint64, cause error) {
	c.mu.Lock()
	if c.session != session {
		// A concurrent Stop already owns the teardown; it has seen (or will
		// see) the same cmd. Nothing else to do.
		c.mu.Unlock()
		return
	}
	cli := c.cli
	cmd := c.cmd
	done := c.done
	job := c.detachJobLocked()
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
		if !debugWaitProc(done, debugAbortWait) {
			debugTerminateProcessTree(cmd, job)
			job = 0 // consumed
			debugWaitProc(done, debugKillWait)
		}
	}
	if job != 0 {
		_ = windows.CloseHandle(job)
	}

	c.mu.Lock()
	// Stop may have completed while the adapter was shutting down; in that
	// case it owns the final state and already bumped the session.
	if c.session != session {
		c.mu.Unlock()
		return
	}
	c.session++
	c.cli = nil
	c.cmd = nil
	c.done = nil
	c.started = false
	c.closing = false
	c.resetSessionStateLocked()
	c.resetBreakpointVerificationLocked()
	c.mu.Unlock()
}

// detachJobLocked hands the kill-on-close job handle to the caller and clears
// it, so exactly one teardown path closes it. c.mu must be held.
func (c *debugController) detachJobLocked() windows.Handle {
	job := c.job
	c.job = 0
	return job
}

// resetSessionStateLocked clears the per-session debugger data and starts a
// new stop generation so in-flight refreshes cannot repopulate it. c.mu must
// be held.
func (c *debugController) resetSessionStateLocked() {
	c.running = false
	c.stopped = false
	c.exited = false
	c.exitCode = 0
	c.reason = ""
	c.threadID = 0
	c.frames = nil
	c.scopes = nil
	c.variables = make(map[int][]dap.Variable)
	c.scopesFrame = 0
	c.lastEvt = ""
	c.invalidateStopsLocked()
}

// debugResolveDlvBinary resolves the Delve executable. An explicit dlvPath
// wins; otherwise the shared tool resolver looks in PATH, GOPATH/bin, GOBIN and
// the usual Go install locations, because a Go toolchain installed with `go
// install` is often not on a GUI app's PATH.
func debugResolveDlvBinary(dlvPath string) (string, error) {
	if resolved := resolveExternalTool(dlvPath, "dlv"); resolved != "" {
		return resolved, nil
	}
	configured := strings.TrimSpace(dlvPath)
	if configured != "" {
		return "", fmt.Errorf("debug: dlvPath %q 不可用", configured)
	}
	return "", errors.New(
		"debug: 找不到 Delve 可执行文件 dlv（可在 settings.json 的 dlvPath 中指定绝对路径，或安装：go install github.com/go-delve/delve/cmd/dlv@latest）")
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
		program, workDir := debugModuleTarget(target)
		return program, workDir, "debug", nil
	}
	dir := filepath.Dir(target)
	if strings.EqualFold(filepath.Ext(target), ".go") {
		// Debug the whole package so sibling files of a multi-file main
		// package are available to the compiler.
		program, workDir := debugModuleTarget(dir)
		return program, workDir, "debug", nil
	}
	return target, dir, "exec", nil
}

// debugModuleTarget keeps the debuggee working directory at the module root
// and names the package relative to it. Without this a program that reads
// configs/ or .env next to go.mod saw the package directory as its cwd and
// failed with exactly the same "file not found" error as `go run` used to.
func debugModuleTarget(pkgDir string) (program, workDir string) {
	dir := pkgDir
	for {
		if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return pkgDir, pkgDir
		}
		dir = parent
	}
	rel, err := filepath.Rel(dir, pkgDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return pkgDir, pkgDir
	}
	return "./" + filepath.ToSlash(rel), dir
}

// debugTestTarget resolves a package directory to a Delve test-mode target.
// Delve accepts the absolute package directory as program and builds the test
// binary itself; the adapter's cwd stays at the module root so relative
// testdata/config paths behave like `go test`.
func debugTestTarget(pkgDir string) (program, workDir string) {
	dir := pkgDir
	for {
		if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
			return pkgDir, dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return pkgDir, pkgDir
		}
		dir = parent
	}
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

// debugTruncate shortens s to at most n runes. Cutting bytes would split a CJK
// rune or an emoji and leave invalid UTF-8 for the text shaper.
func debugTruncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "…"
}

// debugNormalizeSource cleans a source path for use as a breakpoint map key.
func debugNormalizeSource(file string) string {
	file = strings.TrimSpace(file)
	if file == "" {
		return ""
	}
	return filepath.Clean(file)
}

// debugSortedBreakpointLines returns the sorted requested line numbers of a
// breakpoint set as a copy.
func debugSortedBreakpointLines(set map[int]debugBreakpoint) []int {
	if len(set) == 0 {
		return nil
	}
	lines := make([]int, 0, len(set))
	for line := range set {
		if line > 0 {
			lines = append(lines, line)
		}
	}
	sort.Ints(lines)
	if len(lines) == 0 {
		return nil
	}
	return lines
}

// debugBreakpointSpecs converts a local breakpoint set into the ordered specs
// sent to Delve. Conditions travel with their line so a re-sync does not drop
// them.
func debugBreakpointSpecs(set map[int]debugBreakpoint) []dap.BreakpointSpec {
	if len(set) == 0 {
		return nil
	}
	lines := debugSortedBreakpointLines(set)
	specs := make([]dap.BreakpointSpec, 0, len(lines))
	for _, line := range lines {
		specs = append(specs, dap.BreakpointSpec{Line: line, Condition: set[line].Condition})
	}
	return specs
}

// debugSpecLines extracts the sorted line numbers for response mapping.
func debugSpecLines(specs []dap.BreakpointSpec) []int {
	lines := make([]int, len(specs))
	for i, spec := range specs {
		lines[i] = spec.Line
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
	if len(set) == 0 {
		return nil
	}
	out := make([]int, 0, len(set))
	for line := range set {
		out = append(out, line)
	}
	sort.Ints(out)
	return out
}

// --- launch and process helpers -------------------------------------------

// SetLaunchOptions configures the program arguments and environment passed to
// the debuggee by the next Start. A nil or empty args slice and a nil or empty
// environment clear the options, which are the defaults, so the debuggee
// inherits the adapter's environment. The values are copied and may be reused
// by the caller.
//
// The UI can call this before Start with values from settings. Settings has no
// launch-options fields yet, so the App must add them and call this method
// before Start (see the implementation report for the exact wiring).
func (c *debugController) SetLaunchOptions(args []string, env map[string]string) {
	// Program arguments are kept verbatim: an empty element is a valid argv
	// entry. Only a nil/empty slice clears them.
	var cleanArgs []string
	if len(args) > 0 {
		cleanArgs = append([]string(nil), args...)
	}
	var cleanEnv map[string]string
	if len(env) > 0 {
		cleanEnv = make(map[string]string, len(env))
		for key, value := range env {
			if key = strings.TrimSpace(key); key != "" {
				cleanEnv[key] = value
			}
		}
		if len(cleanEnv) == 0 {
			cleanEnv = nil
		}
	}
	c.mu.Lock()
	c.launchArgs = cleanArgs
	c.launchEnv = cleanEnv
	c.mu.Unlock()
}

// launchArguments builds the DAP launch payload, adding the optional argv and
// environment only when the caller configured them (existing sessions keep
// their exact launch request otherwise).
func (c *debugController) launchArguments(program, workDir, mode string) map[string]any {
	args := map[string]any{
		"mode":        mode,
		"program":     program,
		"cwd":         workDir,
		"outputMode":  "remote",
		"stopOnEntry": false,
	}
	c.mu.Lock()
	if len(c.launchArgs) > 0 {
		args["args"] = append([]string(nil), c.launchArgs...)
	}
	if len(c.launchEnv) > 0 {
		env := make(map[string]string, len(c.launchEnv))
		for key, value := range c.launchEnv {
			env[key] = value
		}
		args["env"] = env
	}
	c.mu.Unlock()
	return args
}

// debugNewKillJob puts cmd into a Windows job object that kills every process
// in it when the handle is closed. The adapter starts the debuggee as a child,
// so closing the job during teardown reliably kills __debug_bin*.exe even when
// the DAP disconnect failed. It returns 0 when a job cannot be created (for
// example when the current process is already in a restrictive job);
// debugTerminateProcessTree then falls back to taskkill /T.
func debugNewKillJob(cmd *exec.Cmd) windows.Handle {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		uint32(windows.JobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	// AssignProcessToJobObject needs a process handle, not a pid.
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

// debugTerminateProcessTree force-kills cmd and every process it spawned. The
// job handle (when non-zero) is consumed. taskkill /T runs before the parent is
// killed, otherwise Windows re-parents the children and /T can no longer find
// them.
func debugTerminateProcessTree(cmd *exec.Cmd, job windows.Handle) {
	if job != 0 {
		// KILL_ON_JOB_CLOSE terminates the adapter and every process it
		// spawned, including the debuggee, so no taskkill fallback is needed.
		if err := windows.CloseHandle(job); err == nil {
			return
		}
	}
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return
	}
	// Bound the fallback: a wedged taskkill must not freeze session teardown.
	ctx, cancel := context.WithTimeout(context.Background(), debugProcWait)
	defer cancel()
	kill := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
	// The adapter may already be gone (taskkill /T then fails); make sure the
	// parent itself is dead as well.
	_ = cmd.Process.Kill()
}

// notifyEvent hands msg to the OnEvent callback outside the lock. It is used
// by background tasks (refresh, breakpoint sync) that must wake the frame loop.
func (c *debugController) notifyEvent(msg string) {
	c.mu.Lock()
	callback := c.onEvent
	c.mu.Unlock()
	if callback != nil {
		callback(msg)
	}
}
