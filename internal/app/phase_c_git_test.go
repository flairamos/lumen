package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitFeedbackText returns the last message the Git panel reported.
func gitFeedbackText(a *App) string {
	a.gitMu.Lock()
	defer a.gitMu.Unlock()
	return a.gitFeedback
}

// twoHunkRepo commits f.txt with 30 numbered lines and then changes lines 2 and
// 24, far enough apart to land in separate -U3 hunks.
func twoHunkRepo(t *testing.T) *liveGitRepo {
	t.Helper()
	r := newLiveGitRepo(t)
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = "line " + itoa(i)
	}
	r.write("f.txt", strings.Join(lines, "\n")+"\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	lines[2] = "line 2 changed"
	lines[24] = "line 24 changed"
	r.write("f.txt", strings.Join(lines, "\n")+"\n")
	return r
}

// --- C7: one hunk index for the parser and the inline preview --------------

// TestHunkAfterMalformedHeaderStaysApplicableLive corrupts the header of the
// middle hunk in a real three-hunk diff. The parser must drop exactly that
// block: the hunk after it keeps its file header and still applies, and the
// preview leaves the rows of the dropped block without a hunk, so right-clicking
// one of them can never act on the block before it.
func TestHunkAfterMalformedHeaderStaysApplicableLive(t *testing.T) {
	r := newLiveGitRepo(t)
	lines := make([]string, 50)
	for i := range lines {
		lines[i] = "line " + itoa(i)
	}
	r.write("f.txt", strings.Join(lines, "\n")+"\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	lines[2] = "line 2 changed"
	lines[24] = "line 24 changed"
	lines[45] = "line 45 changed"
	r.write("f.txt", strings.Join(lines, "\n")+"\n")

	out, err := loadGitDiff(r.dir, []string{"f.txt"}, false)
	if err != nil {
		t.Fatalf("loadGitDiff: %v", err)
	}
	whole := parseDiffPatchHunks(out)
	if len(whole) != 3 || !whole[0].Complete || !whole[1].Complete || !whole[2].Complete {
		t.Fatalf("hunks = %+v", whole)
	}
	raw := strings.Replace(out, whole[1].Header, "@@ -x +y @@", 1)
	if raw == out {
		t.Fatal("the middle hunk header was not found in the diff")
	}
	hunks := parseDiffPatchHunks(raw)
	if len(hunks) != 2 || !hunks[0].Complete || !hunks[1].Complete {
		t.Fatalf("hunks after corrupting the middle header = %+v", hunks)
	}
	if hunks[0].OldStart != whole[0].OldStart || hunks[1].OldStart != whole[2].OldStart {
		t.Fatalf("kept hunks start at %d and %d, want %d and %d",
			hunks[0].OldStart, hunks[1].OldStart, whole[0].OldStart, whole[2].OldStart)
	}
	patch := buildHunkPatch(hunks[1])
	if !strings.HasPrefix(patch, "diff --git a/f.txt b/f.txt\n") || strings.Contains(patch, "line 24 changed") {
		t.Fatalf("the last hunk lost its file header or kept the dropped block:\n%s", patch)
	}
	if _, err := runGitStdinTimeout(r.dir, 15*time.Second, patch, "apply", "--cached", "-"); err != nil {
		t.Fatalf("the hunk after the malformed one no longer applies: %v\n%s", err, patch)
	}
	staged, err := loadGitDiff(r.dir, []string{"f.txt"}, true)
	if err != nil {
		t.Fatalf("staged diff: %v", err)
	}
	if !strings.Contains(staged, "line 45 changed") || strings.Contains(staged, "line 24 changed") ||
		strings.Contains(staged, "line 2 changed") {
		t.Fatalf("staged diff = %q, want only the last hunk", staged)
	}

	// The preview and the parser agree on which rows belong to a hunk.
	a := newHeadlessApp()
	diffRows := parseUnifiedDiff(raw)
	styled := a.styleGitDiff("f.txt", diffRows)
	var headers []int
	hunkOf := map[string]int{}
	for i, row := range styled {
		if row.Kind == '@' {
			headers = append(headers, row.Hunk)
		} else if strings.HasPrefix(diffRows[i].Text, "+") {
			hunkOf[diffRows[i].Text] = row.Hunk
		}
	}
	if len(headers) != 3 || headers[0] != 0 || headers[1] != -1 || headers[2] != 1 {
		t.Fatalf("header rows carry hunks %v, want [0 -1 1]", headers)
	}
	for text, want := range map[string]int{"+line 2 changed": 0, "+line 24 changed": -1, "+line 45 changed": 1} {
		if got := hunkOf[text]; got != want {
			t.Fatalf("%q belongs to hunk %d, want %d (all rows: %v)", text, got, want, hunkOf)
		}
	}
}

// TestStyleGitDiffSkipsMalformedHunkBlock is the parser-free half of the check
// for runs that cannot open a repository.
func TestStyleGitDiffSkipsMalformedHunkBlock(t *testing.T) {
	raw := strings.Join([]string{
		"@@ -1,2 +1,2 @@",
		" one",
		"-two",
		"+TWO",
		"@@ -20,2 +20",
		" lost",
		"-LOST",
		"@@ -40,2 +40,2 @@",
		" forty",
		"-fortyone",
		"+FORTYONE",
	}, "\n")
	a := newHeadlessApp()
	lines := parseUnifiedDiff(raw)
	styled := a.styleGitDiff("f.txt", lines)
	want := []int{0, 0, 0, 0, -1, -1, -1, 1, 1, 1, 1}
	if len(styled) != len(want) || len(lines) != len(want) {
		t.Fatalf("rows = %d and %d, want %d", len(styled), len(lines), len(want))
	}
	for i, row := range styled {
		if row.Hunk != want[i] {
			t.Fatalf("row %d (%q) belongs to hunk %d, want %d", i, lines[i].Text, row.Hunk, want[i])
		}
	}
}

// --- C14: branch rename -----------------------------------------------------

// TestGitRenameBranchLive covers the rename action end to end: a real rename,
// the current branch following HEAD, a refused name, and the no-op cases that
// must not start a Git action at all.
func TestGitRenameBranchLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.run("branch", "feature/old")
	a := newGitTestApp(t, r.dir)

	a.gitRenameBranch("feature/old", "feature/new")
	waitGitIdle(t, a)
	branches := r.run("branch", "--list")
	if !strings.Contains(branches, "feature/new") || strings.Contains(branches, "feature/old") {
		t.Fatalf("branches after rename = %q", branches)
	}
	if got := gitFeedbackText(a); !strings.Contains(got, "feature/new") {
		t.Fatalf("feedback = %q, want the new name", got)
	}

	// Renaming the branch that is checked out moves HEAD with it.
	a.gitRenameBranch("main", "trunk")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("branch", "--show-current")); got != "trunk" {
		t.Fatalf("current branch = %q, want trunk", got)
	}

	// A name git would read as an option is refused before git runs.
	a.gitRenameBranch("trunk", "-bad")
	waitGitIdle(t, a)
	if branches = r.run("branch", "--list"); !strings.Contains(branches, "trunk") || strings.Contains(branches, "-bad") {
		t.Fatalf("branches after a refused rename = %q", branches)
	}
	if got := gitFeedbackText(a); !strings.Contains(got, "失败") {
		t.Fatalf("a refused rename reported %q", got)
	}

	// Nothing to rename: no action is started, so the last feedback stays.
	before := gitFeedbackText(a)
	for _, names := range [][2]string{{"trunk", "trunk"}, {"", "x"}, {"trunk", "  "}, {"  ", "x"}} {
		a.gitRenameBranch(names[0], names[1])
	}
	if got := gitFeedbackText(a); got != before {
		t.Fatalf("a no-op rename reported %q, want %q", got, before)
	}
}

// --- C14: stash drop and stash branch ---------------------------------------

// TestGitStashDropAndBranchLive walks both destructive stash entries. Dropping
// asks first and changes nothing until confirmed; branching from a stash
// creates and checks out the branch with the stashed changes applied.
func TestGitStashDropAndBranchLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a.txt", "one changed\n")
	r.run("stash", "push")
	entries, err := loadGitStashList(r.dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("stash list = %+v, err %v", entries, err)
	}
	a := newGitTestApp(t, r.dir)

	a.askGitStashDrop(entries[0])
	if !a.showGitConfirm || !a.gitConfirmDanger {
		t.Fatalf("stash drop did not ask for confirmation: show=%v danger=%v", a.showGitConfirm, a.gitConfirmDanger)
	}
	if got, _ := loadGitStashList(r.dir); len(got) != 1 {
		t.Fatalf("the stash was dropped before the confirmation: %+v", got)
	}
	// Cancelling leaves the stash alone.
	a.showGitConfirm = false
	if got, _ := loadGitStashList(r.dir); len(got) != 1 {
		t.Fatalf("cancelling dropped the stash: %+v", got)
	}
	a.askGitStashDrop(entries[0])
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got, _ := loadGitStashList(r.dir); len(got) != 0 {
		t.Fatalf("the stash survived the confirmed drop: %+v", got)
	}

	// A reference that is not a selector git prints never reaches the card.
	a.showGitConfirm = false
	a.askGitStashDrop(gitStashEntry{Ref: "stash@{0} --force"})
	if a.showGitConfirm {
		t.Fatal("an invalid stash reference was offered for confirmation")
	}

	// Branch from a stash: git applies it, checks the new branch out and drops
	// the stash.
	r.write("a.txt", "one changed again\n")
	r.run("stash", "push")
	if entries, err = loadGitStashList(r.dir); err != nil || len(entries) != 1 {
		t.Fatalf("stash list = %+v, err %v", entries, err)
	}
	a.gitStashBranch(entries[0], "from-stash")
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("branch", "--show-current")); got != "from-stash" {
		t.Fatalf("current branch = %q, want from-stash", got)
	}
	data, err := os.ReadFile(filepath.Join(r.dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "one changed again" {
		t.Fatalf("stashed changes were not applied: %q", data)
	}
	if got, _ := loadGitStashList(r.dir); len(got) != 0 {
		t.Fatalf("stash branch must consume the stash: %+v", got)
	}

	// An empty or invalid name is refused before git runs.
	before := gitFeedbackText(a)
	a.gitStashBranch(gitStashEntry{Ref: "stash@{0}"}, "   ")
	if got := gitFeedbackText(a); got == before || got == "" {
		t.Fatalf("an empty branch name reported %q", got)
	}
	a.gitStashBranch(gitStashEntry{Ref: "stash@{x}"}, "name")
	if got := gitFeedbackText(a); !strings.Contains(got, "无效") {
		t.Fatalf("an invalid stash reference reported %q", got)
	}
}

// --- C14: hunk apply, hunk menu snapshot and discard confirmation -----------

// TestApplyHunkPatchLabelsFailure checks the error contract of the hunk apply:
// a patch git refuses comes back labelled with the command, and the action
// reports it in the panel without staging anything.
func TestApplyHunkPatchLabelsFailure(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	a := newGitTestApp(t, r.dir)

	stale := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-nothing\n+else\n"
	err := applyHunkPatch(r.dir, stale, true, false)
	if err == nil || !strings.Contains(err.Error(), "git apply:") {
		t.Fatalf("applyHunkPatch error = %v, want one labelled git apply:", err)
	}
	a.gitApplyHunk(stale, "暂存此块…", "已暂存此块", true, false)
	waitGitIdle(t, a)
	if got := gitFeedbackText(a); !strings.Contains(got, "失败") {
		t.Fatalf("a refused patch reported %q", got)
	}
	if staged, _ := runGitTimeout(r.dir, 8*time.Second, "diff", "--cached", "--name-only"); strings.TrimSpace(staged) != "" {
		t.Fatalf("a refused patch staged %q", staged)
	}

	// A valid patch still applies through the same function, reversed too.
	r.write("a.txt", "else\n")
	out, err := loadGitDiff(r.dir, []string{"a.txt"}, false)
	if err != nil {
		t.Fatalf("loadGitDiff: %v", err)
	}
	hunks := parseDiffPatchHunks(out)
	if len(hunks) != 1 || !hunks[0].Complete {
		t.Fatalf("hunks = %+v", hunks)
	}
	patch := buildHunkPatch(hunks[0])
	if err := applyHunkPatch(r.dir, patch, true, false); err != nil {
		t.Fatalf("applyHunkPatch: %v", err)
	}
	if err := applyHunkPatch(r.dir, patch, true, true); err != nil {
		t.Fatalf("applyHunkPatch(reverse): %v", err)
	}
	if staged, _ := runGitTimeout(r.dir, 8*time.Second, "diff", "--cached", "--name-only"); strings.TrimSpace(staged) != "" {
		t.Fatalf("staging and unstaging left %q staged", staged)
	}
	// Nothing to apply and no repository: both are no-ops for the action.
	a.gitApplyHunk("   ", "暂存此块…", "已暂存此块", true, false)
	orphan := newHeadlessApp()
	orphan.gitApplyHunk(patch, "暂存此块…", "已暂存此块", true, false)
	waitGitIdle(t, orphan)
}

// TestHunkMenuActsOnSnapshotLive opens the hunk menu, then replaces the stored
// patch as a refresh would. The entries must still act on the hunk that was
// right-clicked, and the discard entry must go through the confirm card.
func TestHunkMenuActsOnSnapshotLive(t *testing.T) {
	r := twoHunkRepo(t)
	a := newGitTestApp(t, r.dir)
	out, err := loadGitDiff(r.dir, []string{"f.txt"}, false)
	if err != nil {
		t.Fatalf("loadGitDiff: %v", err)
	}
	hunks := parseDiffPatchHunks(out)
	if len(hunks) != 2 {
		t.Fatalf("hunks = %d, want 2", len(hunks))
	}
	// A blank patch is not a menu.
	a.gitHunkMenu = false
	a.openGitHunkMenu("   ", "f.txt", false, 10, 20)
	if a.gitHunkMenu {
		t.Fatal("a blank patch opened the hunk menu")
	}

	a.gitMenu, a.gitHeaderMenu, a.gitStashMenu = true, true, true
	a.openGitHunkMenu(buildHunkPatch(hunks[0]), "f.txt", false, 30, 40)
	if !a.gitHunkMenu || a.gitHunkLabel != "f.txt" || a.gitHunkStaged || a.gitHunkMenuX != 30 || a.gitHunkMenuY != 40 {
		t.Fatalf("hunk menu state: open=%v label=%q staged=%v at=%d,%d",
			a.gitHunkMenu, a.gitHunkLabel, a.gitHunkStaged, a.gitHunkMenuX, a.gitHunkMenuY)
	}
	if a.gitMenu || a.gitHeaderMenu || a.gitStashMenu {
		t.Fatal("opening the hunk menu left another Git menu open")
	}
	entries := a.gitHunkMenuEntries()
	if len(entries) != 2 || entries[0].label != "暂存此块" || entries[1].label != "丢弃此块" {
		t.Fatalf("hunk menu entries = %+v", entries)
	}

	// A refresh replaces the stored patch underneath the open menu.
	a.gitHunkPatch = buildHunkPatch(hunks[1])
	entries[0].run()
	waitGitIdle(t, a)
	if a.gitHunkMenu {
		t.Fatal("running a hunk menu entry left the menu open")
	}
	staged, err := loadGitDiff(r.dir, []string{"f.txt"}, true)
	if err != nil {
		t.Fatalf("staged diff: %v", err)
	}
	if !strings.Contains(staged, "line 2 changed") || strings.Contains(staged, "line 24 changed") {
		t.Fatalf("the menu entry did not act on the right-clicked hunk:\n%s", staged)
	}

	// Discard asks first and names the file.
	a.openGitHunkMenu(buildHunkPatch(hunks[1]), "f.txt", false, 30, 40)
	entries = a.gitHunkMenuEntries()
	entries[1].run()
	if !a.showGitConfirm || !a.gitConfirmDanger || !strings.Contains(a.gitConfirmMessage, "f.txt") {
		t.Fatalf("discard hunk confirmation: show=%v danger=%v message=%q",
			a.showGitConfirm, a.gitConfirmDanger, a.gitConfirmMessage)
	}
	if got, _ := readFileString(r.dir, "f.txt"); !strings.Contains(got, "line 24 changed") {
		t.Fatalf("the hunk was discarded before the confirmation:\n%s", got)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	got, err := readFileString(r.dir, "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "line 24 changed") {
		t.Fatalf("the confirmed discard did not revert the hunk:\n%s", got)
	}
	// Without a label the card still explains what it will do; a blank patch
	// never opens one.
	a.showGitConfirm = false
	a.askGitDiscardHunk(buildHunkPatch(hunks[0]), "")
	if !a.showGitConfirm || !strings.Contains(a.gitConfirmMessage, "代码块") {
		t.Fatalf("unlabelled discard confirmation: show=%v message=%q", a.showGitConfirm, a.gitConfirmMessage)
	}
	a.showGitConfirm = false
	a.askGitDiscardHunk("   ", "f.txt")
	if a.showGitConfirm {
		t.Fatal("a blank patch opened the discard confirmation")
	}
}

// --- C14: the change-list hit mapping survives scrolling --------------------

// TestGitRowTopAtInvertsRowIndexAt checks that gitRowTopAt and gitRowIndexAt
// agree for every scroll position, with a section header, an expanded inline
// preview making one row taller than the rest, and the list scrolled so that
// the first visible row is only partly in view. The hunk menu is anchored
// through this pair, so a disagreement would open it for the wrong row.
func TestGitRowTopAtInvertsRowIndexAt(t *testing.T) {
	a := newHeadlessApp()
	a.gitInlinePath = "b.go"
	a.gitInlineStyled = make([]styledDiffLine, 12)
	rows := []gitListRow{
		{header: true, label: "暂存的更改"},
		{change: gitChange{Path: "a.go"}},
		{change: gitChange{Path: "b.go"}},
		{change: gitChange{Path: "c.go"}},
		{change: gitChange{Path: "d.go"}},
	}
	gtx := headlessContext(500, 300)
	heights := make([]int, len(rows))
	for i := range rows {
		heights[i] = a.gitRowHeight(gtx, rows[i])
		if heights[i] <= 0 {
			t.Fatalf("row %d has no height", i)
		}
	}
	if heights[2] <= heights[1] || heights[0] == heights[1] {
		t.Fatalf("heights = %v, want a header, plain rows and a taller expanded row", heights)
	}
	for _, first := range []int{0, 1, 2, len(rows) - 1} {
		for _, offset := range []int{0, 3, heights[first] - 1} {
			a.gitList.Position.First, a.gitList.Position.Offset = first, offset
			y := -offset
			for i := first; i < len(rows); i++ {
				if got := a.gitRowTopAt(gtx, i, rows); got != y {
					t.Fatalf("first=%d offset=%d: row %d top = %d, want %d", first, offset, i, got, y)
				}
				for _, dy := range []int{0, heights[i] / 2, heights[i] - 1} {
					if got := a.gitRowIndexAt(gtx, y+dy, rows); got != i {
						t.Fatalf("first=%d offset=%d: y=%d hits row %d, want %d", first, offset, y+dy, got, i)
					}
				}
				y += heights[i]
			}
		}
	}
}

// --- B5: soft and mixed reset confirm ---------------------------------------

// TestGitSoftMixedResetConfirmationLive checks that both keep-the-worktree
// resets go through a confirmation card and do what the card says: --soft
// leaves the index as it was, --mixed empties it, and neither touches the file.
func TestGitSoftMixedResetConfirmationLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	first := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.write("a.txt", "two\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "second")
	a := newGitTestApp(t, r.dir)

	staged := func() string {
		return strings.TrimSpace(r.run("diff", "--cached", "--name-only"))
	}
	content := func() string {
		data, err := os.ReadFile(filepath.Join(r.dir, "a.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}

	// --soft: the second commit's change returns to the index.
	a.askGitSoftReset(first, "--soft", "first")
	// The card has to describe what --soft really does: it only moves the
	// branch pointer and leaves the index and the working tree alone.
	if !a.showGitConfirm || !a.gitConfirmDanger || !strings.Contains(a.gitConfirmMessage, "只移动分支指针") ||
		strings.Contains(a.gitConfirmMessage, "索引状态将被改写") {
		t.Fatalf("soft reset confirmation: show=%v danger=%v message=%q",
			a.showGitConfirm, a.gitConfirmDanger, a.gitConfirmMessage)
	}
	if got := strings.TrimSpace(r.run("rev-parse", "HEAD")); got == first {
		t.Fatal("the branch moved before the confirmation")
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got := strings.TrimSpace(r.run("rev-parse", "HEAD")); got != first {
		t.Fatalf("HEAD after --soft = %q, want %q", got, first)
	}
	if staged() != "a.txt" || content() != "two" {
		t.Fatalf("--soft: staged %q, file %q; want the change staged and the file kept", staged(), content())
	}

	// --mixed: the index is emptied, the file is still kept.
	r.run("add", "-A")
	r.run("commit", "-qm", "second again")
	a.showGitConfirm = false
	a.askGitSoftReset(first, "mixed", "")
	if !a.showGitConfirm || !strings.Contains(a.gitConfirmTitle, "混合重置") {
		t.Fatalf("mixed reset confirmation: show=%v title=%q", a.showGitConfirm, a.gitConfirmTitle)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if staged() != "" || content() != "two" {
		t.Fatalf("--mixed: staged %q, file %q; want an empty index and the file kept", staged(), content())
	}

	// Only the two keep-the-worktree modes may use this card: --hard has its
	// own, and it must not be reachable through a card that promises the
	// working tree is kept.
	a.showGitConfirm = false
	a.askGitSoftReset(first, "hard", "")
	if a.showGitConfirm {
		t.Fatalf("--hard went through the soft/mixed card: %q / %q", a.gitConfirmTitle, a.gitConfirmMessage)
	}
	a.askGitSoftReset("not a hash", "soft", "")
	if a.showGitConfirm {
		t.Fatal("a malformed hash was offered for a reset")
	}
	a.askGitReset("not a hash", "")
	if a.showPicker {
		t.Fatal("a malformed hash was offered a reset mode")
	}
}

// --- B6: pathspecs are literal in history and blame -------------------------

// TestLogAndBlameTreatBracketPathsLiterally: "a[1].txt" is a glob that also
// matches "a1.txt". The history path filter and both blame loaders must resolve
// it as the file itself.
func TestLogAndBlameTreatBracketPathsLiterally(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a1.txt", "decoy\n")
	r.write("a[1].txt", "bracket one\nbracket two\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a[1].txt", "bracket one\nbracket CHANGED\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "change bracket")
	changed := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.write("a1.txt", "decoy CHANGED\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "change decoy")

	commits, err := loadGitLog(r.dir, filepath.Join(r.dir, "a[1].txt"), gitHistoryFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("loadGitLog: %v", err)
	}
	var subjects []string
	for _, c := range commits {
		subjects = append(subjects, c.Subject)
	}
	// Newest first, and never the commit that only touched the decoy.
	if got := strings.Join(subjects, "|"); got != "change bracket|init" {
		t.Fatalf("history of a[1].txt = %q, want only its own two commits", got)
	}

	rows, truncated, err := loadGitFileBlame(r.dir, filepath.Join(r.dir, "a[1].txt"), "a[1].txt", 0)
	if err != nil {
		t.Fatalf("loadGitFileBlame: %v", err)
	}
	if truncated || len(rows) != 2 || rows[0].Text != "bracket one" || rows[1].Text != "bracket CHANGED" {
		t.Fatalf("blame of a[1].txt = %+v, truncated %v", rows, truncated)
	}
	if rows[1].Hash != changed || rows[1].Summary != "change bracket" {
		t.Fatalf("changed line = %+v, want the commit that changed it", rows[1])
	}
	info, err := loadGitBlame(r.dir, "a[1].txt", 2)
	if err != nil {
		t.Fatalf("loadGitBlame: %v", err)
	}
	if info.Hash != changed || info.Summary != "change bracket" {
		t.Fatalf("line blame of a[1].txt = %+v, want the commit that changed it", info)
	}
}
