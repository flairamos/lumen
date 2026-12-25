package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseHunkHeader(t *testing.T) {
	cases := []struct {
		line                                   string
		oldStart, oldCount, newStart, newCount int
		ok                                     bool
	}{
		{"@@ -1,2 +1,2 @@", 1, 2, 1, 2, true},
		{"@@ -5 +7 @@ func main()", 5, 1, 7, 1, true},
		{"@@ -0,0 +1,12 @@", 0, 0, 1, 12, true},
		{"@@ -12,0 +20,3 @@", 12, 0, 20, 3, true},
		{"@@ not a hunk @@", 0, 0, 0, 0, false},
		{"@@ -1 +x @@", 0, 0, 0, 0, false},
		{"not a hunk", 0, 0, 0, 0, false},
	}
	for _, tc := range cases {
		os, oc, ns, nc, ok := parseHunkHeader(tc.line)
		if ok != tc.ok {
			t.Errorf("%q ok = %v, want %v", tc.line, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if os != tc.oldStart || oc != tc.oldCount || ns != tc.newStart || nc != tc.newCount {
			t.Errorf("%q parsed = %d,%d %d,%d, want %d,%d %d,%d",
				tc.line, os, oc, ns, nc, tc.oldStart, tc.oldCount, tc.newStart, tc.newCount)
		}
	}
}

func TestParseDiffPatchHunks(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/main.go b/main.go",
		"index 1111111..2222222 100644",
		"--- a/main.go",
		"+++ b/main.go",
		"@@ -1,3 +1,3 @@",
		" package main",
		"-func old() {}",
		"+func new() {}",
		" ",
		"@@ -10,3 +10,4 @@",
		" func keep() {}",
		"+func added() {}",
		" ",
		" ",
		"diff --git a/new.txt b/new.txt",
		"new file mode 100644",
		"index 0000000..3333333",
		"--- /dev/null",
		"+++ b/new.txt",
		"@@ -0,0 +1,2 @@",
		"+hello",
		"+world",
		"",
	}, "\n")
	hunks := parseDiffPatchHunks(raw)
	if len(hunks) != 3 {
		t.Fatalf("hunks = %d, want 3: %+v", len(hunks), hunks)
	}
	if !hunks[0].Complete || hunks[0].IsNewFile {
		t.Fatalf("first hunk = %+v", hunks[0])
	}
	if hunks[0].OldStart != 1 || hunks[0].OldCount != 3 || hunks[0].NewCount != 3 {
		t.Fatalf("first counts = %+v", hunks[0])
	}
	if got := strings.Join(hunks[0].SectionHeader, "|"); !strings.Contains(got, "diff --git a/main.go") ||
		!strings.Contains(got, "+++ b/main.go") {
		t.Fatalf("first section header = %q", got)
	}
	if len(hunks[0].Lines) != 4 {
		t.Fatalf("first hunk lines = %+v", hunks[0].Lines)
	}
	if !hunks[2].Complete || !hunks[2].IsNewFile {
		t.Fatalf("new-file hunk = %+v", hunks[2])
	}
	if got := strings.Join(hunks[2].SectionHeader, "|"); !strings.Contains(got, "new file mode 100644") {
		t.Fatalf("new-file header not preserved: %q", got)
	}
	patch := buildHunkPatch(hunks[1])
	for _, want := range []string{"diff --git a/main.go b/main.go", "@@ -10,3 +10,4 @@", "+func added() {}"} {
		if !strings.Contains(patch, want) {
			t.Fatalf("patch missing %q:\n%s", want, patch)
		}
	}
}

func TestParseDiffPatchHunksIncomplete(t *testing.T) {
	// A truncated diff (the 4 MB cap cuts the trailing newline) must not offer
	// the hunk for staging.
	raw := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n a\n-b\n"
	hunks := parseDiffPatchHunks(raw)
	if len(hunks) != 1 || hunks[0].Complete {
		t.Fatalf("incomplete hunk = %+v", hunks)
	}
}

func TestParseDiffPatchHunksNoNewlineMarker(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/f.txt b/f.txt",
		"--- a/f.txt",
		"+++ b/f.txt",
		"@@ -1 +1 @@",
		"-old",
		"\\ No newline at end of file",
		"+new",
		"\\ No newline at end of file",
	}, "\n")
	hunks := parseDiffPatchHunks(raw)
	if len(hunks) != 1 || !hunks[0].Complete {
		t.Fatalf("hunks = %+v", hunks)
	}
	patch := buildHunkPatch(hunks[0])
	if !strings.Contains(patch, "\\ No newline at end of file") {
		t.Fatalf("marker lost:\n%s", patch)
	}
}

// TestHunkStageAndDiscardLive proves the hunk patch really stages or discards
// only the selected block, leaving the other change untouched.
func TestHunkStageAndDiscardLive(t *testing.T) {
	r := newLiveGitRepo(t)
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, "line "+itoa(i))
	}
	r.write("f.txt", strings.Join(lines, "\n")+"\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")

	// Two changes far enough apart to land in separate -U3 hunks.
	lines[2] = "line 2 changed"
	lines[24] = "line 24 changed"
	r.write("f.txt", strings.Join(lines, "\n")+"\n")

	out, err := loadGitDiff(r.dir, []string{"f.txt"}, false)
	if err != nil {
		t.Fatalf("loadGitDiff: %v", err)
	}
	hunks := parseDiffPatchHunks(out)
	if len(hunks) != 2 {
		t.Fatalf("hunks = %d, want 2:\n%s", len(hunks), out)
	}
	if !hunks[0].Complete || !hunks[1].Complete {
		t.Fatalf("hunks incomplete: %+v", hunks)
	}

	// Stage only the first hunk.
	if _, err := runGitStdinTimeout(r.dir, 15*time.Second, buildHunkPatch(hunks[0]), "apply", "--cached", "-"); err != nil {
		t.Fatalf("stage hunk: %v\n%s", err, buildHunkPatch(hunks[0]))
	}
	staged, err := loadGitDiff(r.dir, []string{"f.txt"}, true)
	if err != nil {
		t.Fatalf("load staged diff: %v", err)
	}
	if !strings.Contains(staged, "line 2 changed") {
		t.Fatalf("staged diff missing the first hunk:\n%s", staged)
	}
	if strings.Contains(staged, "line 24 changed") {
		t.Fatalf("staged diff includes the second hunk:\n%s", staged)
	}
	unstaged, err := loadGitDiff(r.dir, []string{"f.txt"}, false)
	if err != nil {
		t.Fatalf("working diff: %v", err)
	}
	if strings.Contains(unstaged, "line 2 changed") || !strings.Contains(unstaged, "line 24 changed") {
		t.Fatalf("working diff should only hold the second hunk:\n%s", unstaged)
	}

	// Discard the remaining working-tree hunk by reverse-applying its patch.
	remaining := parseDiffPatchHunks(unstaged)
	if len(remaining) != 1 || !remaining[0].Complete {
		t.Fatalf("remaining hunks = %+v", remaining)
	}
	if _, err := runGitStdinTimeout(r.dir, 15*time.Second, buildHunkPatch(remaining[0]), "apply", "-R", "-"); err != nil {
		t.Fatalf("discard hunk: %v", err)
	}
	got, err := readFileString(r.dir, "f.txt")
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if !strings.Contains(got, "line 2 changed") || strings.Contains(got, "line 24 changed") {
		t.Fatalf("discard result wrong:\n%s", got)
	}
}

// TestHunkPathsWithSpacesLive guards the header copy: a path with spaces must
// survive parse+build and still apply.
func TestHunkPathsWithSpacesLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a b.txt", "one\ntwo\nthree\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a b.txt", "one changed\ntwo\nthree\n")
	out, err := loadGitDiff(r.dir, []string{"a b.txt"}, false)
	if err != nil {
		t.Fatalf("loadGitDiff: %v", err)
	}
	hunks := parseDiffPatchHunks(out)
	if len(hunks) != 1 || !hunks[0].Complete {
		t.Fatalf("hunks = %+v (raw %q)", hunks, out)
	}
	if _, err := runGitStdinTimeout(r.dir, 15*time.Second, buildHunkPatch(hunks[0]), "apply", "--cached", "-"); err != nil {
		t.Fatalf("apply spaced path: %v", err)
	}
	staged, err := runGitTimeout(r.dir, 8*time.Second, "--literal-pathspecs", "diff", "--cached", "--name-only")
	if err != nil || !strings.Contains(staged, "a b.txt") {
		t.Fatalf("staged paths = %q, err %v", staged, err)
	}
}

// readFileString reads a repository-relative file from the working tree for the
// live tests.
func readFileString(root, rel string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	return string(data), err
}
