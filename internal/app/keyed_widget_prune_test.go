package app

import (
	"testing"

	"gioui.org/gesture"
	"gioui.org/widget"
)

// TestKeyedWidgetStatesArePruned guards the per-path widget maps against the
// leak they used to have. treeClicks and tabDrags were only ever added to, so
// every file the tree had ever shown kept a widget.Clickable for the whole
// session, and every closed tab kept its gesture.Drag.
func TestKeyedWidgetStatesArePruned(t *testing.T) {
	a := newHeadlessApp()
	a.treeClicks = map[string]*widget.Clickable{}
	a.tabDrags = map[string]*gesture.Drag{}

	a.beginClickableFrame()
	// Two paths were drawn earlier in the session and one is drawn now.
	a.treeClicks["stale.go"] = &widget.Clickable{}
	a.tabDrags["stale.go"] = &gesture.Drag{}
	a.treeClick("drawn.go")
	a.tabDragFor("drawn.go")
	a.endClickableFrame()

	if _, ok := a.treeClicks["stale.go"]; ok {
		t.Error("treeClicks kept a path that was not drawn this frame")
	}
	if _, ok := a.tabDrags["stale.go"]; ok {
		t.Error("tabDrags kept a path that was not drawn this frame")
	}
	if _, ok := a.treeClicks["drawn.go"]; !ok {
		t.Error("treeClicks dropped a path that was drawn this frame")
	}
	if _, ok := a.tabDrags["drawn.go"]; !ok {
		t.Error("tabDrags dropped a path that was drawn this frame")
	}
}

// TestKeyedWidgetStatesSurviveAcrossFrames checks that a path drawn in two
// consecutive frames keeps the same state object, so a hover or an in-flight
// press is not reset by the pruning.
func TestKeyedWidgetStatesSurviveAcrossFrames(t *testing.T) {
	a := newHeadlessApp()
	a.treeClicks = map[string]*widget.Clickable{}
	a.tabDrags = map[string]*gesture.Drag{}

	a.beginClickableFrame()
	first := a.treeClick("kept.go")
	firstDrag := a.tabDragFor("kept.go")
	a.endClickableFrame()

	a.beginClickableFrame()
	second := a.treeClick("kept.go")
	secondDrag := a.tabDragFor("kept.go")
	a.endClickableFrame()

	if first != second {
		t.Error("treeClicks rebuilt a clickable that was drawn again")
	}
	if firstDrag != secondDrag {
		t.Error("tabDrags rebuilt a drag that was drawn again")
	}
}
