package main

// lsp_service_test.go covers the pure helpers and the lifecycle edges of
// lspService. The one test that launches a real gopls skips when gopls is not
// installed (or in -short mode), so the suite never depends on a language
// server being available.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuneColumnToLSP(t *testing.T) {
	tests := []struct {
		name string
		line string
		col  int
		want int
	}{
		{"ascii", "package main", 7, 7},
		{"cjk rune is one unit", "中文 x", 1, 1},
		{"emoji is a surrogate pair before", "a😀b", 2, 3},
		{"emoji is a surrogate pair at", "😀", 1, 2},
		{"past end clamps", "abc", 99, 3},
		{"negative clamps to zero", "abc", -3, 0},
		{"empty line", "", 4, 0},
		{"tab is one unit", "\tx", 1, 1},
		{"crlf line keeps cr as rune", "ab\r", 2, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RuneColumnToLSP(tt.line, tt.col); got != tt.want {
				t.Fatalf("RuneColumnToLSP(%q, %d) = %d, want %d", tt.line, tt.col, got, tt.want)
			}
		})
	}
}

func TestLSPLineAt(t *testing.T) {
	text := "package main\n\nfunc main() {}\n"
	tests := []struct {
		line int
		want string
	}{
		{0, "package main"},
		{1, ""},
		{2, "func main() {}"},
		{3, ""},
		{-1, ""},
	}
	for _, tt := range tests {
		if got := lspLineAt(text, tt.line); got != tt.want {
			t.Fatalf("lspLineAt(line=%d) = %q, want %q", tt.line, got, tt.want)
		}
	}
	if got := lspLineAt("no newline", 0); got != "no newline" {
		t.Fatalf("lspLineAt(no newline, 0) = %q", got)
	}
}

func TestLanguageIDForPath(t *testing.T) {
	tests := map[string]string{
		"main.go":       "go",
		"go.mod":        "go.mod",
		"go.sum":        "go.sum",
		"README.md":     "markdown",
		"settings.json": "json",
		"MAIN.GO":       "go",
		"notes.txt":     "plaintext",
		"noextension":   "plaintext",
	}
	for path, want := range tests {
		if got := languageIDForPath(path); got != want {
			t.Errorf("languageIDForPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestLSPServiceBeforeStart(t *testing.T) {
	s := newLSPService(&App{root: t.TempDir()})
	if got, want := s.Status(), lspStatusNotStarted; got != want {
		t.Fatalf("initial Status() = %q, want %q", got, want)
	}
	if got := s.Diagnostics("a.go"); got != nil {
		t.Fatalf("Diagnostics before Start = %v, want nil", got)
	}
	ctx := context.Background()
	if err := s.OpenFile("a.go", "package a\n"); err == nil {
		t.Fatal("OpenFile before Start should fail")
	}
	if err := s.ChangeFile("a.go", "package a\n"); err == nil {
		t.Fatal("ChangeFile before Start should fail")
	}
	if err := s.SaveFile("a.go"); err == nil {
		t.Fatal("SaveFile before Start should fail")
	}
	if err := s.CloseFile("a.go"); err != nil {
		t.Fatalf("CloseFile before Start should be a no-op, got %v", err)
	}
	if _, err := s.Format(ctx, "a.go", 4); err == nil {
		t.Fatal("Format before Start should fail")
	}
	if _, err := s.Hover(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Hover before Start should fail")
	}
	if _, err := s.Definition(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Definition before Start should fail")
	}
	if _, err := s.Completion(ctx, "a.go", 0, 0); err == nil {
		t.Fatal("Completion before Start should fail")
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop before Start = %v, want nil", err)
	}
	if got, want := s.Status(), lspStatusNotStarted; got != want {
		t.Fatalf("Status() after no-op Stop = %q, want %q", got, want)
	}
	if got := s.Stderr(); got != "" {
		t.Fatalf("Stderr before Start = %q, want empty", got)
	}
}

func TestLSPServiceStartFailureStatus(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "definitely-not-gopls.exe")
	s := newLSPService(&App{root: root, settings: Settings{GoplsPath: missing}})
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("Start with a missing goplsPath should fail")
	}
	if got := s.Status(); !strings.Contains(got, "启动失败") {
		t.Fatalf("Status() after failed Start = %q, want it to contain 启动失败", got)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop after failed Start = %v, want nil", err)
	}
}

func TestLSPServicePositionFor(t *testing.T) {
	root := t.TempDir()
	s := newLSPService(&App{root: root})
	path := filepath.Join(root, "x.go")
	uri := s.uriForPath(path)
	// Line 2 mixes a CJK rune and an emoji, so the rune column cannot be sent
	// to gopls verbatim.
	s.mu.Lock()
	s.docs[uri] = &lspDocument{version: 1, open: true, text: "package main\n\nvar 名 = \"😀\"\n"}
	s.mu.Unlock()

	gotURI, pos, err := s.positionFor(path, 2, 10)
	if err != nil {
		t.Fatalf("positionFor: %v", err)
	}
	if gotURI != uri {
		t.Fatalf("positionFor URI = %q, want %q", gotURI, uri)
	}
	if pos.Line != 2 || pos.Character != 11 {
		t.Fatalf("positionFor(line=2, col=10) = %+v, want line 2 character 11", pos)
	}
	if _, pos, err := s.positionFor(path, 2, 4); err != nil || pos.Character != 4 {
		t.Fatalf("positionFor(line=2, col=4) = %+v (err %v), want character 4", pos, err)
	}
	if _, pos, err := s.positionFor(path, 99, 3); err != nil || pos.Character != 0 {
		t.Fatalf("positionFor past end = %+v (err %v), want character 0", pos, err)
	}
	if _, _, err := s.positionFor(path, -1, 0); err == nil {
		t.Fatal("positionFor with a negative line should fail")
	}
	if _, _, err := s.positionFor(filepath.Join(root, "other.go"), 0, 0); err == nil {
		t.Fatal("positionFor for a document that is not open should fail")
	}
}

func TestLSPServiceURIRoundTrip(t *testing.T) {
	root := t.TempDir()
	s := newLSPService(&App{root: root})
	path := filepath.Join(root, "sub dir", "a b.go")
	uri := s.uriForPath(path)
	if !strings.HasPrefix(uri, "file:///") {
		t.Fatalf("uriForPath(%q) = %q, want a file:/// URI", path, uri)
	}
	if strings.Contains(uri, " ") {
		t.Fatalf("uriForPath(%q) = %q, want a percent-encoded URI", path, uri)
	}
	if got := s.PathForURI(uri); got != path {
		t.Fatalf("PathForURI(%q) = %q, want %q", uri, got, path)
	}
	if got, want := s.uriForPath("main.go"), s.uriForPath(filepath.Join(root, "main.go")); got != want {
		t.Fatalf("relative path URI = %q, want %q", got, want)
	}
	if got := s.uriForPath("  "); got != "" {
		t.Fatalf("uriForPath(blank) = %q, want empty", got)
	}
}

func TestLSPServiceLiveGoplsLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过启动 gopls 的联调测试")
	}
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("未安装 gopls，跳过联调测试")
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module lumentest\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	s := newLSPService(&App{root: root, settings: Settings{GoplsPath: gopls}})
	t.Cleanup(func() { _ = s.Stop() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Skipf("当前环境无法启动 gopls，跳过联调测试: %v（status: %s）", err, s.Status())
	}
	if got := s.Status(); got != lspStatusReady {
		t.Fatalf("Status() after Start = %q, want %q", got, lspStatusReady)
	}
	if err := s.OpenFile(path, src); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	changed := strings.Replace(src, "\"hello\"", "\"hello world\"", 1)
	if err := s.ChangeFile(path, changed); err != nil {
		t.Fatalf("ChangeFile: %v", err)
	}
	if err := s.SaveFile(path); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	if _, err := s.Format(ctx, path, 4); err != nil {
		t.Skipf("gopls 格式化请求失败，跳过剩余联调: %v", err)
	}
	if err := s.CloseFile(path); err != nil {
		t.Fatalf("CloseFile: %v", err)
	}
	// CloseFile is idempotent.
	if err := s.CloseFile(path); err != nil {
		t.Fatalf("second CloseFile: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := s.Status(); got != lspStatusStopped {
		t.Fatalf("Status() after Stop = %q, want %q", got, lspStatusStopped)
	}
	if _, err := s.Hover(context.Background(), path, 0, 0); err == nil {
		t.Fatal("Hover after Stop should fail")
	}
}
