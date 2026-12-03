package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeReplaceFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func readReplaceFixture(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReplaceInFilesLiteral(t *testing.T) {
	root := writeReplaceFixture(t, map[string]string{
		"a.go": "foo foo\nFOO\n",
		"b.md": "foo\n",
		"c.go": "nothing\n",
	})
	out, err := replaceInFiles(root, "foo", "bar", true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Files != 2 || out.Replacements != 3 {
		t.Fatalf("summary = %+v", out)
	}
	if got := readReplaceFixture(t, root, "a.go"); got != "bar bar\nFOO\n" {
		t.Fatalf("a.go = %q", got)
	}
	if got := readReplaceFixture(t, root, "b.md"); got != "bar\n" {
		t.Fatalf("b.md = %q", got)
	}
}

func TestReplaceInFilesCaseInsensitive(t *testing.T) {
	root := writeReplaceFixture(t, map[string]string{"a.go": "Foo fOO\n"})
	out, err := replaceInFiles(root, "foo", "bar", false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Replacements != 2 {
		t.Fatalf("summary = %+v", out)
	}
	if got := readReplaceFixture(t, root, "a.go"); got != "bar bar\n" {
		t.Fatalf("a.go = %q", got)
	}
}

func TestReplaceInFilesWholeWord(t *testing.T) {
	root := writeReplaceFixture(t, map[string]string{"a.go": "cat concatenate cat\n"})
	out, err := replaceInFiles(root, "cat", "dog", true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Replacements != 2 {
		t.Fatalf("summary = %+v", out)
	}
	if got := readReplaceFixture(t, root, "a.go"); got != "dog concatenate dog\n" {
		t.Fatalf("a.go = %q", got)
	}
}

func TestReplaceInFilesRegexGroups(t *testing.T) {
	root := writeReplaceFixture(t, map[string]string{"a.go": "alice@example.com bob@example.com\n"})
	out, err := replaceInFiles(root, `(\w+)@example`, "$1@corp", true, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Replacements != 2 {
		t.Fatalf("summary = %+v", out)
	}
	got := readReplaceFixture(t, root, "a.go")
	if !strings.Contains(got, "alice@corp.com") || !strings.Contains(got, "bob@corp.com") {
		t.Fatalf("a.go = %q", got)
	}
}

func TestReplaceInFilesLiteralDollar(t *testing.T) {
	root := writeReplaceFixture(t, map[string]string{"a.go": "foo\n"})
	if _, err := replaceInFiles(root, "foo", "$1", true, false, false); err != nil {
		t.Fatal(err)
	}
	if got := readReplaceFixture(t, root, "a.go"); got != "$1\n" {
		t.Fatalf("literal replacement = %q, want $1", got)
	}
}
