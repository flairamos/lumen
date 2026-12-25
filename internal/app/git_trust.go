package app

import (
	"path/filepath"
	"strings"
)

// A repository's own Git configuration is attacker controlled: .git/config can
// point core.fsmonitor, diff.external or a clean/smudge filter at an executable,
// and hooks run on commit, merge and checkout. Read-only queries are isolated
// (see gitBaseArgs and git_sanitize.go), but a write operation can still run
// hooks, filters and remote helpers, so the first write in an unknown repository
// must be an explicit choice.

// gitRepoTrusted reports whether write operations may run in repo.
func (a *App) gitRepoTrusted(repo string) bool {
	if repo == "" {
		return true
	}
	want := trustKey(repo)
	for _, trusted := range a.state.TrustedRepos {
		if trustKey(trusted) == want {
			return true
		}
	}
	return false
}

// trustGitRepo records the repository as trusted and persists the decision in
// the user-level state file, so it survives restarts.
func (a *App) trustGitRepo(repo string) {
	if repo == "" || a.gitRepoTrusted(repo) {
		return
	}
	a.state.TrustedRepos = append(a.state.TrustedRepos, filepath.Clean(repo))
	saveWorkspaceState(a.state)
	setTrustedGitRepos(a.state.TrustedRepos)
}

// trustKey normalises a repository path for comparison: Windows paths differ
// only by case, and a trailing separator must not create a second entry.
func trustKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

const gitTrustMessage = "该仓库的 Git 配置、钩子和属性可以执行任意命令。信任后才能执行提交、暂存、切换分支等写操作。"

// gitTrustGate reports whether a write operation may start. An untrusted
// repository gets a confirmation card; trusting it there does not replay the
// action, so callers that can defer should use gitAction instead.
func (a *App) gitTrustGate() bool {
	repo := a.gitRepoRoot()
	if a.gitRepoTrusted(repo) {
		return true
	}
	a.openGitConfirm("信任此仓库？", gitTrustMessage, true, func() {
		a.trustGitRepo(repo)
		a.gitNotify("已信任此仓库，请重新执行刚才的操作")
	})
	return false
}

// gitAction is the write entry point: it asks for trust once, then runs the
// action serialized through gitBegin/gitGo. Trusting the repository in the
// prompt continues straight into the action.
func (a *App) gitAction(label, success string, clearCommit bool, fn func() error) {
	repo := a.gitRepoRoot()
	if !a.gitRepoTrusted(repo) {
		a.openGitConfirm("信任此仓库？", gitTrustMessage, true, func() {
			a.trustGitRepo(repo)
			a.gitAction(label, success, clearCommit, fn)
		})
		return
	}
	if !a.gitBegin(label) {
		return
	}
	a.gitGo(success, clearCommit, fn)
}
