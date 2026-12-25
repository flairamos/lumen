package app

import (
	"strings"
	"testing"
	"time"
)

func TestParseGitStashList(t *testing.T) {
	out := strings.Join([]string{
		"stash@{0}\x1fWIP on main: 1234abc fix the parser\x1f2024-05-01 10:00:00 +0800",
		"stash@{1}\x1fOn feature/login: custom message\x1f2024-04-30 09:00:00 +0800",
		"stash@{2}\x1fWIP on 中文分支: 5678def 修复\x1f2024-04-29 08:00:00 +0800",
		"stash@{3}\x1fweird subject without prefix\x1f2024-04-28 08:00:00 +0800",
		"",
	}, "\n")
	got := parseGitStashList(out)
	if len(got) != 4 {
		t.Fatalf("entries = %d: %+v", len(got), got)
	}
	if got[0].Ref != "stash@{0}" || got[0].Branch != "main" || got[0].Date == "" {
		t.Fatalf("entry 0 = %+v", got[0])
	}
	if got[1].Branch != "feature/login" {
		t.Fatalf("entry 1 branch = %q", got[1].Branch)
	}
	if got[2].Branch != "中文分支" {
		t.Fatalf("entry 2 branch = %q", got[2].Branch)
	}
	if got[3].Branch != "" || got[3].message() == "" {
		t.Fatalf("entry 3 = %+v", got[3])
	}
}

func TestValidStashRef(t *testing.T) {
	ok := []string{"stash@{0}", "stash@{12}", "stash@{999}"}
	for _, ref := range ok {
		if !validStashRef(ref) {
			t.Errorf("%q rejected", ref)
		}
	}
	bad := []string{"", "stash@{}", "stash@{x}", "stash@{-1}", "--force", "stash@{0}x", "STASH@{0}"}
	for _, ref := range bad {
		if validStashRef(ref) {
			t.Errorf("%q accepted", ref)
		}
	}
}

func TestStashMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	if got := a.gitStashMenuEntries(); got != nil {
		t.Fatalf("empty stash menu = %+v", got)
	}
	a.gitStashMenuVal = gitStashEntry{Ref: "stash@{2}", Subject: "WIP on main: abc msg", Branch: "main"}
	labels := ""
	for _, e := range a.gitStashMenuEntries() {
		labels += e.label + "|"
	}
	if !containsAll(labels, "应用", "弹出", "从贮藏创建分支", "复制贮藏引用", "丢弃贮藏") {
		t.Fatalf("stash menu = %q", labels)
	}
	if got := stashBranchSuggestion(a.gitStashMenuVal); got != "main-stash" {
		t.Fatalf("branch suggestion = %q", got)
	}
}

func TestSplitCommitMessage(t *testing.T) {
	cases := []struct {
		raw, subject, body string
	}{
		{"subject only\n", "subject only", ""},
		{"subject\n\nbody line 1\nbody line 2\n", "subject", "body line 1\nbody line 2"},
		{"subject\r\n\r\nbody\r\n", "subject", "body"},
		{"  \n\n", "", ""},
	}
	for _, tc := range cases {
		subject, body := splitCommitMessage(tc.raw)
		if subject != tc.subject || body != tc.body {
			t.Errorf("split(%q) = (%q, %q), want (%q, %q)", tc.raw, subject, body, tc.subject, tc.body)
		}
	}
}

func TestGitPushNeedsForce(t *testing.T) {
	force := []string{
		"fatal: 推送失败\n! [rejected]        main -> main (non-fast-forward)",
		"! [rejected] main -> main (fetch first)",
		"! [rejected] main -> main (stale info)",
		"Updates were rejected because the remote contains work",
	}
	for _, msg := range force {
		if !gitPushNeedsForce(newTestError(msg)) {
			t.Errorf("%q not detected as force push", msg)
		}
	}
	if gitPushNeedsForce(nil) {
		t.Fatal("nil error reported as force push")
	}
	if gitPushNeedsForce(newTestError("fatal: Authentication failed")) {
		t.Fatal("auth failure reported as force push")
	}
	// A hook rejection is not a non-fast-forward: forcing would not help.
	if gitPushNeedsForce(newTestError("! [remote rejected] main -> main (pre-receive hook declined)")) {
		t.Fatal("hook rejection reported as force push")
	}
	if !strings.Contains(forcePushConfirmMessage(3), "3") {
		t.Fatalf("confirm message lost the overwrite count: %q", forcePushConfirmMessage(3))
	}
	if strings.Contains(forcePushConfirmMessage(0), "--force ") {
		t.Fatalf("confirm message mentions plain --force")
	}
}

func TestGitStashLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a.txt", "one changed\n")

	// Same command the panel uses; a tab indents the untracked file for the
	// second stash so the entries remain distinguishable in reflog subjects.
	if _, err := runGitTimeout(r.dir, 20*time.Second, "stash", "push"); err != nil {
		t.Fatalf("stash push: %v", err)
	}
	entries, err := loadGitStashList(r.dir)
	if err != nil {
		t.Fatalf("stash list: %v", err)
	}
	if len(entries) != 1 || !validStashRef(entries[0].Ref) {
		t.Fatalf("stash list = %+v", entries)
	}
	if entries[0].Branch != "main" {
		t.Fatalf("stash branch = %q, want main (subject %q)", entries[0].Branch, entries[0].Subject)
	}
	if _, err := runGitTimeout(r.dir, 20*time.Second, "stash", "apply", entries[0].Ref); err != nil {
		t.Fatalf("stash apply: %v", err)
	}
	entries, err = loadGitStashList(r.dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("apply must keep the stash: %+v, err %v", entries, err)
	}
	// Applying left the changes in the working tree; pop would refuse to
	// overwrite them. Reset the file first, exactly like a user would.
	if _, err := runGitTimeout(r.dir, 20*time.Second, "restore", "--worktree", "--", "a.txt"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := runGitTimeout(r.dir, 20*time.Second, "stash", "pop", entries[0].Ref); err != nil {
		t.Fatalf("stash pop: %v", err)
	}
	entries, err = loadGitStashList(r.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("pop must remove the stash: %+v, err %v", entries, err)
	}
}

// newTestError is a tiny error implementation for pure detection tests.
type testError string

func (e testError) Error() string { return string(e) }

func newTestError(msg string) error { return testError(msg) }
