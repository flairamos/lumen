package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The git sequencer state files. When a cherry-pick, a revert or a merge
// stops on a conflict, git leaves one of them behind and refuses every other
// operation until the sequence is continued or aborted. Without an exit the
// repository stays stuck: the user cannot merge anything else and the next
// "git commit" would silently finish the cherry-pick.
const (
	gitSequencerCherryPick = "cherry-pick"
	gitSequencerRevert     = "revert"
	gitSequencerMerge      = "merge"
	gitSequencerRebase     = "rebase"
)

// gitSequencerState reports which sequencer operation is pending in the
// repository, or "" when there is none.
func gitSequencerState(repo string) string {
	gitDir, _, ok := resolveGitDirs(repo)
	if !ok {
		return ""
	}
	// A rebase stops in rebase-merge/ (merge backend) or rebase-apply/
	// (apply backend) and may also leave CHERRY_PICK_HEAD behind, so check
	// these directories first. `git am` (applying) is left alone: it is not a
	// rebase and `git rebase --continue` would not drive it.
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		dir := filepath.Join(gitDir, name)
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			if name == "rebase-apply" {
				if _, err := os.Stat(filepath.Join(dir, "applying")); err == nil {
					continue
				}
			}
			return gitSequencerRebase
		}
	}
	if st, err := os.Stat(filepath.Join(gitDir, "CHERRY_PICK_HEAD")); err == nil && !st.IsDir() {
		return gitSequencerCherryPick
	}
	if st, err := os.Stat(filepath.Join(gitDir, "REVERT_HEAD")); err == nil && !st.IsDir() {
		return gitSequencerRevert
	}
	if st, err := os.Stat(filepath.Join(gitDir, "MERGE_HEAD")); err == nil && !st.IsDir() {
		return gitSequencerMerge
	}
	return ""
}

// gitSequencerLabel is the human readable name of the pending operation.
func gitSequencerLabel(state string) string {
	switch state {
	case gitSequencerCherryPick:
		return "拣选（cherry-pick）"
	case gitSequencerRevert:
		return "回退（revert）"
	case gitSequencerMerge:
		return "合并（merge）"
	case gitSequencerRebase:
		return "变基（rebase）"
	}
	return ""
}

// gitSequencerState returns the pending sequencer operation of the current
// repository. It reads the cached snapshot, so the panel does not stat the
// repository on every frame.
func (a *App) gitSequencerPending() string {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitSequencer
}

// gitSequencerContinue resumes the pending operation after the conflict was
// resolved. It reports whether a sequence was actually pending.
func (a *App) gitSequencerContinue() bool {
	repo := a.gitRepoRoot()
	state := gitSequencerState(repo)
	if state == "" {
		a.gitNotify("没有待完成的拣选/回退/合并")
		return false
	}
	cmd := "continue"
	switch state {
	case gitSequencerCherryPick:
		cmd = "cherry-pick --continue"
	case gitSequencerRevert:
		cmd = "revert --continue"
	case gitSequencerMerge:
		cmd = "merge --continue"
	case gitSequencerRebase:
		cmd = "rebase --continue"
	}
	a.gitAction("继续"+gitSequencerLabel(state)+"…", "已继续"+gitSequencerLabel(state), false, func() error {
		_, err := runGitTimeout(repo, 60*time.Second, strings.Fields(cmd)...)
		return err
	})
	return true
}

// gitSequencerAbort throws the pending operation away and restores the
// repository to the state before it started.
func (a *App) gitSequencerAbort() bool {
	repo := a.gitRepoRoot()
	state := gitSequencerState(repo)
	if state == "" {
		a.gitNotify("没有待完成的拣选/回退/合并")
		return false
	}
	cmd := "abort"
	switch state {
	case gitSequencerCherryPick:
		cmd = "cherry-pick --abort"
	case gitSequencerRevert:
		cmd = "revert --abort"
	case gitSequencerMerge:
		cmd = "merge --abort"
	case gitSequencerRebase:
		cmd = "rebase --abort"
	}
	label := gitSequencerLabel(state)
	a.openGitConfirm("中止"+label+"？", "未完成的"+label+"会被丢弃，工作区将恢复到开始前的状态。", true, func() {
		if a.gitRepoRoot() != repo {
			return
		}
		a.gitAction("中止"+label+"…", "已中止"+label, false, func() error {
			_, err := runGitTimeout(repo, 60*time.Second, strings.Fields(cmd)...)
			return err
		})
	})
	return true
}
