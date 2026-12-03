package searchfiles

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeTestFile creates rel inside root and returns its absolute path.
func writeTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(abs), err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", abs, err)
	}
	return abs
}

func hasRipgrep() bool {
	_, err := exec.LookPath("rg")
	return err == nil
}

// uniqueHitPaths returns the distinct hit paths in result order.
func uniqueHitPaths(res Result) []string {
	seen := make(map[string]struct{}, len(res.Hits))
	paths := make([]string, 0, len(res.Hits))
	for _, hit := range res.Hits {
		if _, ok := seen[hit.Path]; ok {
			continue
		}
		seen[hit.Path] = struct{}{}
		paths = append(paths, hit.Path)
	}
	return paths
}

func mustHitPaths(t *testing.T, res Result, want []string) {
	t.Helper()
	got := uniqueHitPaths(res)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hit paths = %q, want %q (hits: %+v)", got, want, res.Hits)
	}
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		snapshot[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return snapshot
}

func TestBuiltinGitignoreSemantics(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, ".gitignore", strings.Join([]string{
		"# a comment",
		"*.log",
		"!keep.log",
		"/root-only.txt",
		"build/",
		"cache/**",
		"docs/**/draft-*.md",
		"*.tmp",
		"!important.tmp",
	}, "\n")+"\n")

	writeTestFile(t, root, "a.log", "needle\n")             // ignored by *.log
	writeTestFile(t, root, "keep.log", "needle\n")          // re-included
	writeTestFile(t, root, "root-only.txt", "needle\n")     // ignored by /root-only.txt
	writeTestFile(t, root, "sub/root-only.txt", "needle\n") // included: pattern is root-anchored
	writeTestFile(t, root, "build/x.txt", "needle\n")       // parent directory ignored
	writeTestFile(t, root, "sub/build/y.txt", "needle\n")   // dir-only pattern matches any depth
	writeTestFile(t, root, "cache/a/b.txt", "needle\n")     // cache/** ignores contents
	writeTestFile(t, root, "docs/guide/draft-1.md", "needle\n")
	writeTestFile(t, root, "docs/guide/final.md", "needle\n")
	writeTestFile(t, root, "other.tmp", "needle\n")     // ignored
	writeTestFile(t, root, "important.tmp", "needle\n") // re-included
	writeTestFile(t, root, "normal.txt", "needle\n")
	writeTestFile(t, root, ".git/config", "needle\n") // always skipped

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	mustHitPaths(t, res, []string{
		filepath.FromSlash("docs/guide/final.md"),
		"important.tmp",
		"keep.log",
		"normal.txt",
		filepath.FromSlash("sub/root-only.txt"),
	})
	if res.Truncated {
		t.Fatalf("unexpected truncation: %+v", res)
	}
	if res.Engine != engineBuiltin {
		t.Fatalf("engine = %q, want %q", res.Engine, engineBuiltin)
	}
}

func TestNestedGitignorePrecedence(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, ".gitignore", "*.txt\n")
	writeTestFile(t, root, "sub/.gitignore", "!keep.txt\n")
	writeTestFile(t, root, "root.txt", "needle\n")      // ignored by root .gitignore
	writeTestFile(t, root, "keep.txt", "needle\n")      // ignored by root .gitignore
	writeTestFile(t, root, "sub/other.txt", "needle\n") // ignored by inherited rule
	writeTestFile(t, root, "sub/keep.txt", "needle\n")  // un-ignored by sub .gitignore
	writeTestFile(t, root, "sub/deep/keep.txt", "needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	mustHitPaths(t, res, []string{
		filepath.FromSlash("sub/deep/keep.txt"),
		filepath.FromSlash("sub/keep.txt"),
	})
}

func TestEscapedGitignorePatterns(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, ".gitignore", "\\#hash\n\\!bang\n")
	writeTestFile(t, root, "#hash", "needle\n") // '#' escaped in the pattern, so it is a real pattern
	writeTestFile(t, root, "!bang", "needle\n") // '!' escaped, not a negation
	writeTestFile(t, root, "normal.txt", "needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	mustHitPaths(t, res, []string{"normal.txt"})
}

func TestBuiltinLiteralAndCase(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "one.txt", "The Needle is here\nsecond needle line\r\n")
	writeTestFile(t, root, "two.txt", "中文 needle\n")
	writeTestFile(t, root, "multi.txt", "foo foo foo\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 3 {
		t.Fatalf("got %d hits, want 3: %+v", len(res.Hits), res.Hits)
	}
	want := []Hit{
		{Path: "one.txt", Line: 1, Col: 5, LineText: "The Needle is here", MatchStart: 4, MatchEnd: 10},
		{Path: "one.txt", Line: 2, Col: 8, LineText: "second needle line", MatchStart: 7, MatchEnd: 13},
		{Path: "two.txt", Line: 1, Col: 4, LineText: "中文 needle", MatchStart: 7, MatchEnd: 13},
	}
	for i := range want {
		if res.Hits[i] != want[i] {
			t.Fatalf("hit[%d] = %+v, want %+v", i, res.Hits[i], want[i])
		}
	}

	res, err = searchBuiltin(context.Background(), root, "Needle", Options{CaseSensitive: true})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Line != 1 || res.Hits[0].Col != 5 {
		t.Fatalf("case-sensitive hits = %+v", res.Hits)
	}

	res, err = searchBuiltin(context.Background(), root, "foo", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 3 {
		t.Fatalf("got %d foo hits, want 3: %+v", len(res.Hits), res.Hits)
	}
	wantCols := []int{1, 5, 9}
	for i, hit := range res.Hits {
		if hit.Col != wantCols[i] || hit.MatchStart != (i*4) || hit.MatchEnd != (i*4)+3 {
			t.Fatalf("hit[%d] = %+v, want col %d start %d", i, hit, wantCols[i], i*4)
		}
	}
}

func TestBuiltinRegex(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "r.txt", "foo1\nFOO2\nbar\n")

	res, err := searchBuiltin(context.Background(), root, `foo\d`, Options{Regex: true})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 2 || res.Hits[0].Line != 1 || res.Hits[1].Line != 2 {
		t.Fatalf("regex hits = %+v", res.Hits)
	}

	res, err = searchBuiltin(context.Background(), root, `foo\d`, Options{Regex: true, CaseSensitive: true})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Line != 1 {
		t.Fatalf("case-sensitive regex hits = %+v", res.Hits)
	}

	if _, err := searchBuiltin(context.Background(), root, `(`, Options{Regex: true}); err == nil {
		t.Fatal("expected an error for an invalid regular expression")
	}
}

func TestBuiltinMaxHitsTruncation(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeTestFile(t, root, name, "needle\n")
	}

	res, err := searchBuiltin(context.Background(), root, "needle", Options{MaxHits: 2})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 2 || !res.Truncated {
		t.Fatalf("MaxHits=2: len=%d truncated=%v, want 2/true", len(res.Hits), res.Truncated)
	}

	res, err = searchBuiltin(context.Background(), root, "needle", Options{MaxHits: 3})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 3 || res.Truncated {
		t.Fatalf("MaxHits=3: len=%d truncated=%v, want 3/false", len(res.Hits), res.Truncated)
	}

	res, err = searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 3 || res.Truncated {
		t.Fatalf("defaults: len=%d truncated=%v, want 3/false", len(res.Hits), res.Truncated)
	}
}

func TestBuiltinMaxFilesTruncation(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		writeTestFile(t, root, name, "no match here\n")
	}
	writeTestFile(t, root, "e.txt", "needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{MaxFiles: 2})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 0 || !res.Truncated {
		t.Fatalf("MaxFiles=2: len=%d truncated=%v, want 0/true", len(res.Hits), res.Truncated)
	}

	res, err = searchBuiltin(context.Background(), root, "needle", Options{MaxFiles: 10})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 1 || res.Truncated {
		t.Fatalf("MaxFiles=10: len=%d truncated=%v, want 1/false", len(res.Hits), res.Truncated)
	}
}

func TestBuiltinSkipsBinaryAndHugeFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "nul.txt", "needle\x00\n") // binary contents
	writeTestFile(t, root, "image.png", "needle\n")   // binary extension
	writeTestFile(t, root, "big.txt", "needle\n"+strings.Repeat("x", maxFileBytes))
	writeTestFile(t, root, "normal.txt", "needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	mustHitPaths(t, res, []string{"normal.txt"})
}

func TestHitLineEndings(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "crlf.txt", "aaa needle\r\nsecond needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("got %d hits, want 2: %+v", len(res.Hits), res.Hits)
	}
	if res.Hits[0].LineText != "aaa needle" || res.Hits[0].Col != 5 {
		t.Fatalf("crlf hit = %+v", res.Hits[0])
	}
	if res.Hits[1].LineText != "second needle" || res.Hits[1].Col != 8 {
		t.Fatalf("lf hit = %+v", res.Hits[1])
	}
}

func TestHitsSorted(t *testing.T) {
	hits := []Hit{
		{Path: "b.txt", Line: 1, MatchStart: 0, Col: 1},
		{Path: "a.txt", Line: 2, MatchStart: 0, Col: 1},
		{Path: "a.txt", Line: 1, MatchStart: 5, Col: 6},
		{Path: "a.txt", Line: 1, MatchStart: 2, Col: 3},
	}
	sortHits(hits)
	want := []struct {
		path string
		line int
		col  int
	}{
		{"a.txt", 1, 3},
		{"a.txt", 1, 6},
		{"a.txt", 2, 1},
		{"b.txt", 1, 1},
	}
	for i, w := range want {
		if hits[i].Path != w.path || hits[i].Line != w.line || hits[i].Col != w.col {
			t.Fatalf("hit[%d] = %+v, want %v", i, hits[i], w)
		}
	}
}

func TestCaseInsensitivePathOrder(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "needle\n")
	writeTestFile(t, root, "B.txt", "needle\n")

	res, err := searchBuiltin(context.Background(), root, "needle", Options{})
	if err != nil {
		t.Fatalf("searchBuiltin: %v", err)
	}
	paths := uniqueHitPaths(res)
	want := []string{"B.txt", "a.txt"}
	if caseInsensitiveFS {
		want = []string{"a.txt", "B.txt"}
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %q, want %q", paths, want)
	}
}

func TestSearchTwiceIsReadOnly(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "needle\n")
	writeTestFile(t, root, "sub/b.txt", "some needle\nother\n")
	writeTestFile(t, root, ".gitignore", "ignored.txt\n")
	writeTestFile(t, root, "ignored.txt", "needle\n")

	before := snapshotTree(t, root)
	first, err := Search(root, "needle", Options{})
	if err != nil {
		t.Fatalf("first Search: %v", err)
	}
	second, err := Search(root, "needle", Options{})
	if err != nil {
		t.Fatalf("second Search: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated search differs:\nfirst:  %+v\nsecond: %+v", first, second)
	}
	if after := snapshotTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("search modified the workspace: before=%v after=%v", before, after)
	}
}

func TestSearchRootErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := Search(missing, "x", Options{}); err == nil {
		t.Fatal("expected an error for a missing root")
	}
	file := writeTestFile(t, t.TempDir(), "file.txt", "x")
	if _, err := Search(file, "x", Options{}); err == nil {
		t.Fatal("expected an error when the root is a file")
	}
}

func TestSearchEmptyQuery(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "anything\n")
	res, err := Search(root, "", Options{})
	if err != nil {
		t.Fatalf("Search with empty query: %v", err)
	}
	if len(res.Hits) != 0 {
		t.Fatalf("empty query produced hits: %+v", res.Hits)
	}
	if res.Engine == "" {
		t.Fatal("empty query should still report the engine")
	}
}

func TestSearchWithMissingRipgrepFallsBack(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "needle\n")

	res, err := SearchWith(root, "needle", "definitely-not-a-real-rg-binary-xyz", Options{})
	if err != nil {
		t.Fatalf("SearchWith: %v", err)
	}
	if res.Engine == engineRipgrep {
		t.Fatalf("engine = %q, want a fallback engine", res.Engine)
	}
	paths := uniqueHitPaths(res)
	if len(paths) != 1 || paths[0] != "a.txt" {
		t.Fatalf("paths = %q, want [a.txt]", paths)
	}
}

func TestEngineLabelAndDetection(t *testing.T) {
	rgAvailable := hasRipgrep()
	root := t.TempDir()

	if _, ok := resolveRipgrep(""); ok != rgAvailable {
		t.Fatalf("resolveRipgrep() = %v, want %v", ok, rgAvailable)
	}
	if _, ok := resolveRipgrep("definitely-not-a-real-rg-binary-xyz"); ok {
		t.Fatal("resolveRipgrep accepted a bogus path")
	}

	want := engineBuiltin
	if rgAvailable {
		want = engineRipgrep
	}
	if got := EngineLabel(root, ""); got != want {
		t.Fatalf("EngineLabel(%q) = %q, want %q", root, got, want)
	}
	if got := EngineLabel(root, "definitely-not-a-real-rg-binary-xyz"); got == engineRipgrep {
		t.Fatalf("EngineLabel with a bogus path = %q, want a fallback engine", got)
	}
}

func TestPublicSearchOnPlainDirectory(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "needle\n")
	writeTestFile(t, root, "sub/b.txt", "no match\n")

	res, err := SearchWith(root, "needle", "", Options{})
	if err != nil {
		t.Fatalf("SearchWith: %v", err)
	}
	rgAvailable := hasRipgrep()
	wantEngine := engineBuiltin
	if rgAvailable {
		wantEngine = engineRipgrep
	}
	if res.Engine != wantEngine {
		t.Fatalf("engine = %q, want %q", res.Engine, wantEngine)
	}
	paths := uniqueHitPaths(res)
	if len(paths) != 1 || paths[0] != "a.txt" {
		t.Fatalf("paths = %q, want [a.txt]", paths)
	}
}

func TestFoldMatchesUnicode(t *testing.T) {
	cases := []struct {
		line, sub string
		want      [][2]int
	}{
		{"中文Needle", "needle", [][2]int{{6, 12}}},
		{"aaa", "aa", [][2]int{{0, 2}}},
		{"x", "xyz", nil},
		{"abc", "", nil},
	}
	for _, tc := range cases {
		got := foldMatches(tc.line, tc.sub)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("foldMatches(%q, %q) = %v, want %v", tc.line, tc.sub, got, tc.want)
		}
	}
}

func TestLiteralMatches(t *testing.T) {
	got := literalMatches("ababab", "ab")
	want := [][2]int{{0, 2}, {2, 4}, {4, 6}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("literalMatches = %v, want %v", got, want)
	}
	if got := literalMatches("abc", ""); got != nil {
		t.Fatalf("empty query matched: %v", got)
	}
}

func TestDefaults(t *testing.T) {
	if DefaultMaxHits != 500 {
		t.Fatalf("DefaultMaxHits = %d, want 500", DefaultMaxHits)
	}
	if DefaultMaxFiles != 50000 {
		t.Fatalf("DefaultMaxFiles = %d, want 50000", DefaultMaxFiles)
	}
	if got := (Options{}).maxHits(); got != DefaultMaxHits {
		t.Fatalf("maxHits() = %d, want %d", got, DefaultMaxHits)
	}
	if got := (Options{}).maxFiles(); got != DefaultMaxFiles {
		t.Fatalf("maxFiles() = %d, want %d", got, DefaultMaxFiles)
	}
}

func TestScanFileRespectsLimits(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 3; i++ {
		writeTestFile(t, root, fmt.Sprintf("%d.txt", i), "needle\n")
	}
	m, err := newMatcher("needle", Options{MaxHits: 1})
	if err != nil {
		t.Fatalf("newMatcher: %v", err)
	}
	c := newCollector(Options{MaxHits: 1})
	if err := walkTree(context.Background(), c, m, root, "", nil); err != errStop {
		t.Fatalf("walkTree error = %v, want errStop", err)
	}
	if len(c.hits) != 1 || !c.truncated {
		t.Fatalf("collector = %+v", c)
	}
}

func TestSearchContextCancelled(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SearchContext(ctx, root, "needle", Options{}); err == nil {
		t.Fatal("cancelled search returned nil error")
	}
}

func TestSearchInvalidRegexReturnsError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SearchWith(root, "(", "", Options{Regex: true}); err == nil {
		t.Fatal("invalid regex returned no error")
	}
}

func TestSearchTruncatedIsNotAnError(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 12; i++ {
		name := filepath.Join(root, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(name, []byte("needle\nneedle\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := SearchWith(root, "needle", "", Options{MaxHits: 1})
	if err != nil {
		t.Fatalf("truncated search returned error: %v", err)
	}
	if !res.Truncated || len(res.Hits) > 1 {
		t.Fatalf("truncated=%v hits=%d", res.Truncated, len(res.Hits))
	}
}
