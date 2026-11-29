package main

import (
	"testing"

	"gioui.org/widget"

	"github.com/oligo/gvcode"
)

func newFindApp(query string, caseSensitive, whole, regex bool) *App {
	a := &App{findCase: caseSensitive, findWhole: whole, findRegex: regex}
	a.findInput = widget.Editor{}
	a.findInput.SetText(query)
	return a
}

// mustMatches fails the test when the pattern is invalid.
func mustMatches(t *testing.T, a *App, text string) []gvcode.TextRange {
	t.Helper()
	got, err := a.findAllMatches(text)
	if err != nil {
		t.Fatalf("findAllMatches(%q) error: %v", text, err)
	}
	return got
}

func TestFindAllMatchesLiteral(t *testing.T) {
	a := newFindApp("foo", false, false, false)
	got := mustMatches(t, a, "foo bar Foo foobar")
	if len(got) != 3 {
		t.Fatalf("matches = %d, want 3: %+v", len(got), got)
	}
	if got[0].Start != 0 || got[0].End != 3 {
		t.Fatalf("first match = %+v", got[0])
	}
}

func TestFindAllMatchesCaseSensitive(t *testing.T) {
	a := newFindApp("foo", true, false, false)
	if got := len(mustMatches(t, a, "foo Foo foo")); got != 2 {
		t.Fatalf("matches = %d, want 2", got)
	}
}

func TestFindAllMatchesWholeWord(t *testing.T) {
	a := newFindApp("foo", false, true, false)
	if got := len(mustMatches(t, a, "foo foobar bar.foo foo_")); got != 2 {
		t.Fatalf("matches = %d, want 2", got)
	}
}

func TestFindAllMatchesRegex(t *testing.T) {
	a := newFindApp(`fo+`, false, false, true)
	if got := len(mustMatches(t, a, "fo foo fooo")); got != 3 {
		t.Fatalf("matches = %d, want 3", got)
	}
	bad := newFindApp(`(`, false, false, true)
	if got, err := bad.findAllMatches("text"); err == nil || len(got) != 0 {
		t.Fatalf("invalid regex should yield an error and no matches, got %d, %v", len(got), err)
	}
}

func TestFindAllMatchesUnicode(t *testing.T) {
	a := newFindApp("你好", false, false, false)
	got := mustMatches(t, a, "世界 你好，你好")
	if len(got) != 2 {
		t.Fatalf("matches = %d, want 2: %+v", len(got), got)
	}
}

func TestFindWholeWordRegexGrouping(t *testing.T) {
	// Whole-word must wrap the entire pattern, not just the first alternative.
	a := newFindApp("foo|bar", true, true, true)
	got := mustMatches(t, a, "foo bar foobar")
	if len(got) != 2 {
		t.Fatalf("matches = %d, want 2: %+v", len(got), got)
	}
}
