package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTrustKeyCanonicalizesExistingPaths(t *testing.T) {
	dir := t.TempDir()
	want := trustKey(dir)
	if want == "" {
		t.Fatal("empty trust key for a temp directory")
	}
	if got := trustKey(filepath.ToSlash(dir) + "/"); got != want {
		t.Fatalf("slashed trailing path key = %q, want %q", got, want)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(wd, dir); err == nil {
		if got := trustKey(rel); got != want {
			t.Fatalf("relative path key = %q, want %q", got, want)
		}
	}
	if runtime.GOOS == "windows" {
		if got := trustKey(strings.ToUpper(dir)); got != want {
			t.Fatalf("upper-case Windows path key = %q, want %q", got, want)
		}
	}
	link := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(dir, link); err == nil {
		if got := trustKey(link); got != want {
			t.Fatalf("symlink path key = %q, want %q", got, want)
		}
	}
}
