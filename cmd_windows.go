//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hiddenCommand builds a command whose console window is not shown; lumen is a
// GUI-subsystem binary and child consoles would otherwise flash.
func hiddenCommand(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}
