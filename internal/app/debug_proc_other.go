//go:build !windows

package app

import "os/exec"

// debugJob is a no-op outside Windows: there is no job object to group the
// adapter process tree, so teardown kills the adapter process directly.
type debugJob uintptr

// debugHideWindow is a no-op outside Windows (there is no console window to
// hide for a GUI parent).
func debugHideWindow(*exec.Cmd) {}

// debugNewKillJob reports that no platform job object is available.
func debugNewKillJob(*exec.Cmd) debugJob { return 0 }

// debugTerminateProcessTree kills the adapter process itself. The product's
// process-tree ownership relies on Windows job objects; this fallback keeps
// the package buildable and testable on other platforms.
func debugTerminateProcessTree(cmd *exec.Cmd, _ debugJob) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func debugCloseJob(debugJob) error { return nil }
