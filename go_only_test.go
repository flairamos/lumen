package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
)

func TestGoFileDetection(t *testing.T) {
	cases := []struct {
		path string
		src  bool
		doc  bool
	}{
		{`C:\repo\main.go`, true, true},
		{`C:\repo\MAIN.GO`, true, true},
		{`C:\repo\go.mod`, false, true},
		{`C:\repo\go.sum`, false, true},
		{`C:\repo\notes.md`, false, false},
		{`C:\repo\main.go.txt`, false, false},
		{`C:\repo\script.ts`, false, false},
	}
	for _, tc := range cases {
		if got := isGoSource(tc.path); got != tc.src {
			t.Errorf("isGoSource(%q) = %v, want %v", tc.path, got, tc.src)
		}
		if got := isGoDocument(tc.path); got != tc.doc {
			t.Errorf("isGoDocument(%q) = %v, want %v", tc.path, got, tc.doc)
		}
	}
}

// TestRequireGoTabRejectsOtherLanguages pins the Go-only scope: Go-specific
// actions must explain themselves instead of asking gopls about a JSON file.
func TestRequireGoTabRejectsOtherLanguages(t *testing.T) {
	a := newHeadlessApp()
	a.tabs = []*Tab{{Path: `C:\repo\config.json`}}
	a.active = 0
	if tab := a.requireGoTab("格式化"); tab != nil {
		t.Fatalf("requireGoTab returned %v for a JSON file", tab.Path)
	}
	if !strings.Contains(a.status, "仅支持 Go 文件") {
		t.Fatalf("status = %q, want a Go-only hint", a.status)
	}
	a.tabs[0].Path = `C:\repo\main.go`
	if tab := a.requireGoTab("格式化"); tab == nil {
		t.Fatal("requireGoTab rejected a .go file")
	}
	a.tabs = nil
	a.active = -1
	if tab := a.requireGoTab("格式化"); tab != nil || a.status != "没有打开的文件" {
		t.Fatalf("no tab: tab=%v status=%q", tab, a.status)
	}
}

func TestResolveGoBinPrecedence(t *testing.T) {
	cases := []struct {
		gobin   string
		gopaths []string
		want    string
	}{
		{`D:\tools\bin`, []string{`D:\gopath`}, `D:\tools\bin`},
		{"", []string{`D:\gopath`}, filepath.Join(`D:\gopath`, "bin")},
		{"", []string{`D:\gopath`, `E:\other`}, filepath.Join(`D:\gopath`, "bin")},
		{"  ", nil, ""},
	}
	for _, tc := range cases {
		if got := resolveGoBin(tc.gobin, tc.gopaths); got != tc.want {
			t.Errorf("resolveGoBin(%q,%v) = %q, want %q", tc.gobin, tc.gopaths, got, tc.want)
		}
	}
}

func TestMissingInstallableTools(t *testing.T) {
	tools := []devTool{
		{Name: "go", Found: false},
		{Name: "gopls", Found: false, Module: "golang.org/x/tools/gopls@latest"},
		{Name: "dlv", Found: true, Module: "github.com/go-delve/delve/cmd/dlv@latest"},
		{Name: "staticcheck", Found: false, Module: "honnef.co/go/tools/cmd/staticcheck@latest"},
		{Name: "rg", Found: false, Portable: true},
	}
	got := missingInstallableTools(tools)
	names := make([]string, 0, len(got))
	for _, tool := range got {
		names = append(names, tool.Name)
	}
	want := []string{"gopls", "staticcheck", "rg"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("missing installable = %v, want %v", names, want)
	}
}

// TestStateDirLivesUnderGOPATH pins the "state and cache belong to GOPATH"
// requirement.
func TestStateDirLivesUnderGOPATH(t *testing.T) {
	isolateToolEnv(t)
	root := os.Getenv("GOPATH")
	got := lumenStateDir()
	want := filepath.Join(root, "lumen")
	if got != want {
		t.Fatalf("lumenStateDir = %q, want %q", got, want)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Fatalf("state dir was not created: %v", err)
	}
	if statePath := workspaceStatePath(); !strings.HasPrefix(statePath, want) {
		t.Fatalf("workspaceStatePath = %q, want under %q", statePath, want)
	}
}

func TestWelcomeAboutAndKeysLayoutSmoke(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.recentsList.Axis = layout.Vertical
	a.keysList.Axis = layout.Vertical
	recent := t.TempDir()
	a.recents = []string{recent}

	if d := a.welcome(headlessContext(1200, 800)); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("welcome dimensions = %v", d.Size)
	}
	a.root = recent
	if d := a.welcome(headlessContext(1200, 800)); d.Size.X <= 0 {
		t.Fatalf("workspace welcome dimensions = %v", d.Size)
	}
	if d := a.aboutOverlay(headlessContext(1200, 900)); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("about dimensions = %v", d.Size)
	}
	if d := a.keysOverlay(headlessContext(1200, 900)); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("keys dimensions = %v", d.Size)
	}
}

func TestEmptyStatesAndToast(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	gtx := headlessContext(1000, 500)
	if d := a.drawerBody(gtx); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("empty problems dimensions = %v", d.Size)
	}

	a.status = "已保存 main.go"
	a.tickFeedback(gtx)
	if a.toastText != "已保存 main.go" || a.toastAt.IsZero() {
		t.Fatalf("toast not recorded: %q %v", a.toastText, a.toastAt)
	}
	a.toastAt = gtx.Now.Add(-500 * time.Millisecond)
	if d := a.toastLayer(gtx); d.Size.X <= 0 {
		t.Fatalf("toast dimensions = %v", d.Size)
	}

	a.toolInstalling = "dlv"
	if label := a.busyLabel(); !strings.Contains(label, "dlv") {
		t.Fatalf("busyLabel = %q", label)
	}
	if d := a.busyChip(gtx); d.Size.X <= 0 {
		t.Fatalf("busy chip dimensions = %v", d.Size)
	}
	a.statusProgressLine(gtx, 1000)
}

func TestIconAssets(t *testing.T) {
	ico, err := os.ReadFile("assets/icon.ico")
	if err != nil {
		t.Fatal(err)
	}
	if len(ico) < 1000 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 {
		t.Fatalf("assets/icon.ico is not a multi-image ICO (len=%d)", len(ico))
	}
	png, err := os.ReadFile("assets/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(png) < 1000 || string(png[1:4]) != "PNG" {
		t.Fatalf("assets/icon.png is not a PNG (len=%d)", len(png))
	}
}
