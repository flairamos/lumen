package app

import (
	"strings"
	"testing"
)

func TestGitMenuEntriesByRowType(t *testing.T) {
	a := newHeadlessApp()
	a.gitMenuChange = gitChange{Path: "a.go", Worktree: 'M'}
	a.gitMenuStaged = false
	labels := func(entries []contextMenuEntry) string {
		out := ""
		for _, e := range entries {
			out += e.label + "|"
		}
		return out
	}
	if got := labels(a.gitMenuEntries()); !containsAll(got, "查看差异", "暂存更改", "丢弃工作区更改") {
		t.Fatalf("unstaged menu = %q", got)
	}
	a.gitMenuStaged = true
	if got := labels(a.gitMenuEntries()); !containsAll(got, "取消暂存") || containsAll(got, "丢弃工作区更改") {
		t.Fatalf("staged menu = %q", got)
	}
	a.gitMenuConflict = true
	if got := labels(a.gitMenuEntries()); !containsAll(got, "打开合并编辑器", "采用本地版本", "采用远程版本", "标记已解决") {
		t.Fatalf("conflict menu = %q", got)
	}
}

func TestGitRowIndexAtVariableHeights(t *testing.T) {
	a := newHeadlessApp()
	rows := []gitListRow{
		{header: true},
		{change: gitChange{Path: "a.go"}},
		{change: gitChange{Path: "b.go"}},
	}
	gtx := headlessContext(500, 300)
	a.gitList.Position.First = 0
	a.gitList.Position.Offset = 0
	if got := a.gitRowIndexAt(gtx, 0, rows); got != 0 {
		t.Fatalf("header row index = %d", got)
	}
	if got := a.gitRowIndexAt(gtx, 25, rows); got != 1 {
		t.Fatalf("first change row index = %d", got)
	}
}

func TestGitMainPanelWithMenuLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	changes := []gitChange{
		{Path: "conflict.go", Index: 'U', Worktree: 'U'},
		{Path: "staged.go", Index: 'M', Worktree: ' '},
		{Path: "work.go", Index: ' ', Worktree: 'M'},
	}
	a.gitMenu = true
	a.gitMenuChange = changes[2]
	gtx := headlessContext(900, 500)
	if d := a.gitMainPanel(gtx, `C:\repo`, "main", 0, 0, changes, "", false, false, ""); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("panel size = %v", d.Size)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

func TestGitBranchMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	a.gitBranchMenuValue = gitBranch{Name: "feature"}
	labels := ""
	for _, e := range a.gitBranchMenuEntries() {
		labels += e.label + "|"
	}
	if !containsAll(labels, "检出分支", "删除本地分支", "重命名分支", "复制分支名") {
		t.Fatalf("local branch menu = %q", labels)
	}
	a.gitBranchMenuValue = gitBranch{Name: "origin/main", Remote: true}
	labels = ""
	for _, e := range a.gitBranchMenuEntries() {
		labels += e.label + "|"
	}
	if strings.Contains(labels, "检出分支") || !strings.Contains(labels, "复制分支名") {
		t.Fatalf("remote branch menu = %q", labels)
	}
}
