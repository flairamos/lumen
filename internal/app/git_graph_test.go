package app

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func joinLogFields(fields ...string) string {
	return strings.Join(fields, "\x1f")
}

// TestParseGitLogParentsAndRefs pins the extended %P field: the parents list
// (space separated) is what the DAG column is derived from.
func TestParseGitLogParentsAndRefs(t *testing.T) {
	out := strings.Join([]string{
		joinLogFields(
			"1111111111111111111111111111111111111111",
			"2222222222222222222222222222222222222222 3333333333333333333333333333333333333333",
			"11111111", "Alice", "<alice@example.com>",
			"2024-05-01T10:00:00+08:00", "merge: feature", "HEAD -> main, origin/main",
		),
		"\r\n",
		joinLogFields(
			"2222222222222222222222222222222222222222",
			"",
			"22222222", "Bob", "<bob@example.com>",
			"2024-04-30T09:00:00+08:00", "root commit", "",
		),
		"",
	}, "\n")
	commits := parseGitLog(out)
	if len(commits) != 2 {
		t.Fatalf("commits = %d: %+v", len(commits), commits)
	}
	first := commits[0]
	if first.Hash != "1111111111111111111111111111111111111111" || first.Short != "11111111" {
		t.Fatalf("first = %+v", first)
	}
	if len(first.Parents) != 2 || first.Parents[0] != "2222222222222222222222222222222222222222" ||
		first.Parents[1] != "3333333333333333333333333333333333333333" {
		t.Fatalf("parents = %v", first.Parents)
	}
	if first.Email != "alice@example.com" || first.Subject != "merge: feature" {
		t.Fatalf("first metadata = %+v", first)
	}
	if first.Refs != "HEAD -> main, origin/main" {
		t.Fatalf("refs = %q", first.Refs)
	}
	if first.Date.IsZero() || !first.Date.Equal(time.Date(2024, 5, 1, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("date = %v", first.Date)
	}
	if len(commits[1].Parents) != 0 {
		t.Fatalf("root parents = %v", commits[1].Parents)
	}
}

func TestParseGitLogSkipsMalformedRows(t *testing.T) {
	out := "garbage\n" + joinLogFields("abc", "def") + "\n" +
		joinLogFields("4444444444444444444444444444444444444444", "", "44444444", "A",
			"a@x", "2024-01-01T00:00:00Z", "subj", "") + "\n"
	commits := parseGitLog(out)
	if len(commits) != 1 || commits[0].Hash != "4444444444444444444444444444444444444444" {
		t.Fatalf("commits = %+v", commits)
	}
}

func TestGitLogArgsFilters(t *testing.T) {
	root := filepath.Join("C:", "repo")
	args, err := gitLogArgs(root, "", gitHistoryFilter{}, "", 100, 0)
	if err != nil {
		t.Fatalf("plain args: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"log", "--topo-order", "--pretty=format:%H%x1f%P", "-n 100"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %v missing %q", args, want)
		}
	}
	if strings.Contains(joined, "--follow") || strings.Contains(joined, "--skip") {
		t.Fatalf("unexpected flags: %v", args)
	}

	args, err = gitLogArgs(root, "", gitHistoryFilter{Author: "bob", Grep: "fix: parser"}, "", 50, 200)
	if err != nil {
		t.Fatalf("filtered args: %v", err)
	}
	joined = strings.Join(args, " ")
	for _, want := range []string{"-i", "--author=bob", "--grep=fix: parser", "--skip=200", "-n 50"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %v missing %q", args, want)
		}
	}

	// A filter value that could become an option must be rejected, not escaped.
	for _, bad := range []gitHistoryFilter{{Author: "-x"}, {Grep: "--all"}, {Author: "a\nb"}} {
		if _, err := gitLogArgs(root, "", bad, "", 100, 0); err == nil {
			t.Fatalf("filter %+v accepted", bad)
		}
	}
}

func TestGitLogArgsPathAndRef(t *testing.T) {
	root := filepath.Join("C:", "repo")
	file := filepath.Join(root, "sub", "main.go")
	args, err := gitLogArgs(root, file, gitHistoryFilter{}, "abc123", 100, 0)
	if err != nil {
		t.Fatalf("path args: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--follow") || !strings.Contains(joined, "abc123 -- sub/main.go") {
		t.Fatalf("path args = %v", args)
	}
	// Path outside the repository is rejected before git ever runs.
	if _, err := gitLogArgs(root, filepath.Join("D:", "other", "x.go"), gitHistoryFilter{}, "", 100, 0); err == nil {
		t.Fatal("outside path accepted")
	}
	// A sibling directory whose name starts with ".." must not be mistaken for
	// the parent directory.
	if _, err := gitLogArgs(root, filepath.Join(root, "..evil", "x.go"), gitHistoryFilter{}, "", 100, 0); err != nil {
		t.Fatalf("filename starting with .. rejected: %v", err)
	}
}

func TestMergeGitCommitsDedupes(t *testing.T) {
	existing := []gitCommit{{Hash: "a"}, {Hash: "b"}}
	page := []gitCommit{{Hash: "b"}, {Hash: "c"}, {}}
	merged := mergeGitCommits(existing, page)
	if len(merged) != 3 || merged[2].Hash != "c" {
		t.Fatalf("merged = %+v", merged)
	}
	if got := mergeGitCommits(existing, nil); len(got) != 2 {
		t.Fatalf("nil page changed list: %+v", got)
	}
}

// TestBuildGitGraphLinear checks the straight-line case stays minimal: one
// lane, one node per row, no diagonals.
func TestBuildGitGraphLinear(t *testing.T) {
	commits := []gitCommit{
		{Hash: "c3", Parents: []string{"c2"}},
		{Hash: "c2", Parents: []string{"c1"}},
		{Hash: "c1"},
	}
	g := buildGitGraph(commits)
	if g.Lanes != 1 || len(g.Rows) != 3 {
		t.Fatalf("graph = %+v", g)
	}
	if g.Rows[0].Lane != 0 || g.Rows[0].FromTop || !g.Rows[0].Continue {
		t.Fatalf("tip row = %+v", g.Rows[0])
	}
	if !g.Rows[1].FromTop || !g.Rows[1].Continue {
		t.Fatalf("middle row = %+v", g.Rows[1])
	}
	if !g.Rows[2].FromTop || g.Rows[2].Continue {
		t.Fatalf("root row = %+v", g.Rows[2])
	}
	for _, row := range g.Rows {
		if len(row.In) != 0 || len(row.Out) != 0 || len(row.Through) != 0 {
			t.Fatalf("linear row has edges: %+v", row)
		}
	}
}

// TestBuildGitGraphMerge checks a real merge commit: the node continues into
// its first parent and draws a diagonal to the second parent's lane.
func TestBuildGitGraphMerge(t *testing.T) {
	commits := []gitCommit{
		{Hash: "m", Parents: []string{"a", "b"}},
		{Hash: "a", Parents: []string{"x"}},
		{Hash: "b", Parents: []string{"x"}},
		{Hash: "x"},
	}
	g := buildGitGraph(commits)
	if g.Lanes != 2 {
		t.Fatalf("lanes = %d, want 2", g.Lanes)
	}
	if row := g.Rows[0]; row.Lane != 0 || len(row.Out) != 1 || row.Out[0] != 1 || !row.Continue {
		t.Fatalf("merge row = %+v", row)
	}
	if row := g.Rows[1]; row.Lane != 0 || len(row.Through) != 1 || row.Through[0] != 1 {
		t.Fatalf("first-parent row = %+v", row)
	}
	if row := g.Rows[2]; row.Lane != 1 || len(row.Out) != 1 || row.Out[0] != 0 || len(row.Through) != 1 || row.Through[0] != 0 {
		t.Fatalf("second-parent row = %+v", row)
	}
	if row := g.Rows[3]; row.Lane != 0 || !row.FromTop || len(row.Through) != 0 {
		t.Fatalf("merge-base row = %+v", row)
	}
}

// TestBuildGitGraphConvergingLanes covers a commit expected in two lanes: the
// extra lane is reported as an incoming diagonal and then freed.
func TestBuildGitGraphConvergingLanes(t *testing.T) {
	commits := []gitCommit{
		{Hash: "m", Parents: []string{"a", "a"}},
		{Hash: "a"},
	}
	g := buildGitGraph(commits)
	if len(g.Rows) != 2 {
		t.Fatalf("rows = %+v", g.Rows)
	}
	if got := g.Rows[1].In; len(got) != 1 || got[0] != 1 {
		t.Fatalf("incoming lanes = %v", got)
	}
	if g.Rows[1].Lane != 0 || !g.Rows[1].FromTop {
		t.Fatalf("converge row = %+v", g.Rows[1])
	}
}

func TestBuildGitGraphLaneCap(t *testing.T) {
	commits := []gitCommit{
		{Hash: "m", Parents: []string{"a", "b", "c"}},
		{Hash: "a", Parents: []string{"x"}},
		{Hash: "b"},
		{Hash: "c"},
		{Hash: "x"},
	}
	g := buildGitGraphLimit(commits, 2)
	if g.Lanes > 2 {
		t.Fatalf("lanes = %d, cap 2", g.Lanes)
	}
	for _, row := range g.Rows {
		if row.Lane > 1 {
			t.Fatalf("lane above cap: %+v", row)
		}
	}
	// Unknown/empty history must not panic and always reports at least one lane.
	empty := buildGitGraph(nil)
	if empty.Lanes != 1 || len(empty.Rows) != 0 {
		t.Fatalf("empty graph = %+v", empty)
	}
}

func TestBuildGitGraphRandomInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 200; round++ {
		n := 1 + rng.Intn(60)
		commits := make([]gitCommit, n)
		for i := 0; i < n; i++ {
			commits[i].Hash = "h" + itoa(i)
			// Parents always appear later in the list, like git log order.
			if i+1 < n {
				for p := 0; p < 2; p++ {
					if rng.Intn(3) == 0 {
						parent := i + 1 + rng.Intn(n-i-1)
						hash := commits[parent].Hash
						dup := false
						for _, existing := range commits[i].Parents {
							if existing == hash {
								dup = true
							}
						}
						if !dup {
							commits[i].Parents = append(commits[i].Parents, hash)
						}
					}
				}
			}
		}
		for _, capLanes := range []int{1, 2, 4, gitGraphMaxLanes} {
			g := buildGitGraphLimit(commits, capLanes)
			if len(g.Rows) != n || g.Lanes < 1 || g.Lanes > capLanes {
				t.Fatalf("round %d cap %d: rows=%d lanes=%d", round, capLanes, len(g.Rows), g.Lanes)
			}
			for _, row := range g.Rows {
				if row.Lane < 0 || row.Lane >= g.Lanes {
					t.Fatalf("round %d: lane %d out of %d", round, row.Lane, g.Lanes)
				}
				for _, lanes := range [][]int{row.In, row.Out, row.Through} {
					for _, lane := range lanes {
						if lane < 0 || lane >= g.Lanes {
							t.Fatalf("round %d: edge lane %d out of %d", round, lane, g.Lanes)
						}
					}
				}
			}
		}
	}
}

func TestLoadGitLogLiveFiltersAndPaging(t *testing.T) {
	r := newLiveGitRepo(t)
	r.write("a.txt", "one\n")
	r.run("add", "-A")
	r.run("commit", "-qm", "first: add a")
	r.write("b.txt", "two\n")
	r.run("add", "-A")
	r.run("-c", "user.name=Bob", "commit", "-qm", "second: add needle b")
	r.write("a.txt", "three\n")
	r.run("add", "-A")
	r.run("-c", "user.name=Carol", "commit", "-qm", "third: touch a")
	r.run("branch", "older", "HEAD~2")

	all, err := loadGitLog(r.dir, "", gitHistoryFilter{}, 100, 0)
	if err != nil {
		t.Fatalf("loadGitLog: %v", err)
	}
	if len(all) != 3 || all[0].Subject != "third: touch a" {
		t.Fatalf("commits = %+v", all)
	}
	if len(all[0].Parents) != 1 || all[0].Parents[0] != all[1].Hash {
		t.Fatalf("parent link missing: %+v", all[0])
	}

	page1, err := loadGitLog(r.dir, "", gitHistoryFilter{}, 2, 0)
	if err != nil || len(page1) != 2 {
		t.Fatalf("page1 = %v, %v", page1, err)
	}
	page2, err := loadGitLog(r.dir, "", gitHistoryFilter{}, 2, 2)
	if err != nil || len(page2) != 1 {
		t.Fatalf("page2 = %v, %v", page2, err)
	}
	merged := mergeGitCommits(page1, page2)
	if len(merged) != 3 {
		t.Fatalf("paged merge = %+v", merged)
	}

	byAuthor, err := loadGitLog(r.dir, "", gitHistoryFilter{Author: "Bob"}, 100, 0)
	if err != nil || len(byAuthor) != 1 || !strings.Contains(byAuthor[0].Subject, "needle") {
		t.Fatalf("author filter = %+v, %v", byAuthor, err)
	}
	byGrep, err := loadGitLog(r.dir, "", gitHistoryFilter{Grep: "NEEDLE"}, 100, 0)
	if err != nil || len(byGrep) != 1 {
		t.Fatalf("grep filter = %+v, %v", byGrep, err)
	}
	byFile, err := loadGitLog(r.dir, filepath.Join(r.dir, "a.txt"), gitHistoryFilter{}, 100, 0)
	if err != nil || len(byFile) != 2 {
		t.Fatalf("path filter = %+v, %v", byFile, err)
	}
	byRef, err := loadGitLog(r.dir, "", gitHistoryFilter{Ref: "older"}, 100, 0)
	if err != nil || len(byRef) != 1 || byRef[0].Subject != "first: add a" {
		t.Fatalf("ref filter = %+v, %v", byRef, err)
	}
	if _, err := loadGitLog(r.dir, "", gitHistoryFilter{Ref: "-bad"}, 100, 0); err == nil {
		t.Fatal("option-like ref accepted")
	}
	if _, err := loadGitLog(r.dir, "", gitHistoryFilter{Ref: "does-not-exist"}, 100, 0); err == nil {
		t.Fatal("unknown ref accepted")
	}
}

// TestGitHistoryPagingState exercises the App-side paging guard: a second page
// request while one is in flight must not start a duplicate load, and the
// visible history must stay in sync with the graph rows.
func TestGitHistoryPagingState(t *testing.T) {
	a := newHeadlessApp()
	a.gitRoot = `C:\repo`
	a.gitRepo = true
	a.gitLoaded = true
	a.gitHistory = []gitCommit{{Hash: "a"}, {Hash: "b"}}
	a.gitHistoryGraph = buildGitGraph(a.gitHistory)
	a.gitHistoryMore = true
	if len(a.gitHistoryGraph.Rows) != 2 {
		t.Fatalf("graph rows = %d", len(a.gitHistoryGraph.Rows))
	}
	// Loading is blocked while a load is marked in flight.
	a.gitHistoryLoading = true
	a.loadMoreGitHistory()
	if !a.gitHistoryLoading {
		t.Fatal("loading flag cleared by a blocked request")
	}
}

func TestGitHistoryFilterPumpAppliesAfterDebounce(t *testing.T) {
	a := newHeadlessApp()
	a.gitHistoryGrepIn.SetText("  fix  ")
	a.gitHistoryFilterPump()
	if a.gitHistoryGrep != "" {
		t.Fatalf("filter applied before debounce: %q", a.gitHistoryGrep)
	}
	if !a.gitHistoryDirty {
		t.Fatal("draft change not detected")
	}
	// Simulate the debounce elapsing; startGitHistoryLoad is a no-op without a
	// repository root, so only the applied fields change.
	a.gitHistoryFilterAt = time.Now().Add(-time.Second)
	a.gitHistoryFilterPump()
	if a.gitHistoryGrep != "fix" {
		t.Fatalf("filter = %q, want fix", a.gitHistoryGrep)
	}
	if a.gitHistoryDirty {
		t.Fatal("dirty flag not cleared after apply")
	}

	a.gitHistoryAuthorIn.SetText("Alice")
	a.gitHistoryFilterPump() // detect the new draft and restart the debounce
	a.gitHistoryFilterAt = time.Now().Add(-time.Second)
	a.gitHistoryFilterPump()
	if a.gitHistoryAuthor != "Alice" {
		t.Fatalf("author filter = %q", a.gitHistoryAuthor)
	}

	a.clearGitHistoryFilter()
	if a.gitHistoryRef != "" || a.gitHistoryAuthor != "" || a.gitHistoryGrep != "" {
		t.Fatalf("clear left filters: %+v", a.gitHistoryAppliedFilter())
	}
	if a.gitHistoryRefIn.Text() != "" || a.gitHistoryGrepIn.Text() != "" {
		t.Fatal("clear left editor text")
	}
}

func TestGitHistoryMenuEntries(t *testing.T) {
	a := newHeadlessApp()
	if got := a.gitHistoryMenuEntries(); got != nil {
		t.Fatalf("empty menu = %+v", got)
	}
	a.gitHistoryMenuVal = gitCommit{Hash: "0123456789abcdef", Short: "01234567", Subject: "fix"}
	labels := ""
	for _, entry := range a.gitHistoryMenuEntries() {
		labels += entry.label + "|"
	}
	if !containsAll(labels, "查看提交差异", "在此提交新建标签", "重置当前分支到此提交", "回退此提交", "拣选此提交", "复制提交哈希") {
		t.Fatalf("commit menu = %q", labels)
	}
}

func TestGitHistoryPanelLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.gitRoot = `C:\repo`
	a.gitRepo = true
	a.gitLoaded = true
	a.gitHistory = []gitCommit{
		{Hash: "aaaaaaaaaaaaaaaa", Short: "aaaaaaaa", Author: "A", Subject: "merge", Date: time.Now(), Parents: []string{"b", "c"}},
		{Hash: "b", Short: "b", Author: "A", Subject: "left", Date: time.Now()},
	}
	a.gitHistoryGraph = buildGitGraph(a.gitHistory)
	a.gitHistoryAt = time.Now()
	a.gitHistoryMore = false
	gtx := headlessContext(820, 600)
	if d := a.gitHistoryPanel(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("history panel size = %v", d.Size)
	}
	// Context menu open on top of the list must also lay out.
	a.gitHistoryMenu = true
	a.gitHistoryMenuVal = a.gitHistory[0]
	a.gitHistoryMenuX, a.gitHistoryMenuY = 40, 40
	gtx = headlessContext(820, 600)
	if d := a.gitHistoryPanel(gtx); d.Size.X <= 0 {
		t.Fatalf("history panel with menu size = %v", d.Size)
	}
}
