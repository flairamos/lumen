//go:build windows

package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
