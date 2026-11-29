package main

import (
	"fmt"
	"strings"
	"time"
)

// gitRepoRoot returns the enclosing repository root, or "" when the workspace
// is not a Git repository.
func (a *App) gitRepoRoot() string {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitRoot
}

// gitNotify shows a one-line message in the source-control panel. It is only
// called from the UI thread.
func (a *App) gitNotify(msg string) {
	a.gitMu.Lock()
	a.gitFeedback = msg
	a.gitMu.Unlock()
	a.invalidateWindow()
}

// gitBegin marks a Git action busy and returns false when one is already
// running. Git operations are serialized to keep status/refresh ordering sane.
func (a *App) gitBegin(label string) bool {
	a.gitMu.Lock()
	if a.gitBusy {
		// Buttons are disabled while busy, but a stale frame can still deliver
		// a click; say why instead of silently doing nothing.
		a.gitFeedback = "正在执行其他 Git 操作，请稍候…"
		a.gitMu.Unlock()
		a.invalidateWindow()
		return false
	}
	a.gitBusy = true
	a.gitFeedback = label
	a.gitMu.Unlock()
	return true
}

// gitGo runs one serialized action off the UI thread. Completion always goes
// through gitFinish — including panics — so a bad child process can never leave
// a.gitBusy set and every button dead.
func (a *App) gitGo(success string, clearCommit bool, fn func() error) {
	go func() {
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("内部错误: %v", r)
				}
			}()
			err = fn()
		}()
		a.gitFinish(success, err, clearCommit)
	}()
}

// gitFinish reports an action result. It is called from an action goroutine, so
// the state update is posted to the UI thread; this is also the single place
// that clears gitBusy.
func (a *App) gitFinish(success string, err error, clearCommit bool) {
	a.post(func() {
		a.gitMu.Lock()
		a.gitBusy = false
		if err != nil {
			if msg := shortGitError(err); msg != "" {
				a.gitFeedback = "失败: " + msg
			} else {
				a.gitFeedback = "操作失败"
			}
		} else {
			a.gitFeedback = success
			if clearCommit {
				a.gitClearPending = true
			}
		}
		a.gitMu.Unlock()
		// Reflect the new working-tree state (or push counters) in the panel.
		// Do not clear the feedback just reported: this refresh is the direct
		// consequence of the action, not a stale status poll.
		a.startGitRefresh(false)
	})
}

func (a *App) gitRun(label, success string, timeout time.Duration, args ...string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, false, func() error {
		_, err := runGitTimeout(repo, timeout, args...)
		return err
	})
}

// gitUnstagePaths returns the pathspec list used to unstage one change. A
// rename must restore both the new and the original path: restoring only the
// new side leaves the index with a staged delete plus an untracked file, which
// destroys the rename.
func gitUnstagePaths(path, origPath string) []string {
	paths := []string{path}
	if origPath != "" && origPath != path {
		paths = append(paths, origPath)
	}
	return paths
}

// gitStage stages one path, or unstages it. Unstaging a rename passes both the
// new and the original path so the rename survives.
func (a *App) gitStage(path, origPath string, stage bool) {
	if path == "" {
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	label, success := "取消暂存…", "已取消暂存"
	if stage {
		label, success = "暂存…", "已暂存"
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, false, func() error {
		if stage {
			// Only the target path: after a rename the source no longer exists
			// in the working tree, so `git add -- source` would fail.
			_, err := runGitTimeout(repo, 12*time.Second, "--literal-pathspecs", "add", "--", path)
			return err
		}
		paths := gitUnstagePaths(path, origPath)
		args := append([]string{"--literal-pathspecs", "restore", "--staged", "--"}, paths...)
		_, err := runGitTimeout(repo, 12*time.Second, args...)
		if err == nil {
			return nil
		}
		// Older git builds and repositories without HEAD cannot restore the
		// index. With HEAD, `git reset -- <paths>` is the safe equivalent; it
		// must be preferred over `git rm --cached`, which would stage a delete.
		if gitHasHead(repo) {
			args = append([]string{"--literal-pathspecs", "reset", "-q", "--"}, paths...)
			_, err = runGitTimeout(repo, 12*time.Second, args...)
			return err
		}
		// Unborn branch: the entries are new, so dropping them from the index is
		// the unstage. -f is required when the worktree differs from the index.
		args = append([]string{"--literal-pathspecs", "rm", "-r", "--cached", "-q", "-f", "--ignore-unmatch", "--"}, paths...)
		_, err = runGitTimeout(repo, 12*time.Second, args...)
		return err
	})
}

func (a *App) gitStageAll(stage bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	label, success := "取消全部暂存…", "已取消全部暂存"
	if stage {
		label, success = "暂存全部…", "已暂存全部更改"
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, false, func() error {
		if stage {
			_, err := runGitTimeout(repo, 20*time.Second, "add", "-A")
			return err
		}
		_, err := runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "reset", "-q", "HEAD", "--", ".")
		if err == nil {
			return nil
		}
		// Only an unborn branch has no HEAD to reset to; silently emptying the
		// index with `git rm --cached` in a normal repository would stage a
		// delete of every tracked file, so report the failure instead.
		if gitHasHead(repo) {
			return err
		}
		_, err = runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "rm", "-r", "--cached", "-q", "-f", "--ignore-unmatch", ".")
		return err
	})
}

// gitHasHead reports whether the repository has a first commit. Porcelain
// "unborn branch" states need different index handling.
func gitHasHead(repo string) bool {
	_, err := runGitTimeout(repo, 5*time.Second, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil
}

// gitCommit creates a commit with the current subject/body fields, optionally
// pushing it to the upstream branch afterwards.
func (a *App) gitCommit(push bool) {
	subject := strings.TrimSpace(a.gitSubject.Text())
	body := strings.TrimSpace(a.gitBody.Text())
	if subject == "" {
		a.gitNotify("请先填写提交主题")
		return
	}
	a.gitMu.Lock()
	repo := a.gitRoot
	branch := a.gitBranch
	conflicted := false
	for _, ch := range a.gitChanges {
		if ch.Conflicted() {
			conflicted = true
			break
		}
	}
	a.gitMu.Unlock()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if conflicted {
		// Committing an unresolved merge would record conflict markers.
		a.gitNotify("存在未解决的冲突，请先解决后再提交")
		return
	}
	label, success := "提交中…", "已提交"
	if push {
		label, success = "提交并推送中…", "已提交并推送"
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, true, func() error {
		args := []string{"commit", "-m", subject}
		if body != "" {
			args = append(args, "-m", body)
		}
		if _, err := runGitTimeout(repo, 30*time.Second, args...); err != nil {
			return err
		}
		if push {
			return gitPushRepo(repo, branch)
		}
		return nil
	})
}

func (a *App) gitCheckout(name string) {
	if name == "" {
		return
	}
	a.gitRun("切换分支…", "已切换到 "+name, 30*time.Second, "checkout", name)
}

func (a *App) gitFetch() {
	a.gitRun("获取中…", "已获取远程更新", 40*time.Second, "fetch", "--all", "--prune")
}

func (a *App) gitPull() {
	a.gitRun("拉取中…", "已拉取", 60*time.Second, "pull", "--ff-only")
}

func (a *App) gitPush() {
	a.gitMu.Lock()
	repo := a.gitRoot
	branch := a.gitBranch
	a.gitMu.Unlock()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.gitBegin("推送中…") {
		return
	}
	a.gitGo("已推送", false, func() error { return gitPushRepo(repo, branch) })
}

// gitHasUpstream reports whether the checked-out branch tracks a remote ref.
// Asking git directly avoids matching translated/friendly error text.
func gitHasUpstream(repo string) bool {
	out, err := runGitTimeout(repo, 5*time.Second, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	return err == nil && strings.TrimSpace(out) != ""
}

// gitUpstreamRemote resolves the remote a new upstream should live on. It
// prefers the branch's configured upstream remote, then branch.<name>.remote,
// then the first configured remote. It never hardcodes "origin".
func gitUpstreamRemote(repo, branch string) string {
	usable := func(v string) bool { return v != "" && v != "." }
	if branch != "" {
		if out, err := runGitTimeout(repo, 5*time.Second, "for-each-ref",
			"--format=%(upstream:remotename)", "refs/heads/"+branch); err == nil {
			if v := strings.TrimSpace(out); usable(v) {
				return v
			}
		}
		if out, err := runGitTimeout(repo, 5*time.Second, "config", "--get", "branch."+branch+".remote"); err == nil {
			if v := strings.TrimSpace(out); usable(v) {
				return v
			}
		}
	}
	if out, err := runGitTimeout(repo, 5*time.Second, "remote"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if v := strings.TrimSpace(line); v != "" {
				return v
			}
		}
	}
	return "origin"
}

// gitPushRepo pushes the current branch. A branch without an upstream is
// pushed with -u to the remote resolved above, so the retry works for remotes
// other than "origin" and only happens when the upstream is genuinely missing.
func gitPushRepo(repo, branch string) error {
	if gitHasUpstream(repo) {
		_, err := runGitTimeout(repo, 60*time.Second, "push")
		return err
	}
	if branch == "" || branch == "HEAD" {
		// Detached HEAD: a plain push reports the real problem to the user.
		_, err := runGitTimeout(repo, 60*time.Second, "push")
		return err
	}
	remote := gitUpstreamRemote(repo, branch)
	_, err := runGitTimeout(repo, 60*time.Second, "push", "-u", remote, branch)
	return err
}

// gitTakeClearPending lets the UI clear the commit fields on the UI thread
// after a successful commit.
func (a *App) gitTakeClearPending() bool {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	if !a.gitClearPending {
		return false
	}
	a.gitClearPending = false
	return true
}
