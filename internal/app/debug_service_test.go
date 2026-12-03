//go:build windows

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"lumen/internal/dap"
)

// TestNewDebugController checks the idle state of a fresh controller.
func TestNewDebugController(t *testing.T) {
	c := newDebugController()
	if c.Started() {
		t.Error("Started() = true for a fresh controller")
	}
	if c.Running() {
		t.Error("Running() = true for a fresh controller")
	}
	if got := c.Status(); got != debugStatusIdle {
		t.Errorf("Status() = %q, want %q", got, debugStatusIdle)
	}
	snap := c.Snapshot()
	if snap.Running || snap.Stopped || snap.Exited {
		t.Errorf("Snapshot() = %+v, want all-false state", snap)
	}
	if snap.Status != debugStatusIdle {
		t.Errorf("Snapshot().Status = %q, want %q", snap.Status, debugStatusIdle)
	}
	if len(snap.Frames) != 0 || len(snap.Scopes) != 0 || len(snap.Variables) != 0 {
		t.Errorf("Snapshot() carries data before any session: %+v", snap)
	}
	if got := c.Breakpoints(`C:\nope\nope.go`); got != nil {
		t.Errorf("Breakpoints() = %v, want nil", got)
	}
	if got := c.AllBreakpoints(); len(got) != 0 {
		t.Errorf("AllBreakpoints() = %v, want empty", got)
	}
}

// TestDebugControllerBreakpointsLocal checks breakpoint bookkeeping while no
// adapter is connected (no network must be touched).
func TestDebugControllerBreakpointsLocal(t *testing.T) {
	c := newDebugController()
	file := filepath.Join(t.TempDir(), "main.go")

	on, err := c.ToggleBreakpoint(file, 10)
	if err != nil {
		t.Fatalf("ToggleBreakpoint: %v", err)
	}
	if !on {
		t.Error("first ToggleBreakpoint returned off, want on")
	}
	if got, want := c.Breakpoints(file), []int{10}; !equalInts(got, want) {
		t.Errorf("Breakpoints() = %v, want %v", got, want)
	}

	// Toggling the same line again removes it and prunes the empty entry.
	on, err = c.ToggleBreakpoint(file, 10)
	if err != nil {
		t.Fatalf("ToggleBreakpoint off: %v", err)
	}
	if on {
		t.Error("second ToggleBreakpoint returned on, want off")
	}
	if got := c.Breakpoints(file); got != nil {
		t.Errorf("Breakpoints() after removal = %v, want nil", got)
	}
	if got := c.AllBreakpoints(); len(got) != 0 {
		t.Errorf("AllBreakpoints() after removal = %v, want empty", got)
	}

	// SetBreakpoints sorts, de-duplicates and drops invalid lines.
	if err := c.SetBreakpoints(file, []int{30, -1, 20, 0, 20, 30}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if got, want := c.Breakpoints(file), []int{20, 30}; !equalInts(got, want) {
		t.Errorf("Breakpoints() = %v, want %v", got, want)
	}
	all := c.AllBreakpoints()
	if got, want := all[file], []int{20, 30}; !equalInts(got, want) {
		t.Errorf("AllBreakpoints()[file] = %v, want %v", got, want)
	}
	// The returned slices are copies.
	all[file][0] = 999
	if got := c.Breakpoints(file); got[0] != 20 {
		t.Errorf("AllBreakpoints() exposed internal state: %v", got)
	}
	if err := c.SetBreakpoints(file, nil); err != nil {
		t.Fatalf("SetBreakpoints(nil): %v", err)
	}
	if got := c.Breakpoints(file); got != nil {
		t.Errorf("Breakpoints() after clear = %v, want nil", got)
	}

	// Invalid input is rejected.
	if _, err := c.ToggleBreakpoint("", 3); err == nil {
		t.Error("ToggleBreakpoint with empty file: err = nil")
	}
	if _, err := c.ToggleBreakpoint(file, 0); err == nil {
		t.Error("ToggleBreakpoint with line 0: err = nil")
	}
	if err := c.SetBreakpoints("", []int{1}); err == nil {
		t.Error("SetBreakpoints with empty file: err = nil")
	}
}

// TestDebugControllerSnapshotIsolation verifies Snapshot deep-copies its state
// so the UI can hold it past a frame without observing later mutations.
func TestDebugControllerSnapshotIsolation(t *testing.T) {
	c := newDebugController()
	c.mu.Lock()
	c.session = 3
	c.started = true
	c.stopped = true
	c.reason = "breakpoint"
	c.threadID = 7
	c.status = debugStoppedStatus("breakpoint")
	c.lastEvt = "stopped:breakpoint"
	c.frames = []dap.StackFrame{{ID: 1, Name: "main.main", Source: dap.Source{Path: `C:\work\main.go`}, Line: 12}}
	c.scopes = []dap.Scope{{Name: "Locals", VariablesReference: 100}}
	c.variables = map[int][]dap.Variable{100: {{Name: "x", Value: "1"}}}
	c.mu.Unlock()

	snap := c.Snapshot()
	if !snap.Stopped || snap.Running || snap.ThreadID != 7 || snap.Reason != "breakpoint" {
		t.Fatalf("Snapshot() = %+v", snap)
	}
	if len(snap.Frames) != 1 || snap.Frames[0].Line != 12 {
		t.Fatalf("Snapshot().Frames = %+v", snap.Frames)
	}
	if snap.Variables == nil || len(snap.Variables[100]) != 1 {
		t.Fatalf("Snapshot().Variables = %+v", snap.Variables)
	}

	// Mutating the snapshot must not leak back into the controller.
	snap.Frames[0].Name = "mutated"
	snap.Scopes[0].Name = "mutated"
	snap.Variables[100][0].Value = "mutated"
	delete(snap.Variables, 100)

	again := c.Snapshot()
	if got := again.Frames[0].Name; got != "main.main" {
		t.Errorf("frames alias internal state: name = %q", got)
	}
	if got := again.Scopes[0].Name; got != "Locals" {
		t.Errorf("scopes alias internal state: name = %q", got)
	}
	if got := again.Variables[100][0].Value; got != "1" {
		t.Errorf("variables alias internal state: value = %q", got)
	}

	// Empty state yields nil maps/slices, which is fine for `range` in the UI.
	c.mu.Lock()
	c.frames = nil
	c.scopes = nil
	c.variables = nil
	c.mu.Unlock()
	if empty := c.Snapshot(); empty.Frames != nil || empty.Variables != nil {
		t.Errorf("empty Snapshot() = %+v, want nil slices/maps", empty)
	}
}

// TestDebugControllerEvents drives the event handler directly (no adapter) and
// checks the state transitions the UI relies on.
func TestDebugControllerEvents(t *testing.T) {
	c := newDebugController()
	var got []string
	c.SetOnEvent(func(ev string) { got = append(got, ev) })

	c.mu.Lock()
	c.session = 11
	c.started = true
	c.running = true
	c.status = debugStatusRunning
	c.mu.Unlock()

	session := uint64(11)

	// Stale events from a previous session must be ignored.
	c.handleEvent(session-1, dap.Event{Event: dap.EventStopped, Body: json.RawMessage(`{"reason":"breakpoint","threadId":1}`)})
	if c.Snapshot().Stopped {
		t.Fatal("stale session event mutated state")
	}

	// stopped: running -> halted at a known thread.
	c.handleEvent(session, dap.Event{
		Event: dap.EventStopped,
		Body:  json.RawMessage(`{"reason":"breakpoint","threadId":7,"allThreadsStopped":true}`),
	})
	snap := c.Snapshot()
	if !snap.Stopped || snap.Running {
		t.Errorf("after stopped: Running=%v Stopped=%v", snap.Running, snap.Stopped)
	}
	if snap.Reason != "breakpoint" || snap.ThreadID != 7 {
		t.Errorf("after stopped: Reason=%q ThreadID=%d", snap.Reason, snap.ThreadID)
	}
	if snap.LastEvent != "stopped:breakpoint" {
		t.Errorf("LastEvent = %q", snap.LastEvent)
	}
	if snap.Status != "已暂停（断点）" {
		t.Errorf("Status = %q", snap.Status)
	}

	// continued: halted -> running, stale frames cleared.
	c.mu.Lock()
	c.frames = []dap.StackFrame{{ID: 1, Name: "stale"}}
	c.mu.Unlock()
	c.handleEvent(session, dap.Event{Event: dap.EventContinued})
	snap = c.Snapshot()
	if !snap.Running || snap.Stopped || snap.Reason != "" {
		t.Errorf("after continued: %+v", snap)
	}
	if snap.Frames != nil {
		t.Errorf("after continued: Frames = %v, want nil", snap.Frames)
	}
	if snap.Status != debugStatusRunning {
		t.Errorf("Status = %q, want %q", snap.Status, debugStatusRunning)
	}

	// output events reach the callback but do not change the running state.
	c.handleEvent(session, dap.Event{
		Event: dap.EventOutput,
		Body:  json.RawMessage(`{"category":"stdout","output":"hello\n"}`),
	})
	snap = c.Snapshot()
	if !snap.Running {
		t.Error("output event changed Running")
	}
	if !strings.Contains(snap.LastEvent, "output:hello") {
		t.Errorf("LastEvent = %q, want output:hello", snap.LastEvent)
	}

	// exited carries the exit code and clears the running/stopped flags.
	c.handleEvent(session, dap.Event{
		Event: dap.EventExited,
		Body:  json.RawMessage(`{"exitCode":42}`),
	})
	snap = c.Snapshot()
	if !snap.Exited || snap.ExitCode != 42 || snap.Running || snap.Stopped {
		t.Errorf("after exited: %+v", snap)
	}
	if !strings.Contains(snap.Status, "42") {
		t.Errorf("Status = %q, want it to mention exit code 42", snap.Status)
	}

	// terminated after exited keeps the exit status visible.
	c.handleEvent(session, dap.Event{Event: dap.EventTerminated})
	if snap = c.Snapshot(); snap.Exited && snap.ExitCode != 42 {
		t.Errorf("after terminated: %+v, want exit code preserved", snap)
	}

	wantEvents := []string{
		"stopped:breakpoint",
		"continued",
		"output:hello",
		"exited:42",
		"terminated",
	}
	if len(got) != len(wantEvents) {
		t.Fatalf("OnEvent got %v, want %v", got, wantEvents)
	}
	for i, want := range wantEvents {
		if got[i] != want {
			t.Errorf("OnEvent[%d] = %q, want %q", i, got[i], want)
		}
	}
}

// TestDebugControllerStreamClosed checks that losing the connection marks the
// session detached without discarding an exit code.
func TestDebugControllerStreamClosed(t *testing.T) {
	c := newDebugController()
	c.mu.Lock()
	c.session = 5
	c.started = true
	c.running = true
	c.status = debugStatusRunning
	c.mu.Unlock()

	c.onEventStreamClosed(4) // stale
	if !c.Started() {
		t.Fatal("stale stream-close event detached the session")
	}
	c.onEventStreamClosed(5)
	if c.Started() || c.Running() {
		t.Errorf("after stream close: Started=%v Running=%v", c.Started(), c.Running())
	}
	if got := c.Status(); got != debugStatusDisconnected {
		t.Errorf("Status() = %q, want %q", got, debugStatusDisconnected)
	}
}

// TestDebugControllerStopWhenIdle checks that Stop is idempotent.
func TestDebugControllerStopWhenIdle(t *testing.T) {
	c := newDebugController()
	if err := c.Stop(); err != nil {
		t.Fatalf("Stop on idle controller: %v", err)
	}
	if err := c.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if c.Status() != debugStatusIdle {
		t.Errorf("Status() = %q, want %q", c.Status(), debugStatusIdle)
	}
}

// TestDebugControllerStartValidation checks the early Start errors that happen
// before any process or port is touched.
func TestDebugControllerStartValidation(t *testing.T) {
	c := newDebugController()
	if err := c.Start("", ""); err == nil {
		t.Error("Start with empty target: err = nil")
	}
	if err := c.Start(filepath.Join(t.TempDir(), "missing-dir"), ""); err == nil {
		t.Error("Start with missing target: err = nil")
	}

	t.Run("missing dlv", func(t *testing.T) {
		// A developer machine (or Lumen's own auto-installer) may have dlv in
		// GOBIN; isolate the resolver so this checks the "no Delve" error path.
		isolateToolEnv(t)
		t.Setenv("PATH", t.TempDir())
		resetGoEnvCache()
		c := newDebugController()
		dir := t.TempDir()
		err := c.Start(dir, filepath.Join(dir, "missing-dlv.exe"))
		if err == nil {
			t.Fatal("Start with missing dlv: err = nil")
		}
		if !strings.Contains(err.Error(), "Delve") && !strings.Contains(err.Error(), "dlv") {
			t.Errorf("Start error = %q, want it to mention Delve/dlv", err)
		}
		if c.Started() || c.Running() {
			t.Errorf("failed Start left Started=%v Running=%v", c.Started(), c.Running())
		}
		if got := c.Status(); got != debugStatusIdle {
			t.Errorf("Status() after failed Start = %q, want %q", got, debugStatusIdle)
		}
		if err := c.Stop(); err != nil {
			t.Errorf("Stop after failed Start: %v", err)
		}
	})

	// Resolving "dlv" without an explicit path may either find an installed
	// Delve (common on developer machines) or fail cleanly with a hint.
	if resolved, err := debugResolveDlvBinary(""); err != nil {
		if !strings.Contains(err.Error(), "Delve") {
			t.Errorf("empty dlvPath error = %q, want a Delve hint", err)
		}
	} else if info, err := os.Stat(resolved); err != nil || info.IsDir() {
		t.Errorf("debugResolveDlvBinary(\"\") = %q, which is not a usable file (err=%v)", resolved, err)
	}
}

// TestDebugResolveLaunchTarget checks the auto-mode mapping for directories,
// Go files and executables.
func TestDebugResolveLaunchTarget(t *testing.T) {
	dir := t.TempDir()

	program, workDir, mode, err := debugResolveLaunchTarget(dir)
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if program != dir || workDir != dir || mode != "debug" {
		t.Errorf("directory: program=%q workDir=%q mode=%q", program, workDir, mode)
	}

	goFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(goFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	program, workDir, mode, err = debugResolveLaunchTarget(goFile)
	if err != nil {
		t.Fatalf("go file: %v", err)
	}
	if program != dir || workDir != dir || mode != "debug" {
		t.Errorf("go file: program=%q workDir=%q mode=%q", program, workDir, mode)
	}

	exe := filepath.Join(dir, "prog.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	program, workDir, mode, err = debugResolveLaunchTarget(exe)
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	if program != exe || workDir != dir || mode != "exec" {
		t.Errorf("executable: program=%q workDir=%q mode=%q", program, workDir, mode)
	}

	if _, _, _, err := debugResolveLaunchTarget(filepath.Join(dir, "nope")); err == nil {
		t.Error("missing target: err = nil")
	}
}

// TestDebugPickFreePort checks that the chosen port can be bound again.
func TestDebugPickFreePort(t *testing.T) {
	port, err := debugPickFreePort()
	if err != nil {
		t.Fatalf("debugPickFreePort: %v", err)
	}
	if port <= 0 || port > 65535 {
		t.Fatalf("port = %d, out of range", port)
	}
	// The port was released; binding it again normally succeeds (the OS may
	// hand it to another process in between, so a failure is only logged).
	conn, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Logf("port %d is no longer free (acceptable race): %v", port, err)
		return
	}
	_ = conn.Close()
}

// TestDebugLogBuffer checks that adapter logs are capped to their tail.
func TestDebugLogBuffer(t *testing.T) {
	buf := &debugLogBuffer{max: 8}
	for _, chunk := range []string{"abc", "defg", "hij"} {
		if _, err := buf.Write([]byte(chunk)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if got := buf.String(); got != "cdefghij" {
		t.Errorf("String() = %q, want %q", got, "cdefghij")
	}
}

// TestDebugControllerLiveSession is an opt-in end-to-end test against a real
// Delve binary: it starts a debug session for a temp module, stops on a
// breakpoint, refreshes the snapshot, continues to exit and disconnects.
//
// Run it with:
//
//	$env:LUMEN_DEBUG_LIVE='1'; $env:GOOS='windows'
//	go test . -run TestDebugControllerLiveSession -count=1 -v
//
// Set LUMEN_DLV_PATH to override the Delve binary.
func TestDebugControllerLiveSession(t *testing.T) {
	if os.Getenv("LUMEN_DEBUG_LIVE") != "1" {
		t.Skip("set LUMEN_DEBUG_LIVE=1 to run the real dlv integration test")
	}
	dlv := os.Getenv("LUMEN_DLV_PATH")
	if dlv == "" {
		if p, err := exec.LookPath("dlv"); err == nil {
			dlv = p
		} else if gopath := os.Getenv("GOPATH"); gopath != "" {
			for _, name := range []string{"dlv.exe", "dlv"} {
				candidate := filepath.Join(gopath, "bin", name)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					dlv = candidate
					break
				}
			}
		}
	}
	if dlv == "" {
		t.Skip("dlv not found; set LUMEN_DLV_PATH")
	}

	dir := t.TempDir()
	const source = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"lumen-debug-live\")\n}\n"
	mainPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module livedebug\n\ngo 1.27.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := newDebugController()
	events := make(chan string, 128)
	c.SetOnEvent(func(ev string) {
		select {
		case events <- ev:
		default: // never block the event goroutine
		}
	})

	// A breakpoint set before Start must be applied during configuration so
	// the debuggee stops instead of running to completion.
	if on, err := c.ToggleBreakpoint(mainPath, 6); err != nil || !on {
		t.Fatalf("ToggleBreakpoint: on=%v err=%v", on, err)
	}

	if err := c.Start(dir, dlv); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = c.Stop() }()

	// Wait until the breakpoint stops the debuggee. The stop event is also
	// observable through the callback, but polling the snapshot is enough and
	// does not depend on how quickly the test starts listening.
	snap := debugSnapshot{}
	deadline := time.Now().Add(90 * time.Second)
	for {
		snap = c.Snapshot()
		if snap.Stopped && snap.ThreadID > 0 {
			break
		}
		if snap.Exited {
			t.Fatalf("debuggee exited before hitting the breakpoint: %+v", snap)
		}
		if time.Now().After(deadline) {
			t.Fatalf("no stop within 90s: status=%q lastEvent=%q", snap.Status, snap.LastEvent)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if snap.Reason != "breakpoint" {
		t.Errorf("stop reason = %q, want breakpoint", snap.Reason)
	}
	if c.Running() {
		t.Error("Running() = true while stopped")
	}
	if !c.Started() {
		t.Error("Started() = false during a live session")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	if err := c.Refresh(ctx, snap.ThreadID); err != nil {
		cancel()
		t.Fatalf("Refresh: %v", err)
	}
	cancel()

	snap = c.Snapshot()
	if len(snap.Frames) == 0 {
		t.Fatalf("Refresh left no frames in the snapshot: %+v", snap)
	}
	frame := snap.Frames[0]
	if base := filepath.Base(frame.Source.Path); base != "main.go" {
		t.Errorf("frame source = %q, want a main.go file", frame.Source.Path)
	}
	if frame.Line != 6 {
		t.Errorf("frame line = %d, want 6", frame.Line)
	}

	// Continue to the end of main and observe the exit event.
	if err := c.Continue(0); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	deadline = time.Now().Add(45 * time.Second)
	for {
		snap = c.Snapshot()
		if snap.Exited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("debuggee did not exit within 45s: status=%q", snap.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if snap.ExitCode != 0 {
		t.Errorf("exit code = %d, want 0", snap.ExitCode)
	}
	if c.Running() {
		t.Error("Running() = true after exit")
	}

	// The outputMode=remote launch setting must forward the debuggee's stdout.
	sawOutput := false
drain:
	for {
		select {
		case ev := <-events:
			if strings.Contains(ev, "lumen-debug-live") {
				sawOutput = true
			}
		default:
			break drain
		}
	}
	if !sawOutput {
		t.Log("warning: debuggee stdout was not observed through OnEvent (may have raced past)")
	}

	if err := c.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if c.Started() || c.Running() {
		t.Errorf("after Stop: Started=%v Running=%v", c.Started(), c.Running())
	}
	if got := c.Status(); got != debugStatusIdle {
		t.Errorf("Status() after Stop = %q, want %q", got, debugStatusIdle)
	}
	// Breakpoints survive the session for the next one.
	if got, want := c.Breakpoints(mainPath), []int{6}; !equalInts(got, want) {
		t.Errorf("Breakpoints() after Stop = %v, want %v", got, want)
	}
}

// --- test helpers ---------------------------------------------------------

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- stop generation / refresh scheduling ---------------------------------

// TestDebugGenerationRejectsLateRefresh reproduces the "late DAP response
// overwrites newer stop" race: results fetched for an old stop must be dropped
// once a new stop event bumps the generation.
func TestDebugGenerationRejectsLateRefresh(t *testing.T) {
	c := newDebugController()
	cli := &dap.Client{}
	const path = `C:\work\main.go`

	c.mu.Lock()
	c.session = 5
	c.started = true
	c.stopped = true
	c.threadID = 7
	c.cli = cli
	c.status = debugStatusRunning
	gen := c.generationLocked()
	c.mu.Unlock()

	frames := []dap.StackFrame{{ID: 100, Name: "main.main", Source: dap.Source{Path: path}, Line: 10}}
	if !c.storeFrames(gen, cli, frames) {
		t.Fatal("storeFrames rejected a current generation")
	}
	if !c.storeScopes(gen, cli, 100, []dap.Scope{{Name: "Locals", VariablesReference: 1000}}) {
		t.Fatal("storeScopes rejected a current generation")
	}
	if !c.storeVariables(gen, cli, 100, 1000, []dap.Variable{{Name: "x", Value: "1"}}) {
		t.Fatal("storeVariables rejected a current generation")
	}
	if got := c.StoppedLineFor(path); got != 9 {
		t.Fatalf("StoppedLineFor = %d, want 9", got)
	}

	// A new stop event is exactly what used to invalidate only the frames; the
	// generation must now discard the in-flight refresh results as well.
	c.handleEvent(5, dap.Event{
		Event: dap.EventStopped,
		Body:  json.RawMessage(`{"reason":"step","threadId":8}`),
	})
	if c.storeFrames(gen, cli, []dap.StackFrame{{ID: 200, Name: "stale", Source: dap.Source{Path: path}, Line: 99}}) {
		t.Error("storeFrames accepted an old generation after a new stop")
	}
	if c.storeScopes(gen, cli, 100, []dap.Scope{{Name: "stale"}}) {
		t.Error("storeScopes accepted an old generation after a new stop")
	}
	if c.storeVariables(gen, cli, 100, 1000, []dap.Variable{{Name: "stale", Value: "old"}}) {
		t.Error("storeVariables accepted an old generation after a new stop")
	}
	snap := c.Snapshot()
	if snap.Frames != nil || snap.Scopes != nil || snap.Variables != nil {
		t.Errorf("stale refresh data leaked into snapshot: %+v", snap)
	}
	if snap.SelectedFrame != 0 || snap.ThreadID != 8 {
		t.Errorf("new stop state = %+v", snap)
	}
	if got := c.StoppedLineFor(path); got != -1 {
		t.Errorf("StoppedLineFor after new stop = %d, want -1", got)
	}

	// A refresh issued for a dead session must be rejected too.
	newGen := c.currentGeneration()
	c.mu.Lock()
	c.session++
	c.mu.Unlock()
	if c.storeFrames(newGen, cli, frames) {
		t.Error("storeFrames accepted a frame from a closed session")
	}

	// Results from a different client are stale even within one generation.
	c.mu.Lock()
	c.session++
	gen2 := c.generationLocked()
	c.mu.Unlock()
	if c.storeFrames(gen2, &dap.Client{}, frames) {
		t.Error("storeFrames accepted data from a replaced DAP client")
	}
}

// TestDebugRefreshScheduling checks the per-stop scheduler: one refresh at a
// time, backed off after failures, reset by a new selection or a new stop.
func TestDebugRefreshScheduling(t *testing.T) {
	c := newDebugController()
	cli := &dap.Client{}

	c.mu.Lock()
	c.session = 2
	c.started = true
	c.stopped = true
	c.threadID = 3
	c.cli = cli
	gen := c.generationLocked()
	if !c.refreshDueLocked() {
		t.Error("refreshDueLocked = false for a fresh stop")
	}
	c.refresh.inFlight[gen]++
	if c.refreshDueLocked() {
		t.Error("refreshDueLocked = true while a refresh is in flight")
	}
	delete(c.refresh.inFlight, gen)
	c.refresh.ok = true
	if c.refreshDueLocked() {
		t.Error("refreshDueLocked = true when the stop is already loaded")
	}
	c.refresh.ok = false
	c.refresh.nextTry = time.Now().Add(time.Minute)
	if c.refreshDueLocked() {
		t.Error("refreshDueLocked ignored the retry backoff")
	}
	c.refresh.nextTry = time.Now().Add(-time.Second)
	if !c.refreshDueLocked() {
		t.Error("refreshDueLocked = false after the backoff elapsed")
	}
	c.mu.Unlock()

	// A failed scheduled refresh records the error and backs off; a second
	// failure increases the delay.
	c.finishRefresh(gen, context.DeadlineExceeded)
	c.mu.Lock()
	if c.refresh.ok || c.refresh.err == "" {
		t.Errorf("after failure: ok=%v err=%q", c.refresh.ok, c.refresh.err)
	}
	firstDelay := time.Until(c.refresh.nextTry)
	if firstDelay <= 0 {
		t.Errorf("failure did not schedule a retry: %v", firstDelay)
	}
	c.mu.Unlock()
	c.finishRefresh(gen, context.DeadlineExceeded)
	c.mu.Lock()
	secondDelay := time.Until(c.refresh.nextTry)
	if secondDelay <= firstDelay {
		t.Errorf("backoff did not grow: first=%v second=%v", firstDelay, secondDelay)
	}
	c.mu.Unlock()

	// A supersede is not a failure: no error and no backoff.
	c.mu.Lock()
	c.refresh.attempts = 4
	c.refresh.nextTry = time.Now().Add(time.Hour)
	c.mu.Unlock()
	c.finishRefresh(gen, errDebugRefreshSuperseded)
	c.mu.Lock()
	if c.refresh.err != "" || !c.refresh.nextTry.IsZero() || c.refresh.ok {
		t.Errorf("supersede state: %+v", c.refresh)
	}
	if !c.refreshDueLocked() {
		t.Error("superseded refresh did not become due again")
	}
	c.mu.Unlock()

	// Success clears the error and marks the stop loaded.
	c.finishRefresh(gen, nil)
	c.mu.Lock()
	if !c.refresh.ok || c.refresh.err != "" || !c.refresh.nextTry.IsZero() {
		t.Errorf("success state: %+v", c.refresh)
	}
	c.mu.Unlock()

	// An old generation's completion must not touch the new generation's
	// scheduler state.
	c.handleEvent(2, dap.Event{Event: dap.EventContinued})
	c.mu.Lock()
	c.refresh.attempts = 2
	c.refresh.nextTry = time.Now().Add(10 * time.Second)
	c.mu.Unlock()
	c.finishRefresh(gen, context.DeadlineExceeded)
	c.mu.Lock()
	if c.refresh.attempts != 2 {
		t.Errorf("stale finishRefresh changed attempts to %d", c.refresh.attempts)
	}
	c.mu.Unlock()
}

// TestDebugRefreshBackoff checks the delay table stays bounded.
func TestDebugRefreshBackoff(t *testing.T) {
	cases := []struct {
		n    int
		want time.Duration
	}{
		{0, 0},
		{1, debugRefreshBackoffBase},
		{2, 2 * debugRefreshBackoffBase},
		{3, 4 * debugRefreshBackoffBase},
		{4, 8 * debugRefreshBackoffBase},
		{30, debugRefreshBackoffCap},
	}
	for _, tc := range cases {
		if got := debugRefreshBackoff(tc.n); got != tc.want {
			t.Errorf("debugRefreshBackoff(%d) = %v, want %v", tc.n, got, tc.want)
		}
	}
}

// --- breakpoint verification ----------------------------------------------

// TestDebugBreakpointVerification checks that adapter verdicts (verified, the
// resolved line and the warning message) are stored and exposed to the UI.
func TestDebugBreakpointVerification(t *testing.T) {
	c := newDebugController()
	file := filepath.Join(t.TempDir(), "main.go")

	on, err := c.ToggleBreakpoint(file, 12)
	if err != nil || !on {
		t.Fatalf("ToggleBreakpoint: on=%v err=%v", on, err)
	}
	// Pending before the adapter answers: present, but neither verified nor
	// rejected.
	if !c.HasBreakpointAt(file, 11) {
		t.Error("pending breakpoint missing from HasBreakpointAt")
	}
	if c.BreakpointVerifiedAt(file, 11) || c.BreakpointUnverifiedAt(file, 11) {
		t.Error("pending breakpoint reported as verified/unverified")
	}
	if got := c.BreakpointResolvedLineAt(file, 11); got != 11 {
		t.Errorf("pending BreakpointResolvedLineAt = %d, want 11", got)
	}
	if msg, ok := c.BreakpointMessageAt(file, 11); ok || msg != "" {
		t.Errorf("pending BreakpointMessageAt = %q,%v", msg, ok)
	}
	if len(c.Snapshot().BreakpointIssues) != 0 {
		t.Error("pending breakpoint produced a warning")
	}

	c.mu.Lock()
	gen := c.bpSync[file]
	c.mu.Unlock()
	// Delve moved the breakpoint from line 12 to line 14.
	c.applyBreakpointSync(file, gen, []int{12}, &dap.SetBreakpointsResponse{Breakpoints: []dap.Breakpoint{
		{ID: 31, Verified: true, Line: 14},
	}}, nil)
	if !c.BreakpointVerifiedAt(file, 11) || c.BreakpointUnverifiedAt(file, 11) {
		t.Error("verified breakpoint reported wrong state")
	}
	if got := c.BreakpointResolvedLineAt(file, 11); got != 13 {
		t.Errorf("BreakpointResolvedLineAt = %d, want resolved 13", got)
	}
	if len(c.Snapshot().BreakpointIssues) != 0 {
		t.Error("verified breakpoint produced a warning")
	}

	// Rejected breakpoints keep the message and are surfaced.
	if _, err := c.ToggleBreakpoint(file, 20); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	gen = c.bpSync[file]
	c.mu.Unlock()
	c.applyBreakpointSync(file, gen, []int{12, 20}, &dap.SetBreakpointsResponse{Breakpoints: []dap.Breakpoint{
		{ID: 31, Verified: true, Line: 14},
		{ID: 32, Verified: false, Line: 20, Message: "no code at line 20"},
	}}, nil)
	if !c.BreakpointUnverifiedAt(file, 19) {
		t.Error("rejected breakpoint not reported as unverified")
	}
	if msg, ok := c.BreakpointMessageAt(file, 19); !ok || msg != "no code at line 20" {
		t.Errorf("BreakpointMessageAt = %q,%v", msg, ok)
	}
	issues := c.Snapshot().BreakpointIssues
	if len(issues) != 1 || issues[0].Line != 20 || issues[0].Message != "no code at line 20" {
		t.Errorf("BreakpointIssues = %+v", issues)
	}

	// A response from a superseded request is ignored so a removed/edited
	// breakpoint cannot regain stale verification.
	c.mu.Lock()
	staleGen := c.bpSync[file]
	c.mu.Unlock()
	if _, err := c.ToggleBreakpoint(file, 20); err != nil { // remove line 20
		t.Fatal(err)
	}
	c.applyBreakpointSync(file, staleGen, []int{12, 20}, &dap.SetBreakpointsResponse{Breakpoints: []dap.Breakpoint{
		{ID: 31, Verified: false, Line: 12, Message: "stale"},
	}}, nil)
	if c.BreakpointUnverifiedAt(file, 11) {
		t.Error("stale sync response changed breakpoint state")
	}
	if _, ok := c.BreakpointMessageAt(file, 11); ok {
		t.Error("stale sync response stored a message")
	}

	// Transport errors are recorded on the affected breakpoints and exposed.
	c.applyBreakpointSync(file, c.currentBreakpointSync(file), []int{12}, nil, errors.New("adapter gone"))
	if msg, ok := c.BreakpointMessageAt(file, 11); !ok || !strings.Contains(msg, "adapter gone") {
		t.Errorf("sync error not surfaced: %q,%v", msg, ok)
	}
	if got := c.LastBreakpointError(); !strings.Contains(got, "adapter gone") {
		t.Errorf("LastBreakpointError = %q", got)
	}

	// A breakpoint event carries the adapter's own verification state.
	c.mu.Lock()
	c.applyBreakpointEventLocked(dap.BreakpointEvent{
		Reason:     "changed",
		Breakpoint: dap.Breakpoint{ID: 31, Verified: false, Line: 12, Message: "moved by adapter", Source: dap.Source{Path: file}},
	})
	c.mu.Unlock()
	if msg, _ := c.BreakpointMessageAt(file, 11); msg != "moved by adapter" {
		t.Errorf("breakpoint event message = %q", msg)
	}

	// Session teardown forgets everything that belonged to the dead adapter.
	c.mu.Lock()
	c.resetBreakpointVerificationLocked()
	c.mu.Unlock()
	if c.BreakpointVerifiedAt(file, 11) || c.BreakpointUnverifiedAt(file, 11) {
		t.Error("teardown kept adapter verification")
	}
	if msg, ok := c.BreakpointMessageAt(file, 11); ok || msg != "" {
		t.Errorf("teardown kept breakpoint message %q", msg)
	}
	if !c.HasBreakpointAt(file, 11) {
		t.Error("teardown dropped the local breakpoints")
	}
}

// currentBreakpointSync reads the file's sync generation for tests.
func (c *debugController) currentBreakpointSync(file string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bpSync[file]
}

// --- frame selection ------------------------------------------------------

// TestDebugFrameSelection checks that clicking a frame changes the pane's
// scopes source and the stopped line (no live adapter needed).
func TestDebugFrameSelection(t *testing.T) {
	c := newDebugController()
	const path = `C:\work\main.go`

	c.mu.Lock()
	c.session = 4
	c.started = true
	c.stopped = true
	c.status = debugStoppedStatus("breakpoint")
	c.frames = []dap.StackFrame{
		{ID: 100, Name: "main.main", Source: dap.Source{Path: path}, Line: 10, Column: 0},
		{ID: 101, Name: "helper", Source: dap.Source{Path: path}, Line: 20, Column: 3},
	}
	c.scopes = []dap.Scope{{Name: "Locals", VariablesReference: 1000}}
	c.mu.Unlock()

	if snap := c.Snapshot(); snap.SelectedFrame != 0 {
		t.Fatalf("initial SelectedFrame = %d, want 0", snap.SelectedFrame)
	}
	if got := c.StoppedLineFor(path); got != 9 {
		t.Errorf("StoppedLineFor(top frame) = %d, want 9", got)
	}

	if !c.SelectFrame(1) {
		t.Fatal("SelectFrame(1) = false")
	}
	snap := c.Snapshot()
	if snap.SelectedFrame != 1 {
		t.Errorf("SelectedFrame = %d, want 1", snap.SelectedFrame)
	}
	if snap.Scopes != nil || snap.Variables != nil {
		t.Errorf("SelectFrame kept the previous frame's variables: %+v", snap)
	}
	if got := c.StoppedLineFor(path); got != 19 {
		t.Errorf("StoppedLineFor(selected frame) = %d, want 19", got)
	}

	// Out-of-range selections clamp instead of panicking.
	c.SelectFrame(99)
	if snap := c.Snapshot(); snap.SelectedFrame != 1 {
		t.Errorf("SelectFrame(99) SelectedFrame = %d, want 1", snap.SelectedFrame)
	}
	c.SelectFrame(-4)
	if snap := c.Snapshot(); snap.SelectedFrame != 0 {
		t.Errorf("SelectFrame(-4) SelectedFrame = %d, want 0", snap.SelectedFrame)
	}

	// Without frames the selection is ignored.
	c.mu.Lock()
	c.frames = nil
	c.mu.Unlock()
	if c.SelectFrame(0) {
		t.Error("SelectFrame succeeded with no frames")
	}
}

// TestDebugTabFoldMapping checks the helpers that translate source lines to
// folded display rows and back.
func TestDebugTabFoldMapping(t *testing.T) {
	tab := &Tab{}
	if got := tab.debugSourceLine(7); got != 7 {
		t.Errorf("unfolded debugSourceLine = %d, want 7", got)
	}
	if got := tab.debugDisplayLine(7); got != 7 {
		t.Errorf("unfolded debugDisplayLine = %d, want 7", got)
	}
	if got := sourceLineOf(tab, 7); got != 7 {
		t.Errorf("unfolded sourceLineOf = %d, want 7", got)
	}
	if got := displayLineOf(tab, 7); got != 7 {
		t.Errorf("unfolded displayLineOf = %d, want 7", got)
	}

	// Display rows 0,1,2,3 show source lines 0,1,4,5 (a fold hides 2..3).
	tab.FoldOrigLines = []int{0, 1, 4, 5}
	if got := tab.debugSourceLine(2); got != 4 {
		t.Errorf("folded debugSourceLine(2) = %d, want 4", got)
	}
	if got := sourceLineOf(tab, 2); got != 4 {
		t.Errorf("folded sourceLineOf(2) = %d, want 4", got)
	}
	if got := tab.debugDisplayLine(4); got != 2 {
		t.Errorf("folded debugDisplayLine(4) = %d, want 2", got)
	}
	if got := tab.debugDisplayLine(3); got != 1 {
		t.Errorf("hidden source line mapped to %d, want the fold row 1", got)
	}
	if got := tab.debugDisplayLine(99); got != 3 {
		t.Errorf("past-the-end source line mapped to %d, want the last row 3", got)
	}
}

// --- misc -----------------------------------------------------------------

// TestDebugTruncateRunes checks the UI truncation never splits a UTF-8 rune.
func TestDebugTruncateRunes(t *testing.T) {
	cjk := strings.Repeat("测", 10)
	got := debugTruncate(cjk, 4)
	if got != strings.Repeat("测", 4)+"…" {
		t.Errorf("debugTruncate(CJK) = %q", got)
	}
	if !utf8.ValidString(got) {
		t.Errorf("debugTruncate produced invalid UTF-8: %q", got)
	}
	if got := debugTruncate("abc", 3); got != "abc" {
		t.Errorf("debugTruncate exact = %q", got)
	}
	if got := debugTruncate("abcd", 3); got != "abc…" {
		t.Errorf("debugTruncate overflow = %q", got)
	}
	if got := debugTruncate("abc", 0); got != "" {
		t.Errorf("debugTruncate(0) = %q", got)
	}
}

// TestDebugLaunchArguments checks the optional argv/env launch API.
func TestDebugLaunchArguments(t *testing.T) {
	c := newDebugController()
	args := c.launchArguments("/tmp/prog", "/tmp", "debug")
	if _, ok := args["args"]; ok {
		t.Error("default launch arguments carry program args")
	}
	if _, ok := args["env"]; ok {
		t.Error("default launch arguments carry an environment")
	}
	if args["mode"] != "debug" || args["program"] != "/tmp/prog" || args["cwd"] != "/tmp" {
		t.Errorf("default launch arguments = %#v", args)
	}

	programArgs := []string{"-listen=:0", "--name=测试"}
	env := map[string]string{"LUMEN_TEST": "1"}
	c.SetLaunchOptions(programArgs, env)
	// The controller must copy the caller's data.
	programArgs[0] = "mutated"
	env["LUMEN_TEST"] = "mutated"

	args = c.launchArguments("/tmp/prog", "/tmp", "exec")
	gotArgs, ok := args["args"].([]string)
	if !ok || len(gotArgs) != 2 || gotArgs[0] != "-listen=:0" {
		t.Errorf("launch args = %#v", args["args"])
	}
	gotEnv, ok := args["env"].(map[string]string)
	if !ok || gotEnv["LUMEN_TEST"] != "1" {
		t.Errorf("launch env = %#v", args["env"])
	}

	c.SetLaunchOptions(nil, nil)
	args = c.launchArguments("/tmp/prog", "/tmp", "debug")
	if _, ok := args["args"]; ok {
		t.Error("cleared launch arguments still carry program args")
	}
	if _, ok := args["env"]; ok {
		t.Error("cleared launch arguments still carry an environment")
	}
}

func TestDebugModuleTargetUsesModuleRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "cmd", "server")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	program, workDir := debugModuleTarget(pkg)
	if program != "./cmd/server" || workDir != root {
		t.Fatalf("debugModuleTarget = %q, %q; want ./cmd/server, %q", program, workDir, root)
	}
}

func TestSetBreakpointCondition(t *testing.T) {
	c := newDebugController()
	file := `C:\repo\main.go`
	if _, err := c.SetBreakpointCondition(file, 12, "i == 3"); err != nil {
		t.Fatal(err)
	}
	if got := c.BreakpointCondition(file, 12); got != "i == 3" {
		t.Fatalf("condition = %q", got)
	}
	if lines := c.Breakpoints(file); len(lines) != 1 || lines[0] != 12 {
		t.Fatalf("breakpoint lines = %v", lines)
	}
	// A bulk SetBreakpoints call that keeps this line must preserve the
	// condition instead of silently turning it back into an unconditional stop.
	if err := c.SetBreakpoints(file, []int{12}); err != nil {
		t.Fatal(err)
	}
	if got := c.BreakpointCondition(file, 12); got != "i == 3" {
		t.Fatalf("condition after SetBreakpoints = %q", got)
	}
	if _, err := c.SetBreakpointCondition(file, 12, ""); err != nil {
		t.Fatal(err)
	}
	if got := c.BreakpointCondition(file, 12); got != "" {
		t.Fatalf("cleared condition = %q", got)
	}
}

func TestDebugWatchListAddRemove(t *testing.T) {
	a := newHeadlessApp()
	a.debugEvalInput.SetText("x + 1")
	a.addDebugWatch()
	if len(a.debugWatches) != 1 || a.debugWatches[0] != "x + 1" {
		t.Fatalf("watches = %v", a.debugWatches)
	}
	a.addDebugWatch()
	if len(a.debugWatches) != 1 {
		t.Fatalf("duplicate watch added: %v", a.debugWatches)
	}
	a.removeDebugWatch("x + 1")
	if len(a.debugWatches) != 0 {
		t.Fatalf("watch not removed: %v", a.debugWatches)
	}
}

func TestDebugTestTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "internal", "svc")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	program, workDir := debugTestTarget(pkg)
	if program != pkg || workDir != root {
		t.Fatalf("pkg target = %q / %q", program, workDir)
	}
	program, workDir = debugTestTarget(root)
	if program != root || workDir != root {
		t.Fatalf("root target = %q / %q", program, workDir)
	}
}
