//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideToolWindow keeps `go install` / `winget` from popping a console window in
// front of the frameless editor.
func hideToolWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
