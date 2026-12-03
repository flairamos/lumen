package app

import (
	"strings"
	"testing"
)

func TestBuildVariableExtraction(t *testing.T) {
	text := "func f() {\n\tx := a + b\n}\n"
	start := strings.Index(text, "a + b")
	end := start + len("a + b")
	ex, err := buildVariableExtraction(text, start, end, "v")
	if err != nil {
		t.Fatal(err)
	}
	if ex.Insert != "\tv := a + b\n" || ex.Prefix != "\tx := " || ex.Name != "v" {
		t.Fatalf("extraction = %+v", ex)
	}
	out := string([]rune(text)[:ex.LineStart]) + ex.Insert + ex.Prefix + ex.Name + string([]rune(text)[ex.SelEnd:])
	want := "func f() {\n\tv := a + b\n\tx := v\n}\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestBuildVariableExtractionValidation(t *testing.T) {
	if _, err := buildVariableExtraction("a\n", 0, 0, "v"); err == nil {
		t.Fatal("empty selection accepted")
	}
	if _, err := buildVariableExtraction("a\n", 0, 1, "for"); err == nil {
		t.Fatal("keyword accepted as variable name")
	}
	if _, err := buildVariableExtraction("a\n", 0, 1, "not valid"); err == nil {
		t.Fatal("invalid identifier accepted")
	}
}

func TestBuildVariableExtractionMultiline(t *testing.T) {
	text := "func f() {\n\tx := call(\n\t\ta,\n\t\tb,\n\t)\n}\n"
	start := strings.Index(text, "call(")
	end := start + len("call(\n\t\ta,\n\t\tb,\n\t)")
	ex, err := buildVariableExtraction(text, start, end, "v")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ex.Insert, "v := (") || !strings.Contains(ex.Insert, "call(") {
		t.Fatalf("multiline extraction = %q", ex.Insert)
	}
}

func TestBuildConstExtraction(t *testing.T) {
	text := "func f() {\n\tx := a + b\n}\n"
	start := strings.Index(text, "a + b")
	end := start + len("a + b")
	ex, err := buildConstExtraction(text, start, end, "sum")
	if err != nil {
		t.Fatal(err)
	}
	if ex.Insert != "\tconst sum = a + b\n" {
		t.Fatalf("const insert = %q", ex.Insert)
	}
	out := string([]rune(text)[:ex.LineStart]) + ex.Insert + ex.Prefix + ex.Name + string([]rune(text)[ex.SelEnd:])
	want := "func f() {\n\tconst sum = a + b\n\tx := sum\n}\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}
