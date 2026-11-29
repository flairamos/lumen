package main

import (
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// TestRunGutterSitsBeforeLineNumbers pins the gutter column order: the run
// affordance must be the leftmost column (higher priority than the 100 used by
// gvcode's line numbers), while fold chevrons/breakpoints stay in marksGutter.
func TestRunGutterSitsBeforeLineNumbers(t *testing.T) {
	run := (&runGutter{}).Priority()
	marks := (&marksGutter{}).Priority()
	divider := (&dividerGutter{}).Priority()
	if run <= 100 {
		t.Fatalf("run gutter priority = %d, want > 100 (line numbers)", run)
	}
	if marks >= 100 || marks <= divider {
		t.Fatalf("marks priority = %d, want between divider (%d) and line numbers (100)", marks, divider)
	}
	if divider != 0 {
		t.Fatalf("divider priority = %d, want 0 (rightmost)", divider)
	}
}

// TestRunGutterClickRouting verifies the left column only claims clicks on
// runnable lines; everything else falls through to the fold/breakpoint column.
func TestRunGutterClickRouting(t *testing.T) {
	tab := &Tab{
		Path:    `C:\repo\main.go`,
		Markers: map[int]runMarker{8: {Kind: "run", Name: "main"}},
	}
	g := &runGutter{a: newHeadlessApp(), tab: tab}
	if !g.HandleClick(8, pointer.Source(0), 1, key.Modifiers(0)) {
		t.Fatal("run gutter did not claim a click on a runnable line")
	}
	if g.HandleClick(9, pointer.Source(0), 1, key.Modifiers(0)) {
		t.Fatal("run gutter claimed a click on a line without a marker")
	}
}
