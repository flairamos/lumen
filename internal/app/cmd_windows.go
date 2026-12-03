//go:build windows

package app

import (
	"context"
	"os/exec"
	"syscall"
)

// hiddenCommandContext is hiddenCommand with cancellation for long-running
// child processes that the UI can stop.
func hiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}
