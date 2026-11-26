package lsp

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestPathToURI(t *testing.T) {
	var tests []struct {
		path string
		want string
	}
	if runtime.GOOS == "windows" {
		tests = []struct {
			path string
			want string
		}{
			{`C:\work\main.go`, "file:///C:/work/main.go"},
			{`C:\work dir\main.go`, "file:///C:/work%20dir/main.go"},
			{`C:\work\a#b.go`, "file:///C:/work/a%23b.go"},
			{`C:\work\中文.go`, "file:///C:/work/%E4%B8%AD%E6%96%87.go"},
			{`c:\lower\case.go`, "file:///c:/lower/case.go"},
		}
	} else {
		tests = []struct {
			path string
			want string
		}{
			{"/work/main.go", "file:///work/main.go"},
			{"/work dir/main.go", "file:///work%20dir/main.go"},
			{"/work/a#b.go", "file:///work/a%23b.go"},
			{"/work/中文.go", "file:///work/%E4%B8%AD%E6%96%87.go"},
		}
	}
	for _, test := range tests {
		if got := PathToURI(test.path); got != test.want {
			t.Errorf("PathToURI(%q) = %q, want %q", test.path, got, test.want)
		}
	}
	if got := PathToURI(""); got != "" {
		t.Errorf("PathToURI(\"\") = %q, want empty string", got)
	}
}

func TestURIToPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		tests := []struct {
			uri  string
			want string
		}{
			{"file:///C:/work/main.go", `C:\work\main.go`},
			{"file:///C:/work%20dir/main.go", `C:\work dir\main.go`},
			{"file:///c%3A/work/main.go", `c:\work\main.go`},
			{"file:///C|/legacy/main.go", `C:\legacy\main.go`},
			{"file://server/share/main.go", `\\server\share\main.go`},
		}
		for _, test := range tests {
			if got := URIToPath(test.uri); got != test.want {
				t.Errorf("URIToPath(%q) = %q, want %q", test.uri, got, test.want)
			}
		}
	} else {
		tests := []struct {
			uri  string
			want string
		}{
			{"file:///work/main.go", "/work/main.go"},
			{"file:///work%20dir/main.go", "/work dir/main.go"},
		}
		for _, test := range tests {
			if got := URIToPath(test.uri); got != test.want {
				t.Errorf("URIToPath(%q) = %q, want %q", test.uri, got, test.want)
			}
		}
	}
	for _, uri := range []string{"", "https://example.com/main.go", "not a uri"} {
		if got := URIToPath(uri); got != "" {
			t.Errorf("URIToPath(%q) = %q, want empty string", uri, got)
		}
	}
}

func TestPathURIRoundTrip(t *testing.T) {
	path := "/work dir/sub/main.go"
	if runtime.GOOS == "windows" {
		path = `C:\work dir\sub\main.go`
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("filepath.Abs(%q): %v", path, err)
	}
	if got := URIToPath(PathToURI(abs)); got != abs {
		t.Fatalf("URIToPath(PathToURI(%q)) = %q, want %q", abs, got, abs)
	}
}
