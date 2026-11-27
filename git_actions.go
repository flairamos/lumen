package main

import (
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

// gitBegin marks a Git action busy and returns false when one is already
// running. Git operations are serialized to keep status/refresh ordering sane.
func (a *App) gitBegin(label string) bool {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	if a.gitBusy {
		return false
	}
	a.gitBusy = true
	a.gitFeedback = label
	return true
}

func (a *App) gitFinish(success string, err error, clearCommit bool) {
	a.gitMu.Lock()
	a.gitBusy = false
	if err != nil {
		a.gitFeedback = "失败: " + shortGitError(err)
	} else {
		a.gitFeedback = success
		if clearCommit {
			a.gitClearPending = true
		}
	}
	win := a.win
	a.gitMu.Unlock()
	if win != nil {
		win.Invalidate()
	}
	a.refreshGitStatus()
}

func (a *App) gitRun(label, success string, timeout time.Duration, args ...string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		return
	}
	if !a.gitBegin(label) {
		return
	}
	go func() {
		_, err := runGitTimeout(repo, timeout, args...)
		a.gitFinish(success, err, false)
	}()
}

func (a *App) gitStage(path string, stage bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		return
	}
	label, success := "取消暂存…", "已取消暂存"
	if stage {
		label, success = "暂存…", "已暂存"
	}
	if !a.gitBegin(label) {
		return
	}
	go func() {
		var err error
		if stage {
			_, err = runGitTimeout(repo, 12*time.Second, "add", "--", path)
		} else {
			_, err = runGitTimeout(repo, 12*time.Second, "restore", "--staged", "--", path)
			if err != nil {
				// A repository without HEAD (first commit) has nothing to
				// restore; drop the index entry instead.
				_, err = runGitTimeout(repo, 12*time.Second, "rm", "--cached", "--", path)
			}
		}
		a.gitFinish(success, err, false)
	}()
}

func (a *App) gitStageAll(stage bool) {
	repo := a.gitRepoRoot()
	if repo == "" {
		return
	}
	label, success := "取消全部暂存…", "已取消全部暂存"
	if stage {
		label, success = "暂存全部…", "已暂存全部更改"
	}
	if !a.gitBegin(label) {
		return
	}
	go func() {
		var err error
		if stage {
			_, err = runGitTimeout(repo, 20*time.Second, "add", "-A")
		} else {
			_, err = runGitTimeout(repo, 20*time.Second, "reset", "-q", "HEAD", "--", ".")
			if err != nil {
				_, err = runGitTimeout(repo, 20*time.Second, "rm", "-r", "--cached", ".")
			}
		}
		a.gitFinish(success, err, false)
	}()
}

// gitCommit creates a commit with the current subject/body fields, optionally
// pushing it to the upstream branch afterwards.
func (a *App) gitCommit(push bool) {
	repo := a.gitRepoRoot()
	subject := strings.TrimSpace(a.gitSubject.Text())
	body := strings.TrimSpace(a.gitBody.Text())
	if subject == "" {
		a.gitMu.Lock()
		a.gitFeedback = "请先填写提交主题"
		a.gitMu.Unlock()
		return
	}
	if repo == "" {
		return
	}
	label, success := "提交中…", "已提交"
	if push {
		label, success = "提交并推送中…", "已提交并推送"
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitMu.Lock()
	branch := a.gitBranch
	a.gitMu.Unlock()
	go func() {
		args := []string{"commit", "-m", subject}
		if body != "" {
			args = append(args, "-m", body)
		}
		_, err := runGitTimeout(repo, 30*time.Second, args...)
		if err == nil && push {
			err = gitPushRepo(repo, branch)
		}
		a.gitFinish(success, err, err == nil)
	}()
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
	repo := a.gitRepoRoot()
	if repo == "" {
		return
	}
	a.gitMu.Lock()
	branch := a.gitBranch
	a.gitMu.Unlock()
	if !a.gitBegin("推送中…") {
		return
	}
	go func() {
		err := gitPushRepo(repo, branch)
		a.gitFinish("已推送", err, false)
	}()
}

func gitPushRepo(repo, branch string) error {
	_, err := runGitTimeout(repo, 60*time.Second, "push")
	if err == nil {
		return nil
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "no upstream") || strings.Contains(low, "has no upstream branch") {
		_, err = runGitTimeout(repo, 60*time.Second, "push", "-u", "origin", branch)
	}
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
