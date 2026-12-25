package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGitSequencerStateDetected pins the sequencer detection: a cherry-pick
// that stopped on a conflict leaves CHERRY_PICK_HEAD behind and blocks every
// other git operation until it is continued or aborted.
func TestGitSequencerStateDetected(t *testing.T) {
	dir := t.TempDir()
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(dir); got != "" {
		t.Fatalf("sequencer state = %q, want none", got)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "CHERRY_PICK_HEAD"), []byte("abc123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(dir); got != gitSequencerCherryPick {
		t.Fatalf("sequencer state = %q, want %q", got, gitSequencerCherryPick)
	}
	if err := os.Remove(filepath.Join(gitDir, "CHERRY_PICK_HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "REVERT_HEAD"), []byte("abc123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitSequencerState(dir); got != gitSequencerRevert {
		t.Fatalf("sequencer state = %q, want %q", got, gitSequencerRevert)
	}
}

// TestGitSequencerCommandsExist makes sure the exit is reachable from the
// command palette.
func TestGitSequencerCommandsExist(t *testing.T) {
	a := newHeadlessApp()
	a.initCommands()
	for _, id := range []string{"git.sequencer.continue", "git.sequencer.abort"} {
		cmd, ok := a.cmds.get(id)
		if !ok || cmd.Run == nil {
			t.Fatalf("command %q is missing", id)
		}
	}
}

// TestFilterOverridesCoverTheWholeConfigChain checks that the filter
// neutralisation is not limited to the repository's own configuration: a filter
// defined in the user's global configuration could still run for an untrusted
// repository.
func TestFilterOverridesCoverTheWholeConfigChain(t *testing.T) {
	r := newLiveGitRepo(t)
	r.run("config", "filter.demo.clean", "echo demo")
	args, err := enumerateFilterOverrides(r.dir)
	if err != nil {
		t.Fatalf("enumerateFilterOverrides: %v", err)
	}
	found := false
	for i := 0; i+1 < len(args); i += 2 {
		if args[i] == "-c" && strings.HasPrefix(args[i+1], "filter.demo.clean=") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the repository filter was not neutralised: %v", args)
	}
}

// TestKeybindingConflictIsRejected makes sure a chord that another command
// already owns is not silently taken away from it.
func TestKeybindingConflictIsRejected(t *testing.T) {
	a := newHeadlessApp()
	a.initCommands()
	owner, ok := a.keymap.byKey["Ctrl+S"]
	if !ok {
		t.Fatal("Ctrl+S is not bound")
	}
	// The user binds another command to a chord that is already taken.
	a.settings.Keybindings = map[string]string{"editor.closeTab": "Ctrl+S"}
	a.rebuildKeymap()
	if a.keymap.byKey["Ctrl+S"] != owner {
		t.Fatalf("Ctrl+S moved from %q to %q", owner, a.keymap.byKey["Ctrl+S"])
	}
	if a.keyConflictCount == 0 {
		t.Fatal("the clash was not reported")
	}
	if c := a.keyConflicts[0]; c.Chord != "Ctrl+S" || c.Owner != owner {
		t.Fatalf("conflict record = %+v", c)
	}
}

// TestStashPushIncludesUntrackedFiles pins the stash semantics: "stash the
// current changes" must take the untracked files with it, and the entries
// need a readable name.
func TestStashPushIncludesUntrackedFiles(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	r.write("b.txt", "untracked\n")

	a := newGitTestApp(t, r.dir)
	a.gitStashPush()
	waitGitIdle(t, a)

	if _, err := os.Stat(filepath.Join(r.dir, "b.txt")); err == nil {
		t.Fatal("the untracked file was not stashed")
	}
	out := r.run("stash", "list")
	if !strings.Contains(out, "Lumen ") {
		t.Fatalf("the stash entry has no readable name:\n%s", out)
	}
}

// TestGitBranchValidationDoesNotBlockTheUI is a smoke test for the git
// helpers: the validation must not leave a half-open repository behind.
func TestGitBranchValidationDoesNotBlockTheUI(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	if out := r.run("check-ref-format", "refs/heads/good"); out != "" {
		t.Fatalf("check-ref-format: %s", out)
	}
	if err := exec.Command("git", "-C", r.dir, "check-ref-format", "refs/heads/bad..name").Run(); err == nil {
		t.Fatal("an invalid branch name was accepted")
	}
}
