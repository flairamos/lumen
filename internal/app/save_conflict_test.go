package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExternalSaveConflictRequiresOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n// original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	tab := a.openFile(path)
	if tab == nil {
		t.Fatal("openFile returned nil")
	}
	tab.Editor.SetText("package main\n// local edit\n")
	tab.Dirty = true

	// Another editor changes the same file after Lumen loaded it.
	if err := os.WriteFile(path, []byte("package main\n// external edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.saveActive()
	if !a.showSaveConflict || a.saveConflictTab != tab {
		t.Fatalf("save did not show conflict: open=%v tab=%v", a.showSaveConflict, a.saveConflictTab)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "package main\n// external edit\n" {
		t.Fatalf("file was overwritten before confirmation: %q", data)
	}
	a.confirmSaveConflict()
	if a.showSaveConflict {
		t.Fatal("conflict card stayed open")
	}
	data, _ = os.ReadFile(path)
	if string(data) != "package main\n// local edit\n" {
		t.Fatalf("confirmed overwrite wrote %q", data)
	}
	if tab.Dirty {
		t.Fatal("tab still dirty after overwrite")
	}
}
