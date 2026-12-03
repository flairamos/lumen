package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTreeFileAndDirectoryOperations(t *testing.T) {
	root := t.TempDir()
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = root
	if err := os.Mkdir(filepath.Join(root, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}

	a.openTreePrompt("file", root, "")
	a.treePromptInput.SetText("created.txt")
	a.applyTreePrompt()
	if _, err := os.Stat(filepath.Join(root, "created.txt")); err != nil {
		t.Fatalf("new file missing: %v", err)
	}

	a.openTreePrompt("dir", root, "")
	a.treePromptInput.SetText("newdir")
	a.applyTreePrompt()
	if st, err := os.Stat(filepath.Join(root, "newdir")); err != nil || !st.IsDir() {
		t.Fatalf("new directory missing: %v", err)
	}

	oldPath := filepath.Join(root, "created.txt")
	tab := a.openFile(oldPath)
	if tab == nil {
		t.Fatal("openFile returned nil")
	}
	a.openTreePrompt("rename", root, oldPath)
	a.treePromptInput.SetText("renamed.txt")
	a.applyTreePrompt()
	newPath := filepath.Join(root, "renamed.txt")
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old file still exists: %v", err)
	}
	if tab.Path != newPath {
		t.Fatalf("open tab path = %q, want %q", tab.Path, newPath)
	}

	a.openTreeDelete(newPath)
	if !a.treeConfirm {
		t.Fatal("delete confirmation did not open")
	}
	if a.treeConfirmDir {
		t.Fatal("file deletion was treated as a directory deletion")
	}
	a.applyTreeDelete()
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("deleted file still exists: %v", err)
	}
	if a.tabByPath(newPath) != nil {
		t.Fatal("deleted file tab is still open")
	}
	if _, err := os.Stat(filepath.Join(root, "alpha")); err != nil {
		t.Fatalf("sibling directory was removed: %v", err)
	}
}

func TestTreeSelectionState(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = root
	a.rebuildTreeRows()
	if len(a.treeRows) == 0 {
		t.Fatal("no tree rows")
	}
	a.treeRowClicked(a.treeRows[0])
	if a.treeSelected != dir {
		t.Fatalf("selected=%q, want %q", a.treeSelected, dir)
	}
	if !a.treeExpanded[dir] || !a.treeRebuildPending {
		t.Fatal("folder selection did not expand/defer rebuild")
	}
}

func TestTreeRowIndexAt(t *testing.T) {
	a := newHeadlessApp()
	a.treeRows = []treeRow{{Name: "alpha", Dir: true}, {Name: "README.md"}, {Name: "main.go"}}
	a.treeList.Position.First = 0
	a.treeList.Position.Offset = 0
	if got := a.treeRowIndexAt(52, 26); got != 2 {
		t.Fatalf("y=52 index=%d, want 2", got)
	}
	a.treeList.Position.First = 1
	a.treeList.Position.Offset = 10
	if got := a.treeRowIndexAt(16, 26); got != 2 {
		t.Fatalf("scrolled index=%d, want 2", got)
	}
	if got := a.treeRowIndexAt(-30, 26); got != -1 {
		t.Fatalf("negative index=%d, want -1", got)
	}
}

func TestTreeDeleteClassifiesFileAndFolder(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = root

	a.openTreeDelete(file)
	if !a.treeConfirm || a.treeConfirmDir {
		t.Fatalf("file confirm: open=%v dir=%v", a.treeConfirm, a.treeConfirmDir)
	}
	a.treeConfirm = false
	a.openTreeDelete(dir)
	if !a.treeConfirm || !a.treeConfirmDir {
		t.Fatalf("folder confirm: open=%v dir=%v", a.treeConfirm, a.treeConfirmDir)
	}
}

func TestTreeDirectoryCollapseDefersRebuild(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "alpha")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = root
	a.rebuildTreeRows()
	if len(a.treeRows) != 1 {
		t.Fatalf("rows = %+v", a.treeRows)
	}
	row := a.treeRows[0]
	a.treeRowClicked(row)
	if !a.treeExpanded[dir] || !a.treeRebuildPending {
		t.Fatalf("collapse state not deferred: expanded=%v pending=%v", a.treeExpanded[dir], a.treeRebuildPending)
	}
	a.treeRebuildPending = false
	a.rebuildTreeRows()
}

func TestTreeRejectsUnsafeNames(t *testing.T) {
	for _, name := range []string{"", "..", "../x", `a/b`, `a\b`, `bad:name`, "trailing."} {
		if validTreeName(name) {
			t.Fatalf("validTreeName(%q) = true", name)
		}
	}
	if !validTreeName("中文-file_1.go") {
		t.Fatal("valid Unicode name rejected")
	}
}

func TestTreePromptIsAnOverlay(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	a.openTreePrompt("file", a.root, "")
	if !a.anyOverlay() {
		t.Fatal("tree prompt is not part of the overlay layer")
	}
	if !a.treePrompt {
		t.Fatal("tree prompt not active")
	}
	gtx := headlessContext(1200, 800)
	a.overlayLayer(gtx)
	a.treeConfirm = true
	if !a.anyOverlay() {
		t.Fatal("tree confirm is not part of the overlay layer")
	}
}

func TestTreeFolderExpansionIsAppliedAfterList(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "inside.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = root
	a.rebuildTreeRows()
	if len(a.treeRows) != 1 || !a.treeRows[0].Dir {
		t.Fatalf("initial rows = %+v", a.treeRows)
	}
	a.treeRowClicked(a.treeRows[0])
	if !a.treeRebuildPending || !a.treeExpanded[dir] {
		t.Fatalf("toggle not deferred: pending=%v expanded=%v", a.treeRebuildPending, a.treeExpanded[dir])
	}
	a.applyTreeRebuildPending()
	if len(a.treeRows) != 2 {
		t.Fatalf("expanded rows = %+v, want folder and its child", a.treeRows)
	}
	if a.treeRows[1].Path != filepath.Join(dir, "inside.txt") {
		t.Fatalf("child row = %+v", a.treeRows[1])
	}
}

func TestTreeContextMenuRequiresSelection(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = t.TempDir()
	row := treeRow{Path: filepath.Join(a.root, "main.go"), Name: "main.go"}
	a.openTreeMenu(row, 40, 80)
	if a.treeMenu {
		t.Fatal("first right-click opened the menu without selecting the row")
	}
	if a.treeSelected != row.Path {
		t.Fatalf("selection = %q, want %q", a.treeSelected, row.Path)
	}
	a.openTreeMenu(row, 42, 84)
	if !a.treeMenu {
		t.Fatal("right-click on the selected row did not open the menu")
	}
	if a.treeMenuX != 42 || a.treeMenuY != 84 {
		t.Fatalf("menu anchor = %d,%d, want 42,84", a.treeMenuX, a.treeMenuY)
	}
}
