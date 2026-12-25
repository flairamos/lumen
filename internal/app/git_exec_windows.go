//go:build windows

package app

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func execGit(timeout time.Duration, full []string) (string, error) {
	return execGitStdin(timeout, full, "")
}

// execGitStdin runs git with a hidden console and captures stderr so the UI
// can show the actual failure instead of just "exit status 1".
func execGitStdin(timeout time.Duration, full []string, stdin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = gitWaitDelay
	cmd.Env = gitEnv()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	wait, err := startProcess(ctx, cmd)
	if err == nil {
		err = wait()
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if ctx.Err() == context.DeadlineExceeded {
			if msg == "" {
				msg = "git 命令超时"
			} else {
				msg = "git 命令超时: " + msg
			}
		}
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), &gitExecError{msg: msg, err: err}
	}
	return stdout.String(), nil
}
