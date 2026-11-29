package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/widget"
)

func TestTabSwitchAfterLayoutRelease(t *testing.T) {
	dir := t.TempDir()
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	a.tabClicks = map[string]*widget.Clickable{}
	a.tabClose = map[string]*widget.Clickable{}
	a.overlayActs = map[string]*widget.Clickable{}
	for i := 0; i < 5; i++ {
		path := filepath.Join(dir, string(rune('a'+i))+".go")
		var b strings.Builder
		b.WriteString("package main\n\n")
		for j := 0; j < 400; j++ {
			b.WriteString("func f() { println(\"hello\") }\n")
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if tab := a.openFile(path); tab == nil {
			t.Fatal("openFile returned nil")
		}
	}
	gtx := headlessContext(1200, 800)
	for round := 0; round < 8; round++ {
		a.active = round % len(a.tabs)
		for _, tab := range a.tabs {
			tab.inactiveSince = time.Now().Add(-2 * layoutReleaseDelay)
		}
		a.layout(gtx)
	}
}
