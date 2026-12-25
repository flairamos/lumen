package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestForcePushDetectionAndLeaseLive covers S3 end to end: a rejected push is
// classified as force-needed, the overwrite count is read from the upstream,
// and --force-with-lease succeeds without ever using plain --force.
func TestForcePushDetectionAndLeaseLive(t *testing.T) {
	r := newLiveGitRepo(t)
	bare := filepath.Join(t.TempDir(), "upstream.git")
	initBare := exec.Command("git", "init", "--bare", "-q", bare)
	initBare.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := initBare.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	r.write("a.txt", "base\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "base")
	r.run("remote", "add", "origin", filepath.ToSlash(bare))
	if err := gitPushRepo(r.dir, "main"); err != nil {
		t.Fatalf("initial push: %v", err)
	}

	// Local and remote diverge: remote gets "remote", local rewinds and writes
	// "local".
	r.write("a.txt", "remote\n")
	r.run("commit", "-qam", "remote")
	if err := gitPushRepo(r.dir, "main"); err != nil {
		t.Fatalf("second push: %v", err)
	}
	r.run("reset", "--hard", "HEAD~1")
	r.write("a.txt", "local\n")
	r.run("commit", "-qam", "local")

	err := gitPushRepo(r.dir, "main")
	if err == nil {
		t.Fatal("diverged push unexpectedly succeeded")
	}
	if !gitPushNeedsForce(err) {
		t.Fatalf("rejection not classified as force-needed: %v", err)
	}
	if behind := gitRemoteAheadCount(r.dir); behind != 1 {
		t.Fatalf("overwrite count = %d, want 1", behind)
	}

	// Force-with-lease pushes the local history over the remote.
	if err := gitPushForceRepo(r.dir, "main"); err != nil {
		t.Fatalf("force-with-lease push: %v", err)
	}
	remoteLog := exec.Command("git", "--git-dir", bare, "log", "-1", "--format=%s", "main")
	out, err := remoteLog.CombinedOutput()
	if err != nil {
		t.Fatalf("remote log: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "local" {
		t.Fatalf("remote subject = %q, want local", strings.TrimSpace(string(out)))
	}
}

// TestRemoteAheadCountNoUpstream ensures the helper degrades to 0 instead of
// failing when the branch has no upstream.
func TestRemoteAheadCountNoUpstream(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "x\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	if got := gitRemoteAheadCount(r.dir); got != 0 {
		t.Fatalf("ahead count without upstream = %d", got)
	}
	if gitHasUpstream(r.dir) {
		t.Fatal("fresh branch unexpectedly has an upstream")
	}
	// gitPushForce is a UI entry point; with no upstream it must not start a
	// command (it only notifies).
	a := newHeadlessApp()
	a.gitRoot = r.dir
	a.gitRepo = true
	a.gitBranch = "main"
	a.gitPushForce()
	if a.gitIsBusy() {
		t.Fatal("force push started without an upstream")
	}
}

// TestSplitAndAmendArgsLive proves `git commit --amend` with the prefilled
// message replaces the previous commit instead of creating a second one.
func TestSplitAndAmendArgsLive(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first")
	r.write("a.txt", "two\n")
	r.run("add", "-A")

	subject, body := splitCommitMessage("first\n\noriginal body\n")
	args := []string{"commit", "--amend", "-m", subject}
	if body != "" {
		args = append(args, "-m", body)
	}
	if _, err := runGitTimeout(r.dir, 30*time.Second, args...); err != nil {
		t.Fatalf("amend: %v", err)
	}
	log, err := runGitTimeout(r.dir, 8*time.Second, "log", "--format=%s", "-2")
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if got := strings.TrimSpace(log); got != "first" {
		t.Fatalf("commit subjects = %q, want a single amended commit", got)
	}
}
