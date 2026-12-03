package app

import "testing"

func scopesFor(path, src string) map[string][]string {
	out := map[string][]string{}
	tokens := syntaxTokensFor(path, src)
	runes := []rune(src)
	for _, tk := range tokens {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start >= tk.End {
			continue
		}
		out[string(tk.Scope)] = append(out[string(tk.Scope)], string(runes[tk.Start:tk.End]))
	}
	return out
}

func hasScope(scopes map[string][]string, scope, text string) bool {
	for _, v := range scopes[scope] {
		if v == text {
			return true
		}
	}
	return false
}

func TestJSONSyntaxTokens(t *testing.T) {
	src := "{\n  \"name\": \"lumen\",\n  \"ok\": true,\n  \"n\": 12,\n  // note\n  \"x\": null\n}"
	got := scopesFor("settings.json", src)
	for _, want := range [][2]string{{"key", `"name"`}, {"string", `"lumen"`}, {"constant", "true"}, {"number", "12"}, {"comment", "// note"}, {"constant", "null"}} {
		if !hasScope(got, want[0], want[1]) {
			t.Errorf("JSON scope %q missing %q; got %v", want[0], want[1], got[want[0]])
		}
	}
}

func TestYAMLSyntaxTokens(t *testing.T) {
	src := "---\nname: lumen\nenabled: true\n# comment\nitems:\n  - one\n"
	got := scopesFor("config.yaml", src)
	for _, want := range [][2]string{{"keyword", "---"}, {"key", "name"}, {"constant", "true"}, {"comment", "# comment"}, {"punctuation", "-"}} {
		if !hasScope(got, want[0], want[1]) {
			t.Errorf("YAML scope %q missing %q; got %v", want[0], want[1], got[want[0]])
		}
	}
}

func TestTOMLSyntaxTokens(t *testing.T) {
	src := "# cfg\n[package]\nname = \"lumen\"\ndebug = true\nport = 8080\n"
	got := scopesFor("go.mod.toml", src)
	for _, want := range [][2]string{{"comment", "# cfg"}, {"keyword", "[package]"}, {"key", "name"}, {"string", `"lumen"`}, {"constant", "true"}, {"number", "8080"}} {
		if !hasScope(got, want[0], want[1]) {
			t.Errorf("TOML scope %q missing %q; got %v", want[0], want[1], got[want[0]])
		}
	}
}

func TestMarkdownSyntaxTokens(t *testing.T) {
	src := "# 标题\n正文 [链接](https://example.com) 与 `代码`\n```go\nfmt.Println()\n```\n"
	got := scopesFor("README.md", src)
	for _, want := range [][2]string{{"keyword", "#"}, {"key", "标题"}, {"link", "[链接]"}, {"string", "`代码`"}} {
		if !hasScope(got, want[0], want[1]) {
			t.Errorf("Markdown scope %q missing %q; got %v", want[0], want[1], got[want[0]])
		}
	}
}

func TestYAMLValueColonIsNotAKey(t *testing.T) {
	// "http" is a value followed by ':', not a mapping key; the old lexer
	// coloured it as a key because it only looked at the next character.
	src := "url: http://example.com/path\n"
	got := scopesFor("config.yml", src)
	if hasScope(got, "key", "http") {
		t.Fatalf("YAML value %q was coloured as a key: %v", "http", got["key"])
	}
	if !hasScope(got, "key", "url") {
		t.Fatalf("YAML key %q missing; got %v", "url", got["key"])
	}
}

func TestTOMLArrayIsNotATableHeader(t *testing.T) {
	src := "ports = [8080, 9090]\n[server]\nhost = \"local\"\n"
	got := scopesFor("config.toml", src)
	if hasScope(got, "keyword", "[") {
		t.Fatalf("array bracket was coloured as a table header: %v", got["keyword"])
	}
	if !hasScope(got, "keyword", "[server]") {
		t.Fatalf("table header missing; got %v", got["keyword"])
	}
	if !hasScope(got, "number", "8080") {
		t.Fatalf("array number missing; got %v", got["number"])
	}
}

func TestGoImportAliasStaysString(t *testing.T) {
	src := "package main\n\nimport (\n\t_ \"embed\"\n\tf \"fmt\"\n)\n"
	tokens, err := syntaxForGoHelper(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"embed"`, `"fmt"`} {
		if !hasScope(tokens, "importPath", want) {
			t.Errorf("import path %s not coloured as a string; got %v", want, tokens["importPath"])
		}
	}
}

// syntaxForGoHelper tokenizes Go source with the same mapping the editor uses.
func syntaxForGoHelper(src string) (map[string][]string, error) {
	out := map[string][]string{}
	runes := []rune(src)
	for _, tk := range goSyntaxTokens(src) {
		if tk.Start < 0 || tk.End > len(runes) || tk.Start >= tk.End {
			continue
		}
		out[string(tk.Scope)] = append(out[string(tk.Scope)], string(runes[tk.Start:tk.End]))
	}
	return out, nil
}

func TestRunMarkersClassifyBenchmarks(t *testing.T) {
	src := "package x\n\nfunc TestAdd(t *testing.T) {}\nfunc BenchmarkAdd(b *testing.B) {}\nfunc main() {}\n"
	markers := runMarkers(src)
	if m := markers[2]; m.Kind != "test" {
		t.Errorf("TestAdd kind = %q, want test", m.Kind)
	}
	if m := markers[3]; m.Kind != "bench" {
		t.Errorf("BenchmarkAdd kind = %q, want bench", m.Kind)
	}
	if m := markers[4]; m.Kind != "run" {
		t.Errorf("main kind = %q, want run", m.Kind)
	}
}
