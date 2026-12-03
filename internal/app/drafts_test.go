package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveredDraftSurvivesUntilSave(t *testing.T) {
	base := t.TempDir()
	draftDirOverride = filepath.Join(base, "drafts")
	defer func() { draftDirOverride = "" }()
	if err := os.MkdirAll(draftDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "main.go")
	if err := os.WriteFile(source, []byte("package main\n// old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	draftFile := "abc.draft"
	if err := os.WriteFile(filepath.Join(draftDirOverride, draftFile), []byte("package main\n// recovered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.drafts = []draftEntry{{Path: source, Name: "main.go", File: draftFile}}
	a.recoverDrafts()
	tab := a.activeTab()
	if tab == nil || !tab.Dirty || tab.DraftFile != draftFile {
		t.Fatalf("recover: tab=%v dirty=%v draft=%q", tab, tab != nil && tab.Dirty, tabDraft(tab))
	}
	if _, err := os.Stat(filepath.Join(draftDirOverride, draftFile)); err != nil {
		t.Fatal("draft file deleted before save")
	}
	a.saveActive()
	if _, err := os.Stat(filepath.Join(draftDirOverride, draftFile)); !os.IsNotExist(err) {
		t.Fatalf("draft file still exists after save: %v", err)
	}
	if len(a.drafts) != 0 {
		t.Fatalf("manifest entries after save: %+v", a.drafts)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "package main\n// recovered\n" {
		t.Fatalf("saved content = %q", data)
	}
}

func tabDraft(tab *Tab) string {
	if tab == nil {
		return ""
	}
	return tab.DraftFile
}
