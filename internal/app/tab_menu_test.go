package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTabMenuEntriesAndCloseRight(t *testing.T) {
	dir := t.TempDir()
	a := newHeadlessApp()
	paths := make([]string, 3)
	for i := range paths {
		paths[i] = filepath.Join(dir, "f"+itoa(i)+".go")
		if err := os.WriteFile(paths[i], []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.openFile(paths[i])
	}
	a.tabMenuIdx = 0
	entries := a.tabMenuEntries()
	labels := ""
	for _, e := range entries {
		labels += e.label + "|"
	}
	if !containsAll(labels, "关闭", "关闭其他", "关闭右侧", "复制路径") {
		t.Fatalf("tab menu = %q", labels)
	}
	a.closeTabsRight(0)
	if len(a.tabs) != 1 || a.tabs[0].Path != paths[0] {
		t.Fatalf("close right left tabs: %v", len(a.tabs))
	}
}

func TestTabBarMenuLayoutSmoke(t *testing.T) {
	dir := t.TempDir()
	a := newHeadlessApp()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openFile(path)
	a.tabMenu = true
	a.tabMenuIdx = 0
	gtx := headlessContext(900, 200)
	if d := a.tabBar(gtx); d.Size.X <= 0 || d.Size.Y != gtx.Dp(tabBarHeight) {
		t.Fatalf("tab bar size = %v, want fixed %v height", d.Size, tabBarHeight)
	}
}
