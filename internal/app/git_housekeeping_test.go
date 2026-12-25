package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureLocalGitExcludes(t *testing.T) {
	repo := newLiveGitRepo(t)
	dir := repo.dir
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
