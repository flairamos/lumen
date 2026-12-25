package searchfiles

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRipgrepOutput(t *testing.T) {
	root := t.TempDir()
	input := strings.Join([]string{
		`{"type":"begin","data":{"path":{"text":"a.txt"}}}`,
		`{"type":"match","data":{"path":{"text":"a.txt"},"lines":{"text":"foo bar foo\n"},"line_number":3,"submatches":[{"match":{"text":"foo"},"start":0,"end":3},{"match":{"text":"foo"},"start":8,"end":11}]}}`,
		`{"type":"end","data":{"path":{"text":"a.txt"},"stats":{}}}`,
		`{"type":"summary","data":{"stats":{}}}`,
	}, "\n") + "\n"

	c := newCollector(Options{})
	if err := parseRipgrepOutput(strings.NewReader(input), root, c); err != nil {
		t.Fatalf("parseRipgrepOutput: %v", err)
	}
	res := c.result(engineRipgrep)
	if len(res.Hits) != 2 {
		t.Fatalf("got %d hits, want 2: %+v", len(res.Hits), res.Hits)
	}
	want := []Hit{
		{Path: "a.txt", Line: 3, Col: 1, LineText: "foo bar foo", MatchStart: 0, MatchEnd: 3},
		{Path: "a.txt", Line: 3, Col: 9, LineText: "foo bar foo", MatchStart: 8, MatchEnd: 11},
	}
	for i := range want {
		if res.Hits[i] != want[i] {
			t.Fatalf("hit[%d] = %+v, want %+v", i, res.Hits[i], want[i])
		}
	}
}

func TestParseRipgrepBytesFields(t *testing.T) {
	root := t.TempDir()
	pathB64 := base64.StdEncoding.EncodeToString([]byte("sub/b.txt"))
	lineB64 := base64.StdEncoding.EncodeToString([]byte("needle here\r\n"))
	input := `{"type":"begin","data":{"path":{"bytes":"` + pathB64 + `"}}}` + "\n" +
		`{"type":"match","data":{"path":{"bytes":"` + pathB64 + `"},"lines":{"bytes":"` + lineB64 + `"},"line_number":7,"submatches":[{"match":{"text":"needle"},"start":0,"end":6}]}}` + "\n"

	c := newCollector(Options{})
	if err := parseRipgrepOutput(strings.NewReader(input), root, c); err != nil {
		t.Fatalf("parseRipgrepOutput: %v", err)
	}
	res := c.result(engineRipgrep)
	if len(res.Hits) != 1 {
		t.Fatalf("got %d hits, want 1: %+v", len(res.Hits), res.Hits)
	}
	hit := res.Hits[0]
	if hit.Path != filepath.FromSlash("sub/b.txt") {
		t.Fatalf("path = %q, want %q", hit.Path, filepath.FromSlash("sub/b.txt"))
	}
	if hit.Line != 7 || hit.LineText != "needle here" {
		t.Fatalf("hit = %+v", hit)
	}
}

func TestParseRipgrepSkipsMalformedAndInvalid(t *testing.T) {
	root := t.TempDir()
	input := strings.Join([]string{
		`not json at all`,
		`{"type":"match","data":{}}`,
		`{"type":"match","data":{"path":{"text":"a.txt"},"lines":{"text":"needle\n"},"line_number":1,"submatches":[{"start":0,"end":0},{"start":5,"end":99},{"start":0,"end":6}]}}`,
		`{"type":"summary","data":{"stats":{}}}`,
	}, "\n") + "\n"

	c := newCollector(Options{})
	if err := parseRipgrepOutput(strings.NewReader(input), root, c); err != nil {
		t.Fatalf("parseRipgrepOutput: %v", err)
	}
	res := c.result(engineRipgrep)
	if len(res.Hits) != 1 || res.Hits[0].MatchStart != 0 || res.Hits[0].MatchEnd != 6 {
		t.Fatalf("hits = %+v, want only the valid submatch", res.Hits)
	}
}

func TestParseRipgrepMaxHits(t *testing.T) {
	root := t.TempDir()
	input := `{"type":"match","data":{"path":{"text":"a.txt"},"lines":{"text":"foo foo\n"},"line_number":1,"submatches":[{"start":0,"end":3},{"start":4,"end":7}]}}` + "\n"

	c := newCollector(Options{MaxHits: 1})
	err := parseRipgrepOutput(strings.NewReader(input), root, c)
	if !errors.Is(err, errStop) {
		t.Fatalf("error = %v, want errStop", err)
	}
	if len(c.hits) != 1 || !c.truncated {
		t.Fatalf("collector = %+v, want 1 hit and truncation", c)
	}
}

func TestParseRipgrepMaxFiles(t *testing.T) {
	root := t.TempDir()
	input := `{"type":"begin","data":{"path":{"text":"a.txt"}}}` + "\n" +
		`{"type":"begin","data":{"path":{"text":"b.txt"}}}` + "\n"

	c := newCollector(Options{MaxFiles: 1})
	err := parseRipgrepOutput(strings.NewReader(input), root, c)
	if !errors.Is(err, errStop) {
		t.Fatalf("error = %v, want errStop", err)
	}
	if !c.truncated {
		t.Fatal("expected truncation when MaxFiles is exceeded")
	}
}

func TestRgRelPath(t *testing.T) {
	root := t.TempDir()
	abs := root + string(filepath.Separator) + "a.txt"
	if rel := rgRelPath(root, abs); rel != "a.txt" {
		t.Fatalf("rgRelPath(%q) = %q, want a.txt", abs, rel)
	}
	if rel := rgRelPath(root, "sub/b.txt"); rel != filepath.FromSlash("sub/b.txt") {
		t.Fatalf("relative rg path = %q", rel)
	}
	if rel := rgRelPath(root, filepath.Dir(root)+string(filepath.Separator)+"outside.txt"); rel != "" {
		t.Fatalf("path outside the root should be rejected, got %q", rel)
	}
}

func TestRgRelPathCaseInsensitive(t *testing.T) {
	if !caseInsensitiveFS {
		t.Skip("path comparisons are case-sensitive on this platform")
	}
	base := t.TempDir()
	root := filepath.Join(base, "WorkSpace")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(base, "workspace", "a.txt")
	if rel := rgRelPath(root, lower); rel != "a.txt" {
		t.Fatalf("case-insensitive rg path = %q, want a.txt", rel)
	}
}

func TestRipgrepLive(t *testing.T) {
	rgPath, err := exec.LookPath("rg")
	if err != nil {
		t.Skip("ripgrep is not installed")
	}
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "hello\nneedle here\n")
	writeTestFile(t, root, "b.txt", "nothing\n")

	// A query that matches nothing exits with code 1. That is a successful
	// search with an empty result, not a failure: reporting it as an error
	// turned "search for a word that does not exist" into "search failed".
	res, used, err := searchRipgrep(context.Background(), root, rgPath, "nothing-matches-this", Options{})
	if err != nil {
		t.Fatalf("searchRipgrep with no match: %v", err)
	}
	if !used {
		t.Fatal("ripgrep was not used")
	}
	if len(res.Hits) != 0 {
		t.Fatalf("hits = %d, want 0", len(res.Hits))
	}
	res, used, err = searchRipgrep(context.Background(), root, rgPath, "needle", Options{})
	if err != nil {
		t.Fatalf("searchRipgrep: %v", err)
	}
	if !used {
		t.Fatal("searchRipgrep reported the engine as unused")
	}
	if res.Engine != engineRipgrep {
		t.Fatalf("engine = %q, want %q", res.Engine, engineRipgrep)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("got %d hits, want 1: %+v", len(res.Hits), res.Hits)
	}
	if res.Hits[0].Path != "a.txt" || res.Hits[0].Line != 2 || res.Hits[0].Col != 1 {
		t.Fatalf("hit = %+v", res.Hits[0])
	}
}
