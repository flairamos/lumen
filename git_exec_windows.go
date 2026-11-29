//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"
)

// gitWaitDelay bounds how long exec waits for inherited stdout/stderr handles
// after git itself has exited. Hooks and credential helpers can spawn children
// that keep those handles open; without this the command would hang past its
// context deadline and leave a.gitBusy true forever.
const gitWaitDelay = 2 * time.Second

// gitEnv returns the environment for git children. A windowless GUI must never
// let git open an interactive credential prompt: the prompt would either block
// until the timeout or steal keyboard focus from the editor.
func gitEnv() []string {
	return append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
	)
}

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
	// -z is mandatory: quoted paths cannot be opened or staged. It also makes
	// rename entries carry their source as a second NUL-separated field.
	out, err := runGit(root, "status", "--porcelain=v1", "-z", "--branch")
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

// loadGitDiff returns the unified diff of a path list. staged selects the index
// (git diff --cached) instead of the working tree. Renames pass both the new
// and the original path so git can render the rename as such. quotePath=false
// keeps non-ASCII header names readable in the rename note, and
// --literal-pathspecs stops a bracketed filename like "a[1].txt" from matching
// "a1.txt".
func loadGitDiff(root string, paths []string, staged bool) (string, error) {
	args := []string{"--literal-pathspecs", "-c", "core.quotePath=false", "diff", "--no-color", "--unified=3"}
	if staged {
		args = append(args, "--cached")
	}
	args = append(args, "--")
	args = append(args, paths...)
	return runGit(root, args...)
}

// gitPathTracked reports whether git already tracks rel. `git diff` is silent
// for untracked files, so the caller must confirm a path is untracked before
// synthesizing a whole-file diff; otherwise any empty diff (binary file, mode
// change) would be dumped as text. The pathspec is literal so a name with glob
// characters is not confused with a tracked sibling.
func gitPathTracked(root, rel string) bool {
	if rel == "" {
		return false
	}
	_, err := runGitTimeout(root, 5*time.Second, "--literal-pathspecs", "ls-files", "--error-unmatch", "--", rel)
	return err == nil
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
	cmd.WaitDelay = gitWaitDelay
	cmd.Env = gitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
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
		return string(out), fmt.Errorf("%s", msg)
	}
	return string(out), nil
}
