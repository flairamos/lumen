package main

import "testing"

func TestParseGitStatus(t *testing.T) {
	out := "## main...origin/main [ahead 1, behind 2]\n" +
		" M a.go\n" +
		"M  b.go\n" +
		"?? c.txt\n"
	branch, ahead, behind, changes := parseGitStatus(out)
	if branch != "main" || ahead != 1 || behind != 2 {
		t.Fatalf("header = %q %d/%d", branch, ahead, behind)
	}
	if len(changes) != 3 {
		t.Fatalf("changes = %d", len(changes))
	}
	byPath := map[string]gitChange{}
	for _, ch := range changes {
		byPath[ch.Path] = ch
	}
	if byPath["a.go"].Staged() || !byPath["a.go"].Unstaged() {
		t.Fatalf("a.go staged=%v unstaged=%v", byPath["a.go"].Staged(), byPath["a.go"].Unstaged())
	}
	if !byPath["b.go"].Staged() || byPath["b.go"].Unstaged() {
		t.Fatalf("b.go staged=%v unstaged=%v", byPath["b.go"].Staged(), byPath["b.go"].Unstaged())
	}
	if byPath["c.txt"].Code() != "??" || !byPath["c.txt"].Unstaged() {
		t.Fatalf("c.txt = %q", byPath["c.txt"].Code())
	}
}

func TestParseGitStatusUnbornAndTrack(t *testing.T) {
	out := "## No commits yet on master\n?? first.go\n"
	branch, _, _, changes := parseGitStatus(out)
	if branch != "master" || len(changes) != 1 || changes[0].Path != "first.go" {
		t.Fatalf("branch=%q changes=%v", branch, changes)
	}
	if ahead, behind := parseBranchTrack("[ahead 3, behind 4]"); ahead != 3 || behind != 4 {
		t.Fatalf("track = %d/%d", ahead, behind)
	}
}
