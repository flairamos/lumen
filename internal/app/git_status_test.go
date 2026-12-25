package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// zStatus joins records the way `git status --porcelain=v1 -z` does: raw UTF-8
// fields separated and terminated by NUL bytes.
func zStatus(records ...string) string {
	return strings.Join(records, "\x00") + "\x00"
}

func changesByPath(changes []gitChange) map[string]gitChange {
	out := make(map[string]gitChange, len(changes))
	for _, ch := range changes {
		out[ch.Path] = ch
	}
	return out
}

func TestParseGitStatusZRecords(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []gitChange
	}{
		{
			name: "unicode and spaced paths stay literal",
			out: zStatus("## main",
				"?? 中文 文件.txt",
				" M dir one/a b.txt",
				"A  new file.go",
			),
			want: []gitChange{
				{Index: '?', Worktree: '?', Path: "中文 文件.txt"},
				{Index: ' ', Worktree: 'M', Path: "dir one/a b.txt"},
				{Index: 'A', Worktree: ' ', Path: "new file.go"},
			},
		},
		{
			name: "quoted-looking name is not unquoted",
			out:  zStatus("## main", `?? "quoted".txt`),
			want: []gitChange{{Index: '?', Worktree: '?', Path: `"quoted".txt`}},
		},
		{
			name: "staged rename carries the source field",
			out:  zStatus("## main", "R  new name.txt", "old name.txt"),
			want: []gitChange{{
				Index: 'R', Worktree: ' ', Path: "new name.txt", OrigPath: "old name.txt",
			}},
		},
		{
			name: "modified staged rename",
			out:  zStatus("## main", "RM 中文.txt", "old name.txt"),
			want: []gitChange{{
				Index: 'R', Worktree: 'M', Path: "中文.txt", OrigPath: "old name.txt",
			}},
		},
		{
			name: "copy carries the source field",
			out:  zStatus("## main", "C  copy.txt", "source.txt"),
			want: []gitChange{{
				Index: 'C', Worktree: ' ', Path: "copy.txt", OrigPath: "source.txt",
			}},
		},
		{
			name: "rename source that looks like a record is consumed",
			out:  zStatus("## main", "R  new.txt", "M  fake.txt", "?? real.txt"),
			want: []gitChange{
				{Index: 'R', Worktree: ' ', Path: "new.txt", OrigPath: "M  fake.txt"},
				{Index: '?', Worktree: '?', Path: "real.txt"},
			},
		},
		{
			name: "unmerged entries",
			out:  zStatus("## main", "UU f.txt", "AA both.txt", "DD gone.txt", "AU added.txt"),
			want: []gitChange{
				{Index: 'U', Worktree: 'U', Path: "f.txt"},
				{Index: 'A', Worktree: 'A', Path: "both.txt"},
				{Index: 'D', Worktree: 'D', Path: "gone.txt"},
				{Index: 'A', Worktree: 'U', Path: "added.txt"},
			},
		},
		{
			name: "arrow in a filename is not a rename separator",
			out:  zStatus("## main", "?? a -> b.txt"),
			want: []gitChange{{Index: '?', Worktree: '?', Path: "a -> b.txt"}},
		},
		{
			name: "newline in a filename stays one record",
			out:  zStatus("## main", "?? line\nbreak.txt"),
			want: []gitChange{{Index: '?', Worktree: '?', Path: "line\nbreak.txt"}},
		},
		{
			name: "untracked directory keeps its trailing slash",
			out:  zStatus("## main", "?? dir one/"),
			want: []gitChange{{Index: '?', Worktree: '?', Path: "dir one/"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, got := parseGitStatus(tc.out)
			if len(got) != len(tc.want) {
				t.Fatalf("changes = %d (%+v), want %d (%+v)", len(got), got, len(tc.want), tc.want)
			}
			byPath := changesByPath(got)
			for _, want := range tc.want {
				ch, ok := byPath[want.Path]
				if !ok {
					t.Fatalf("missing %q in %+v", want.Path, got)
				}
				if ch.Index != want.Index || ch.Worktree != want.Worktree || ch.OrigPath != want.OrigPath {
					t.Errorf("%q = %+v, want %+v", want.Path, ch, want)
				}
			}
		})
	}
}

func TestParseGitStatusZOrder(t *testing.T) {
	out := zStatus("## main", " M z.go", "?? a b.txt", "R  new.txt", "old.txt")
	_, _, _, got := parseGitStatus(out)
	want := []string{"a b.txt", "new.txt", "z.go"}
	if len(got) != len(want) {
		t.Fatalf("changes = %+v", got)
	}
	for i, path := range want {
		if got[i].Path != path {
			t.Errorf("change %d = %q, want %q", i, got[i].Path, path)
		}
	}
}

func TestParseGitStatusZBranchHeader(t *testing.T) {
	cases := []struct {
		name          string
		out           string
		branch        string
		ahead, behind int
	}{
		{"tracking", zStatus("## main...origin/main [ahead 1, behind 2]"), "main", 1, 2},
		{"ahead only", zStatus("## dev...origin/dev [ahead 12]"), "dev", 12, 0},
		{"no counters", zStatus("## feature/x...origin/feature/x"), "feature/x", 0, 0},
		{"gone upstream", zStatus("## main...origin/main [gone]"), "main", 0, 0},
		{"unborn", zStatus("## No commits yet on master"), "master", 0, 0},
		{"initial commit", zStatus("## Initial commit on main"), "main", 0, 0},
		{"detached", zStatus("## HEAD (no branch)"), "HEAD", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			branch, ahead, behind, _ := parseGitStatus(tc.out)
			if branch != tc.branch || ahead != tc.ahead || behind != tc.behind {
				t.Fatalf("header = %q %d/%d, want %q %d/%d",
					branch, ahead, behind, tc.branch, tc.ahead, tc.behind)
			}
		})
	}
}

func TestGitChangeClassification(t *testing.T) {
	cases := []struct {
		code                         string
		staged, unstaged, conflicted bool
	}{
		{code: "??", unstaged: true},
		{code: " M", unstaged: true},
		{code: "M ", staged: true},
		{code: "MM", staged: true, unstaged: true},
		{code: "A ", staged: true},
		{code: " D", unstaged: true},
		{code: "UU", unstaged: true, conflicted: true},
		{code: "AA", unstaged: true, conflicted: true},
		{code: "DD", unstaged: true, conflicted: true},
		{code: "AU", unstaged: true, conflicted: true},
		{code: "UA", unstaged: true, conflicted: true},
		{code: "DU", unstaged: true, conflicted: true},
		{code: "UD", unstaged: true, conflicted: true},
		{code: "RM", staged: true, unstaged: true},
	}
	for _, tc := range cases {
		ch := gitChange{Index: tc.code[0], Worktree: tc.code[1], Path: "f.txt"}
		if got := ch.Staged(); got != tc.staged {
			t.Errorf("%q Staged() = %v, want %v", tc.code, got, tc.staged)
		}
		if got := ch.Unstaged(); got != tc.unstaged {
			t.Errorf("%q Unstaged() = %v, want %v", tc.code, got, tc.unstaged)
		}
		if got := ch.Conflicted(); got != tc.conflicted {
			t.Errorf("%q Conflicted() = %v, want %v", tc.code, got, tc.conflicted)
		}
		if want := strings.TrimSpace(tc.code); want != "" && ch.Code() != want {
			t.Errorf("%q Code() = %q, want %q", tc.code, ch.Code(), want)
		}
	}
}

func TestGitChangeDisplayPath(t *testing.T) {
	ren := gitChange{Index: 'R', Path: "new name.txt", OrigPath: "old name.txt"}
	if got, want := ren.DisplayPath(), "old name.txt → new name.txt"; got != want {
		t.Fatalf("DisplayPath() = %q, want %q", got, want)
	}
	plain := gitChange{Index: 'M', Worktree: 'M', Path: "a b.txt"}
	if got, want := plain.DisplayPath(), "a b.txt"; got != want {
		t.Fatalf("DisplayPath() = %q, want %q", got, want)
	}
}

// liveGitRepo is a throwaway repository under t.TempDir(); integration tests
// must never touch the work tree.
type liveGitRepo struct {
	t   *testing.T
	dir string
}

func newLiveGitRepo(t *testing.T) *liveGitRepo {
	t.Helper()
	if testing.Short() {
		t.Skip("short mode: skipping live git integration test")
	}
	if runtime.GOOS != "windows" {
		t.Skip("git integration is Windows-only in lumen")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &liveGitRepo{t: t, dir: t.TempDir()}
	r.run("init", "-q", "-b", "main")
	r.run("config", "user.email", "lumen@example.invalid")
	r.run("config", "user.name", "Lumen Test")
	r.run("config", "core.autocrlf", "false")
	r.run("config", "commit.gpgsign", "false")
	return r
}

func (r *liveGitRepo) run(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r *liveGitRepo) write(name, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func sameRepoPath(a, b string) bool {
	canon := func(p string) string {
		p = filepath.Clean(filepath.FromSlash(p))
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return p
	}
	a, b = canon(a), canon(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func TestGitStatusLiveQuotedRenameAndUntracked(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("old name.txt", "old\n")
	r.write("keep.txt", "keep\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "init")
	if err := os.Rename(filepath.Join(r.dir, "old name.txt"), filepath.Join(r.dir, "中文.txt")); err != nil {
		t.Fatal(err)
	}
	r.run("add", "-A") // stage the rename only
	// Create the untracked directory after staging, so it stays untracked.
	r.write("dir one/f.txt", "x\n")

	repo, root, branch, ahead, behind, changes, errText := loadGitStatus(r.dir)
	if !repo || errText != "" {
		t.Fatalf("repo=%v err=%q", repo, errText)
	}
	if !sameRepoPath(root, r.dir) {
		t.Fatalf("repo root = %q, want %q", root, r.dir)
	}
	if branch != "main" || ahead != 0 || behind != 0 {
		t.Fatalf("branch = %q %d/%d", branch, ahead, behind)
	}
	byPath := changesByPath(changes)
	ren, ok := byPath["中文.txt"]
	if !ok {
		t.Fatalf("staged unicode rename missing from %+v", changes)
	}
	if ren.OrigPath != "old name.txt" || !ren.Staged() || ren.Code() != "R" {
		t.Fatalf("rename change = %+v", ren)
	}
	dirCh, ok := byPath["dir one/"]
	if !ok || dirCh.Index != '?' || !dirCh.Unstaged() {
		t.Fatalf("untracked directory change = %+v (all %+v)", dirCh, changes)
	}
}

func TestGitStatusLiveConflict(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("f.txt", "base\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "base")
	r.run("checkout", "-q", "-b", "side")
	r.write("f.txt", "side\n")
	r.run("commit", "-qam", "side")
	r.run("checkout", "-q", "main")
	r.write("f.txt", "main\n")
	r.run("commit", "-qam", "main")
	// The merge is expected to stop on a conflict; do not use run(), which
	// treats a nonzero exit as a test failure.
	merge := exec.Command("git", "-C", r.dir, "merge", "side")
	merge.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	_ = merge.Run()

	repo, _, branch, _, _, changes, errText := loadGitStatus(r.dir)
	if !repo || errText != "" || branch != "main" {
		t.Fatalf("repo=%v branch=%q err=%q", repo, branch, errText)
	}
	ch, ok := changesByPath(changes)["f.txt"]
	if !ok {
		t.Fatalf("conflicted file missing from %+v", changes)
	}
	if !ch.Conflicted() || ch.Code() != "UU" || ch.Staged() || !ch.Unstaged() {
		t.Fatalf("conflict change = %+v (code %q)", ch, ch.Code())
	}
}
