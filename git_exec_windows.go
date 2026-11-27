//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// loadGitStatus discovers the enclosing repository and reads its working-tree
// status. Errors are returned as friendly text; an absent .git directory is not
// treated as a crash.
func loadGitStatus(root string) (repo bool, repoRoot, branch string, ahead, behind int, changes []gitChange, errText string) {
	top, err := runGit(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, "", "", 0, 0, nil, "未检测到 Git 仓库"
	}
	repoRoot = strings.TrimSpace(top)
	if repoRoot == "" {
		return false, "", "", 0, 0, nil, "未检测到 Git 仓库"
	}
	if b, err := runGit(root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = strings.TrimSpace(b)
	}
	out, err := runGit(root, "status", "--porcelain=v1", "-b")
	if err != nil {
		return true, repoRoot, branch, 0, 0, nil, "Git 状态读取失败: " + shortGitError(err)
	}
	b, a, be, ch := parseGitStatus(out)
	if b != "" {
		branch = b
	}
	if branch == "" {
		branch = "HEAD"
	}
	return true, repoRoot, branch, a, be, ch, ""
}

// runGit is the short helper used by the status loader.
func runGit(root string, args ...string) (string, error) {
	return runGitTimeout(root, 8*time.Second, args...)
}

// runGitTimeout runs git with a hidden console and captures stderr so the UI
// can show the actual failure instead of just "exit status 1".
func runGitTimeout(root string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	full := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("%s", msg)
	}
	return string(out), nil
}
