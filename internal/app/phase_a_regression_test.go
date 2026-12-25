package app

import (
	"fmt"
	"image"
	"io"
	"strings"
	"sync"
	"testing"

	"gioui.org/unit"

	"lumen/internal/conpty"
)

// --- A5: clickable identity survives a list reorder ------------------------

// TestGitRowClickIdentitySurvivesReorder proves the change-row clickable is keyed
// by path (not list index): reordering the list must not collide two rows'
// clickables. The identity key "git.row.<path>\x00<staged>" maps to the same
// clickable before and after a reorder, so a click can never land on the wrong
// file.
func TestGitRowClickIdentitySurvivesReorder(t *testing.T) {
	a := newHeadlessApp()
	a.root = t.TempDir()
	a.gitChanges = []gitChange{
		{Path: "a.go", Index: 'M', Worktree: ' '},
		{Path: "b.go", Index: ' ', Worktree: 'M'},
	}
	gtx := headlessContext(900, 500)
	a.gitChangesView(gtx)
	keyA := "git.row.a.go\x00false"
	before := a.overlayAction(keyA)

	// Reverse the list: index 0 is now b.go. With an index key the two rows
	// would share a clickable and a click on a.go could toggle b.go.
	a.gitChanges = []gitChange{
		{Path: "b.go", Index: ' ', Worktree: 'M'},
		{Path: "a.go", Index: 'M', Worktree: ' '},
	}
	a.gitChangesView(gtx)
	after := a.overlayAction(keyA)
	if before == nil || after == nil {
		t.Fatal("clickable for a.go missing before or after reorder")
	}
	if before != after {
		t.Fatal("reorder produced a different clickable for the same path; identity key is not stable")
	}
}

// --- A6: Esc closes the history commit menu --------------------------------

func TestCloseTopOverlayClosesGitHistoryMenu(t *testing.T) {
	a := newHeadlessApp()
	a.gitHistoryMenu = true
	if !a.anyOverlay() {
		t.Fatal("gitHistoryMenu is not an overlay")
	}
	a.closeTopOverlay()
	if a.gitHistoryMenu {
		t.Fatal("closeTopOverlay did not clear gitHistoryMenu")
	}
	if a.anyOverlay() {
		t.Fatal("anyOverlay still true after closing the history menu")
	}
}

// --- A7: applyGitStatus resets the hunk menu ------------------------------

func TestApplyGitStatusResetsHunkMenu(t *testing.T) {
	a := newHeadlessApp()
	dir := t.TempDir()
	a.root = dir
	a.gitHunkMenu = true
	a.gitHunkMenuX, a.gitHunkMenuY = 10, 10
	a.applyGitStatus(dir, gitStatusResult{repo: true})
	if a.gitHunkMenu {
		t.Fatal("applyGitStatus did not clear gitHunkMenu")
	}
}

// --- A9: paste is bounded -------------------------------------------------

func TestReadPasteLimited(t *testing.T) {
	small := strings.Repeat("a", 100)
	got, ok := readPasteLimited(strings.NewReader(small), 4<<20)
	if !ok || got != small {
		t.Fatalf("small paste = (%q,%v), want content and ok", got[:min(8, len(got))], ok)
	}
	// A payload one byte over the limit is dropped.
	_, ok = readPasteLimited(strings.NewReader(strings.Repeat("a", (4<<20)+1)), 4<<20)
	if ok {
		t.Fatal("oversized paste was accepted")
	}
}

// --- A10: merged history is capped ----------------------------------------

func TestMergeGitCommitsCapped(t *testing.T) {
	page := make([]gitCommit, gitHistoryMax+200)
	for i := range page {
		page[i].Hash = hashLike(i)
		page[i].Subject = "c"
	}
	merged := mergeGitCommits(nil, page)
	if len(merged) != gitHistoryMax {
		t.Fatalf("merged length = %d, want %d", len(merged), gitHistoryMax)
	}
	// The cap is applied by the caller (startGitHistoryLoad); this test pins
	// the helper's merge is monotonic so the cap logic is meaningful.
	if merged[gitHistoryMax-1].Hash != hashLike(gitHistoryMax-1) {
		t.Fatalf("cap dropped the wrong row")
	}
}

// hashLike makes a stable, unique, non-empty commit hash for synthetic fixtures.
func hashLike(i int) string {
	return fmt.Sprintf("%016x", i)
}

// --- A3: RestartShell refuses to hijack a running one-shot -----------------

func TestRestartShellRefusesWhileOneShotRuns(t *testing.T) {
	a := newHeadlessApp()
	rec := stubTerminalStart(t)
	p := newTerminalPane(a)
	defer p.Close()
	p.mu.Lock()
	p.taskOnly = true // a task pane never auto-starts a shell
	p.mu.Unlock()
	if !p.Run([]string{"cmd.exe", "/c", "echo hold"}, "") {
		t.Fatal("one-shot did not start")
	}
	if got := len(rec.sessions()); got != 1 {
		t.Fatalf("terminalStart calls = %d, want 1", got)
	}
	before := p.oneshotView
	if p.RestartShell() {
		t.Fatal("RestartShell returned true while a one-shot task was running")
	}
	if p.oneshotView != before {
		t.Fatal("RestartShell replaced the one-shot grid")
	}
}

// --- A12: a failed resize is retried, not lost ----------------------------

func TestApplyPendingSizeRetriesOnResizeFailure(t *testing.T) {
	a := newHeadlessApp()
	old := terminalStart
	var started *failingPTY
	terminalStart = func(cfg conpty.Config) (ptySession, error) {
		started = newFailingPTY()
		return started, nil
	}
	t.Cleanup(func() { terminalStart = old })
	p := newTerminalPane(a)
	defer p.Close()
	if !p.Run([]string{"cmd.exe", "/c", "echo hold"}, "") {
		t.Fatal("one-shot did not start")
	}
	if started == nil {
		t.Fatal("terminalStart was not used")
	}
	// Force a pending resize; the fake PTY fails every Resize.
	p.mu.Lock()
	oldCols, oldRows := p.cols, p.rows
	p.wantCols, p.wantRows = 120, 40
	p.resizeTimer = nil
	p.mu.Unlock()
	p.applyPendingSize()
	// The applied size must stay at the old value while the resize failed.
	p.mu.Lock()
	gotCols, gotRows := p.cols, p.rows
	p.mu.Unlock()
	if gotCols == 120 && gotRows == 40 {
		t.Fatal("applyPendingSize committed a size whose PTY resize failed")
	}
	if gotCols != oldCols || gotRows != oldRows {
		t.Fatalf("grid rolled back to %dx%d, want %dx%d", gotCols, gotRows, oldCols, oldRows)
	}
	started.mu.Lock()
	resizes := append([]struct{ c, r int }(nil), started.resizes...)
	started.mu.Unlock()
	if len(resizes) == 0 || resizes[0].c != 120 || resizes[0].r != 40 {
		t.Fatalf("resize attempts = %v, want the pending 120x40", resizes)
	}
}

// failingPTY is a fake ptySession whose Resize always fails and whose Read
// blocks until Close, so no real process is ever launched.
type failingPTY struct {
	mu      sync.Mutex
	resizes []struct{ c, r int }
	done    chan struct{}
	once    sync.Once
}

func newFailingPTY() *failingPTY {
	return &failingPTY{done: make(chan struct{})}
}

func (f *failingPTY) Read(p []byte) (int, error) {
	<-f.done
	return 0, io.EOF
}
func (f *failingPTY) Write(p []byte) (int, error) { return len(p), nil }
func (f *failingPTY) Resize(cols, rows int) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, struct{ c, r int }{cols, rows})
	f.mu.Unlock()
	return errResizeFailed
}
func (f *failingPTY) Wait() error {
	<-f.done
	return nil
}
func (f *failingPTY) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}
func (f *failingPTY) Pid() int { return 0 }

var errResizeFailed = &resizeError{}

type resizeError struct{}

func (resizeError) Error() string { return "resize failed" }

// --- A8: the branch menu is anchored below the measured header -------------

// TestGitBranchMenuAnchorsToMeasuredHeader lays the sidebar out at 1 px per
// dp, right-clicks the first local branch row and checks that the header was
// measured from the layout instead of assumed, so the context menu opens next
// to the click rather than over the header.
func TestGitBranchMenuAnchorsToMeasuredHeader(t *testing.T) {
	a := newHeadlessApp()
	local := []gitBranch{{Name: "main", Current: true}, {Name: "feature/a"}}
	remote := []gitBranch{{Name: "origin/main", Remote: true}}
	gtx, r := routedContext(700, 500)
	draw := func() { layOutSettled(&gtx, r, func(gtx C) D { return a.gitSidebar(gtx, local, remote, false) }) }
	draw()
	// The header is the Inset 6+4 around the 22dp button row; the list starts
	// under the divider below it.
	if got, want := a.gitBranchHeaderPx, gtx.Dp(unit.Dp(32)); got != want {
		t.Fatalf("measured header = %d px, want %d", got, want)
	}
	listTop := a.gitBranchListTop(gtx)
	if got, want := listTop, gtx.Dp(unit.Dp(33)); got != want {
		t.Fatalf("list top = %d px, want %d", got, want)
	}
	// Rows: the 24dp "本地分支" header, then 26dp branch rows.
	click := image.Pt(60, listTop+gtx.Dp(unit.Dp(24))+8)
	rightClickAt(r, click)
	draw()
	if a.gitBranchSelected != "main" || a.gitBranchMenu {
		t.Fatalf("first right-click: selected = %q, menu = %v; want the row selected and no menu yet",
			a.gitBranchSelected, a.gitBranchMenu)
	}
	rightClickAt(r, click)
	draw()
	if !a.gitBranchMenu {
		t.Fatal("second right-click did not open the branch menu")
	}
	// The list-local click offset plus the list top must be the click itself.
	if got := a.gitBranchMenuY + a.gitBranchListTop(gtx); got != click.Y {
		t.Fatalf("menu anchored at y = %d, want the clicked row at %d", got, click.Y)
	}
}
