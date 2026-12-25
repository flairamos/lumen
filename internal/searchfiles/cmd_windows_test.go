//go:build windows

package searchfiles

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The flag test in cmd_test.go shows that the launch attributes are set. This
// file pins the system half: Windows then really creates no console window for
// the child. lumen.exe is a windowsgui process, so the probe re-executes the
// test binary and detaches that copy from its console to stand in for the
// editor.

const (
	probeModeEnv = "LUMEN_SEARCHFILES_CONSOLE_PROBE_MODE"
	// probeSleepEnv turns a re-executed test binary into the console child the
	// probe inspects.
	probeSleepEnv = "LUMEN_SEARCHFILES_CONSOLE_PROBE_SLEEP"
	// probeResult prefixes the helper's one line of output.
	probeResult = "console-probe: "
	// probeChildLifetime is far longer than the probe needs, so the child can
	// only ever exit through the kill that ends the inspection.
	probeChildLifetime = 30 * time.Second
)

// consoleProbe is what the detached helper observed about its child's console.
// HWND is the console's window: zero means the console has none. Visible is
// informational only; it depends on whether the session has an interactive
// desktop.
type consoleProbe struct {
	HWND    uintptr
	Visible bool
	Err     string
}

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole    = kernel32.NewProc("AttachConsole")
	procFreeConsole      = kernel32.NewProc("FreeConsole")
	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	user32               = syscall.NewLazyDLL("user32.dll")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
)

func freeConsole() {
	_, _, _ = procFreeConsole.Call()
}

// TestHiddenLaunchLeavesChildNoConsoleWindow is the regression test for the
// command window that flashed on every search in the sidebar: a console child
// of a process without a console gets a window of its own unless it is
// launched without one.
func TestHiddenLaunchLeavesChildNoConsoleWindow(t *testing.T) {
	control := probeConsole(t, "control")
	hidden := probeConsole(t, "hidden")
	t.Logf("control probe: hwnd %#x, hidden probe: hwnd %#x", control.HWND, hidden.HWND)
	if control.Err != "" {
		t.Skipf("the console probe cannot run in this session: %s", control.Err)
	}
	if control.HWND == 0 {
		t.Skip("this session gives the child of a console-less process no console window; nothing to observe")
	}
	if hidden.Err != "" {
		t.Fatalf("hidden probe: %s", hidden.Err)
	}
	if hidden.HWND != 0 {
		t.Fatalf("the hidden launch still gave its child a console window (hwnd %#x)", hidden.HWND)
	}
}

// probeConsole re-executes the test binary as a detached stand-in for the
// editor and returns what it observed about its child's console.
func probeConsole(t *testing.T, mode string) consoleProbe {
	t.Helper()
	helper := exec.Command(os.Args[0], "-test.run=^TestConsoleProbeHelper$")
	helper.Env = append(os.Environ(), probeModeEnv+"="+mode)
	out, err := helper.CombinedOutput()
	if err != nil {
		return consoleProbe{Err: fmt.Sprintf("helper failed: %v\n%s", err, out)}
	}
	data := ""
	for _, line := range strings.Split(string(out), "\n") {
		if after, ok := strings.CutPrefix(strings.TrimSpace(line), probeResult); ok {
			data = after
		}
	}
	if data == "" {
		return consoleProbe{Err: "helper printed no probe result:\n" + string(out)}
	}
	var res consoleProbe
	if err := json.Unmarshal([]byte(data), &res); err != nil {
		return consoleProbe{Err: fmt.Sprintf("helper result %q: %v", data, err)}
	}
	return res
}

// TestConsoleProbeHelper is the body of the detached stand-in. It does nothing
// unless probeConsole re-executed it with a mode.
func TestConsoleProbeHelper(t *testing.T) {
	mode := os.Getenv(probeModeEnv)
	if mode == "" {
		return
	}
	data, _ := json.Marshal(runConsoleProbe(mode))
	fmt.Println(probeResult + string(data))
	os.Exit(0)
}

// TestConsoleProbeSleeper is the console child: the test binary parked in a
// sleep. It does nothing unless runConsoleProbe started it.
func TestConsoleProbeSleeper(t *testing.T) {
	if os.Getenv(probeSleepEnv) == "" {
		return
	}
	time.Sleep(probeChildLifetime)
}

// runConsoleProbe starts a console child from a process without a console and
// reports the window of the console the child ended up with.
func runConsoleProbe(mode string) consoleProbe {
	exe, err := os.Executable()
	if err != nil {
		return consoleProbe{Err: "locate the test binary: " + err.Error()}
	}
	args := []string{"-test.run=^TestConsoleProbeSleeper$"}
	var child *exec.Cmd
	switch mode {
	case "hidden":
		child = hiddenCommandContext(context.Background(), exe, args...)
	case "control":
		// HideWindow alone still creates a console window and only keeps it out
		// of sight: without a flash on screen it proves that the probe can see
		// a child's window at all.
		child = exec.Command(exe, args...)
		child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	default:
		return consoleProbe{Err: "unknown probe mode " + mode}
	}
	child.Env = append(os.Environ(), probeSleepEnv+"=1")
	child.Stdout, child.Stderr = nil, nil

	// The stand-in must own no console at the moment it starts the child,
	// exactly like lumen.exe.
	freeConsole()
	if err := child.Start(); err != nil {
		return consoleProbe{Err: "start child: " + err.Error()}
	}
	probe := consoleProbe{Err: "could not attach to the child's console"}
	// Creating a console with a window takes the console host a few hundred
	// milliseconds; the retries cover that.
	for i := 0; i < 150 && probe.Err != ""; i++ {
		if attached, _, _ := procAttachConsole.Call(uintptr(child.Process.Pid)); attached == 0 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		hwnd, _, _ := procGetConsoleWindow.Call()
		probe = consoleProbe{HWND: hwnd}
		if visible, _, _ := procIsWindowVisible.Call(hwnd); hwnd != 0 && visible != 0 {
			probe.Visible = true
		}
		freeConsole()
	}
	_ = child.Process.Kill()
	_, _ = child.Process.Wait()
	return probe
}
