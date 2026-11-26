//go:build !windows

package lsp

import "os/exec"

// hideProcessWindow is a no-op outside Windows.
func hideProcessWindow(*exec.Cmd) {}
