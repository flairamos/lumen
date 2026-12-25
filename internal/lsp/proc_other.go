//go:build !windows

package lsp

import "os/exec"

// hideProcessWindow is a no-op outside Windows.
func hideProcessWindow(*exec.Cmd) {}

// attachProcessJob is Windows-only: outside Windows Close kills the direct
// process and the command has no job handle to return.
func attachProcessJob(*exec.Cmd) uintptr { return 0 }

func closeProcessJob(uintptr) {}
