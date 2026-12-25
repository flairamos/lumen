package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const blameTestHashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const blameTestHashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const blameTestZero = "0000000000000000000000000000000000000000"

// blamePorcelainEntry renders one --line-porcelain entry the way git does.
func blamePorcelainEntry(hash string, line int, author, summary, content string) string {
	return strings.Join([]string{
		hash + " 1 " + itoa(line) + " 1",
		"author " + author,
		"author-mail <" + strings.ToLower(author) + "@example.com>",
		"author-time 1700000000",
		"author-tz +0800",
		"summary " + summary,
		"filename f.go",
		"\t" + content,
		"",
	}, "\n")
}

func TestParseGitBlamePorcelain(t *testing.T) {
	out := blamePorcelainEntry(blameTestHashA, 1, "Alice", "first commit", "line one") +
		blamePorcelainEntry(blameTestHashB, 2, "Bob", "second commit", "line two") +
		blamePorcelainEntry(blameTestZero, 3, "Not Committed Yet", "Version of f.go from HEAD", "work in progress")
	rows := parseGitBlamePorcelain(out)
	if len(rows) != 3 {
		t.Fatalf("rows = %d: %+v", len(rows), rows)
	}
	if rows[0].Line != 1 || rows[0].Hash != blameTestHashA || rows[0].Short != "aaaaaaaa" {
		t.Fatalf("row 0 = %+v", rows[0])
	}
	if rows[0].Author != "Alice" || rows[0].Summary != "first commit" || rows[0].Text != "line one" {
		t.Fatalf("row 0 metadata = %+v", rows[0])
	}
	if rows[0].Date.IsZero() {
		t.Fatalf("row 0 date not parsed: %+v", rows[0])
	}
	if rows[1].Line != 2 || rows[1].Short != "bbbbbbbb" || rows[1].Text != "line two" {
		t.Fatalf("row 1 = %+v", rows[1])
	}
	if !rows[2].Uncommitted || rows[2].Hash != "" || rows[2].Text != "work in progress" || rows[2].Line != 3 {
		t.Fatalf("row 2 = %+v", rows[2])
	}
}

// TestParseGitBlamePorcelainContentEdgeCases covers tab content: an empty
// source line is "\t" and a source line starting with a tab keeps its tab.
func TestParseGitBlamePorcelainContentEdgeCases(t *testing.T) {
	out := blamePorcelainEntry(blameTestHashA, 1, "Alice", "s", "") +
		blamePorcelainEntry(blameTestHashA, 2, "Alice", "s", "\tindented")
	rows := parseGitBlamePorcelain(out)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Text != "" || rows[1].Text != "\tindented" {
		t.Fatalf("text = %q / %q", rows[0].Text, rows[1].Text)
	}
}

// TestParseGitBlamePorcelainBoundaryHash covers the '^' prefix older git
// versions print for boundary commits.
func TestParseGitBlamePorcelainBoundaryHash(t *testing.T) {
	out := "^" + blameTestHashA + " 1 7 1\nauthor A\nsummary s\n\n\troot line\n"
	rows := parseGitBlamePorcelain(out)
	if len(rows) != 1 || rows[0].Short != "aaaaaaaa" || rows[0].Line != 7 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestCountFileLines(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		content string
		cap     int
		want    int
	}{
		{"", 10, 0},
		{"a\n", 10, 1},
		{"a\nb\nc\n", 10, 3},
		{"a\nb", 10, 2},
		{"a\nb\nc\nd\n", 2, 2},
	}
	for i, tc := range cases {
		path := write("f"+itoa(i)+".txt", tc.content)
		got, err := countFileLines(path, tc.cap)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if got != tc.want {
			t.Fatalf("case %d: lines = %d, want %d", i, got, tc.want)
		}
	}
	if _, err := countFileLines(filepath.Join(dir, "missing.txt"), 10); err == nil {
		t.Fatal("missing file did not error")
	}
}

func TestLoadGitFileBlameLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("f.txt", "one\ntwo\nthree\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	second := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	// A working-tree change must show up as "not committed yet" for that line.
	r.write("f.txt", "one\nTWO changed\nthree\n")

	full := filepath.Join(r.dir, "f.txt")
	rows, truncated, err := loadGitFileBlame(r.dir, full, "f.txt", 0)
	if err != nil {
		t.Fatalf("loadGitFileBlame: %v", err)
	}
	if truncated || len(rows) != 3 {
		t.Fatalf("rows = %d truncated=%v", len(rows), truncated)
	}
	if rows[1].Text != "TWO changed" || !rows[1].Uncommitted {
		t.Fatalf("changed row = %+v", rows[1])
	}
	if rows[0].Hash != second || rows[0].Uncommitted {
		t.Fatalf("committed row = %+v", rows[0])
	}

	// maxLines caps the result and reports truncation honestly.
	rows, truncated, err = loadGitFileBlame(r.dir, full, "f.txt", 2)
	if err != nil {
		t.Fatalf("capped load: %v", err)
	}
	if len(rows) != 2 || !truncated {
		t.Fatalf("capped rows = %d truncated=%v", len(rows), truncated)
	}
}

func TestLoadGitFileBlameEmptyFileLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("empty.txt", "")
	r.run("add", "-A")
	r.run("commit", "-qm", "empty")
	rows, truncated, err := loadGitFileBlame(r.dir, filepath.Join(r.dir, "empty.txt"), "empty.txt", 0)
	if err != nil || len(rows) != 0 || truncated {
		t.Fatalf("empty blame = %+v truncated=%v err=%v", rows, truncated, err)
	}
}

func TestBlameOverlayLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.showBlame = true
	a.blameTitle = "文件 Blame · f.go"
	a.blameRows = []gitBlameLine{
		{Line: 1, Hash: blameTestHashA, Short: "aaaaaaaa", Author: "Alice", Text: "package main"},
		{Line: 2, Short: "未提交", Author: "Not Committed Yet", Text: "// work in progress", Uncommitted: true},
	}
	gtx := headlessContext(1100, 780)
	if d := a.blameOverlay(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("blame overlay size = %v", d.Size)
	}
	a.blameLoading = true
	a.blameRows = nil
	gtx = headlessContext(1100, 780)
	if d := a.blameOverlay(gtx); d.Size.X <= 0 {
		t.Fatalf("loading blame overlay size = %v", d.Size)
	}
}
