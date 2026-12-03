package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceSwitchAsksBeforeDiscarding(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dirty.go")
	if err := os.WriteFile(file, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	newDir := filepath.Join(dir, "next")
	if err := os.Mkdir(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	tab := a.openFile(file)
	if tab == nil {
		t.Fatal("openFile returned nil")
	}
	tab.Editor.SetText("package main\n// dirty\n")
	tab.Dirty = true
	a.openWorkspace(newDir)
	if !a.showWorkspaceConfirm || a.pendingWorkspace != newDir {
		t.Fatalf("dirty switch was not confirmed first: open=%v pending=%q", a.showWorkspaceConfirm, a.pendingWorkspace)
	}
	a.cancelWorkspaceSwitch()
	if a.showWorkspaceConfirm || a.pendingWorkspace != "" {
		t.Fatalf("cancel did not clear the dialog: open=%v pending=%q", a.showWorkspaceConfirm, a.pendingWorkspace)
	}
	a.openWorkspace(newDir)
	a.confirmWorkspaceSwitchDiscard()
	if a.showWorkspaceConfirm || a.root != newDir {
		t.Fatalf("discard did not switch: open=%v root=%q", a.showWorkspaceConfirm, a.root)
	}
}
