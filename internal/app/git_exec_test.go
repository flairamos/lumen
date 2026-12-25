package app

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A repository (or user) without any configured filters makes `git config
// --get-regexp` exit 1 with no output. That is not an enumeration failure:
// gitArgs must keep working, and the wrapped error must still expose the exit
// code to gitExitCode.
func TestGitFilterEnumerationNoMatchesIsEmpty(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	empty := filepath.Join(t.TempDir(), "empty-gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_SYSTEM", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	setTrustedGitRepos(nil)

	overrides, err := enumerateFilterOverrides(dir)
	if err != nil || len(overrides) != 0 {
		t.Fatalf("enumerateFilterOverrides = (%v, %v), want (none, nil)", overrides, err)
	}
	if full, err := gitArgs(dir, "status", "--porcelain"); err != nil {
		t.Fatalf("gitArgs without filters failed: %v", err)
	} else if len(full) == 0 {
		t.Fatal("gitArgs returned an empty command")
	}

	_, err = runGitTimeout(dir, 5*time.Second, "config", "--get-regexp", "^lumen-no-such-key$")
	if err == nil || !gitExitCode(err, 1) {
		t.Fatalf("missing config error = %v, want exit code 1 preserved", err)
	}
}
