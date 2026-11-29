//go:build !windows

package main

import "os/exec"

func hideToolWindow(cmd *exec.Cmd) {}
