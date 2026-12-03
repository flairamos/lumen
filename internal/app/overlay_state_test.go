package app

import "testing"

func TestCloseAllOverlaysClearsEveryModal(t *testing.T) {
	a := newHeadlessApp()
	a.mergeOpen = true
	a.showGitPrompt = true
	a.showGitConfirm = true
	a.showAppCloseConfirm = true
	a.showSignature = true
	a.showSaveConflict = true
	a.saveConflictTab = &Tab{}
	a.showPalette = true
	a.closeAllOverlays()
	if a.mergeOpen || a.showGitPrompt || a.showGitConfirm || a.showAppCloseConfirm ||
		a.showSignature || a.showSaveConflict || a.saveConflictTab != nil || a.showPalette {
		t.Fatalf("modal state survived closeAllOverlays: merge=%v gitPrompt=%v gitConfirm=%v appClose=%v signature=%v saveConflict=%v palette=%v",
			a.mergeOpen, a.showGitPrompt, a.showGitConfirm, a.showAppCloseConfirm,
			a.showSignature, a.showSaveConflict, a.showPalette)
	}
}

func TestAnyOverlayIncludesMergeAndPrompt(t *testing.T) {
	a := newHeadlessApp()
	if a.anyOverlay() {
		t.Fatal("fresh app reports an overlay")
	}
	a.mergeOpen = true
	if !a.anyOverlay() {
		t.Fatal("merge editor is not in anyOverlay")
	}
	a.mergeOpen = false
	a.showGitPrompt = true
	if !a.anyOverlay() {
		t.Fatal("git prompt is not in anyOverlay")
	}
}

func TestOverlayStackClosesTopmost(t *testing.T) {
	a := newHeadlessApp()
	a.showDiff = true
	a.mergeOpen = true
	// Drawing order and Esc order must both pick showDiff (the top card).
	var draw, close string
	for _, entry := range a.overlayStack() {
		if entry.open() {
			draw = entry.id
			entry.close()
			close = entry.id
			break
		}
	}
	if draw != "diff" || close != "diff" {
		t.Fatalf("top overlay = draw %q close %q, want diff", draw, close)
	}
	if a.showDiff || !a.mergeOpen {
		t.Fatalf("wrong overlay closed: diff=%v merge=%v", a.showDiff, a.mergeOpen)
	}
}
