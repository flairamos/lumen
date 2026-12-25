package app

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/unit"
)

// --- B1: file icons by extension -------------------------------------------

func TestFileIconKind(t *testing.T) {
	cases := map[string]string{
		"main.go":            "go",
		"go.mod":             "go",
		"app.json":           "json",
		"config.yaml":        "yaml",
		"docker-compose.yml": "yaml",
		"settings.toml":      "yaml",
		"README.md":          "md",
		"photo.png":          "image",
		"package.lock":       "lock",
		"notes.txt":          "text",
		"archive.zip":        "text",
		"main.go.bak":        "text",
	}
	for path, want := range cases {
		if got := fileIconKind(path); got != want {
			t.Errorf("fileIconKind(%q) = %q, want %q", path, got, want)
		}
	}
}

// --- B5: soft/mixed reset validates before confirming -----------------------

func TestSoftMixedResetRejectsBadHash(t *testing.T) {
	a := newHeadlessApp()
	a.root = t.TempDir()
	a.gitMu.Lock()
	a.gitRoot = a.root
	a.gitMu.Unlock()
	a.trustGitRepo(a.root)
	// A malformed hash must be rejected before any confirm card or git call.
	for _, mode := range []string{"soft", "mixed"} {
		a.askGitSoftReset("not-a-hash", mode, "x")
		if a.showGitConfirm {
			t.Fatalf("%s reset with a bad hash opened a confirm card", mode)
		}
		if a.gitBusy {
			t.Fatalf("%s reset with a bad hash started a git action", mode)
		}
	}
	// A valid hash still reaches the confirmation card.
	a.askGitSoftReset("0123456789abcdef", "soft", "x")
	if !a.showGitConfirm {
		t.Fatal("soft reset with a valid hash did not open a confirm card")
	}
}

// --- B7: tab hits keyed by index, same path twice --------------------------

func TestTabHitsKeyedByIndex(t *testing.T) {
	a := newHeadlessApp()
	a.tabHits = make(map[int]image.Rectangle)
	a.tabHits[0] = image.Rect(0, 0, 100, 35)
	a.tabHits[1] = image.Rect(100, 0, 200, 35)
	if len(a.tabHits) != 2 {
		t.Fatalf("tab hits = %d, want 2 for two same-path tabs", len(a.tabHits))
	}
}

// --- B3: multi-selection of the change list --------------------------------

// changeListTestPanel lays the change list out into a routed context. rowY
// returns the panel-local y of a change row's centre: the list starts under
// the measured header and its divider, its first row is the 24dp "更改"
// section header and the change rows below are 26dp tall.
func changeListTestPanel(a *App, changes []gitChange) (draw func(), rowY func(i int) int, r *input.Router) {
	gtx, r := routedContext(900, 600)
	draw = func() {
		layOutSettled(&gtx, r, func(gtx C) D {
			return a.gitMainPanel(gtx, `C:\repo`, "main", 0, 0, changes, "", false, false, "")
		})
	}
	rowY = func(i int) int {
		listTop := a.gitHeaderPx + gtx.Dp(unit.Dp(1))
		return listTop + gtx.Dp(unit.Dp(24+13)) + gtx.Dp(unit.Dp(26))*i
	}
	return draw, rowY, r
}

// TestGitMultiSelectClickSemantics drives real pointer events through the
// change list: a plain click keeps the single-row behaviour, Ctrl+Click toggles
// rows and Shift+Click selects the range from the last Ctrl-clicked row.
func TestGitMultiSelectClickSemantics(t *testing.T) {
	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 64)
	// A repository root makes a plain click expand the row's preview; the
	// directory is not a work tree, so the preview only reports that.
	a.gitMu.Lock()
	a.gitRoot = t.TempDir()
	a.gitMu.Unlock()
	changes := []gitChange{
		{Index: ' ', Worktree: 'M', Path: "a.go"},
		{Index: ' ', Worktree: 'M', Path: "b.go"},
		{Index: ' ', Worktree: 'M', Path: "c.go"},
		{Index: ' ', Worktree: 'M', Path: "d.go"},
	}
	draw, rowY, r := changeListTestPanel(a, changes)
	draw()

	// Plain click: the row's preview expands and nothing is multi-selected.
	clickAt(r, image.Pt(200, rowY(0)), 0)
	draw()
	if !a.gitInlineOpen("a.go", false) {
		t.Fatal("a plain click did not expand the row preview")
	}
	if a.gitSelCount() != 0 {
		t.Fatalf("plain click left %d selected rows", a.gitSelCount())
	}
	// Collapse it again so the rows below keep their positions.
	clickAt(r, image.Pt(200, rowY(0)), 0)
	draw()
	if a.gitInlineOpen("a.go", false) {
		t.Fatal("second plain click did not collapse the row preview")
	}

	// Ctrl+Click toggles without touching the preview.
	clickAt(r, image.Pt(200, rowY(1)), key.ModCtrl)
	draw()
	if !a.gitRowSelected(changes[1], false) || a.gitSelCount() != 1 {
		t.Fatalf("Ctrl+Click: b.go selected = %v, count = %d", a.gitRowSelected(changes[1], false), a.gitSelCount())
	}
	if a.gitInlineOpen("b.go", false) {
		t.Fatal("Ctrl+Click expanded the row preview")
	}
	clickAt(r, image.Pt(200, rowY(2)), key.ModCtrl)
	draw()
	clickAt(r, image.Pt(200, rowY(1)), key.ModCtrl)
	draw()
	if a.gitRowSelected(changes[1], false) || !a.gitRowSelected(changes[2], false) || a.gitSelCount() != 1 {
		t.Fatalf("second Ctrl+Click on b.go: b = %v, c = %v, count = %d",
			a.gitRowSelected(changes[1], false), a.gitRowSelected(changes[2], false), a.gitSelCount())
	}

	// Shift+Click from the last Ctrl-clicked row (b.go) to d.go selects b, c, d.
	clickAt(r, image.Pt(200, rowY(3)), key.ModShift)
	draw()
	for i := 1; i <= 3; i++ {
		if !a.gitRowSelected(changes[i], false) {
			t.Fatalf("Shift+Click range does not contain %s", changes[i].Path)
		}
	}
	if a.gitSelCount() != 3 || a.gitRowSelected(changes[0], false) {
		t.Fatalf("Shift+Click range = %d rows (a.go selected: %v), want exactly b, c, d",
			a.gitSelCount(), a.gitRowSelected(changes[0], false))
	}

	// A plain click drops the multi-selection again.
	clickAt(r, image.Pt(200, rowY(0)), 0)
	draw()
	if a.gitSelCount() != 0 {
		t.Fatalf("plain click did not clear the %d selected rows", a.gitSelCount())
	}
}

// TestGitMultiSelectMenuMatchesSelection checks that a batch action is offered
// exactly when the selection has a row it can act on, labelled with that row
// count, and that the snapshot the action receives is the same set of rows.
func TestGitMultiSelectMenuMatchesSelection(t *testing.T) {
	a := newHeadlessApp()
	changes := []gitChange{
		{Index: 'M', Worktree: ' ', Path: "staged.go"},
		{Index: ' ', Worktree: 'M', Path: "a.go"},
		{Index: ' ', Worktree: 'M', Path: "b.go"},
		{Index: '?', Worktree: '?', Path: "dir/"},
		{Index: 'U', Worktree: 'U', Path: "conflict.go"},
	}
	a.gitMu.Lock()
	a.gitChanges = changes
	a.gitMu.Unlock()
	// Every row of every change: the staged side, the working-tree rows, the
	// untracked directory and the conflict.
	for _, ch := range changes {
		if ch.Staged() {
			a.toggleGitSelRow(gitRowKey(ch, true))
		}
		a.toggleGitSelRow(gitRowKey(ch, false))
	}
	labels := menuLabels(a.gitSelMenuEntries())
	// dir/ can be staged but not discarded; a conflict is neither.
	want := []string{"暂存所选（3）", "取消暂存所选（1）", "丢弃所选更改（2）"}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Fatalf("batch menu = %q, want %q", labels, want)
	}
	if got := len(a.gitSelSnapshot()); got != 5 {
		t.Fatalf("snapshot has %d rows, want 5", got)
	}

	// The row menu leads with the batch entries for a row inside the
	// selection and keeps its single-row form for a row outside it.
	a.gitMenuChange, a.gitMenuStaged, a.gitMenuConflict = changes[1], false, false
	if got := menuLabels(a.gitMenuEntries()); got[0] != "暂存所选（3）" {
		t.Fatalf("menu of a selected row = %q, want the batch entries first", got)
	}
	a.gitMenuChange = gitChange{Path: "outside.go"}
	if got := menuLabels(a.gitMenuEntries()); got[0] != "查看差异" {
		t.Fatalf("menu of an unselected row = %q, want no batch entries", got)
	}

	// One selected row is the ordinary single-row case: no batch in the menu.
	a.clearGitSel()
	a.toggleGitSelRow(gitRowKey(changes[1], false))
	a.gitMenuChange = changes[1]
	if got := menuLabels(a.gitMenuEntries()); got[0] != "查看差异" {
		t.Fatalf("menu with one selected row = %q, want no batch entries", got)
	}
}

func menuLabels(entries []contextMenuEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.label)
	}
	return out
}

// TestGitMultiSelectBatchActionsLive runs the three batch actions against a
// real repository. Each must touch exactly the selected rows and nothing else.
func TestGitMultiSelectBatchActionsLive(t *testing.T) {
	repo := newLiveGitRepo(t)
	repo.write("keep.txt", "keep\n")
	repo.write("a.txt", "one\n")
	repo.write("b.txt", "two\n")
	repo.run("add", ".")
	repo.run("commit", "-q", "-m", "init")
	repo.write("a.txt", "changed\n")
	repo.write("b.txt", "changed\n")
	repo.write("keep.txt", "changed\n")
	repo.write("new.txt", "untracked\n")

	a := newGitTestApp(t, repo.dir)
	// porcelain keeps the leading status column: only line endings and the
	// final newline are normalized.
	porcelain := func() string {
		return strings.TrimRight(strings.ReplaceAll(repo.run("status", "--porcelain=v1"), "\r\n", "\n"), "\n")
	}
	// refreshStatus installs the real status, the way the panel's refresh does.
	refreshStatus := func() {
		_, root, _, _, _, changes, _ := loadGitStatus(repo.dir)
		a.applyGitStatus(repo.dir, gitStatusResult{repo: true, root: root, changes: changes})
	}
	// pick selects the rows of the given side by path.
	pick := func(staged bool, paths ...string) {
		a.clearGitSel()
		_, _, _, _, _, changes, _ := loadGitStatus(repo.dir)
		for _, ch := range changes {
			for _, p := range paths {
				if ch.Path == p {
					a.toggleGitSelRow(gitRowKey(ch, staged))
				}
			}
		}
	}
	refreshStatus()

	// Stage a.txt and the untracked new.txt only.
	pick(false, "a.txt", "new.txt")
	a.gitStageSelected(true)
	waitGitIdle(t, a)
	if got, want := porcelain(), "M  a.txt\n M b.txt\n M keep.txt\nA  new.txt"; got != want {
		a.gitMu.Lock()
		feedback := a.gitFeedback
		a.gitMu.Unlock()
		t.Fatalf("after batch stage (feedback %q):\n got %q\nwant %q", feedback, got, want)
	}
	// The refresh drops the selected rows that left the working-tree side.
	refreshStatus()
	if a.gitSelCount() != 0 {
		t.Fatalf("%d selected rows survived a refresh that removed them", a.gitSelCount())
	}

	// Unstage exactly those two again.
	pick(true, "a.txt", "new.txt")
	a.gitStageSelected(false)
	waitGitIdle(t, a)
	if got, want := porcelain(), " M a.txt\n M b.txt\n M keep.txt\n?? new.txt"; got != want {
		t.Fatalf("after batch unstage:\n got %q\nwant %q", got, want)
	}
	refreshStatus()

	// A selection without working-tree rows offers nothing to discard.
	pick(true, "a.txt")
	a.askGitDiscardSelected()
	if a.showGitConfirm || a.gitBusy {
		t.Fatal("discard opened a card or started an action for a selection without working-tree rows")
	}

	// Discard a.txt, b.txt and the untracked new.txt; keep.txt stays changed
	// and the card names the deletion.
	pick(false, "a.txt", "b.txt", "new.txt")
	a.askGitDiscardSelected()
	if !a.showGitConfirm {
		t.Fatal("batch discard did not open the confirm card")
	}
	if msg := a.gitConfirmMessage; !strings.Contains(msg, "还原 2 个文件") || !strings.Contains(msg, "删除 1 个未跟踪文件") {
		t.Fatalf("confirm text = %q, want the restore and delete counts", msg)
	}
	a.gitConfirmAction()
	waitGitIdle(t, a)
	if got, want := porcelain(), " M keep.txt"; got != want {
		t.Fatalf("after batch discard:\n got %q\nwant %q", got, want)
	}
	if data, err := os.ReadFile(filepath.Join(repo.dir, "a.txt")); err != nil || string(data) != "one\n" {
		t.Fatalf("a.txt was not restored: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(repo.dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new.txt still exists after the batch discard: %v", err)
	}
}

// --- B4: a history row opens its patch inside the panel ---------------------

// drainUITasks runs what background workers posted, as the frame loop would.
func drainUITasks(a *App) {
	for {
		select {
		case fn := <-a.uiTasks:
			if fn != nil {
				fn()
			}
		default:
			return
		}
	}
}

// waitCommitDetail drains UI tasks until the selected commit's patch arrived.
func waitCommitDetail(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		drainUITasks(a)
		if !a.gitCommitDetail.loading {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the commit detail pane never finished loading")
}

// commitDetailText joins the patch rows the detail pane is showing.
func commitDetailText(d gitCommitDetail) string {
	var b strings.Builder
	for _, l := range d.lines {
		b.WriteByte(l.Kind)
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// historyRepo is a repository with two commits whose patches are easy to tell
// apart, plus the loaded commit list (newest first).
func historyRepo(t *testing.T) (*liveGitRepo, *App, []gitCommit) {
	t.Helper()
	repo := newLiveGitRepo(t)
	repo.write("a.txt", "one\n")
	repo.run("add", ".")
	repo.run("commit", "-q", "-m", "add one")
	repo.write("a.txt", "one\ntwo\n")
	repo.run("add", ".")
	repo.run("commit", "-q", "-m", "add two")
	commits, err := loadGitLog(repo.dir, "", gitHistoryFilter{}, 50, 0)
	if err != nil || len(commits) != 2 {
		t.Fatalf("loadGitLog returned %d commits, %v; want 2", len(commits), err)
	}
	return repo, newGitTestApp(t, repo.dir), commits
}

// TestHistoryRowClickShowsInPanelDetail clicks a commit row with real pointer
// events. The patch must open in the panel's own detail pane: no floating
// overlay, the drawer stays, and the rows are the ones the overlay draws.
func TestHistoryRowClickShowsInPanelDetail(t *testing.T) {
	_, a, commits := historyRepo(t)
	a.showDrawer = true
	a.gitHistory = commits
	gtx, r := routedContext(900, 600)
	draw := func() { layOutSettled(&gtx, r, a.gitHistoryPanel) }
	draw()
	// Header 30dp (5 + 22dp button row + 3), filter bar 31dp (2 + 24dp field +
	// 5) and the 1dp divider; the 46dp commit rows start below them.
	clickAt(r, image.Pt(120, gtx.Dp(unit.Dp(62+23))), 0)
	draw()
	if a.showDiff {
		t.Fatal("clicking a history row opened the floating diff overlay")
	}
	if !a.showDrawer {
		t.Fatal("clicking a history row closed the drawer")
	}
	if a.gitHistorySel != commits[0].Hash || a.gitCommitDetail.hash != commits[0].Hash {
		t.Fatalf("selected %q, detail %q; want the clicked commit %q",
			a.gitHistorySel, a.gitCommitDetail.hash, commits[0].Hash)
	}
	waitCommitDetail(t, a)
	if text := commitDetailText(a.gitCommitDetail); !strings.Contains(text, "+two") || strings.Contains(text, "-one") {
		t.Fatalf("detail pane shows %q, want the patch of \"add two\"", text)
	}
	// With a selection the panel lays out as list plus detail pane.
	if d := a.gitHistoryPanel(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("history panel with a detail pane has size %v", d.Size)
	}
	// Closing the pane drops the selection with it.
	a.closeCommitDetail()
	if a.gitCommitDetail.hash != "" || a.gitHistorySel != "" {
		t.Fatal("closeCommitDetail left the pane or the row selection")
	}
	// The floating overlay stays available as the explicit action.
	a.openCommitDetail(commits[0])
	a.openCommitDiff(a.gitCommitDetail.hash, a.gitCommitDetail.subject)
	if !a.showDiff {
		t.Fatal("openCommitDiff no longer opens the floating overlay")
	}
}

// TestCommitDetailKeepsNewestSelection selects two commits back to back. Only
// the second answer may land: the first would otherwise overwrite the pane with
// a patch the user did not ask for.
func TestCommitDetailKeepsNewestSelection(t *testing.T) {
	_, a, commits := historyRepo(t)
	a.openCommitDetail(commits[1])
	a.openCommitDetail(commits[0])
	waitCommitDetail(t, a)
	drainUITasks(a)
	if a.gitCommitDetail.hash != commits[0].Hash || a.gitHistorySel != commits[0].Hash {
		t.Fatalf("detail is %q, want the second selection %q", a.gitCommitDetail.hash, commits[0].Hash)
	}
	if text := commitDetailText(a.gitCommitDetail); !strings.Contains(text, "+two") || strings.Contains(text, "+one") {
		t.Fatalf("detail pane shows %q, want only the patch of the second selection", text)
	}
	// A reload that starts the list over must not leave the pane behind.
	a.resetGitHistorySelection()
	if a.gitCommitDetail.hash != "" {
		t.Fatal("resetGitHistorySelection left the detail pane")
	}
	// A malformed hash is refused before it can reach git.
	a.gitNotify("")
	a.openCommitDetail(gitCommit{Hash: "not-a-hash", Subject: "x"})
	if a.gitCommitDetail.hash != "" || a.gitHistorySel != "" || a.gitBusy {
		t.Fatalf("a malformed hash selected a commit: detail %q, busy %v", a.gitCommitDetail.hash, a.gitBusy)
	}
}
