package app

import (
	"errors"
	"strings"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/key"

	"lumen/internal/conpty"
)

// filterHasKey reports whether the filter set contains a filter for the given
// key name.
func filterHasKey(filters []event.Filter, name key.Name) bool {
	for _, f := range filters {
		if kf, ok := f.(key.Filter); ok && kf.Name == name {
			return true
		}
	}
	return false
}

// TestFunctionKeysBelongToTheTerminal pins the key routing: the function keys
// are bound to global commands (F5 starts the debugger, F1 opens the palette),
// but a shell expects them as escape sequences. While a terminal pane owns the
// keyboard, the global shortcuts must step aside.
func TestFunctionKeysBelongToTheTerminal(t *testing.T) {
	a := newHeadlessApp()
	a.initCommands()

	// The global keymap knows the function keys.
	if !filterHasKey(a.keymap.filters, key.NameF5) {
		t.Fatal("F5 is not bound globally")
	}
	// The reduced set drops them.
	for _, name := range []key.Name{key.NameF1, key.NameF2, key.NameF3, key.NameF5, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12} {
		if filterHasKey(a.keymap.filtersNoF, name) {
			t.Fatalf("%s is still claimed by the global shortcuts", name)
		}
		if !filterHasKey(a.keymap.filters, name) {
			t.Fatalf("%s disappeared from the global shortcuts", name)
		}
	}
	// The non-function keys stay available.
	if !filterHasKey(a.keymap.filtersNoF, "S") {
		t.Fatal("Ctrl+S disappeared from the reduced key set")
	}
	// And the terminal asks for them.
	tag := &struct{}{}
	_ = tag
	p := newTestTerminalPane()
	if !filterHasKey(vtKeyFilters(&p.vtKeyTag), key.NameF5) {
		t.Fatal("the terminal does not register F5")
	}
}

// TestTerminalStartupFailureOffersRestart makes sure a failed shell start can
// be retried: the pane used to stay on the failure notice with no way out.
func TestTerminalStartupFailureOffersRestart(t *testing.T) {
	a := testApp(t)
	old := terminalStart
	terminalStart = func(cfg conpty.Config) (ptySession, error) {
		return nil, errors.New("boom")
	}
	t.Cleanup(func() { terminalStart = old })

	p := newTerminalPane(a)
	defer p.Close()
	if p.StartShell() {
		t.Fatal("the failed startup reported success")
	}
	p.mu.Lock()
	hadSession, shellExited, notice := p.hadSession, p.shellExited, p.notice
	p.mu.Unlock()
	if !shellExited {
		t.Fatal("the pane does not know the shell exited")
	}
	if !hadSession {
		t.Fatal("the pane does not count as used, so the restart entry stays missing")
	}
	if !strings.Contains(notice, "boom") {
		t.Fatalf("the failure notice is %q", notice)
	}
	// The context menu offers a restart.
	entries := p.tabMenuEntries(a)
	var restart bool
	for _, e := range entries {
		if strings.Contains(e.label, "重新启动") || strings.Contains(e.label, "重启") {
			restart = true
		}
	}
	if !restart {
		labels := make([]string, 0, len(entries))
		for _, e := range entries {
			labels = append(labels, e.label)
		}
		t.Fatalf("no restart entry in the terminal tab menu: %v", labels)
	}
}
