package app

import (
	"image"
	"testing"

	"gioui.org/layout"
)

func TestGitHeaderMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	labels := ""
	for _, e := range a.gitHeaderMenuEntries() {
		labels += e.label + "|"
	}
	if !containsAll(labels, "贮藏当前更改", "拉取：仅快进", "拉取：变基", "拉取：合并", "强制推送") {
		t.Fatalf("header menu = %q", labels)
	}
	if containsAll(labels, "--force ") {
		t.Fatalf("header menu offers plain --force: %q", labels)
	}
}

func TestGitHunkMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	if got := a.gitHunkMenuEntries(); got != nil {
		t.Fatalf("empty hunk menu = %+v", got)
	}
	a.gitHunkPatch = "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	a.gitHunkLabel = "a.go"
	a.gitHunkStaged = false
	labels := ""
	for _, e := range a.gitHunkMenuEntries() {
		labels += e.label + "|"
	}
	if !containsAll(labels, "暂存此块", "丢弃此块") {
		t.Fatalf("working-tree hunk menu = %q", labels)
	}
	a.gitHunkStaged = true
	labels = ""
	for _, e := range a.gitHunkMenuEntries() {
		labels += e.label + "|"
	}
	if !containsAll(labels, "取消暂存此块") || containsAll(labels, "丢弃此块") {
		t.Fatalf("staged hunk menu = %q", labels)
	}
}

func TestSourceControlViewSwitchLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	views := []int{gitViewChanges, gitViewHistory, gitViewStash}
	for _, view := range views {
		a.gitView = view
		gtx := headlessContext(1000, 620)
		if d := a.gitOverlayView(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("view %d dimensions = %v", view, d.Size)
		}
	}
}

func TestGitStashPanelLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.root = t.TempDir()
	// Without a Git repository the panel must show the empty state, not panic.
	gtx := headlessContext(900, 500)
	if d := a.gitStashPanel(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("empty stash panel dimensions = %v", d.Size)
	}
}

func TestGitInlinePreviewLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.gitInlinePath = "main.go"
	a.gitInlineStaged = false
	a.gitInlineStyled = []styledDiffLine{
		{Kind: '@', Hunk: 0, Spans: []styledDiffSpan{{Text: "@@ -1 +1 @@", Col: a.ui.Info}}},
		{Kind: '-', Hunk: 0, Prefix: "-", Spans: []styledDiffSpan{{Text: "-old", Col: a.ui.Err}}},
		{Kind: '+', Hunk: 0, Prefix: "+", Spans: []styledDiffSpan{{Text: "+new", Col: a.ui.Ok}}},
	}
	gtx := headlessContext(640, 300)
	// The block is laid out with a loose height budget inside the change list,
	// so it must report its content height instead of filling the viewport.
	gtx.Constraints = layout.Constraints{Max: image.Pt(640, 300)}
	d := a.gitInlineDiffBlock(gtx, gitChange{Path: "main.go"}, false)
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("inline block dimensions = %v", d.Size)
	}
	if want := a.gitInlineBlockHeight(gtx); d.Size.Y != want {
		t.Fatalf("inline block height = %d, height helper = %d", d.Size.Y, want)
	}
}

func TestGitCommitBoxAmendToggleLayout(t *testing.T) {
	a := newHeadlessApp()
	gtx := headlessContext(640, 300)
	if d := a.gitAmendToggle(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("amend toggle dimensions = %v", d.Size)
	}
	a.gitAmend = true
	gtx = headlessContext(640, 300)
	if d := a.gitAmendToggle(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("checked amend toggle dimensions = %v", d.Size)
	}
}

func TestGitStatusBadgeLayout(t *testing.T) {
	a := newHeadlessApp()
	for _, code := range []string{"M", "??", "UU", "R", "D"} {
		gtx := headlessContext(200, 40)
		if d := a.gitStatusBadge(gtx, code); d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("badge %q dimensions = %v", code, d.Size)
		}
	}
}

func TestGitMainPanelWithInlineDiffSmoke(t *testing.T) {
	a := newHeadlessApp()
	changes := []gitChange{
		{Index: 'M', Worktree: ' ', Path: "staged.go"},
		{Index: ' ', Worktree: 'M', Path: "main.go"},
	}
	a.gitInlinePath = "main.go"
	a.gitInlineStyled = []styledDiffLine{
		{Kind: '@', Hunk: 0, Spans: []styledDiffSpan{{Text: "@@ -1 +1 @@", Col: a.ui.Info}}},
		{Kind: '-', Hunk: 0, Prefix: "-", Spans: []styledDiffSpan{{Text: "-old", Col: a.ui.Err}}},
		{Kind: '+', Hunk: 0, Prefix: "+", Spans: []styledDiffSpan{{Text: "+new", Col: a.ui.Ok}}},
	}
	gtx := headlessContext(900, 600)
	if d := a.gitMainPanel(gtx, `C:\repo`, "main", 0, 0, changes, "", false, false, ""); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("panel with inline diff dimensions = %v", d.Size)
	}
	// The row list reports the expanded height, so right-click hit testing stays
	// aligned with the painted rows.
	rows := a.gitRows(nil, changes[:1], changes[1:], false)
	for i := range rows {
		rows[i].index = i
	}
	gtx = headlessContext(900, 600)
	target := -1
	for i, row := range rows {
		if row.change.Path == "main.go" {
			target = i
		}
	}
	if target < 0 {
		t.Fatal("expanded row missing from the row model")
	}
	if got := a.gitRowHeight(gtx, rows[target]); got <= gtx.Dp(26) {
		t.Fatalf("expanded change row height = %d", got)
	}
	top := a.gitRowTopAt(gtx, target, rows)
	if idx := a.gitRowIndexAt(gtx, top+1, rows); idx != target {
		t.Fatalf("row index at expanded row top = %d, want %d", idx, target)
	}
}

func TestGitHeaderMenuLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	changes := []gitChange{{Index: ' ', Worktree: 'M', Path: "main.go"}}
	a.gitHeaderMenu = true
	a.gitHeaderMenuX = 300
	a.gitHeaderMenuY = 4
	gtx := headlessContext(900, 600)
	if d := a.gitMainPanel(gtx, `C:\repo`, "main", 0, 0, changes, "", false, false, ""); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("panel with header menu dimensions = %v", d.Size)
	}
}

func TestGitStashRowLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	gtx := headlessContext(700, 300)
	d := a.gitStashRow(gtx, 0, gitStashEntry{
		Ref: "stash@{0}", Subject: "WIP on main: abc1234 测试消息", Branch: "main", Date: "2024-05-01 10:00:00 +0800",
	})
	if d.Size.X <= 0 || d.Size.Y != gtx.Dp(gitStashRowDp) {
		t.Fatalf("stash row dimensions = %v", d.Size)
	}
}
