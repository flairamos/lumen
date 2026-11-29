package main

import (
	"testing"
)

// TestDrawerHeightIsSharedAndResizable pins two requirements: every tab uses
// the same tall sheet (source control used to be 560dp while the rest were
// 320dp) and the stored drag height controls the rendered height.
func TestDrawerHeightIsSharedAndResizable(t *testing.T) {
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.showDrawer = true
	a.root = t.TempDir()

	for _, tab := range []int{0, 2, 3} {
		a.drawerTab = tab
		d := a.drawerOverlay(headlessContext(1200, 800))
		if d.Size.Y != 400 {
			t.Fatalf("tab %d drawer height = %d, want 400", tab, d.Size.Y)
		}
	}

	a.drawerHeightDp = 250
	d := a.drawerOverlay(headlessContext(1200, 800))
	if d.Size.Y != 250 {
		t.Fatalf("resized drawer height = %d, want 250", d.Size.Y)
	}

	// Clamp below the minimum instead of producing an unusable strip.
	a.drawerHeightDp = 10
	d = a.drawerOverlay(headlessContext(1200, 800))
	if d.Size.Y < 220 {
		t.Fatalf("clamped drawer height = %d, want >= 220", d.Size.Y)
	}
}

// TestDrawerIsNonModal verifies the floating-overlay test that decides whether
// the editor remains interactive while the drawer is open.
func TestDrawerIsNonModal(t *testing.T) {
	a := newHeadlessApp()
	a.showDrawer = true
	if a.floatingOverlayOpen() {
		t.Fatal("drawer alone must not count as a floating/modal overlay")
	}
	a.showSettings = true
	if !a.floatingOverlayOpen() {
		t.Fatal("settings must count as a floating overlay")
	}
}
