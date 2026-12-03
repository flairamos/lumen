//go:build !windows

package app

import "os/exec"

func hideToolWindow(cmd *exec.Cmd) {}
