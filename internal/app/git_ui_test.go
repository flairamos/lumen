package app

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// newHeadlessApp builds the minimum App state the git widgets need so their
// layout can be exercised without a window. Fonts are bundled, so shaping works
// in a headless test run.
func newHeadlessApp() *App {
	a := &App{}
	a.initListAxes()
	a.ui, a.syn = newUI(true, "#f0b03c")
	a.th = newMaterialTheme(a.ui)
	a.overlayActs = map[string]*widget.Clickable{}
	a.largeCh = make(chan largeIndexResult, 4)
	return a
}

func headlessContext(w, h int) layout.Context {
	var ops op.Ops
	return layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(w, h)),
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

func TestGitMainPanelLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	changes := []gitChange{
		{Index: 'U', Worktree: 'U', Path: "冲突.txt"},
		{Index: 'R', Worktree: ' ', Path: "中文 new.txt", OrigPath: "old name.txt"},
		{Index: '?', Worktree: '?', Path: "dir one/"},
		{Index: ' ', Worktree: 'M', Path: "keep.txt"},
	}
	// Conflicted entries, a loading refresh and both message rows at once.
	gtx := headlessContext(1100, 620)
	d := a.gitMainPanel(gtx, `C:\repo`, "main", 1, 2, changes,
		"Git 状态读取失败: test", false, true, "正在执行其他 Git 操作，请稍候…")
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("panel dimensions = %v", d.Size)
	}
	// Busy state: every action button is disabled but the row layout must run.
	gtx = headlessContext(1100, 620)
	if d := a.gitMainPanel(gtx, `C:\repo`, "main", 0, 0, changes, "", true, false, "暂存…"); d.Size.X <= 0 {
		t.Fatalf("busy panel dimensions = %v", d.Size)
	}
}

func TestDiffOverlayLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.showDiff = true
	a.diffTitle = "差异 · " + strings.Repeat("长", 40)
	a.diffLines = clipDiffLines([]diffLine{
		{Kind: '@', Text: "@@ -1,3 +1,3 @@"},
		{Kind: '-', Text: "-" + strings.Repeat("旧", 300)},
		{Kind: '+', Text: "+" + strings.Repeat("x", maxDiffLineRunes+200)},
		{Kind: ' ', Text: " " + strings.Repeat("context ", 200)},
	})
	gtx := headlessContext(1200, 800)
	if d := a.diffOverlay(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("overlay dimensions = %v", d.Size)
	}
}

// TestDiffRowWrapsLongLines pins requirement 12: a long line must grow the row
// instead of being clipped at the viewport edge.
func TestDiffRowWrapsLongLines(t *testing.T) {
	a := newHeadlessApp()
	const width = 400
	oneLine := headlessContext(width, 1000)
	short := a.diffRow(oneLine, diffLine{Kind: ' ', Text: " context"})
	long := a.diffRow(headlessContext(width, 1000), diffLine{Kind: '+', Text: "+" + strings.Repeat("x", 400)})
	if short.Size.Y <= 0 || long.Size.Y <= 0 {
		t.Fatalf("row heights short=%d long=%d", short.Size.Y, long.Size.Y)
	}
	if long.Size.Y <= short.Size.Y*2 {
		t.Fatalf("long line did not wrap: short=%d long=%d", short.Size.Y, long.Size.Y)
	}
	if long.Size.X != width {
		t.Fatalf("row width = %d, want %d", long.Size.X, width)
	}
}

func TestGitDialogsLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.showGitPrompt = true
	a.gitPromptTitle = "新建分支"
	gtx := headlessContext(1200, 800)
	if d := a.gitPromptOverlay(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("prompt overlay size = %v", d.Size)
	}
	a.showGitPrompt = false
	a.showGitConfirm = true
	a.gitConfirmTitle = "放弃更改"
	a.gitConfirmMessage = "还原 main.go 的本地更改？"
	gtx = headlessContext(1200, 800)
	if d := a.gitConfirmOverlay(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("confirm overlay size = %v", d.Size)
	}
}

func TestGitUntrackedDirGuard(t *testing.T) {
	if !gitUntrackedDir(gitChange{Index: '?', Worktree: '?', Path: "dir/"}) {
		t.Fatal("untracked directory not detected")
	}
	if gitUntrackedDir(gitChange{Index: '?', Worktree: '?', Path: "file.go"}) {
		t.Fatal("untracked file treated as directory")
	}
	if gitUntrackedDir(gitChange{Index: ' ', Worktree: 'M', Path: "dir/"}) {
		t.Fatal("tracked path treated as untracked directory")
	}
}
