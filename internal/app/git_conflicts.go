package app

import (
	"fmt"
	"time"
)

// gitAcceptConflict asks before replacing a conflicted file with one side of
// the merge. This is destructive to the working file but does not commit
// anything, and it is the fastest exit from a binary or generated-file
// conflict where editing markers by hand is not practical.
func (a *App) askGitAcceptConflict(ch gitChange, side string) {
	if ch.Path == "" {
		return
	}
	label := "本地（ours）"
	if side == "theirs" {
		label = "远程（theirs）"
	}
	a.openGitConfirm("解决冲突", fmt.Sprintf("用 %s 版本覆盖 %s 的冲突内容？", label, ch.DisplayPath()), true, func() {
		a.gitAcceptConflict(ch.Path, side)
	})
}

func (a *App) gitAcceptConflict(path, side string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if side != "ours" && side != "theirs" {
		a.gitNotify("未知的冲突解决方式")
		return
	}
	if !a.saveBeforeGoTool() {
		return
	}
	if !a.gitBegin("解决冲突…") {
		return
	}
	a.gitGo("已取用 "+side+" 版本", false, func() error {
		if _, err := runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "checkout", "--"+side, "--", path); err != nil {
			return err
		}
		// Marking the path resolved stages the chosen content. The separate
		// mark-resolved action exists for users who edited the file manually.
		_, err := runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "add", "--", path)
		return err
	})
}

func (a *App) askGitMarkResolved(ch gitChange) {
	if ch.Path == "" {
		return
	}
	a.openGitConfirm("标记冲突已解决",
		fmt.Sprintf("确认 %s 中已没有冲突标记，并加入暂存区？", ch.DisplayPath()), false, func() {
			a.gitMarkResolved(ch.Path)
		})
}

func (a *App) gitMarkResolved(path string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.saveBeforeGoTool() {
		return
	}
	if !a.gitBegin("标记冲突已解决…") {
		return
	}
	a.gitGo("已标记为已解决", false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "--literal-pathspecs", "add", "--", path)
		return err
	})
}
