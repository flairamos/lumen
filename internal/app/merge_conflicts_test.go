package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveConflictText(t *testing.T) {
	text := "head\n<<<<<<< HEAD\nours1\n||||||| base\nbase1\n=======\ntheirs1\n>>>>>>> feature\nmiddle\n<<<<<<< HEAD\nours2\n=======\ntheirs2\n>>>>>>> feature\ntail\n"
	ours, err := resolveConflictText(text, "ours")
	if err != nil {
		t.Fatal(err)
	}
	if ours != "head\nours1\nmiddle\nours2\ntail\n" {
		t.Fatalf("ours = %q", ours)
	}
	theirs, err := resolveConflictText(text, "theirs")
	if err != nil {
		t.Fatal(err)
	}
	if theirs != "head\ntheirs1\nmiddle\ntheirs2\ntail\n" {
		t.Fatalf("theirs = %q", theirs)
	}
	both, err := resolveConflictText(text, "both")
	if err != nil {
		t.Fatal(err)
	}
	if both != "head\nours1\ntheirs1\nmiddle\nours2\ntheirs2\ntail\n" {
		t.Fatalf("both = %q", both)
	}
	if countConflictHunks(text) != 2 {
		t.Fatalf("hunks = %d", countConflictHunks(text))
	}
}

func TestResolveConflictTextUnclosed(t *testing.T) {
	if _, err := resolveConflictText("<<<<<<< HEAD\nours\n", "ours"); err == nil {
		t.Fatal("unclosed conflict accepted")
	}
	if _, err := resolveConflictText("clean\n", "ours"); err == nil {
		t.Fatal("clean file accepted")
	}
}

func TestMergeEditorOverlayLayout(t *testing.T) {
	a := newHeadlessApp()
	a.mergeOpen = true
	a.mergePath = `C:\repo\main.go`
	a.mergeTitle = `main.go`
	a.mergeOurs.SetText("package main\n")
	a.mergeTheirs.SetText("package main\n")
	a.mergeResult.SetText("<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\n")
	gtx := headlessContext(1400, 900)
	if d := a.mergeEditorOverlay(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("merge overlay size = %v", d.Size)
	}
}

func runMergeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestMergeEditorSaveIntegration(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	runMergeGit(t, repo, "init", "-b", "main")
	runMergeGit(t, repo, "config", "user.email", "test@example.com")
	runMergeGit(t, repo, "config", "user.name", "Lumen Test")
	path := filepath.Join(repo, "main.go")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base := "package main\n\nfunc main() { println(\"base\") }\n"
	write(base)
	runMergeGit(t, repo, "add", ".")
	runMergeGit(t, repo, "commit", "-m", "base")
	runMergeGit(t, repo, "checkout", "-b", "feature")
	write("package main\n\nfunc main() { println(\"feature\") }\n")
	runMergeGit(t, repo, "commit", "-am", "feature")
	runMergeGit(t, repo, "checkout", "main")
	write("package main\n\nfunc main() { println(\"main\") }\n")
	runMergeGit(t, repo, "commit", "-am", "main")
	cmd := exec.Command("git", "-C", repo, "merge", "feature")
	if err := cmd.Run(); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !hasConflictMarker(string(data)) {
		t.Fatal("fixture has no conflict markers")
	}

	a := newHeadlessApp()
	a.uiTasks = make(chan func(), 16)
	a.root = repo
	a.gitMu.Lock()
	a.gitRoot = repo
	a.gitMu.Unlock()
	// The merge save stages via the trust-gated git pipeline (A4); trust the
	// fixture repo so the integration test exercises the real staging path.
	a.trustGitRepo(repo)
	a.openMergeEditor(gitChange{Path: "main.go", Index: 'U', Worktree: 'U'})
	deadline := time.Now().Add(8 * time.Second)
	for !a.mergeOpen && time.Now().Before(deadline) {
		select {
		case fn := <-a.uiTasks:
			fn()
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !a.mergeOpen || !hasConflictMarker(a.mergeSource) {
		t.Fatalf("merge editor did not load: open=%v source=%d", a.mergeOpen, len(a.mergeSource))
	}
	a.applyMergeChoice("theirs")
	a.saveMergeEditor()

	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-a.uiTasks:
			fn()
		default:
			time.Sleep(5 * time.Millisecond)
		}
		if !a.mergeOpen && !a.mergeBusy {
			break
		}
	}
	if a.mergeOpen {
		t.Fatal("merge editor did not close after save")
	}
	resolved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if hasConflictMarker(string(resolved)) || !strings.Contains(string(resolved), "feature") {
		t.Fatalf("resolved file = %q", resolved)
	}
	status := runMergeGit(t, repo, "status", "--porcelain")
	if !strings.HasPrefix(status, "M ") {
		t.Fatalf("git status = %q, want a staged resolved file", status)
	}
}
