package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// askGitDiscard confirms and then discards one working-tree change. Discarding
// is irreversible, so it always goes through the shared confirm card.
func (a *App) askGitDiscard(ch gitChange) {
	if ch.Path == "" {
		return
	}
	if gitUntrackedDir(ch) {
		a.gitNotify("未跟踪目录请用终端删除，避免误删整个文件夹")
		return
	}
	untracked := ch.Index == '?' && ch.Worktree == '?'
	action := "还原"
	if untracked {
		action = "删除"
	}
	msg := fmt.Sprintf("%s %s 的本地更改？此操作不可撤销。", action, ch.DisplayPath())
	if untracked {
		msg = fmt.Sprintf("删除未跟踪文件 %s？此操作不可撤销。", ch.DisplayPath())
	}
	a.openGitConfirm("放弃更改", msg, true, func() {
		a.gitDiscardChange(ch)
	})
}

func (a *App) gitDiscardChange(ch gitChange) {
	a.gitDiscardChanges([]gitChange{ch}, "放弃更改…", "已放弃更改")
}

// gitDiscardChanges discards the working-tree changes of a snapshotted list in
// one serialized action. The multi-selection passes its rows here; a path that
// fails does not stop the others, the failures are reported together.
func (a *App) gitDiscardChanges(changes []gitChange, label, success string) {
	if len(changes) == 0 {
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, false, func() error {
		var failed []string
		for _, ch := range changes {
			if err := gitDiscardPath(repo, ch); err != nil {
				failed = append(failed, ch.DisplayPath()+": "+shortGitError(err))
			}
		}
		return gitBatchError(len(changes), failed)
	})
}

// gitDiscardPath discards one working-tree change: an untracked file is
// deleted, everything else is restored from the index. It is the per-path half
// of gitDiscardChanges so the multi-selection can loop over it.
func gitDiscardPath(repo string, ch gitChange) error {
	untracked := ch.Index == '?' && ch.Worktree == '?'
	if untracked {
		target := filepath.Join(repo, filepath.FromSlash(ch.Path))
		rel, err := filepath.Rel(repo, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("路径不在仓库内")
		}
		return os.RemoveAll(target)
	}
	paths := []string{ch.Path}
	if ch.OrigPath != "" && ch.OrigPath != ch.Path {
		paths = append(paths, ch.OrigPath)
	}
	// Discard only the working tree. Resetting the index as well would
	// silently throw away staged content (and delete staged new files).
	args := append([]string{"--literal-pathspecs", "restore", "--worktree", "--"}, paths...)
	if _, err := runGitTimeout(repo, 20*time.Second, args...); err == nil {
		return nil
	}
	// Older git builds do not know `restore`; `checkout -- <path>` is the
	// worktree-only equivalent (no HEAD argument, so the index is kept).
	args = append([]string{"--literal-pathspecs", "checkout", "--"}, paths...)
	_, err := runGitTimeout(repo, 20*time.Second, args...)
	return err
}

func (a *App) openGitNewBranch() {
	a.openGitPrompt("新建分支", "分支名称", "", func(name string) {
		a.gitCreateBranch(name)
	})
}

func (a *App) gitCreateBranch(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		a.gitNotify("分支名称不能为空")
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !a.gitBegin("创建分支…") {
		return
	}
	a.gitGo("已创建并切换到 "+name, false, func() error {
		// check-ref-format catches spaces, leading dashes and other names that
		// `git checkout -b` would reject with a much less readable message.
		if _, err := runGitTimeout(repo, 5*time.Second, "check-ref-format", "--branch", name); err != nil {
			return fmt.Errorf("无效的分支名称: %w", err)
		}
		_, err := runGitTimeout(repo, 30*time.Second, "checkout", "-b", name)
		return err
	})
}

func (a *App) askGitDeleteBranch(name string) {
	if name == "" {
		return
	}
	a.openGitConfirm("删除分支", "删除本地分支 "+name+"？未合并的提交会丢失。", true, func() {
		a.gitDeleteBranch(name)
	})
}

func (a *App) gitDeleteBranch(name string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitBranchNameValid(repo, name) {
		a.gitNotify("分支名无效，已拒绝删除")
		return
	}
	if !a.gitBegin("删除分支…") {
		return
	}
	a.gitGo("已删除分支 "+name, false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "branch", "-d", "--", name)
		return err
	})
}

func (a *App) askGitMergeBranch(name string) {
	if name == "" {
		return
	}
	a.openGitConfirm("合并分支", "将 "+name+" 合并到当前分支？", false, func() {
		a.gitMergeBranch(name)
	})
}

func (a *App) gitMergeBranch(name string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitBranchNameValid(repo, name) {
		a.gitNotify("分支名无效，已拒绝合并")
		return
	}
	if !a.gitBegin("合并分支…") {
		return
	}
	a.gitGo("已合并 "+name, false, func() error {
		_, err := runGitTimeout(repo, 60*time.Second, "merge", "--no-edit", "--", "refs/heads/"+name)
		return err
	})
}

// pickGitBranch opens a picker for branches and runs one of the branch
// operations. Commands use this instead of forcing users to remember names.
func (a *App) pickGitBranch(mode string) {
	local, _ := a.gitBranches()
	if len(local) == 0 {
		a.gitNotify("没有本地分支")
		return
	}
	title := "切换分支"
	switch mode {
	case "delete":
		title = "删除分支"
	case "merge":
		title = "合并分支"
	}
	items := make([]pickerItem, 0, len(local))
	for _, b := range local {
		b := b
		if b.Remote {
			continue
		}
		if (mode == "delete" || mode == "merge") && b.Current {
			continue
		}
		detail := b.Name
		if b.Current {
			detail += " · 当前"
		}
		items = append(items, pickerItem{
			Icon:   "⑂",
			Label:  b.Name,
			Detail: detail,
			Run: func() {
				switch mode {
				case "delete":
					a.askGitDeleteBranch(b.Name)
				case "merge":
					a.askGitMergeBranch(b.Name)
				default:
					a.gitCheckout(b.Name)
				}
			},
		})
	}
	if len(items) == 0 {
		a.gitNotify("没有可用的本地分支")
		return
	}
	a.openPicker(title, items)
}

// gitDiscardAll unstages and restores every changed tracked path. Untracked
// files are intentionally not deleted by this bulk action; the per-file
// confirmation remains the only way to remove them.
func (a *App) gitDiscardAll() {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.openGitConfirm("放弃全部更改", "还原所有已跟踪文件的本地更改？已暂存的内容会保留，未跟踪和已暂存的新文件不会被删除。", true, func() {
		if !a.gitBegin("放弃全部更改…") {
			return
		}
		a.gitGo("已放弃全部更改", false, func() error {
			return gitDiscardAllInRepo(repo)
		})
	})
}

// gitDiscardAllInRepo restores every tracked file in the working tree.
//
// Worktree only: resetting the index as well would silently throw away staged
// content and delete staged new files, which is the opposite of what the
// confirmation promises.
func gitDiscardAllInRepo(repo string) error {
	if _, err := runGitTimeout(repo, 30*time.Second, "restore", "--worktree", "--", "."); err != nil {
		// Older git builds do not know `restore`; `checkout -- .` is the
		// worktree-only equivalent (no HEAD argument, so the index is kept).
		_, err = runGitTimeout(repo, 30*time.Second, "checkout", "--", ".")
		return err
	}
	return nil
}

// gitUntrackedDir reports porcelain's untracked-directory form ("dir/"). The
// discard button is hidden for these paths: deleting a whole directory from a
// one-click confirm is too destructive and the terminal is the right tool.
func gitUntrackedDir(ch gitChange) bool {
	return ch.Index == '?' && ch.Worktree == '?' && strings.HasSuffix(filepath.ToSlash(ch.Path), "/")
}
