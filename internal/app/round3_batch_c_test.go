package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lumen/internal/lsp"
)

// TestGitFilterOverridesFailClosed proves an enumeration failure is reported
// and never cached: running git without the neutralisation would let an
// untrusted checkout execute its own filters while only reading status.
func TestGitFilterOverridesFailClosed(t *testing.T) {
	r := newLiveGitRepo(t)
	r.run("config", "filter.failclosed.clean", "lumen-must-not-run")
	setTrustedGitRepos(nil)
	t.Cleanup(func() { setTrustedGitRepos(nil) })

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	args, err := gitFilterOverrides(r.dir)
	if err == nil {
		t.Fatalf("gitFilterOverrides succeeded with an unusable PATH: %v", args)
	}
	if len(args) != 0 {
		t.Fatalf("failed enumeration returned overrides: %v", args)
	}
	gitFilterArgs.mu.Lock()
	_, cached := gitFilterArgs.cache[r.dir]
	gitFilterArgs.mu.Unlock()
	if cached {
		t.Fatal("failed filter enumeration was cached")
	}

	t.Setenv("PATH", origPath)
	args, err = gitFilterOverrides(r.dir)
	if err != nil {
		t.Fatalf("gitFilterOverrides after restoring PATH: %v", err)
	}
	if !hasFilterOverride(args, "filter.failclosed.clean=") {
		t.Fatalf("overrides = %v, want filter.failclosed.clean neutralised", args)
	}
}

func hasFilterOverride(args []string, want string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c" && strings.HasPrefix(args[i+1], want) {
			return true
		}
	}
	return false
}

// TestGitFilterOverridesRefreshOnIncludeChange ensures a filter introduced
// through [include] invalidates the cached filter list.
func TestGitFilterOverridesRefreshOnIncludeChange(t *testing.T) {
	r := newLiveGitRepo(t)
	include := filepath.Join(r.dir, "extra.inc")
	if err := os.WriteFile(include, []byte("[core]\n\tquotepath = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.run("config", "--local", "include.path", filepath.ToSlash(include))
	setTrustedGitRepos(nil)
	t.Cleanup(func() { setTrustedGitRepos(nil) })

	args, err := gitFilterOverrides(r.dir)
	if err != nil {
		t.Fatalf("first gitFilterOverrides: %v", err)
	}
	if hasFilterOverride(args, "filter.late.clean=") {
		t.Fatalf("unexpected filter before it was configured: %v", args)
	}

	body := "[core]\n\tquotepath = true\n[filter \"late\"]\n\tclean = lumen-late\n"
	if err := os.WriteFile(include, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	args, err = gitFilterOverrides(r.dir)
	if err != nil {
		t.Fatalf("gitFilterOverrides after include change: %v", err)
	}
	if !hasFilterOverride(args, "filter.late.clean=") {
		t.Fatalf("included filter not neutralised after cache refresh: %v", args)
	}
}

// TestGitDirsAndSequencerInLinkedWorktree exercises the `.git` file +
// commondir layout and the per-worktree sequencer state.
func TestGitDirsAndSequencerInLinkedWorktree(t *testing.T) {
	base := t.TempDir()
	worktree := filepath.Join(base, "wt")
	mainGit := filepath.Join(base, "main", ".git")
	wtGit := filepath.Join(mainGit, "worktrees", "wt")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGit, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+wtGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gitDir, commonDir, ok := resolveGitDirs(worktree)
	if !ok {
		t.Fatal("resolveGitDirs failed for a linked worktree")
	}
	if !strings.EqualFold(filepath.Clean(gitDir), filepath.Clean(wtGit)) {
		t.Fatalf("gitDir = %q, want %q", gitDir, wtGit)
	}
	wantCommon := filepath.Clean(filepath.Join(wtGit, "..", ".."))
	if !strings.EqualFold(filepath.Clean(commonDir), wantCommon) {
		t.Fatalf("commonDir = %q, want %q", commonDir, wantCommon)
	}
	files, ok := gitConfigFiles(worktree)
	if !ok {
		t.Fatal("gitConfigFiles failed for a linked worktree")
	}
	wantCommonConfig := filepath.Join(wantCommon, "config")
	wantWorktreeConfig := filepath.Join(wtGit, "config.worktree")
	foundCommon, foundWorktree := false, false
	for _, f := range files {
		if strings.EqualFold(filepath.Clean(f), filepath.Clean(wantCommonConfig)) {
			foundCommon = true
		}
		if strings.EqualFold(filepath.Clean(f), filepath.Clean(wantWorktreeConfig)) {
			foundWorktree = true
		}
	}
	if !foundCommon || !foundWorktree {
		t.Fatalf("config files = %v, want %q and %q", files, wantCommonConfig, wantWorktreeConfig)
	}

	if got := gitSequencerState(worktree); got != "" {
		t.Fatalf("sequencer state = %q, want none", got)
	}
	if err := os.MkdirAll(filepath.Join(wtGit, "rebase-merge"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(worktree); got != gitSequencerRebase {
		t.Fatalf("rebase-merge state = %q, want %q", got, gitSequencerRebase)
	}
	if err := os.Remove(filepath.Join(wtGit, "rebase-merge")); err != nil {
		t.Fatal(err)
	}
	rebaseApply := filepath.Join(wtGit, "rebase-apply")
	if err := os.MkdirAll(rebaseApply, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(worktree); got != gitSequencerRebase {
		t.Fatalf("rebase-apply state = %q, want %q", got, gitSequencerRebase)
	}
	// `git am` (`applying`) is not a rebase and must not be driven by
	// `git rebase --continue`; a cherry-pick marker still takes precedence.
	if err := os.WriteFile(filepath.Join(rebaseApply, "applying"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(worktree); got != "" {
		t.Fatalf("applying state = %q, want none", got)
	}
	if err := os.WriteFile(filepath.Join(wtGit, "CHERRY_PICK_HEAD"), []byte("abc123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(worktree); got != gitSequencerCherryPick {
		t.Fatalf("state with applying + cherry-pick = %q, want %q", got, gitSequencerCherryPick)
	}
}

// TestGitSequencerAbortAsksBeforeRunning checks that abort never executes from
// a click and that an open confirmation cannot touch a newly switched workspace.
func TestGitSequencerAbortAsksBeforeRunning(t *testing.T) {
	repo := t.TempDir()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(gitDir, "CHERRY_PICK_HEAD")
	if err := os.WriteFile(marker, []byte("abc123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.root = repo
	a.gitMu.Lock()
	a.gitRepo = true
	a.gitRoot = repo
	a.gitBranch = "main"
	a.gitMu.Unlock()

	if !a.gitSequencerAbort() {
		t.Fatal("gitSequencerAbort returned false for a pending cherry-pick")
	}
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("abort did not open a danger confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	if a.gitIsBusy() {
		t.Fatal("abort started before the confirmation")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("sequencer state removed before confirmation: %v", err)
	}

	// The user switches to another repository while the card is still open.
	other := t.TempDir()
	a.gitMu.Lock()
	a.gitRoot = other
	a.gitMu.Unlock()
	a.gitConfirmAction()
	if a.gitIsBusy() {
		t.Fatal("a stale abort confirmation started a git action in the new workspace")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("stale abort touched the old repository: %v", err)
	}
}

// TestForcePushConfirmGuardsWorkspaceSwitch verifies force push is never
// started without an explicit confirmation bound to the current workspace.
func TestForcePushConfirmGuardsWorkspaceSwitch(t *testing.T) {
	repo := t.TempDir()
	a := newHeadlessApp()
	a.root = repo
	a.uiTasks = make(chan func(), 8)
	a.gitMu.Lock()
	a.gitRepo = true
	a.gitRoot = repo
	a.gitBranch = "main"
	a.gitMu.Unlock()

	a.askGitForcePush(repo, "main", 2)
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("force push did not open a danger confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	if a.gitIsBusy() {
		t.Fatal("force push started before confirmation")
	}

	a.gitMu.Lock()
	a.gitRoot = ""
	a.gitGen++
	a.gitMu.Unlock()
	a.gitConfirmAction()
	if a.gitIsBusy() {
		t.Fatal("confirmation from the old workspace started a force push")
	}
	if !strings.Contains(a.gitFeedback, "取消") {
		t.Fatalf("feedback = %q, want cancellation notice", a.gitFeedback)
	}

	a.showGitConfirm = false
	a.askGitForcePush(repo, "main", 2)
	if a.showGitConfirm {
		t.Fatal("askGitForcePush opened a card for a repository that is no longer current")
	}
}

// TestGitFinishIgnoresStaleGeneration makes an old action finish unable to
// clear the busy flag of the new workspace's in-flight action.
func TestGitFinishIgnoresStaleGeneration(t *testing.T) {
	repo := t.TempDir()
	a := newHeadlessApp()
	a.root = repo
	a.uiTasks = make(chan func(), 16)
	a.state.TrustedRepos = []string{repo}
	a.gitMu.Lock()
	a.gitRoot = repo
	a.gitGen = 5
	a.gitMu.Unlock()

	if !a.gitBegin("旧操作") {
		t.Fatal("first gitBegin rejected")
	}
	a.gitMu.Lock()
	oldGen := a.gitActionGen
	a.gitGen++
	a.gitBusy = false
	a.gitFeedback = "新操作"
	a.gitMu.Unlock()

	if !a.gitBegin("新操作") {
		t.Fatal("second gitBegin rejected")
	}
	a.gitMu.Lock()
	newGen := a.gitActionGen
	a.gitMu.Unlock()
	a.gitFinish(oldGen, "旧操作完成", nil, false)
	a.gitMu.Lock()
	if !a.gitBusy {
		a.gitMu.Unlock()
		t.Fatal("stale gitFinish cleared the newer action's busy flag")
	}
	if a.gitFeedback != "新操作" {
		got := a.gitFeedback
		a.gitMu.Unlock()
		t.Fatalf("stale gitFinish changed feedback to %q", got)
	}
	a.gitMu.Unlock()

	a.gitFinish(newGen, "新操作完成", nil, false)
	a.gitMu.Lock()
	busy := a.gitBusy
	feedback := a.gitFeedback
	a.gitMu.Unlock()
	if busy || feedback != "新操作完成" {
		t.Fatalf("current gitFinish left busy=%v feedback=%q", busy, feedback)
	}
}

// TestParseDiffPatchHunksCRLF preserves the raw CRLF content lines so the
// rebuilt patch still matches a CRLF file while the header stays parsable.
func TestParseDiffPatchHunksCRLF(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/f.txt b/f.txt",
		"index 1111111..2222222 100644",
		"--- a/f.txt",
		"+++ b/f.txt",
		"@@ -1,2 +1,2 @@",
		"-old line",
		"+new line",
		" same line",
		"",
	}, "\r\n")
	hunks := parseDiffPatchHunks(raw)
	if len(hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(hunks))
	}
	h := hunks[0]
	if !h.Complete {
		t.Fatalf("CRLF hunk not complete: %+v", h)
	}
	if strings.Contains(h.Header, "\r") {
		t.Fatalf("hunk header kept CR: %q", h.Header)
	}
	if len(h.Lines) != 3 || h.Lines[0] != "-old line\r" || h.Lines[1] != "+new line\r" || h.Lines[2] != " same line\r" {
		t.Fatalf("hunk lines lost CRLF terminators: %q", h.Lines)
	}
	patch := buildHunkPatch(h)
	for _, want := range []string{"diff --git a/f.txt b/f.txt\n", "--- a/f.txt\n", "+++ b/f.txt\n",
		"@@ -1,2 +1,2 @@\n", "-old line\r\n", "+new line\r\n", " same line\r\n"} {
		if !strings.Contains(patch, want) {
			t.Fatalf("patch missing %q:\n%q", want, patch)
		}
	}
}

// TestDraftManifestCorruptionPreserved ensures a damaged manifest is neither
// overwritten nor silently ignored.
func TestDraftManifestCorruptionPreserved(t *testing.T) {
	base := t.TempDir()
	draftDirOverride = filepath.Join(base, "drafts")
	t.Cleanup(func() { draftDirOverride = "" })
	if err := os.MkdirAll(draftDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte("{not valid json")
	if err := os.WriteFile(draftManifestPath(), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "dirty.go")
	if err := os.WriteFile(source, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	tab := &Tab{Path: source, Dirty: true}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText("package main\n// dirty\n")
	a.tabs = []*Tab{tab}

	a.saveOpenDrafts()
	raw, err := os.ReadFile(draftManifestPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(corrupt) {
		t.Fatalf("damaged manifest was overwritten: %q", raw)
	}

	b := newHeadlessApp()
	b.loadDrafts()
	if len(b.drafts) != 0 {
		t.Fatalf("loadDrafts accepted a damaged manifest: %+v", b.drafts)
	}
	if !strings.Contains(b.status, "草稿清单解析失败") {
		t.Fatalf("status = %q, want manifest parse failure message", b.status)
	}
}

// TestApplyWorkspaceEditUnversionedBaseline checks the only stale guard for
// the older `changes` map: the buffer must still hold the text the request
// started from.
func TestApplyWorkspaceEditUnversionedBaseline(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.root = root
	tab := a.openFile(path)
	if tab == nil || tab.Editor == nil {
		t.Fatal("openFile returned no editable tab")
	}
	baseline := a.captureEditBaseline()
	tab.Editor.SetText("package main\n// edited while in flight\n")

	edit := &lsp.WorkspaceEdit{
		Changes: map[string][]lsp.TextEdit{
			lsp.PathToURI(path): {{Range: testRange(0, 8, 0, 12), NewText: "demo"}},
		},
	}
	applied, skipped := a.applyWorkspaceEdit(edit, baseline)
	if applied != 0 || skipped != 1 {
		t.Fatalf("stale unversioned edit = (%d, %d), want (0, 1)", applied, skipped)
	}
	if got := tab.Editor.Text(); got != "package main\n// edited while in flight\n" {
		t.Fatalf("stale edit changed the buffer: %q", got)
	}

	// With the current content as baseline the edit is applied normally.
	applied, skipped = a.applyWorkspaceEdit(edit, a.captureEditBaseline())
	if applied != 1 || skipped != 0 {
		t.Fatalf("fresh unversioned edit = (%d, %d), want (1, 0)", applied, skipped)
	}
	if got := tab.Editor.Text(); got != "package demo\n// edited while in flight\n" {
		t.Fatalf("fresh edit result = %q", got)
	}
}

// TestLSPServiceAttachRejectsConfigChange makes a startup for an old workspace
// unable to publish its client after the configuration changed.
func TestLSPServiceAttachRejectsConfigChange(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	s := newLSPService(&App{root: rootA})
	s.mu.Lock()
	epoch := s.stopEpoch
	configured := s.configuredGopls
	s.mu.Unlock()

	client := lsp.Dial(nil)
	t.Cleanup(func() { _ = client.Close() })
	s.setConfig(rootB, configured, 4)
	if s.attachClient(client, epoch, rootA, configured) {
		t.Fatal("attachClient accepted a client for the previous workspace root")
	}
	s.mu.Lock()
	if s.client != nil {
		s.mu.Unlock()
		t.Fatal("rejected client was published")
	}
	s.mu.Unlock()

	configured2 := "gopls-next"
	s.mu.Lock()
	s.configuredGopls = configured2
	s.mu.Unlock()
	client2 := lsp.Dial(nil)
	t.Cleanup(func() { _ = client2.Close() })
	if s.attachClient(client2, epoch, rootB, configured) {
		t.Fatal("attachClient accepted a client for the previous gopls configuration")
	}
	if s.Ready() {
		t.Fatal("service became ready after rejected attaches")
	}
}

// TestReplaceInFilesRefusesTruncatedResults ensures a replace never edits only
// the prefix of a result set that hit the search cap.
func TestReplaceInFilesRefusesTruncatedResults(t *testing.T) {
	// More than the 50000-hit cap used by replaceInFilesWith.
	body := strings.Repeat("needle\n", 50001)
	root := writeReplaceFixture(t, map[string]string{"big.txt": body})
	out, err := replaceInFilesWith(root, "needle", "changed", "", true, false, false)
	if err == nil {
		t.Fatalf("replaceInFilesWith succeeded on a truncated result: %+v", out)
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Fatalf("error = %v, want the truncation explanation", err)
	}
	if out.Files != 0 || out.Replacements != 0 {
		t.Fatalf("summary = %+v, want nothing changed", out)
	}
	if got := readReplaceFixture(t, root, "big.txt"); got != body {
		t.Fatalf("file was modified despite truncation: %d bytes, want %d", len(got), len(body))
	}
}

// TestWriteFileAtomicPreservesPermissions verifies an existing file's mode is
// carried across the temporary-file rename.
func TestWriteFileAtomicPreservesPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte("new\n")); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("permissions changed from %v to %v", before.Mode().Perm(), after.Mode().Perm())
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new\n" {
		t.Fatalf("saved content = %q, %v", data, err)
	}
}

// TestWriteFileAtomicRefusesReadOnlyTarget checks the Windows read-only error
// names the real cause and leaves the original file and directory untouched.
func TestWriteFileAtomicRefusesReadOnlyTarget(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("read-only replacement refusal is Windows-specific")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	err := writeFileAtomic(path, []byte("new\n"))
	if err == nil {
		t.Fatal("writeFileAtomic overwrote a read-only target")
	}
	if !strings.Contains(err.Error(), "只读") {
		t.Fatalf("error = %v, want a read-only explanation", err)
	}
	if data, rerr := os.ReadFile(path); rerr != nil || string(data) != "old\n" {
		t.Fatalf("target content = %q, %v; want original preserved", data, rerr)
	}
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lumen-save-") {
			t.Fatalf("temporary save file left behind: %s", entry.Name())
		}
	}
}

// TestPostFullQueueDoesNotDrop makes a saturated UI task queue defer delivery
// instead of silently discarding a closure that may release feature state.
func TestPostFullQueueDoesNotDrop(t *testing.T) {
	a := &App{uiTasks: make(chan func(), 1)}
	a.uiTasks <- func() {}
	ran := make(chan struct{})
	a.post(func() { close(ran) })
	select {
	case <-ran:
		t.Fatal("posted task ran outside the UI queue")
	default:
	}
	<-a.uiTasks
	select {
	case fn := <-a.uiTasks:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("posted task was dropped when the queue was full")
	}
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("posted task never ran")
	}
}

// TestApplyGitStatusGenDropsStaleSnapshot verifies a result from the previous
// workspace or generation cannot overwrite the new workspace's state or clear
// its loading/pending flags.
func TestApplyGitStatusGenDropsStaleSnapshot(t *testing.T) {
	a := newHeadlessApp()
	a.root = `C:\new-workspace`
	a.gitMu.Lock()
	a.gitGen = 5
	a.gitLoading = true
	a.gitRefreshPending = true
	a.gitBranch = "new-branch"
	a.gitChanges = []gitChange{{Path: "new.go", Worktree: 'M'}}
	a.gitMu.Unlock()

	stale := gitStatusResult{
		repo: true, root: `C:\old-workspace`, repoRoot: `C:\old-workspace`,
		branch: "old-branch", changes: []gitChange{{Path: "old.go", Worktree: 'M'}},
	}
	a.applyGitStatusGen(`C:\old-workspace`, 5, stale)
	a.gitMu.Lock()
	if !a.gitLoading || !a.gitRefreshPending || a.gitBranch != "new-branch" ||
		len(a.gitChanges) != 1 || a.gitChanges[0].Path != "new.go" {
		a.gitMu.Unlock()
		t.Fatal("stale workspace snapshot modified the new workspace's git state")
	}
	a.gitMu.Unlock()

	a.applyGitStatusGen(`C:\new-workspace`, 4, stale)
	a.gitMu.Lock()
	if !a.gitLoading || !a.gitRefreshPending || a.gitBranch != "new-branch" ||
		len(a.gitChanges) != 1 || a.gitChanges[0].Path != "new.go" {
		a.gitMu.Unlock()
		t.Fatal("stale generation snapshot modified the current git state")
	}
	a.gitMu.Unlock()
}
