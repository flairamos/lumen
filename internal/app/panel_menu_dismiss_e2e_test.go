package app

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
)

// panelMenuHarness lays out the tree menu card plus the dismiss layer inside a
// live Gio input router, so a queued press is delivered exactly the way the
// window would deliver it.
type panelMenuHarness struct {
	a   *App
	r   *input.Router
	gtx *layout.Context
}

func newPanelMenuHarness(t *testing.T) *panelMenuHarness {
	t.Helper()
	a := newHeadlessApp()
	a.root = t.TempDir()
	a.treeMenu = true
	a.treeMenuPath = a.root
	a.treeMenuDir = true
	a.treeMenuX, a.treeMenuY = 40, 40
	gtx, r := routedContext(600, 400)
	return &panelMenuHarness{a: a, r: r, gtx: &gtx}
}

func (h *panelMenuHarness) frame() {
	a := h.a
	layOutIn(h.gtx, h.r, func(gtx C) D {
		a.snapshotPanelMenus()
		return layout.Stack{Alignment: layout.NW}.Layout(gtx,
			layout.Stacked(func(gtx C) D { return a.treeMenuView(gtx) }),
			layout.Stacked(func(gtx C) D { return a.panelMenuDismissLayer(gtx) }),
		)
	})
}

// TestTreeMenuClosesOnOutsidePress is the end-to-end contract: with a right-click
// menu open, a press anywhere outside the card dismisses it.
func TestTreeMenuClosesOnOutsidePress(t *testing.T) {
	h := newPanelMenuHarness(t)
	h.frame() // publish the hit areas of the open menu

	clickAt(h.r, image.Pt(500, 350), 0)
	h.frame()

	if h.a.treeMenu {
		t.Fatal("menu still open after a press outside the card")
	}
}

// pressAt queues only the press half of a click. A row's clickable needs the
// matching release to fire, so a press that closes the menu would swallow the
// click entirely; this is what the dismiss layer must not do.
func pressAt(r *input.Router, p image.Point) {
	r.Queue(pointer.Event{
		Kind:     pointer.Press,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Point{X: float32(p.X), Y: float32(p.Y)},
	})
}

// TestTreeMenuStaysOpenOnCardPress: a press on a menu row must not dismiss the
// menu, because the row still needs the matching release to become a click.
func TestTreeMenuStaysOpenOnCardPress(t *testing.T) {
	h := newPanelMenuHarness(t)
	h.frame()

	// The card is anchored at (40,40) and is 212dp wide with 31dp rows; the
	// first row's centre is well inside it.
	pressAt(h.r, image.Pt(120, 60))
	h.frame()

	if !h.a.treeMenu {
		t.Fatal("menu was dismissed by a press on its own row")
	}
}

// TestTreeMenuStaysOpenOnCardPadding: the card's 4dp top inset is not a row, so
// nothing else would consume the press — the menu must still stay open, which
// proves the dismiss layer is reading the card itself and not just relying on
// the rows to swallow the press.
func TestTreeMenuStaysOpenOnCardPadding(t *testing.T) {
	h := newPanelMenuHarness(t)
	h.frame()

	pressAt(h.r, image.Pt(120, 42))
	h.frame()

	if !h.a.treeMenu {
		t.Fatal("menu was dismissed by a press on its own card padding")
	}
}

// TestTreeMenuRowStillClicks: the whole point of keeping the menu open on a
// card press is that the row's click survives. Press and release on a row must
// still run the entry.
func TestTreeMenuRowStillClicks(t *testing.T) {
	h := newPanelMenuHarness(t)
	h.frame()

	clickAt(h.r, image.Pt(120, 60), 0)
	h.frame()

	// Whatever the first entry does, it must have run: no context menu survives
	// a completed click on one of its own rows.
	if h.a.treeMenu {
		t.Fatal("menu still open after a completed click on its own row")
	}
}

// TestTreeMenuSurvivesItsOwnOpeningPress: the press that opens the menu must not
// dismiss it in the same gesture.
func TestTreeMenuSurvivesItsOwnOpeningPress(t *testing.T) {
	h := newPanelMenuHarness(t)
	// The menu is closed when the frame starts; the press being processed opens
	// it, so the dismiss layer must leave it alone.
	h.a.treeMenu = false
	h.frame()

	h.a.treeMenu = true
	h.a.treeMenuX, h.a.treeMenuY = 40, 40
	clickAt(h.r, image.Pt(500, 350), 0)
	h.frame()

	if !h.a.treeMenu {
		t.Fatal("the press that opened the menu also closed it")
	}
}
