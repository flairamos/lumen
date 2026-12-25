package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDrawerTabsExcludeHistory(t *testing.T) {
	for _, label := range drawerTabs() {
		if label == "历史" {
			t.Fatalf("history is still a separate drawer tab: %v", drawerTabs())
		}
	}
	if got := len(drawerTabs()); got != 5 {
		t.Fatalf("drawer tabs = %d, want 5", got)
	}
}

func TestGitHistoryLivesInSourceControlTab(t *testing.T) {
	a := newHeadlessApp()
	a.openGitHistory("")
	if !a.showDrawer || a.drawerTab != 1 || a.gitView != gitViewHistory {
		t.Fatalf("history view: show=%v tab=%d view=%v", a.showDrawer, a.drawerTab, a.gitView)
	}
	a.openSourceControl()
	if a.drawerTab != 1 || a.gitView != gitViewChanges {
		t.Fatalf("changes view: tab=%d view=%v", a.drawerTab, a.gitView)
	}
	a.openGitStash()
	if a.drawerTab != 1 || a.gitView != gitViewStash {
		t.Fatalf("stash view: tab=%d view=%v", a.drawerTab, a.gitView)
	}
}

func TestTabSwitchSyncsTreeSelection(t *testing.T) {
	dir := t.TempDir()
	a := newHeadlessApp()
	paths := []string{filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.openFile(p)
	}
	a.active = 0
	a.syncActiveTreeSelection()
	if a.treeSelected != paths[0] {
		t.Fatalf("selection = %q, want %q", a.treeSelected, paths[0])
	}
	a.active = 1
	a.syncActiveTreeSelection()
	if a.treeSelected != paths[1] {
		t.Fatalf("selection = %q, want %q", a.treeSelected, paths[1])
	}
}
