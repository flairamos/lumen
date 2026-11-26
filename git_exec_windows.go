//go:build windows

package main

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// loadGitStatus discovers the enclosing repository and reads its working-tree
// status. Errors are returned as friendly text; an absent .git directory is not
// treated as a crash.
func loadGitStatus(root string) (repo bool, repoRoot, branch string, changes []gitChange, errText string) {
	top, err := runGit(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return false, "", "", nil, "未检测到 Git 仓库"
	}
	repoRoot = strings.TrimSpace(top)
	if repoRoot == "" {
		return false, "", "", nil, "未检测到 Git 仓库"
	}
	if b, err := runGit(root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = strings.TrimSpace(b)
	}
	out, err := runGit(root, "status", "--porcelain=v1", "-b")
	if err != nil {
		return true, repoRoot, branch, nil, "Git 状态读取失败: " + err.Error()
	}
	b, ch := parseGitStatus(out)
	if b != "" {
		branch = b
	}
	if branch == "" {
		branch = "HEAD"
	}
	return true, repoRoot, branch, ch, ""
}

func runGit(root string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	full := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	return string(out), err
}
