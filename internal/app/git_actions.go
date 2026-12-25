package app

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// errGitForceNeeded marks a push that git rejected because the remote moved. It
// is not shown as a failure: the action goroutine has already queued the
// force-with-lease confirmation card, and gitFinish only needs to keep the
// feedback truthful.
var errGitForceNeeded = errors.New("force push confirmation required")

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
	if !a.gitTrustGate() {
		return false
	}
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
	a.gitActionGen = a.gitGen
	a.gitFeedback = label
	a.gitMu.Unlock()
	return true
}

// gitGo runs one serialized action off the UI thread. Completion always goes
// through gitFinish — including panics — so a bad child process can never leave
// a.gitBusy set and every button dead.
func (a *App) gitGo(success string, clearCommit bool, fn func() error) {
	a.gitMu.Lock()
	gen := a.gitActionGen
	a.gitMu.Unlock()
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
		a.gitFinish(gen, success, err, clearCommit)
	}()
}

// gitFinish reports an action result. It is called from an action goroutine.
// The busy flag and the feedback text are mutex-protected, so they are updated
// here instead of through post(): post drops updates when the UI queue is
// saturated, and a dropped unlock would leave every Git button disabled
// forever. Only the widget-side follow-up is posted.
func (a *App) gitFinish(gen uint64, success string, err error, clearCommit bool) {
	a.gitMu.Lock()
	if gen != a.gitGen {
		// A workspace switch cleared the busy flag for this action already;
		// finishing an old action must not unlock a newer workspace's action.
		a.gitMu.Unlock()
		return
	}
	a.gitBusy = false
	switch {
	case errors.Is(err, errGitForceNeeded):
		a.gitFeedback = "推送被拒绝：请确认是否强制推送"
	case err != nil:
		if msg := shortGitError(err); msg != "" {
			a.gitFeedback = "失败: " + msg
		} else {
			a.gitFeedback = "操作失败"
		}
	default:
		a.gitFeedback = success
	}
	a.gitMu.Unlock()
	a.invalidateWindow()
	a.post(func() {
		if clearCommit && (err == nil || errors.Is(err, errGitForceNeeded)) {
			a.gitClearPending = true
		}
		// A finished action changes the working tree, the index or the stash
		// list. Refresh what is currently visible instead of waiting for the
		// next status poll; an expanded inline preview must show the new rows.
		a.reloadGitInlineIfOpen()
		a.gitStashAt = time.Time{}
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
	a.gitAction(label, success, false, func() error {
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
	a.gitAction(label, success, false, func() error {
		return gitStagePath(repo, path, origPath, stage)
	})
}

// gitStagePath stages one path, or unstages it, without the serialization of
// gitStage: the multi-selection actions loop over it inside a single action.
// Unstaging a rename passes both the new and the original path so the rename
// survives.
func gitStagePath(repo, path, origPath string, stage bool) error {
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
	a.gitAction(label, success, false, func() error {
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
// pushing it to the upstream branch afterwards. With amend checked the commit
// replaces the previous one (S3).
func (a *App) gitCommit(push bool) {
	subject := strings.TrimSpace(a.gitSubject.Text())
	body := strings.TrimSpace(a.gitBody.Text())
	amend := a.gitAmend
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
	if amend {
		label, success = "修订提交中…", "已修订上次提交"
	}
	if push {
		label, success = "提交并推送中…", "已提交并推送"
		if amend {
			label, success = "修订提交并推送中…", "已修订并推送"
		}
	}
	a.gitAction(label, success, true, func() error {
		args := []string{"commit"}
		if amend {
			args = append(args, "--amend")
		}
		args = append(args, "-m", subject)
		if body != "" {
			args = append(args, "-m", body)
		}
		if _, err := runGitTimeout(repo, 30*time.Second, args...); err != nil {
			return err
		}
		if push {
			if err := gitPushRepo(repo, branch); err != nil {
				if gitPushNeedsForce(err) {
					behind := gitRemoteAheadCount(repo)
					a.post(func() { a.askGitForcePush(repo, branch, behind) })
					return errGitForceNeeded
				}
				return err
			}
		}
		return nil
	})
}

// splitCommitMessage splits `git log -1 --format=%B` output into the subject
// line and the remaining body, so the amend checkbox can prefill both fields.
func splitCommitMessage(raw string) (subject, body string) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return "", ""
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+1:])
	}
	return text, ""
}

// toggleGitAmend flips the amend checkbox. Turning it on prefills the previous
// commit message; the async result is ignored if the box was toggled off again
// meanwhile.
func (a *App) toggleGitAmend() {
	a.gitAmend = !a.gitAmend
	a.gitAmendSeq++
	seq := a.gitAmendSeq
	if !a.gitAmend {
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitAmend = false
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	go func() {
		out, err := runGitTimeout(repo, 8*time.Second, "log", "-1", "--format=%B")
		a.post(func() {
			if seq != a.gitAmendSeq || !a.gitAmend {
				return
			}
			if err != nil {
				a.gitNotify("读取上次提交信息失败: " + shortGitError(err))
				return
			}
			subject, body := splitCommitMessage(out)
			if subject == "" {
				a.gitNotify("上次提交信息为空")
				return
			}
			a.gitSubject.SetText(subject)
			a.gitBody.SetText(body)
			a.invalidateWindow()
		})
	}()
}

func (a *App) gitCheckout(name string) {
	if name == "" {
		return
	}
	if !gitBranchNameValid(a.gitRepoRoot(), name) {
		a.gitNotify("分支名无效，已拒绝切换")
		return
	}
	a.gitRun("切换分支…", "已切换到 "+name, 30*time.Second, "checkout", name)
}

// gitBranchNameValid rejects branch names git would read as command options.
// check-ref-format is the authority; the leading-dash test keeps a hostile name
// off the command line even when the query itself cannot run.
func gitBranchNameValid(repo, name string) bool {
	if repo == "" || name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	_, err := runGitTimeout(repo, 5*time.Second, "check-ref-format", "--branch", name)
	return err == nil
}

func (a *App) gitFetch() {
	a.gitRun("获取中…", "已获取远程更新", 40*time.Second, "fetch", "--all", "--prune")
}

func (a *App) gitPull() {
	a.gitPullWith("--ff-only")
}

// gitPullWith runs a pull with an explicit strategy flag. The header menu offers
// ff-only / rebase / merge; the quick button stays ff-only so a pull can never
// silently create a merge commit.
func (a *App) gitPullWith(strategy string) {
	args, ok := gitPullArgs(strategy)
	if !ok {
		a.gitNotify("不支持的拉取策略")
		return
	}
	a.gitRun("拉取中…", "已拉取", 60*time.Second, args...)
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
	a.gitAction("推送中…", "已推送", false, func() error {
		err := gitPushRepo(repo, branch)
		if err == nil || !gitPushNeedsForce(err) {
			return err
		}
		behind := gitRemoteAheadCount(repo)
		a.post(func() { a.askGitForcePush(repo, branch, behind) })
		return errGitForceNeeded
	})
}

// gitPushNeedsForce reports a push rejected because the remote has commits the
// local branch does not contain. Matching git's text is the only portable way:
// the exit code is the same as for every other push failure.
func gitPushNeedsForce(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, marker := range []string{
		"non-fast-forward",
		"fetch first",
		"[rejected]",
		"stale info",
		"updates were rejected because",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// gitRemoteAheadCount counts upstream commits missing from HEAD: exactly the
// commits a forced push would overwrite. It reads the last fetched state, so it
// never touches the network from a menu callback.
func gitRemoteAheadCount(repo string) int {
	out, err := runGitTimeout(repo, 8*time.Second, "rev-list", "--count", "HEAD..@{u}")
	if err != nil {
		return 0
	}
	n := 0
	for _, r := range strings.TrimSpace(out) {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// forcePushConfirmMessage describes the overwrite risk of --force-with-lease.
func forcePushConfirmMessage(behind int) string {
	if behind > 0 {
		return fmt.Sprintf("远程分支有 %d 个提交不在本地。强制推送（--force-with-lease）会覆盖这些提交，可能丢失他人的工作。", behind)
	}
	return "使用 --force-with-lease 强制推送？只有远程分支仍是你上次看到的状态时才会覆盖；千万不要在多人分支上强推。"
}

// askGitForcePush shows the confirmation card for an overwrite push. The push
// never runs without this confirmation, and plain --force is never used.
func (a *App) askGitForcePush(repo, branch string, behind int) {
	if a.gitRepoRoot() != repo {
		return
	}
	a.openGitConfirm("强制推送？", forcePushConfirmMessage(behind), true, func() {
		if a.gitRepoRoot() != repo {
			a.gitNotify("工作区已切换，已取消强制推送")
			return
		}
		a.gitAction("强制推送中…", "已强制推送", false, func() error {
			return gitPushForceRepo(repo, branch)
		})
	})
}

// gitPushForce is the manual entry point in the header menu. It refuses when the
// branch has no upstream because the overwrite target would be ambiguous.
func (a *App) gitPushForce() {
	a.gitMu.Lock()
	repo := a.gitRoot
	branch := a.gitBranch
	a.gitMu.Unlock()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitHasUpstream(repo) {
		a.gitNotify("当前分支没有上游分支，请先推送一次建立跟踪")
		return
	}
	go func() {
		behind := gitRemoteAheadCount(repo)
		a.post(func() {
			// The workspace may have been switched while the count ran.
			if a.gitRepoRoot() != repo {
				return
			}
			a.askGitForcePush(repo, branch, behind)
		})
	}()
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

// gitPushForceRepo performs the overwrite push. --force-with-lease is the only
// force flag used: it refuses to overwrite a remote that moved since the last
// fetch, which a plain --force would happily destroy.
func gitPushForceRepo(repo, branch string) error {
	if gitHasUpstream(repo) {
		_, err := runGitTimeout(repo, 60*time.Second, "push", "--force-with-lease")
		return err
	}
	if branch == "" || branch == "HEAD" {
		return fmt.Errorf("当前分支没有上游分支，无法强制推送")
	}
	remote := gitUpstreamRemote(repo, branch)
	_, err := runGitTimeout(repo, 60*time.Second, "push", "--force-with-lease", "-u", remote, branch)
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
