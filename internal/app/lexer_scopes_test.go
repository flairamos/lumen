package app

import "testing"

func TestGoSyntaxTokensContextScopes(t *testing.T) {
	const src = `package main

import "fmt"

const Max = 3

type Config struct { Name string }

func main() {
	var x int
	y := len("hi")
	u := Config{Name: "x", Max: 4}
	fmt.Println(u.Name, x, y)
}
`
	tokens := goSyntaxTokens(src)
	runes := []rune(src)
	got := map[string][]string{}
	for _, tk := range tokens {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start >= tk.End {
			continue
		}
		got[string(tk.Scope)] = append(got[string(tk.Scope)], string(runes[tk.Start:tk.End]))
	}
	expect := map[string]string{
		"builtinType":  "int",
		"builtin":      "len",
		"importPath":   `"fmt"`,
		"package":      "fmt",
		"key":          "Max",
		"function":     "Println",
		"type":         "Config",
		"property":     "Name",
		"variable":     "x",
		"constantName": "Max",
	}
	for scope, want := range expect {
		found := false
		for _, text := range got[scope] {
			if text == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("scope %q missing %q; got %v", scope, want, got[scope])
		}
	}
}

func TestGoImportedPackageQualifiers(t *testing.T) {
	const src = `package main

import (
	_ "embed"
	f "fmt"
	"github.com/foo/bar/v2"
)

func main() {
	f.Println(bar.Name, embed.Data)
}
`
	tokens := goSyntaxTokens(src)
	runes := []rune(src)
	got := map[string][]string{}
	for _, tk := range tokens {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start >= tk.End {
			continue
		}
		got[string(tk.Scope)] = append(got[string(tk.Scope)], string(runes[tk.Start:tk.End]))
	}
	for _, want := range []string{"f", "bar"} {
		found := false
		for _, text := range got["package"] {
			if text == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("package qualifier %q missing; got %v", want, got["package"])
		}
	}
	for _, text := range got["package"] {
		if text == "embed" {
			t.Errorf("blank import should not register a package qualifier; got %v", got["package"])
		}
	}
}

func TestGoSyntaxTokensUnicodeOffsets(t *testing.T) {
	const src = "// 日本語\nvar 变量 = 1\n"
	tokens := goSyntaxTokens(src)
	runes := []rune(src)
	for _, tk := range tokens {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start > tk.End {
			t.Fatalf("invalid token range %+v", tk)
		}
		if string(tk.Scope) == "keyword" && string(runes[tk.Start:tk.End]) != "var" {
			t.Fatalf("keyword = %q", string(runes[tk.Start:tk.End]))
		}
	}
}
