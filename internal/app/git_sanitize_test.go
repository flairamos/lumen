package app

import (
	"strings"
	"testing"
)

// A repository's own configuration must not be able to run a command while
// Lumen only reads status or a diff from a checkout the user has not trusted.
func TestGitFilterOverridesNeutralizeUntrustedRepo(t *testing.T) {
	r := newLiveGitRepo(t)
	r.run("config", "filter.evil.clean", "lumen-must-not-run")
	r.run("config", "filter.evil.smudge", "lumen-must-not-run")
	r.run("config", "filter.evil.process", "lumen-must-not-run")

	setTrustedGitRepos(nil)
	args, err := gitFilterOverrides(r.dir)
	if err != nil {
		t.Fatalf("gitFilterOverrides: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"filter.evil.clean=", "filter.evil.smudge=", "filter.evil.process="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("overrides %q missing %q", joined, want)
		}
	}

	setTrustedGitRepos([]string{r.dir})
	if got, err := gitFilterOverrides(r.dir); err != nil || got != nil {
		t.Fatalf("trusted repository overrides = (%v, %v), want none", got, err)
	}
}

// The filter and textconv commands below do not exist, so a query that still
// runs them fails; both reads must succeed on an untrusted repository.
func TestUntrustedRepoReadsIgnoreFilterCommands(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "old\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	r.write("a.txt", "new\n")
	r.write(".gitattributes", "* filter=evil\na.txt diff=evil\n")
	r.run("config", "filter.evil.clean", "lumen-must-not-run")
	r.run("config", "diff.evil.textconv", "lumen-must-not-run")

	setTrustedGitRepos(nil)

	repo, _, _, _, _, changes, errText := loadGitStatus(r.dir)
	if !repo || errText != "" {
		t.Fatalf("status = %v, %q; want a clean read", repo, errText)
	}
	if _, ok := changesByPath(changes)["a.txt"]; !ok {
		t.Fatalf("changes = %+v, want a.txt", changes)
	}

	lines, note := buildGitDiff(r.dir, "a.txt", "", false)
	if note != "" || !diffHasLine(lines, "+new") {
		t.Fatalf("diff = %+v, note %q", lines, note)
	}
}
