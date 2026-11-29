package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func isolateToolEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GOPATH", filepath.Join(home, "gopath"))
	t.Setenv("GOBIN", "")
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	resetGoEnvCache()
}

func TestCheckDevToolsConfiguredPath(t *testing.T) {
	dir := t.TempDir()
	name := "my-gopls"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := defaultSettings()
	s.GoplsPath = path
	tools := checkDevTools(&s)
	var gopls *devTool
	for i := range tools {
		if tools[i].Name == "gopls" {
			gopls = &tools[i]
		}
	}
	if gopls == nil {
		t.Fatal("gopls not checked")
	}
	if !gopls.Found || gopls.Path != path {
		t.Fatalf("gopls = %+v, want found at %s", gopls, path)
	}
}

func TestCheckDevToolsConfiguredDirectory(t *testing.T) {
	isolateToolEnv(t)
	dir := t.TempDir()
	name := "gopls"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	want := filepath.Join(dir, name)
	if err := os.WriteFile(want, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := defaultSettings()
	s.GoplsPath = dir
	tools := checkDevTools(&s)
	for _, tool := range tools {
		if tool.Name == "gopls" {
			if !tool.Found || tool.Path != want {
				t.Fatalf("gopls = %+v, want found at %s", tool, want)
			}
			// Detection must not rewrite the settings: the discovered path is
			// cached for this session and settings stay user-owned.
			if s.GoplsPath != dir {
				t.Fatalf("checkDevTools mutated settings path to %s", s.GoplsPath)
			}
			return
		}
	}
	t.Fatal("gopls not checked")
}

func TestCheckDevToolsStalePathFallsBackToPATH(t *testing.T) {
	isolateToolEnv(t)
	dir := t.TempDir()
	name := "gopls"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := defaultSettings()
	s.GoplsPath = filepath.Join(t.TempDir(), "old-gopls.exe")
	tools := checkDevTools(&s)
	for _, tool := range tools {
		if tool.Name == "gopls" {
			if !tool.Found || tool.Path != path {
				t.Fatalf("gopls = %+v, want fallback at %s", tool, path)
			}
			return
		}
	}
	t.Fatal("gopls not checked")
}

func TestCheckDevToolsInvalidConfiguredPath(t *testing.T) {
	isolateToolEnv(t)
	s := defaultSettings()
	s.DlvPath = filepath.Join(t.TempDir(), "missing-dlv")
	tools := checkDevTools(&s)
	for _, tool := range tools {
		if tool.Name == "dlv" {
			if tool.Found || tool.Issue == "" {
				t.Fatalf("dlv = %+v, want missing with an issue", tool)
			}
			return
		}
	}
	t.Fatal("dlv not checked")
}

func TestToolInstallDirUsesGOPATH(t *testing.T) {
	isolateToolEnv(t)
	got, err := toolInstallDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(os.Getenv("GOPATH"), "bin")
	if got != want {
		t.Fatalf("toolInstallDir = %s, want %s", got, want)
	}
}

func TestToolInstallDirPrefersGOBIN(t *testing.T) {
	isolateToolEnv(t)
	bin := filepath.Join(t.TempDir(), "managed bin")
	t.Setenv("GOBIN", bin)
	resetGoEnvCache()
	got, err := toolInstallDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(bin) {
		t.Fatalf("toolInstallDir = %s, want GOBIN %s", got, bin)
	}
}

func TestVersionHelpers(t *testing.T) {
	if got := parseVersion("golang.org/x/tools/gopls v0.20.0 go1.23.0 windows/amd64"); got != "0.20.0" {
		t.Fatalf("parseVersion = %q", got)
	}
	if got := parseVersion("ripgrep 14.1.0 (rev abc)"); got != "14.1.0" {
		t.Fatalf("parseVersion = %q", got)
	}
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"0.21.0", "0.20.0", true},
		{"0.20.0", "0.20.0", false},
		{"0.19.0", "0.20.0", false},
		{"1.24.1", "1.24.0", true},
	}
	for _, c := range cases {
		if got := versionNewer(c.latest, c.current); got != c.want {
			t.Errorf("versionNewer(%q,%q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestTailText(t *testing.T) {
	if got := tailText("abcdef", 3); got != "…def" {
		t.Fatalf("tailText = %q", got)
	}
	if got := tailText("abc", 10); got != "abc" {
		t.Fatalf("tailText = %q", got)
	}
}
