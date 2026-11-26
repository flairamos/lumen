package searchfiles

import (
	"regexp"
	"testing"
)

func compileGlob(t *testing.T, pattern string, foldCase bool) *regexp.Regexp {
	t.Helper()
	expr := "^" + globToRegexp(pattern) + "$"
	if foldCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		t.Fatalf("glob %q produced invalid regexp %q: %v", pattern, expr, err)
	}
	return re
}

func TestGlobToRegexp(t *testing.T) {
	cases := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"*.log", "a.log", true},
		{"*.log", "a.txt", false},
		{"*.log", "dir/a.log", false},
		{"foo?", "foo1", true},
		{"foo?", "foo12", false},
		{"a*b", "ab", true},
		{"a*b", "axxb", true},
		{"**/foo", "foo", true},
		{"**/foo", "a/b/foo", true},
		{"**/foo", "a/foo/bar", false},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**/b", "a/xb", false},
		{"foo/**", "foo/x", true},
		{"foo/**", "foo", false},
		{"**", "anything/at/all", true},
		{"doc/frotz", "doc/frotz", true},
		{"doc/frotz", "other/doc/frotz", false},
		{"[abc].txt", "a.txt", true},
		{"[abc].txt", "d.txt", false},
		{"[!abc].txt", "a.txt", false},
		{"[!abc].txt", "d.txt", true},
		{`\#hash`, "#hash", true},
		{`\*star`, "*star", true},
		{`\*star`, "xstar", false},
	}
	for _, tc := range cases {
		re := compileGlob(t, tc.pattern, false)
		if got := re.MatchString(tc.target); got != tc.want {
			t.Fatalf("glob %q against %q = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestGlobToRegexpCaseFold(t *testing.T) {
	re := compileGlob(t, "*.LOG", true)
	if !re.MatchString("readme.log") {
		t.Fatal("case-insensitive glob did not match")
	}
}

func TestGlobToRegexpUnicode(t *testing.T) {
	re := compileGlob(t, "文档/*.md", false)
	if !re.MatchString("文档/说明.md") {
		t.Fatal("unicode glob did not match")
	}
	if re.MatchString("docs/说明.md") {
		t.Fatal("unicode glob matched the wrong directory")
	}
}

func TestIgnoreRulesCaseInsensitiveOnWindows(t *testing.T) {
	if !caseInsensitiveFS {
		t.Skip("path comparisons are case-sensitive on this platform")
	}
	rule, ok := parseIgnoreRule("*.LOG", "")
	if !ok {
		t.Fatal("failed to parse rule")
	}
	if !isIgnored([]ignoreRule{rule}, "readme.log", "readme.log", false) {
		t.Fatal("gitignore matching should ignore case on Windows")
	}
}

func TestParseIgnoreRuleNegation(t *testing.T) {
	rule, ok := parseIgnoreRule("!keep.log", "")
	if !ok || !rule.negate {
		t.Fatalf("rule = %+v ok=%v, want a negated rule", rule, ok)
	}
	if _, ok := parseIgnoreRule("# comment", ""); ok {
		t.Fatal("comment parsed as a rule")
	}
	if _, ok := parseIgnoreRule("   ", ""); ok {
		t.Fatal("blank line parsed as a rule")
	}
	if _, ok := parseIgnoreRule("!", ""); ok {
		t.Fatal("lone '!' parsed as a rule")
	}
	rule, ok = parseIgnoreRule("build/", "")
	if !ok || !rule.dirOnly || rule.anchored {
		t.Fatalf("rule = %+v ok=%v, want dir-only and unanchored", rule, ok)
	}
	rule, ok = parseIgnoreRule("/root.txt", "")
	if !ok || !rule.anchored {
		t.Fatalf("rule = %+v ok=%v, want anchored", rule, ok)
	}
	rule, ok = parseIgnoreRule("sub/file.txt", "")
	if !ok || !rule.anchored || rule.dirOnly {
		t.Fatalf("rule = %+v ok=%v, want anchored file rule", rule, ok)
	}
}

func TestIgnoreRulesMatch(t *testing.T) {
	lines := []string{
		"*.log",
		"!keep.log",
		"/root.txt",
		"build/",
		"docs/**",
		"!docs/keep.md",
	}
	var rules []ignoreRule
	for _, line := range lines {
		if rule, ok := parseIgnoreRule(line, ""); ok {
			rules = append(rules, rule)
		}
	}
	cases := []struct {
		relPath string
		name    string
		isDir   bool
		want    bool
	}{
		{"a.log", "a.log", false, true},
		{"keep.log", "keep.log", false, false},
		{"root.txt", "root.txt", false, true},
		{"sub/root.txt", "root.txt", false, false},
		{"build", "build", true, true},
		{"build", "build", false, false}, // dir-only rule does not match files
		{"sub/build", "build", true, true},
		{"docs/readme.md", "readme.md", false, true},
		{"docs/keep.md", "keep.md", false, false},
	}
	for _, tc := range cases {
		if got := isIgnored(rules, tc.relPath, tc.name, tc.isDir); got != tc.want {
			t.Fatalf("isIgnored(%q, dir=%v) = %v, want %v", tc.relPath, tc.isDir, got, tc.want)
		}
	}
}

func TestIgnoreRulesBaseDirectory(t *testing.T) {
	rule, ok := parseIgnoreRule("foo/bar", "sub")
	if !ok {
		t.Fatal("failed to parse rule")
	}
	rules := []ignoreRule{rule}
	cases := []struct {
		relPath string
		want    bool
	}{
		{"sub/foo/bar", true},
		{"foo/bar", false},       // outside the base directory
		{"sub/x/foo/bar", false}, // pattern is anchored right under the base
	}
	for _, tc := range cases {
		if got := isIgnored(rules, tc.relPath, "bar", false); got != tc.want {
			t.Fatalf("isIgnored(%q) = %v, want %v", tc.relPath, got, tc.want)
		}
	}
}

func TestTrimTrailingSpaces(t *testing.T) {
	cases := []struct{ in, want string }{
		{"foo  ", "foo"},
		{"foo", "foo"},
		{"   ", ""},
		{`foo\ `, `foo\ `},
	}
	for _, tc := range cases {
		if got := trimTrailingSpaces(tc.in); got != tc.want {
			t.Fatalf("trimTrailingSpaces(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestContainsUnescapedSlash(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"foo/bar", true},
		{"/foo", true},
		{"foo", false},
		{`foo\/bar`, false},
		{`foo\\/bar`, true},
	}
	for _, tc := range cases {
		if got := containsUnescapedSlash(tc.in); got != tc.want {
			t.Fatalf("containsUnescapedSlash(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
