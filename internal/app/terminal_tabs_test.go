package app

import "testing"

func TestRunnableTerminalSpawnsSparePane(t *testing.T) {
	a := newHeadlessApp()
	if a.terminalPane == nil {
		a.terminalPane = newTerminalPane(a)
	}
	if a.terminalPane == nil {
		t.Fatal("could not create terminal pane")
	}
	a.terminals = []*terminalPane{a.terminalPane}
	a.terminalPane.running = true
	busy := a.terminalPane
	got := a.runnableTerminal()
	if got == nil || got == busy {
		t.Fatalf("runnableTerminal returned the busy pane")
	}
	if len(a.terminals) != 2 || a.terminalPane != got {
		t.Fatalf("terminals=%d active=%p got=%p", len(a.terminals), a.terminalPane, got)
	}
	a.closeAllTerminals()
}
