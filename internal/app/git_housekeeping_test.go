package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureLocalGitExcludes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	if !ensureLocalGitExcludes(dir) {
		t.Fatal("first call did not change the exclude file")
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range localExcludePatterns {
		if !strings.Contains(string(data), pattern) {
			t.Errorf("exclude file missing %q:\n%s", pattern, data)
		}
	}
	if ensureLocalGitExcludes(dir) {
		t.Fatal("second call rewrote an already complete exclude file")
	}
}
