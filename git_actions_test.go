package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitUnstagePathsIncludesRenameSource(t *testing.T) {
	got := gitUnstagePaths("new name.txt", "old name.txt")
	if len(got) != 2 || got[0] != "new name.txt" || got[1] != "old name.txt" {
		t.Fatalf("rename paths = %v", got)
	}
	if got := gitUnstagePaths("a.txt", ""); len(got) != 1 || got[0] != "a.txt" {
		t.Fatalf("plain paths = %v", got)
	}
	if got := gitUnstagePaths("same.txt", "same.txt"); len(got) != 1 {
		t.Fatalf("duplicate path = %v", got)
	}
}

// TestGitPushRepoUsesConfiguredRemote covers requirement 11: a branch without
// an upstream must be pushed with -u to the remote git actually knows about,
// not to a hardcoded "origin".
func TestGitPushRepoUsesConfiguredRemote(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "a\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")

	bare := filepath.Join(t.TempDir(), "upstream.git")
	initBare := exec.Command("git", "init", "--bare", "-q", bare)
	initBare.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := initBare.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	r.run("remote", "add", "upstream", filepath.ToSlash(bare))

	if err := gitPushRepo(r.dir, "main"); err != nil {
		t.Fatalf("push without upstream: %v", err)
	}
	upstream := strings.TrimSpace(r.run("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"))
	if upstream != "upstream/main" {
		t.Fatalf("upstream = %q, want upstream/main", upstream)
	}
	// A second push now takes the plain `git push` path and must still work.
	if err := gitPushRepo(r.dir, "main"); err != nil {
		t.Fatalf("push with upstream: %v", err)
	}
}
