package app

import "testing"

func TestParseGoFileCachedReusesAST(t *testing.T) {
	text := "package p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1) }\n"
	f1, fs1 := parseGoFileCached(text)
	f2, fs2 := parseGoFileCached(text)
	if f1 == nil || fs1 == nil || f1 != f2 || fs1 != fs2 {
		t.Fatal("same text did not reuse the parsed AST")
	}
	f3, _ := parseGoFileCached(text + "// changed\n")
	if f3 == f1 {
		t.Fatal("changed text reused a stale AST")
	}
}
