package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initGitTestRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init unavailable: %v (%s)", err, out)
	}
}

func TestEnsureSettingsIgnoredAppendsOnce(t *testing.T) {
	dir := t.TempDir()
	initGitTestRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, note := ensureWorkspaceSettingsIgnored(dir)
	if !changed {
		t.Fatalf("first call did not update .gitignore: %q", note)
	}
	if note == "" {
		t.Fatal("expected a status note")
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, settingsIgnoreMarker) || !strings.Contains(text, settingsIgnorePattern) {
		t.Fatalf(".gitignore = %q, want marker and %q", text, settingsIgnorePattern)
	}
	if runGitQuiet(dir, "check-ignore", "-q", "--", "settings.json") != nil {
		t.Fatal("settings.json is not ignored by git")
	}

	// A second launch must not append a duplicate block.
	changed, _ = ensureWorkspaceSettingsIgnored(dir)
	if changed {
		t.Fatal("second call appended a duplicate block")
	}
	data2, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.Count(string(data2), settingsIgnorePattern) != 1 {
		t.Fatalf("duplicate ignore pattern: %q", data2)
	}
}

func TestEnsureSettingsIgnoredSkipsTracked(t *testing.T) {
	dir := t.TempDir()
	initGitTestRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "add", "settings.json").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, out)
	}
	if changed, _ := ensureWorkspaceSettingsIgnored(dir); changed {
		t.Fatal("tracked settings.json must not be ignored")
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatal(".gitignore was created for a tracked settings file")
	}
}

func TestEnsureSettingsIgnoredRespectsExistingRules(t *testing.T) {
	dir := t.TempDir()
	initGitTestRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	original := "*.json\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ensureWorkspaceSettingsIgnored(dir); changed {
		t.Fatal("an already-ignored settings.json was modified")
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(data) != original {
		t.Fatalf(".gitignore changed to %q", data)
	}
}

func TestEnsureSettingsIgnoredPreservesNoFinalNewline(t *testing.T) {
	dir := t.TempDir()
	initGitTestRepo(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ensureWorkspaceSettingsIgnored(dir); !changed {
		t.Fatal("expected .gitignore update")
	}
	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.HasPrefix(string(data), "*.log\n"+settingsIgnoreMarker) {
		t.Fatalf(".gitignore did not preserve/add the separating newline: %q", data)
	}
}

func TestEnsureSettingsIgnoredSkipsNonGitDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ensureWorkspaceSettingsIgnored(dir); changed {
		t.Fatal("non-git directory must not be modified")
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatal(".gitignore was created outside a git work tree")
	}
}
