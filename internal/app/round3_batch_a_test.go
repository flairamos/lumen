package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGitDiscardAllKeepsStagedContent pins the bulk discard semantics: it
// restores the working tree but must not throw away staged content and must
// not delete files that were staged but never committed.
func TestGitDiscardAllKeepsStagedContent(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("main.go", "package main\n// v1\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")

	// A staged modification of a tracked file.
	r.write("main.go", "package main\n// staged change\n")
	r.run("add", "main.go")
	// A staged new file: HEAD does not know it, so `restore --staged
	// --worktree` would delete it from disk.
	r.write("added.go", "package main\n// new file\n")
	r.run("add", "added.go")
	// An unstaged modification that the discard is supposed to revert.
	r.write("main.go", "package main\n// staged change\n// worktree change\n")

	if err := gitDiscardAllInRepo(r.dir); err != nil {
		t.Fatalf("gitDiscardAllInRepo: %v", err)
	}

	staged := r.run("diff", "--cached", "--name-only")
	if !strings.Contains(staged, "main.go") {
		t.Fatalf("staged change was lost:\n%s", staged)
	}
	if !strings.Contains(staged, "added.go") {
		t.Fatalf("staged new file was lost from the index:\n%s", staged)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "added.go")); err != nil {
		t.Fatalf("staged new file was deleted from disk: %v", err)
	}
	// The unstaged part must be gone.
	body, err := os.ReadFile(filepath.Join(r.dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "worktree change") {
		t.Fatalf("working tree was not restored: %q", body)
	}
}

// TestSaveAllReportsEveryConflict makes sure "save all" lists all conflicting
// files instead of only the first one, and that a conflict which appears after
// the confirmation is reported rather than silently overwritten.
func TestSaveAllReportsEveryConflict(t *testing.T) {
	dir := t.TempDir()
	a := newHeadlessApp()
	a.tabs = nil

	// mk writes the current disk content and records the baseline the tab was
	// loaded with. A conflict is a disk content that differs from that
	// baseline and from the buffer.
	mk := func(name, baseline, disk, buffer string) *Tab {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(disk), 0o644); err != nil {
			t.Fatal(err)
		}
		tab := &Tab{Path: path, Dirty: true}
		tab.Editor = a.newTabEditor(tab)
		tab.Editor.SetText(buffer)
		tab.loadedHash = fileContentHash([]byte(baseline))
		tab.hashReady = true
		a.tabs = append(a.tabs, tab)
		return tab
	}
	first := mk("one.go", "package main\n// original one\n", "package main\n// disk one\n", "package main\n// buffer one\n")
	second := mk("two.go", "package main\n// original two\n", "package main\n// disk two\n", "package main\n// buffer two\n")
	// A third file that only conflicts after the card was shown.
	third := mk("three.go", "package main\n// disk three\n", "package main\n// disk three\n", "package main\n// buffer three\n")

	a.saveAll()
	if !a.showSaveConflict {
		t.Fatal("save all did not report the conflict")
	}
	if len(a.saveConflictTabs) != 2 {
		t.Fatalf("conflict card lists %d files, want 2", len(a.saveConflictTabs))
	}
	if a.saveConflictTabs[0] != first || a.saveConflictTabs[1] != second {
		t.Fatal("conflict card does not list the conflicting files")
	}

	// The third file changes on disk after the card was shown.
	if err := os.WriteFile(third.Path, []byte("package main\n// external three\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a.confirmSaveConflict()
	if a.showSaveConflict {
		t.Fatal("conflict card stayed open")
	}
	// The two listed files were overwritten on purpose.
	for _, tab := range []*Tab{first, second} {
		body, err := os.ReadFile(tab.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "buffer") {
			t.Fatalf("confirmed file was not written: %q", body)
		}
	}
	// The third file was never shown, so it must not be overwritten.
	body, err := os.ReadFile(third.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "external three") {
		t.Fatalf("unlisted conflict was silently overwritten: %q", body)
	}
	if !strings.Contains(a.status, "three.go") {
		t.Fatalf("status does not mention the skipped file: %q", a.status)
	}
}

// TestRecoverDraftDetectsExternalEditAfterCrash covers the crash-recovery
// path: a file edited after the crash must not be overwritten silently.
func TestRecoverDraftDetectsExternalEditAfterCrash(t *testing.T) {
	base := t.TempDir()
	draftDirOverride = filepath.Join(base, "drafts")
	defer func() { draftDirOverride = "" }()
	if err := os.MkdirAll(draftDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "main.go")
	if err := os.WriteFile(source, []byte("package main\n// before crash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	draftFile := "crash.draft"
	draftPath := filepath.Join(draftDirOverride, draftFile)
	if err := os.WriteFile(draftPath, []byte("package main\n// recovered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The crash happened a minute ago; the file was edited a minute later.
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(draftPath, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("package main\n// edited after crash\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a := newHeadlessApp()
	a.drafts = []draftEntry{{Path: source, Name: "main.go", File: draftFile, SavedAt: old}}
	a.recoverDrafts()
	tab := a.activeTab()
	if tab == nil || !tab.Dirty {
		t.Fatal("draft was not restored")
	}
	if !strings.Contains(a.status, "外部修改") {
		t.Fatalf("status does not warn about the external edit: %q", a.status)
	}
	// Saving must ask before it overwrites the newer content.
	a.saveActive()
	if !a.showSaveConflict {
		t.Fatal("saving the recovered draft overwrote the external edit silently")
	}
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "edited after crash") {
		t.Fatalf("file was overwritten before confirmation: %q", body)
	}
}

// TestDraftManifestKeepsOlderEntries makes sure a second crash does not
// orphan the drafts of the first one.
func TestDraftManifestKeepsOlderEntries(t *testing.T) {
	base := t.TempDir()
	draftDirOverride = filepath.Join(base, "drafts")
	defer func() { draftDirOverride = "" }()
	if err := os.MkdirAll(draftDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	// An older draft that the user has not recovered yet.
	oldFile := "old.draft"
	if err := os.WriteFile(filepath.Join(draftDirOverride, oldFile), []byte("package main\n// old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	older := []draftEntry{{Path: filepath.Join(base, "old.go"), Name: "old.go", File: oldFile}}
	data, err := json.MarshalIndent(older, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draftManifestPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}

	// A fresh crash with one dirty buffer.
	dir := t.TempDir()
	path := filepath.Join(dir, "new.go")
	if err := os.WriteFile(path, []byte("package main\n// new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	tab := &Tab{Path: path, Dirty: true}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText("package main\n// new\n")
	a.tabs = []*Tab{tab}

	a.saveOpenDrafts()

	raw, err := os.ReadFile(draftManifestPath())
	if err != nil {
		t.Fatal(err)
	}
	var entries []draftEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("manifest has %d entries, want 2 (old + new)", len(entries))
	}
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Path] = true
	}
	if !seen[filepath.Join(base, "old.go")] {
		t.Fatalf("the older draft was orphaned: %+v", entries)
	}
	if !seen[path] {
		t.Fatalf("the new draft is missing: %+v", entries)
	}
}

// TestDraftKeepsLineEndings makes sure a CRLF file survives a crash and
// recovery with its line endings intact.
func TestDraftKeepsLineEndings(t *testing.T) {
	base := t.TempDir()
	draftDirOverride = filepath.Join(base, "drafts")
	defer func() { draftDirOverride = "" }()
	if err := os.MkdirAll(draftDirOverride, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "crlf.go")
	crlf := "package main\r\n// first\r\n"
	if err := os.WriteFile(path, []byte(crlf), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	tab := &Tab{Path: path, Dirty: true}
	tab.Editor = a.newTabEditor(tab)
	tab.Editor.SetText(crlf)
	a.tabs = []*Tab{tab}

	a.saveOpenDrafts()

	entries, err := readDraftManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("manifest entries = %d, want 1", len(entries))
	}
	raw, err := os.ReadFile(filepath.Join(draftDirOverride, entries[0].File))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\r\n") {
		t.Fatalf("draft lost the CRLF line endings: %q", raw)
	}
}

// TestWorkspaceMenuCommandFocusesInput pins the focus contract for the
// workspace card: without it the keystrokes land in the source file.
func TestWorkspaceMenuCommandFocusesInput(t *testing.T) {
	a := newHeadlessApp()
	a.initCommands()
	cmd, ok := a.cmds.get("workspace.menu")
	if !ok {
		t.Fatal("workspace.menu command is missing")
	}
	cmd.Run()
	if !a.showWorkspace {
		t.Fatal("workspace menu did not open")
	}
	if a.focusTag == nil {
		t.Fatal("workspace menu did not take the keyboard focus")
	}
	if a.focusTag != &a.wsInput {
		t.Fatal("workspace menu focused the wrong widget")
	}
}
