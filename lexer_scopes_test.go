package main

import "testing"

func TestGoSyntaxTokensContextScopes(t *testing.T) {
	const src = `package main

import "fmt"

type Config struct { Name string }

func main() {
	var x int
	y := len("hi")
	fmt.Println(Config{Name: "x"}, x, y)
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
		"builtinType": "int",
		"builtin":     "len",
		"link":        `"fmt"`,
		"key":         "Name",
		"property":    "Println",
		"variable":    "x",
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
