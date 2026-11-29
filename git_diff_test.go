package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUnifiedDiff(t *testing.T) {
	out := "diff --git a/main.go b/main.go\nindex 1234..5678 100644\n--- a/main.go\n+++ b/main.go\n@@ -1,2 +1,2 @@\n-old\n+new\n context\n"
	got := parseUnifiedDiff(out)
	if len(got) != 4 {
		t.Fatalf("lines = %d, want 4: %+v", len(got), got)
	}
	want := []struct {
		kind byte
		text string
	}{
		{'@', "@@ -1,2 +1,2 @@"}, {'-', "-old"}, {'+', "+new"}, {' ', " context"},
	}
	for i, w := range want {
		if got[i].Kind != w.kind || got[i].Text != w.text {
			t.Errorf("line %d = %+v, want %+v", i, got[i], w)
		}
	}
}

func TestParseUnifiedDiffKeepsHeaderLikeContent(t *testing.T) {
	// Inside a hunk a removed "-- foo" renders as "--- foo" and an added
	// "++ foo" as "+++ foo"; those must not be filtered as file headers.
	out := "diff --git a/x.go b/x.go\n" +
		"--- a/x.go\n" +
		"+++ b/x.go\n" +
		"@@ -1,4 +1,4 @@\n" +
		"--- this is removed content\n" +
		"+++ this is added content\n" +
		" context\n" +
		"--- also removed\n"
	got := parseUnifiedDiff(out)
	want := []struct {
		kind byte
		text string
	}{
		{'@', "@@ -1,4 +1,4 @@"},
		{'-', "--- this is removed content"},
		{'+', "+++ this is added content"},
		{' ', " context"},
		{'-', "--- also removed"},
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %d (%+v), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i].Kind != want[i].kind || got[i].Text != want[i].text {
			t.Errorf("line %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseUnifiedDiffMultipleFiles(t *testing.T) {
	// The second file's ---/+++ headers must still be skipped.
	out := "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n+++ b/a.go\n" +
		"@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git a/b.go b/b.go\n" +
		"--- a/b.go\n+++ b/b.go\n" +
		"@@ -1 +1 @@\n-c\n+d\n"
	got := parseUnifiedDiff(out)
	if len(got) != 6 {
		t.Fatalf("lines = %d, want 6: %+v", len(got), got)
	}
	for _, line := range got {
		if strings.HasPrefix(line.Text, "--- a/") || strings.HasPrefix(line.Text, "+++ b/") {
			t.Errorf("file header leaked into diff: %+v", line)
		}
	}
}

func TestDiffLooksBinary(t *testing.T) {
	if !diffLooksBinary("diff --git a/x.png b/x.png\nBinary files a/x.png and b/x.png differ\n") {
		t.Fatal("binary marker not detected")
	}
	if diffLooksBinary("@@ -1 +1 @@\n-a\n+b\n") {
		t.Fatal("text diff misdetected as binary")
	}
	// A removed line that mentions the marker is still text.
	if diffLooksBinary("@@ -1 +1 @@\n-Binary files a and b differ\n") {
		t.Fatal("diff content misdetected as binary")
	}
}

func TestWholeFileAddedLines(t *testing.T) {
	cases := []struct {
		name string
		data string
		ok   bool
		want []string
	}{
		{name: "text", data: "one\ntwo\n", ok: true, want: []string{"+one", "+two"}},
		{name: "no trailing newline", data: "one", ok: true, want: []string{"+one"}},
		{name: "crlf", data: "one\r\ntwo\r\n", ok: true, want: []string{"+one", "+two"}},
		{name: "unicode", data: "中文\n", ok: true, want: []string{"+中文"}},
		{name: "binary nul", data: "a\x00b", ok: false},
		{name: "invalid utf8", data: string([]byte{0xff, 0xfe, 0x41}), ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := wholeFileAddedLines([]byte(tc.data))
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !tc.ok {
				return
			}
			if len(got) != len(tc.want) {
				t.Fatalf("lines = %+v, want %v", got, tc.want)
			}
			for i, want := range tc.want {
				if got[i].Kind != '+' || got[i].Text != want {
					t.Errorf("line %d = %+v, want +%q", i, got[i], want)
				}
			}
		})
	}
}

func TestClipDiffLines(t *testing.T) {
	long := "+" + strings.Repeat("x", maxDiffLineRunes+10)
	got := clipDiffLines([]diffLine{{Kind: '+', Text: long}})
	if len(got) != 1 || !strings.Contains(got[0].Text, "行过长") {
		t.Fatalf("long line not clipped: %d lines", len(got))
	}
	if n := len([]rune(got[0].Text)); n > maxDiffLineRunes+30 {
		t.Fatalf("clipped line still %d runes", n)
	}

	many := make([]diffLine, maxGitDiffLines+5)
	for i := range many {
		many[i] = diffLine{Kind: ' ', Text: " x"}
	}
	got = clipDiffLines(many)
	if len(got) != maxGitDiffLines+1 {
		t.Fatalf("line cap = %d, want %d", len(got), maxGitDiffLines+1)
	}
	if !strings.Contains(got[len(got)-1].Text, "差异过大") {
		t.Fatalf("missing truncation note: %+v", got[len(got)-1])
	}
}

func TestPreviewUntrackedFileRefusesDirectoryAndBinary(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if lines, note := previewUntrackedFile(dir, "sub/"); len(lines) != 0 || note == "" {
		t.Fatalf("directory preview = %+v, %q; want a note", lines, note)
	}
	if lines, note := previewUntrackedFile(dir, "sub"); len(lines) != 0 || note == "" {
		t.Fatalf("directory (no slash) preview = %+v, %q; want a note", lines, note)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if lines, note := previewUntrackedFile(dir, "bin.dat"); len(lines) != 0 || !strings.Contains(note, "二进制") {
		t.Fatalf("binary preview = %+v, %q", lines, note)
	}
	if err := os.WriteFile(filepath.Join(dir, "中文.txt"), []byte("第一行\n第二行\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, note := previewUntrackedFile(dir, "中文.txt")
	if note != "" || len(lines) != 2 || lines[0].Text != "+第一行" {
		t.Fatalf("text preview = %+v, %q", lines, note)
	}
	if _, note := previewUntrackedFile(dir, "missing.txt"); note == "" {
		t.Fatal("missing file should produce a note")
	}
}

func TestDiffRenameNote(t *testing.T) {
	out := "diff --git a/old.txt b/new.txt\nsimilarity index 100%\nrename from old.txt\nrename to new.txt\n"
	if got := diffRenameNote(out); !strings.Contains(got, "old.txt → new.txt") {
		t.Fatalf("rename note = %q", got)
	}
	if got := diffRenameNote("@@ -1 +1 @@\n-a\n+b\n"); got != "" {
		t.Fatalf("content diff produced rename note %q", got)
	}
}

func TestBuildGitDiffLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "old\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")

	// Modified tracked text file: a normal diff.
	r.write("a.txt", "new\n")
	lines, note := buildGitDiff(r.dir, "a.txt", "", false)
	if note != "" || !diffHasLine(lines, "-old") || !diffHasLine(lines, "+new") {
		t.Fatalf("modified diff = %+v, note %q", lines, note)
	}

	// Untracked text file: synthesized whole-file diff.
	r.write("新 文件.txt", "hello\nworld\n")
	lines, note = buildGitDiff(r.dir, "新 文件.txt", "", false)
	if note != "" || len(lines) != 2 || lines[0].Text != "+hello" {
		t.Fatalf("untracked diff = %+v, note %q", lines, note)
	}

	// Untracked directory: never read as a file.
	if err := os.MkdirAll(filepath.Join(r.dir, "dir one"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "dir one", "f.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if lines, note = buildGitDiff(r.dir, "dir one/", "", false); len(lines) != 0 || !strings.Contains(note, "目录") {
		t.Fatalf("directory diff = %+v, note %q", lines, note)
	}

	// Tracked binary file with a modification: git reports only a binary
	// marker, so no text must be synthesized.
	bin := []byte("PNG\x00\x01\x02binary")
	if err := os.WriteFile(filepath.Join(r.dir, "img.dat"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	r.run("add", "img.dat")
	r.run("commit", "-qm", "binary")
	if err := os.WriteFile(filepath.Join(r.dir, "img.dat"), append(bin, 'x'), 0o644); err != nil {
		t.Fatal(err)
	}
	if lines, note = buildGitDiff(r.dir, "img.dat", "", false); len(lines) != 0 || !strings.Contains(note, "二进制") {
		t.Fatalf("binary diff = %+v, note %q", lines, note)
	}

	// Staged rename diff uses both paths so git renders a rename. A pure rename
	// has no hunks, so it is reported as a note instead of "没有差异".
	r.run("add", "-A")
	r.run("commit", "-qm", "staged")
	if err := os.Rename(filepath.Join(r.dir, "a.txt"), filepath.Join(r.dir, "renamed 中文.txt")); err != nil {
		t.Fatal(err)
	}
	r.run("add", "-A")
	if _, note = buildGitDiff(r.dir, "renamed 中文.txt", "a.txt", true); !strings.Contains(note, "重命名") {
		t.Fatalf("pure rename note = %q", note)
	}
	// Now change the content so the rename carries hunks.
	r.write("renamed 中文.txt", "new\nchanged\n")
	r.run("add", "-A")
	lines, note = buildGitDiff(r.dir, "renamed 中文.txt", "a.txt", true)
	if note != "" || len(lines) == 0 {
		t.Fatalf("rename diff = %+v, note %q", lines, note)
	}
}

// TestBuildGitDiffLiteralPaths guards literal pathspecs: "a[1].txt" must be
// resolved as that file, not as the glob that also matches "a1.txt".
func TestBuildGitDiffLiteralPaths(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a1.txt", "decoy\n")
	r.write("a[1].txt", "bracket\n")
	r.write("b1.txt", "sibling\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a[1].txt", "bracket changed\n")
	r.write("b[1].txt", "new bracket\n")

	lines, note := buildGitDiff(r.dir, "a[1].txt", "", false)
	if note != "" || !diffHasLine(lines, "-bracket") || !diffHasLine(lines, "+bracket changed") {
		t.Fatalf("bracket diff = %+v, note %q", lines, note)
	}
	// An untracked bracket name must not inherit its sibling's tracked status,
	// otherwise the whole-file preview is skipped.
	lines, note = buildGitDiff(r.dir, "b[1].txt", "", false)
	if note != "" || len(lines) == 0 || lines[0].Text != "+new bracket" {
		t.Fatalf("untracked bracket preview = %+v, note %q", lines, note)
	}
}

func diffHasLine(lines []diffLine, text string) bool {
	for _, line := range lines {
		if line.Text == text {
			return true
		}
	}
	return false
}
