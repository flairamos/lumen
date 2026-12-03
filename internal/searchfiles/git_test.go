package searchfiles

import (
	"context"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func requireGit(t *testing.T) string {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	return gitPath
}

func runGit(t *testing.T, gitPath, root string, args ...string) {
	t.Helper()
	cmd := exec.Command(gitPath, append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestGitEngine(t *testing.T) {
	gitPath := requireGit(t)
	root := t.TempDir()
	runGit(t, gitPath, root, "init", "-q")
	writeTestFile(t, root, ".gitignore", "*.log\n")
	writeTestFile(t, root, "tracked.txt", "needle here\n")
	writeTestFile(t, root, "untracked.txt", "another needle\n")
	writeTestFile(t, root, "ignored.log", "needle\n")
	runGit(t, gitPath, root, "add", "tracked.txt", ".gitignore")

	res, used, err := searchGit(context.Background(), root, gitPath, "needle", Options{})
	if err != nil {
		t.Fatalf("searchGit: %v", err)
	}
	if !used {
		t.Fatal("searchGit did not detect the git work tree")
	}
	if res.Engine != engineGit {
		t.Fatalf("engine = %q, want %q", res.Engine, engineGit)
	}
	mustHitPaths(t, res, []string{"tracked.txt", "untracked.txt"})
}

func TestGitEngineSubdirectoryRoot(t *testing.T) {
	gitPath := requireGit(t)
	root := t.TempDir()
	runGit(t, gitPath, root, "init", "-q")
	writeTestFile(t, root, "root.txt", "needle\n")
	writeTestFile(t, root, "sub/.gitignore", "*.log\n")
	writeTestFile(t, root, "sub/tracked.txt", "needle\n")
	writeTestFile(t, root, "sub/ignored.log", "needle\n")
	runGit(t, gitPath, root, "add", "sub/tracked.txt", "sub/.gitignore")

	sub := filepath.Join(root, "sub")
	res, used, err := searchGit(context.Background(), sub, gitPath, "needle", Options{})
	if err != nil {
		t.Fatalf("searchGit: %v", err)
	}
	if !used {
		t.Fatal("searchGit did not detect the git work tree")
	}
	// Only files under the search root are reported, relative to that root.
	mustHitPaths(t, res, []string{"tracked.txt"})
}

func TestGitEngineMaxFilesTruncation(t *testing.T) {
	gitPath := requireGit(t)
	root := t.TempDir()
	runGit(t, gitPath, root, "init", "-q")
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		writeTestFile(t, root, name, "no match here\n")
	}
	writeTestFile(t, root, "e.txt", "needle\n")
	runGit(t, gitPath, root, "add", "a.txt", "b.txt", "c.txt", "d.txt", "e.txt")

	res, used, err := searchGit(context.Background(), root, gitPath, "needle", Options{MaxFiles: 2})
	if err != nil {
		t.Fatalf("searchGit: %v", err)
	}
	if !used {
		t.Fatal("searchGit did not detect the git work tree")
	}
	if len(res.Hits) != 0 || !res.Truncated {
		t.Fatalf("MaxFiles=2: len=%d truncated=%v, want 0/true", len(res.Hits), res.Truncated)
	}

	res, used, err = searchGit(context.Background(), root, gitPath, "needle", Options{MaxFiles: 10})
	if err != nil || !used {
		t.Fatalf("searchGit: used=%v err=%v", used, err)
	}
	mustHitPaths(t, res, []string{"e.txt"})
	if res.Truncated {
		t.Fatalf("unexpected truncation: %+v", res)
	}
}

func TestGitEngineOutsideRepository(t *testing.T) {
	gitPath := requireGit(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "needle\n")
	res, used, err := searchGit(context.Background(), root, gitPath, "needle", Options{})
	if err != nil {
		t.Fatalf("searchGit: %v", err)
	}
	if used {
		t.Fatalf("searchGit used the git engine outside a repository: %+v", res)
	}
}

func TestPublicSearchOnGitRepository(t *testing.T) {
	gitPath := requireGit(t)
	root := t.TempDir()
	runGit(t, gitPath, root, "init", "-q")
	writeTestFile(t, root, "tracked.txt", "needle\n")
	writeTestFile(t, root, "ignored.log", "needle\n")
	writeTestFile(t, root, ".gitignore", "*.log\n")
	runGit(t, gitPath, root, "add", "tracked.txt", ".gitignore")

	if hasRipgrep() {
		if got := EngineLabel(root, ""); got != engineRipgrep {
			t.Fatalf("EngineLabel = %q, want %q", got, engineRipgrep)
		}
	} else if got := EngineLabel(root, ""); got != engineGit {
		t.Fatalf("EngineLabel = %q, want %q", got, engineGit)
	}

	res, err := SearchWith(root, "needle", "", Options{})
	if err != nil {
		t.Fatalf("SearchWith: %v", err)
	}
	wantEngine := engineGit
	if hasRipgrep() {
		wantEngine = engineRipgrep
	}
	if res.Engine != wantEngine {
		t.Fatalf("engine = %q, want %q", res.Engine, wantEngine)
	}
	mustHitPaths(t, res, []string{"tracked.txt"})
}

func TestParseGitLsFiles(t *testing.T) {
	absPath := filepath.ToSlash(filepath.Join(string(filepath.Separator), "abs", "path"))
	out := []byte("a.txt\x00sub/b.txt\x00a.txt\x00../escape\x00" + absPath + "\x00\x00")
	got := parseGitLsFiles(out)
	want := []string{"a.txt", filepath.FromSlash("sub/b.txt")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseGitLsFiles = %q, want %q", got, want)
	}
}
