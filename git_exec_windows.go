//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"sort"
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

// loadGitBranches reads local and remote branch refs for the sidebar.
func loadGitBranches(root string) (local, remote []gitBranch) {
	local = loadBranchRefs(root, "refs/heads", false)
	remote = loadBranchRefs(root, "refs/remotes", true)
	sort.SliceStable(local, func(i, j int) bool {
		if local[i].Current != local[j].Current {
			return local[i].Current
		}
		return local[i].Name < local[j].Name
	})
	sort.SliceStable(remote, func(i, j int) bool { return remote[i].Name < remote[j].Name })
	return local, remote
}

func loadBranchRefs(root, prefix string, remote bool) []gitBranch {
	out, err := runGit(root, "for-each-ref",
		"--format=%(refname:short)%09%(HEAD)%09%(upstream:short)%09%(upstream:track)", prefix)
	if err != nil {
		return nil
	}
	var branches []gitBranch
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 4 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" || strings.HasSuffix(name, "/HEAD") {
			continue
		}
		b := gitBranch{
			Name:     name,
			Current:  strings.TrimSpace(parts[1]) == "*",
			Remote:   remote,
			Upstream: strings.TrimSpace(parts[2]),
		}
		b.Ahead, b.Behind = parseBranchTrack(parts[3])
		branches = append(branches, b)
	}
	return branches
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
