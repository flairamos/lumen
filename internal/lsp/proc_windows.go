//go:build windows

package lsp

import (
	"os/exec"
	"syscall"
)

// hideProcessWindow prevents the language server child process from flashing a
// console window when lumen runs as a GUI application.
func hideProcessWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
