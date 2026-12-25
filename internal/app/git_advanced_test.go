package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newGitTestApp builds a headless App bound to a live repository with the
// workspace trust gate already satisfied, so write actions can be exercised.
func newGitTestApp(t *testing.T, repo string) *App {
	t.Helper()
	a := newHeadlessApp()
	a.root = repo
	a.uiTasks = make(chan func(), 256)
	a.state.TrustedRepos = []string{repo}
	setTrustedGitRepos([]string{repo})
	t.Cleanup(func() { setTrustedGitRepos(nil) })
	a.gitMu.Lock()
	a.gitRepo = true
	a.gitRoot = repo
	a.gitBranch = "main"
	a.gitLoaded = true
	a.gitMu.Unlock()
	return a
}

// waitGitIdle blocks until the serialized git action has finished.
func waitGitIdle(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		a.gitMu.Lock()
		busy := a.gitBusy
		a.gitMu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("git action did not finish")
}

func TestValidationHelpers(t *testing.T) {
	goodHashes := []string{"0123456", "0123456789abcdef0123456789abcdef01234567"}
	for _, hash := range goodHashes {
		if !gitHashArgValid(hash) {
			t.Errorf("hash %q rejected", hash)
		}
	}
	for _, hash := range []string{"", "abc", "-0123456", "0123456789abcdef0123456789abcdef012345678", "zzzzzzzz", "--hard"} {
		if gitHashArgValid(hash) {
			t.Errorf("hash %q accepted", hash)
		}
	}

	if !gitResetModeValid("soft") || !gitResetModeValid("--mixed") || !gitResetModeValid("hard") {
		t.Error("valid reset mode rejected")
	}
	for _, mode := range []string{"", "keep", "--force", "hard --force", "-hard"} {
		if gitResetModeValid(mode) {
			t.Errorf("reset mode %q accepted", mode)
		}
	}

	goodRemotes := []string{"origin", "up.stream", "remote-1", "a_b"}
	for _, name := range goodRemotes {
		if !gitRemoteNameValid(name) {
			t.Errorf("remote %q rejected", name)
		}
	}
	for _, name := range []string{"", "-origin", "a b", "a/b", "a;b", "..", "x.lock", "远端"} {
		if gitRemoteNameValid(name) {
			t.Errorf("remote %q accepted", name)
		}
	}

	if !gitRemoteURLValid("https://example.com/x.git") || !gitRemoteURLValid("git@example.com:x/y.git") {
		t.Error("valid remote URL rejected")
	}
	for _, url := range []string{"", "-x", "https://x/\nrm", "https://x/\x00"} {
		if gitRemoteURLValid(url) {
			t.Errorf("remote URL %q accepted", url)
		}
	}

	if !hexOnly("0123456789abcdefABCDEF") || hexOnly("") || hexOnly("xyz") {
		t.Error("hexOnly misbehaved")
	}
	if shortCommitHash("0123456789abcdef") != "01234567" || shortCommitHash("abc") != "abc" {
		t.Error("shortCommitHash misbehaved")
	}
}

func TestGitTagNameValidLive(t *testing.T) {
	r := newLiveGitRepo(t)
	valid := []string{"v1.0.0", "release/1.2", "hotfix_9"}
	for _, name := range valid {
		if !gitTagNameValid(r.dir, name) {
			t.Errorf("tag %q rejected", name)
		}
	}
	invalid := []string{"", "-v1", "v 1", "v..1", "v~1", "v^1", "v:1", "v?1", "v*1", "v[1", "v\\1", "v.", "/v1", "v1//x", "@{x}", "--force"}
	for _, name := range invalid {
		if gitTagNameValid(r.dir, name) {
			t.Errorf("tag %q accepted", name)
		}
	}
}

func TestGitResolveCommitishLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "a\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	head := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	got, err := gitResolveCommitish(r.dir, "HEAD")
	if err != nil || got != head {
		t.Fatalf("resolve HEAD = %q, %v (want %q)", got, err, head)
	}
	for _, bad := range []string{"", "-x", "does-not-exist", "HEAD\nrm"} {
		if _, err := gitResolveCommitish(r.dir, bad); err == nil {
			t.Errorf("commitish %q resolved", bad)
		}
	}
}

func TestGitPullArgs(t *testing.T) {
	cases := map[string]string{
		"":          "pull",
		"--ff-only": "pull --ff-only",
		"--rebase":  "pull --rebase",
		"--no-ff":   "pull --no-ff",
	}
	for strategy, want := range cases {
		args, ok := gitPullArgs(strategy)
		if !ok || strings.Join(args, " ") != want {
			t.Fatalf("pull args %q = %v, %v", strategy, args, ok)
		}
	}
	for _, bad := range []string{"--force", "rebase", "--ff"} {
		if _, ok := gitPullArgs(bad); ok {
			t.Errorf("pull strategy %q accepted", bad)
		}
	}
}

func TestParseGitRemoteList(t *testing.T) {
	out := strings.Join([]string{
		"upstream\thttps://example.com/up.git (fetch)",
		"upstream\thttps://example.com/up.git (push)",
		"origin\tgit@example.com:me/repo.git (fetch)",
		"origin\tgit@example.com:me/repo.git (push)",
		"",
		"garbage-line",
	}, "\n")
	remotes := parseGitRemoteList(out)
	if len(remotes) != 2 {
		t.Fatalf("remotes = %+v", remotes)
	}
	if remotes[0].Name != "origin" || remotes[0].URL != "git@example.com:me/repo.git" {
		t.Fatalf("remote 0 = %+v", remotes[0])
	}
	if remotes[1].Name != "upstream" || remotes[1].URL != "https://example.com/up.git" {
		t.Fatalf("remote 1 = %+v", remotes[1])
	}
}

func TestParseGitTagList(t *testing.T) {
	tags := parseGitTagList("v1.0.0\r\nv0.9.0\n\nv0.8.0\n", 2)
	if len(tags) != 2 || tags[0] != "v1.0.0" || tags[1] != "v0.9.0" {
		t.Fatalf("tags = %v", tags)
	}
}

func TestGitMenuAdvancedEntries(t *testing.T) {
	a := newHeadlessApp()
	a.gitMenuChange = gitChange{Path: "a.go", Worktree: 'M'}
	labels := ""
	for _, entry := range a.gitMenuEntries() {
		labels += entry.label + "|"
	}
	if !containsAll(labels, "查看文件历史", "查看文件 Blame") {
		t.Fatalf("file menu = %q", labels)
	}
	a.gitMenuChange = gitChange{Index: '?', Worktree: '?', Path: "dir/"}
	labels = ""
	for _, entry := range a.gitMenuEntries() {
		labels += entry.label + "|"
	}
	if strings.Contains(labels, "Blame") {
		t.Fatalf("untracked directory menu offers blame: %q", labels)
	}

	labels = ""
	for _, entry := range a.gitHeaderMenuEntries() {
		labels += entry.label + "|"
	}
	if !containsAll(labels, "新建标签", "删除标签", "管理远端") {
		t.Fatalf("header menu = %q", labels)
	}

	a.gitBranchMenuValue = gitBranch{Name: "feature"}
	labels = ""
	for _, entry := range a.gitBranchMenuEntries() {
		labels += entry.label + "|"
	}
	if !strings.Contains(labels, "在此分支创建标签") {
		t.Fatalf("branch menu = %q", labels)
	}
}

func TestGitCreateTagLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "a\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	a := newGitTestApp(t, r.dir)

	a.gitCreateTag("v1.0.0", "")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("tag", "--list")); got != "v1.0.0" {
		t.Fatalf("tags = %q", got)
	}

	// A hostile name must be rejected by the validation inside the action.
	a.gitCreateTag("--force", "")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("tag", "--list")); got != "v1.0.0" {
		t.Fatalf("tags after invalid create = %q", got)
	}
}

func TestGitDeleteTagConfirmationLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "a\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.run("tag", "v9")
	a := newGitTestApp(t, r.dir)

	a.askGitDeleteTag("v9")
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("delete tag did not ask for confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("tag", "--list")); got != "" {
		t.Fatalf("tags after delete = %q", got)
	}
}

func TestGitHardResetConfirmationLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	first := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.write("a.txt", "two\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "second")
	a := newGitTestApp(t, r.dir)

	a.askGitReset(first, "first")
	if !a.showPicker || len(a.pickerItems) != 3 {
		t.Fatalf("reset did not offer three modes: show=%v items=%d", a.showPicker, len(a.pickerItems))
	}
	a.pickerItems[2].Run() // hard reset -> confirmation
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("hard reset did not ask for confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("rev-parse", "HEAD")); got != first {
		t.Fatalf("HEAD = %q, want %q", got, first)
	}
	data, err := os.ReadFile(filepath.Join(r.dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "one" {
		t.Fatalf("worktree content = %q", data)
	}
}

func TestGitRevertConfirmationLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	first := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.write("a.txt", "two\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "second")
	second := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	a := newGitTestApp(t, r.dir)

	a.askGitRevert(second, "second")
	if !a.showGitConfirm || a.gitConfirmDanger {
		t.Fatalf("revert confirmation state: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("log", "-1", "--format=%s")); got != `Revert "second"` {
		t.Fatalf("revert subject = %q", got)
	}
	if got := strings.TrimSpace(r.run("rev-parse", "HEAD~1")); got != second {
		t.Fatalf("history rewritten unexpectedly: %q", got)
	}
	_ = first
}

func TestGitCherryPickLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "base")
	r.run("checkout", "-q", "-b", "feature")
	r.write("b.txt", "feature\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "feature: add b")
	featureHash := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.run("checkout", "-q", "main")
	a := newGitTestApp(t, r.dir)

	a.askGitCherryPick(featureHash, "feature: add b")
	if !a.showGitConfirm || a.gitConfirmDanger {
		t.Fatalf("cherry-pick confirmation state: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	data, err := os.ReadFile(filepath.Join(r.dir, "b.txt"))
	if err != nil {
		t.Fatalf("cherry-picked file missing: %v", err)
	}
	if strings.TrimSpace(string(data)) != "feature" {
		t.Fatalf("file content = %q", data)
	}
	if got := strings.TrimSpace(r.run("log", "-1", "--format=%s")); got != "feature: add b" {
		t.Fatalf("cherry-pick subject = %q", got)
	}
}

func TestGitRemoteLifecycleLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "a\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	a := newGitTestApp(t, r.dir)

	a.gitRemoteAdd("up", "https://example.invalid/repo.git")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("remote", "get-url", "up")); got != "https://example.invalid/repo.git" {
		t.Fatalf("remote url = %q", got)
	}

	a.gitRemoteSetURL("up", "https://example.invalid/other.git")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("remote", "get-url", "up")); got != "https://example.invalid/other.git" {
		t.Fatalf("remote url after set-url = %q", got)
	}

	a.gitRemoteRename("up", "upstream")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("remote")); got != "upstream" {
		t.Fatalf("remotes after rename = %q", got)
	}

	a.askGitRemoteRemove("upstream")
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("remote remove did not ask for confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("remote")); got != "" {
		t.Fatalf("remotes after remove = %q", got)
	}

	// Invalid names must not start a git command.
	a.gitRemoteAdd("-bad", "https://example.invalid/x.git")
	if a.gitIsBusy() {
		t.Fatal("invalid remote name started an action")
	}
	if got := strings.TrimSpace(r.run("remote")); got != "" {
		t.Fatalf("invalid add changed remotes = %q", got)
	}
}
