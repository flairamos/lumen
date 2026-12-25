//go:build !windows

package app

import (
	"context"
	"os/exec"
)

// startProcess starts cmd and returns a wait function. On non-Windows systems
// the command context already kills the child on cancellation.
func startProcess(_ context.Context, cmd *exec.Cmd) (func() error, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}
