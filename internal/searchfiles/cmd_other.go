//go:build !windows

package searchfiles

import (
	"context"
	"os/exec"
)

// hiddenCommandContext is the non-Windows counterpart of the hidden-console
// launch: nothing to hide on these platforms.
func hiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// hidesConsole is only meaningful on Windows; elsewhere no window can appear.
func hidesConsole(cmd *exec.Cmd) bool {
	return true
}

// startProcess starts cmd and returns a wait function. On non-Windows systems
// the command context already kills the child on cancellation.
func startProcess(_ context.Context, cmd *exec.Cmd) (func() error, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}
